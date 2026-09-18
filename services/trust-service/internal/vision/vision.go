// Package vision talks to the local model that suggests a category from a
// seller's photo.
//
// The model is OPTIONAL INFRASTRUCTURE: it runs on whatever machine has the
// GPU, reachable over the LAN, and `vision/` in this repository is the half that
// runs THERE (server.py, ask.py, its README). This package is the half that runs
// here: it sends one image and a list of leaf categories, and reads one answer
// back.
//
// Three decisions are baked into the shape of this package:
//
//   - **The category list travels with every request.** The taxonomy is seeded
//     data that changes; a model server holding its own copy would answer with
//     ids that no longer exist. The caller (the catalog) fetches and caches the
//     leaves, and the model is a pure function of (image, list).
//   - **base64, not a URL.** A presigned MinIO URL carries the compose-internal
//     host (a documented pitfall in this repo) and would need the model PC to
//     reach object storage. 100–200 kB of base64 is cheaper than that
//     dependency.
//   - **A failure is not an answer.** Every error path returns an error and no
//     category: the caller falls back to the title heuristic, which is what the
//     product did before this package existed. A timeout is a slightly worse
//     suggestion, never a spinner a seller is waiting on.
package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Category is one leaf of the taxonomy with its full path, as the model sees it
// ("Sport, hobi i slobodno vrijeme > Bicikli").
type Category struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

// Alternative is a runner-up, kept so the UI can offer "nije ovo? onda…".
type Alternative struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
}

// Result is what the model answered.
type Result struct {
	CategoryID   string
	Confidence   float64
	Alternatives []Alternative
	Model        string
	LatencyMS    int64
}

// Suggester is the seam: the service depends on this, so a test (and the day
// the model changes) does not need a GPU or an HTTP server.
type Suggester interface {
	Suggest(ctx context.Context, image []byte, contentType string, leaves []Category) (Result, error)
}

// DefaultTopK is how many alternatives the model is asked for.
const DefaultTopK = 3

// Client is the HTTP client for the model server.
type Client struct {
	// URL is the server's base (VISION_URL). Empty means "not configured": the
	// constructor returns nil in that case, which is how the feature is off.
	URL   string
	Token string
	TopK  int
	HTTP  *http.Client
}

// New builds a client. An empty url returns nil — deliberately, because the
// callers treat a nil Suggester as "no vision" rather than as an error, and
// that is exactly what a deployment without a GPU should get.
func New(url, token string, timeout time.Duration) *Client {
	if strings.TrimSpace(url) == "" {
		return nil
	}
	if timeout <= 0 {
		timeout = 2500 * time.Millisecond
	}
	return &Client{
		URL:   strings.TrimRight(url, "/"),
		Token: token,
		TopK:  DefaultTopK,
		HTTP:  &http.Client{Timeout: timeout},
	}
}

type suggestRequest struct {
	ImageBase64 string     `json:"image_base64"`
	ContentType string     `json:"content_type"`
	Categories  []Category `json:"categories"`
	TopK        int        `json:"top_k"`
}

type suggestResponse struct {
	CategoryID   string  `json:"category_id"`
	Confidence   float64 `json:"confidence"`
	Alternatives []struct {
		ID    string  `json:"id"`
		Score float64 `json:"score"`
	} `json:"alternatives"`
	Model     string `json:"model"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error"`
}

// Suggest sends one image and the leaf categories, and reads one answer.
//
// An answer naming a category that was not in the list is DISCARDED rather than
// returned: a model that invents an id would otherwise have the seller's photo
// filed under a category that does not exist.
func (c *Client) Suggest(ctx context.Context, image []byte, contentType string, leaves []Category) (Result, error) {
	if c == nil {
		return Result{}, fmt.Errorf("vision: not configured")
	}
	if len(image) == 0 {
		return Result{}, fmt.Errorf("vision: no image")
	}
	if len(leaves) == 0 {
		return Result{}, fmt.Errorf("vision: no categories to choose from")
	}
	topK := c.TopK
	if topK <= 0 {
		topK = DefaultTopK
	}
	body, err := json.Marshal(suggestRequest{
		ImageBase64: base64.StdEncoding.EncodeToString(image),
		ContentType: contentType,
		Categories:  leaves,
		TopK:        topK,
	})
	if err != nil {
		return Result{}, fmt.Errorf("vision: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/v1/suggest-category", bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 2500 * time.Millisecond}
	}
	started := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("vision: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if res.StatusCode != http.StatusOK {
		// 503 is the model's "busy, one at a time" answer, and it is the common
		// one under a page-load burst; 401 a bad token; 413 an image too big.
		// All three are the same thing to a seller: no suggestion this time.
		return Result{}, fmt.Errorf("vision: http %d: %s", res.StatusCode, truncate(string(raw), 160))
	}
	var parsed suggestResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Result{}, fmt.Errorf("vision: decode response: %w", err)
	}
	if parsed.CategoryID == "" {
		return Result{}, nil // a legitimate answer: "no idea"
	}
	if !hasCategory(leaves, parsed.CategoryID) {
		return Result{}, fmt.Errorf("vision: answer %q is not one of the %d categories sent", parsed.CategoryID, len(leaves))
	}
	out := Result{
		CategoryID: parsed.CategoryID,
		Confidence: clamp01(parsed.Confidence),
		Model:      parsed.Model,
		LatencyMS:  parsed.LatencyMS,
	}
	if out.LatencyMS == 0 {
		out.LatencyMS = time.Since(started).Milliseconds()
	}
	for _, a := range parsed.Alternatives {
		if !hasCategory(leaves, a.ID) || a.ID == parsed.CategoryID {
			continue
		}
		out.Alternatives = append(out.Alternatives, Alternative{ID: a.ID, Score: clamp01(a.Score)})
		if len(out.Alternatives) == topK {
			break
		}
	}
	return out, nil
}

// Health asks the model server whether it is up, for the metrics endpoint: "the
// model PC is off" should be visible on a dashboard before a seller notices.
func (c *Client) Health(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("vision: not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/healthz", nil)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("vision health: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("vision health: http %d", res.StatusCode)
	}
	return nil
}

func hasCategory(leaves []Category, id string) bool {
	for _, c := range leaves {
		if c.ID == id {
			return true
		}
	}
	return false
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
