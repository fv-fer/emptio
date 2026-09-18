// Package service: the personal half of search — the searches a person saved,
// and the ones the search box remembers. (See service.go for the query layer.)
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/search-service/internal/model"
	goredis "github.com/redis/go-redis/v9"
)

// SavedSearchRepository is what the personal surface needs from storage.
type SavedSearchRepository interface {
	CreateSavedSearch(ctx context.Context, s model.SavedSearch) (*model.SavedSearch, error)
	ListSavedSearches(ctx context.Context, userID string) ([]model.SavedSearch, error)
	GetSavedSearch(ctx context.Context, id, userID string) (*model.SavedSearch, error)
	UpdateSavedSearch(ctx context.Context, id, userID string, name *string, paused *bool) (*model.SavedSearch, error)
	DeleteSavedSearch(ctx context.Context, id, userID string) (bool, error)
	CountSavedSearches(ctx context.Context, userID string) (int, error)
}

// recentsTTL is how long a search box remembers. Losing the list costs a
// suggestion, not data — the same reasoning as the viewed-history cache.
const recentsTTL = 90 * 24 * time.Hour

// Personal holds a user's own search state: the reminders they set and the
// searches they typed.
//
// Reminders live in Postgres (they cause mail, so they have to survive
// everything) and recents live in Redis (they cause a dropdown, so they do
// not). Signed-out visitors keep their own list in localStorage and never
// reach this code — nothing here is called anonymously.
type Personal struct {
	repo   SavedSearchRepository
	rdb    *goredis.Client
	logger *slog.Logger
}

// NewPersonal builds the personal surface.
func NewPersonal(repo SavedSearchRepository, rdb *goredis.Client, logger *slog.Logger) *Personal {
	return &Personal{repo: repo, rdb: rdb, logger: logger}
}

// CreateSavedSearch stores a reminder. It is idempotent by fingerprint, capped
// per user, and refuses an empty search: a reminder for "everything" would mail
// the whole catalogue.
func (p *Personal) CreateSavedSearch(ctx context.Context, userID, name, q string, f model.Filters) (*model.SavedSearch, error) {
	if userID == "" {
		return nil, sharederrors.ErrForbidden("sign in to be reminded")
	}
	q = strings.TrimSpace(q)
	if q == "" && f.Empty() {
		return nil, sharederrors.ErrInvalidInput("choose at least one filter to be reminded about")
	}
	name = strings.TrimSpace(name)
	if len(name) > 80 {
		name = name[:80]
	}
	fp := model.Fingerprint(q, f)
	// The cap is checked against the fingerprints the user already has: the
	// same search pressed twice is not an 11th reminder, it is the first one.
	existing, err := p.repo.ListSavedSearches(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(existing) >= model.MaxSavedSearches {
		found := false
		for _, e := range existing {
			if e.Fingerprint == fp {
				found = true
				break
			}
		}
		if !found {
			return nil, sharederrors.ErrConflictMsg(fmt.Sprintf(
				"možete pratiti najviše %d pretraga — obrišite neku od postojećih", model.MaxSavedSearches))
		}
	}
	if name == "" {
		// The client names a search from the labels it is showing ("Bicikli ·
		// Zagreb · do 300 €"); when it does not, the query itself is a better
		// name than anything this service could invent from ids.
		name = q
	}
	if name == "" {
		name = "Moja pretraga"
	}
	return p.repo.CreateSavedSearch(ctx, model.SavedSearch{
		ID:          idgen.NewID(),
		UserID:      userID,
		Name:        name,
		Q:           q,
		Filters:     f,
		Fingerprint: fp,
	})
}

// ListSavedSearches returns the user's reminders.
func (p *Personal) ListSavedSearches(ctx context.Context, userID string) ([]model.SavedSearch, error) {
	if userID == "" {
		return nil, sharederrors.ErrForbidden("sign in to see your reminders")
	}
	return p.repo.ListSavedSearches(ctx, userID)
}

// UpdateSavedSearch renames and/or pauses one reminder.
func (p *Personal) UpdateSavedSearch(ctx context.Context, id, userID string, name *string, paused *bool) (*model.SavedSearch, error) {
	if userID == "" {
		return nil, sharederrors.ErrForbidden("sign in to change your reminders")
	}
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if trimmed == "" {
			return nil, sharederrors.ErrInvalidInput("name cannot be empty")
		}
		if len(trimmed) > 80 {
			trimmed = trimmed[:80]
		}
		name = &trimmed
	}
	return p.repo.UpdateSavedSearch(ctx, id, userID, name, paused)
}

