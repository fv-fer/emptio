// Package catalog keeps the leaf categories the vision model chooses from.
//
// The taxonomy lives in the listings service, and it changes when the catalogue
// does (the seed is the source of truth). Rather than a copy baked into the
// model server, or a fetch per suggestion, this is a snapshot with a content
// VERSION: the leaves are re-fetched at most once per refresh interval, and the
// version is a hash of the list itself — so it changes exactly when the taxonomy
// does, and a cached suggestion can say which taxonomy it was made against
// without anybody having to remember a version number.
package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/fv-fer/emptio/services/trust-service/internal/vision"
)

// refreshInterval is how long a snapshot is trusted. The taxonomy changes a few
// times a year; a few minutes of staleness costs one wrong leaf at worst, and a
// fetch per suggestion would put the listings service in the path of every
// photo upload.
const refreshInterval = 10 * time.Minute

// Catalog holds the current leaves and their version.
type Catalog struct {
	baseURL string
	http    *http.Client

	mu      sync.Mutex
	leaves  []vision.Category
	version string
	fetched time.Time
}

// New builds a catalog reading GET {baseURL}/api/v1/categories.
func New(baseURL string) *Catalog {
	return &Catalog{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: 5 * time.Second},
	}
}

type category struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ParentID string `json:"parent_id"`
}

// Leaves returns the leaf categories (the ones nobody's parent) with their full
// paths, and the version of the snapshot they came from.
//
// A fetch failure with a warm snapshot keeps serving the snapshot: the model
// asking about a taxonomy that is ten minutes old is better than a seller
// getting no suggestion because listings-service blinked.
func (c *Catalog) Leaves(ctx context.Context) ([]vision.Category, string, error) {
	if c == nil || c.baseURL == "" {
		return nil, "", fmt.Errorf("catalog: not configured")
	}
	c.mu.Lock()
	if len(c.leaves) > 0 && time.Since(c.fetched) < refreshInterval {
		leaves, version := c.leaves, c.version
		c.mu.Unlock()
		return leaves, version, nil
	}
	c.mu.Unlock()

	leaves, version, err := c.fetch(ctx)
	if err != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(c.leaves) > 0 {
			return c.leaves, c.version, nil
		}
		return nil, "", err
	}
	c.mu.Lock()
	c.leaves, c.version, c.fetched = leaves, version, time.Now()
	c.mu.Unlock()
	return leaves, version, nil
}

// Version returns the current snapshot's version without fetching ("" when
// nothing has been fetched yet).
func (c *Catalog) Version() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version
}

func (c *Catalog) fetch(ctx context.Context) ([]vision.Category, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/categories", nil)
	if err != nil {
		return nil, "", err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("catalog: fetch categories: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("catalog: fetch categories: http %d", res.StatusCode)
	}
	var body struct {
		Categories []category `json:"categories"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return nil, "", fmt.Errorf("catalog: decode categories: %w", err)
	}

	byID := make(map[string]category, len(body.Categories))
	for _, cat := range body.Categories {
		byID[cat.ID] = cat
	}
	isParent := make(map[string]bool, len(body.Categories))
	for _, cat := range body.Categories {
		if cat.ParentID != "" {
			isParent[cat.ParentID] = true
		}
	}
	leaves := make([]vision.Category, 0, len(body.Categories))
	for _, cat := range body.Categories {
		if isParent[cat.ID] {
			continue
		}
		leaves = append(leaves, vision.Category{ID: cat.ID, Path: pathOf(cat, byID)})
	}
	if len(leaves) == 0 {
		return nil, "", fmt.Errorf("catalog: the taxonomy has no leaves")
	}
	// Sorted, so the version does not change when the API reorders rows.
	sortLeaves(leaves)
	return leaves, versionOf(leaves), nil
}

// pathOf walks parent_id up to the root: "Sport, hobi i slobodno vrijeme >
// Bicikli". The model is told the path, not just the name, because "Bicikli"
// alone is ambiguous in a catalogue with bicycle parts.
func pathOf(c category, byID map[string]category) string {
	names := []string{c.Name}
	seen := map[string]bool{c.ID: true}
	for cur := c.ParentID; cur != ""; {
		if seen[cur] {
			break // a cycle in the data: stop rather than loop forever
		}
		seen[cur] = true
		parent, ok := byID[cur]
		if !ok {
			break
		}
		names = append([]string{parent.Name}, names...)
		cur = parent.ParentID
	}
	return strings.Join(names, " > ")
}

func sortLeaves(leaves []vision.Category) {
	for i := 1; i < len(leaves); i++ {
		for j := i; j > 0 && leaves[j].ID < leaves[j-1].ID; j-- {
			leaves[j], leaves[j-1] = leaves[j-1], leaves[j]
		}
	}
}

// versionOf hashes the leaf list: the same taxonomy always produces the same
// string, and any change to an id or a path produces a different one.
func versionOf(leaves []vision.Category) string {
	h := sha256.New()
	for _, c := range leaves {
		h.Write([]byte(c.ID))
		h.Write([]byte{0})
		h.Write([]byte(c.Path))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}