// DeleteSavedSearch removes one reminder.
func (p *Personal) DeleteSavedSearch(ctx context.Context, id, userID string) (bool, error) {
	if userID == "" {
		return false, sharederrors.ErrForbidden("sign in to change your reminders")
	}
	return p.repo.DeleteSavedSearch(ctx, id, userID)
}

// RecentSearches returns the user's last searches, newest first.
func (p *Personal) RecentSearches(ctx context.Context, userID string) ([]model.RecentSearch, error) {
	if userID == "" || p.rdb == nil {
		return []model.RecentSearch{}, nil
	}
	raw, err := p.rdb.LRange(ctx, model.RecentKey(userID), 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("recent searches: %w", err)
	}
	out := make([]model.RecentSearch, 0, len(raw))
	for _, item := range raw {
		var r model.RecentSearch
		if err := json.Unmarshal([]byte(item), &r); err != nil {
			// A single unreadable entry is dropped, not fatal: this list is a
			// convenience, and one bad row must not empty the dropdown.
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// RecordRecentSearch moves a search to the top of the list (the same search
// twice moves instead of duplicating), trims to the cap and refreshes the TTL.
func (p *Personal) RecordRecentSearch(ctx context.Context, userID string, r model.RecentSearch) error {
	if userID == "" || p.rdb == nil {
		return nil
	}
	r.Q = strings.TrimSpace(r.Q)
	if r.Q == "" && r.Filters.Empty() {
		return nil
	}
	if r.At.IsZero() {
		r.At = time.Now().UTC()
	}
	// The fingerprint is the dedup key: searching the same thing twice must not
	// fill eight slots with one search.
	entry, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("encode recent search: %w", err)
	}
	key := model.RecentKey(userID)
	items, err := p.rdb.LRange(ctx, key, 0, -1).Result()
	if err != nil {
		return fmt.Errorf("read recent searches: %w", err)
	}
	fp := model.Fingerprint(r.Q, r.Filters)
	for _, item := range items {
		var existing model.RecentSearch
		if err := json.Unmarshal([]byte(item), &existing); err != nil {
			continue
		}
		if model.Fingerprint(existing.Q, existing.Filters) == fp {
			if err := p.rdb.LRem(ctx, key, 0, item).Err(); err != nil {
				return fmt.Errorf("dedupe recent search: %w", err)
			}
		}
	}
	pipe := p.rdb.TxPipeline()
	pipe.LPush(ctx, key, entry)
	pipe.LTrim(ctx, key, 0, model.MaxRecentSearches-1)
	pipe.Expire(ctx, key, recentsTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("record recent search: %w", err)
	}
	return nil
}

// ForgetRecentSearch removes ONE entry ("×" in the panel). The list is eight
// JSON entries, so this reads it, drops the matching fingerprint and writes it
// back — a Lua script would save a round trip and cost the readability of the
// only interesting line here.
func (p *Personal) ForgetRecentSearch(ctx context.Context, userID, q string, f model.Filters) error {
	if userID == "" || p.rdb == nil {
		return nil
	}
	key := model.RecentKey(userID)
	items, err := p.rdb.LRange(ctx, key, 0, -1).Result()
	if err != nil {
		return fmt.Errorf("read recent searches: %w", err)
	}
	want := model.Fingerprint(strings.TrimSpace(q), f)
	kept := make([]interface{}, 0, len(items))
	for _, item := range items {
		var existing model.RecentSearch
		if err := json.Unmarshal([]byte(item), &existing); err != nil {
			continue
		}
		if model.Fingerprint(existing.Q, existing.Filters) == want {
			continue
		}
		kept = append(kept, item)
	}
	if len(kept) == len(items) {
		return nil // nothing matched: forget is idempotent
	}
	pipe := p.rdb.TxPipeline()
	pipe.Del(ctx, key)
	if len(kept) > 0 {
		pipe.RPush(ctx, key, kept...)
		pipe.Expire(ctx, key, recentsTTL)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("forget recent search: %w", err)
	}
	return nil
}

// ClearRecentSearches empties the list ("Obriši povijest").
func (p *Personal) ClearRecentSearches(ctx context.Context, userID string) error {
	if userID == "" || p.rdb == nil {
		return nil
	}
	if err := p.rdb.Del(ctx, model.RecentKey(userID)).Err(); err != nil {
		return fmt.Errorf("clear recent searches: %w", err)
	}
	return nil
}
