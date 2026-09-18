package service_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/search-service/internal/history"
	"github.com/fv-fer/emptio/services/search-service/internal/model"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
	goredis "github.com/redis/go-redis/v9"
)

// ── Redis, or a skip ─────────────────────────────────────────────────────────

// testRedis connects to the dev Redis (REDIS_ADDR, localhost:6379 by default).
// The recents list is a Redis list and testing it against a map would test the
// fake, not the feature; a machine without Redis skips instead of failing, the
// same way the repository tests skip without TEST_DATABASE_URL.
func testRedis(t *testing.T) *goredis.Client {
	t.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	rdb := goredis.NewClient(&goredis.Options{Addr: addr})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		t.Skipf("no redis at %s: %v", addr, err)
	}
	t.Cleanup(func() { _ = rdb.Close() })
	return rdb
}

// uniqueUser keeps concurrent runs (and repeated local runs) out of each
// other's keys.
func uniqueUser(prefix string) string {
	return fmt.Sprintf("test-%s-%d", prefix, time.Now().UnixNano())
}

func cleanupRedis(t *testing.T, user string) {
	t.Helper()
	rdb := testRedis(t)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rdb.Del(ctx, model.RecentKey(user)).Err()
	})
}

// pushViews records views so the LAST id given is the most recent one.
func pushViews(ctx context.Context, rdb *goredis.Client, user string, ids ...string) error {
	for _, id := range ids {
		if err := history.PushView(ctx, rdb, user, id); err != nil {
			return err
		}
	}
	return nil
}

// ── fakes ────────────────────────────────────────────────────────────────────

// fakeSavedRepo is the saved-search storage, in memory. UNIQUE (user,
// fingerprint) is reproduced because it is the behaviour under test.
type fakeSavedRepo struct {
	rows map[string]*model.SavedSearch // by id
}

func newSavedRepo() *fakeSavedRepo { return &fakeSavedRepo{rows: map[string]*model.SavedSearch{}} }

func (r *fakeSavedRepo) CreateSavedSearch(_ context.Context, s model.SavedSearch) (*model.SavedSearch, error) {
	for _, existing := range r.rows {
		if existing.UserID == s.UserID && existing.Fingerprint == s.Fingerprint {
			existing.Name = s.Name
			return existing, nil
		}
	}
	s.LastCheckedAt = time.Now().UTC()
	s.CreatedAt = time.Now().UTC()
	stored := s
	r.rows[s.ID] = &stored
	return &stored, nil
}

func (r *fakeSavedRepo) ListSavedSearches(_ context.Context, userID string) ([]model.SavedSearch, error) {
	out := []model.SavedSearch{}
	for _, s := range r.rows {
		if s.UserID == userID {
			out = append(out, *s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *fakeSavedRepo) GetSavedSearch(_ context.Context, id, userID string) (*model.SavedSearch, error) {
	if s, ok := r.rows[id]; ok && s.UserID == userID {
		return s, nil
	}
	return nil, sharederrors.ErrNotFound
}

func (r *fakeSavedRepo) UpdateSavedSearch(_ context.Context, id, userID string, name *string, paused *bool) (*model.SavedSearch, error) {
	s, ok := r.rows[id]
	if !ok || s.UserID != userID {
		return nil, sharederrors.ErrNotFound
	}
	if name != nil {
		s.Name = *name
	}
	if paused != nil {
		s.AlertsPaused = *paused
	}
	return s, nil
}

func (r *fakeSavedRepo) DeleteSavedSearch(_ context.Context, id, userID string) (bool, error) {
	s, ok := r.rows[id]
	if !ok || s.UserID != userID {
		return false, nil
	}
	delete(r.rows, id)
	return true, nil
}

func (r *fakeSavedRepo) CountSavedSearches(_ context.Context, userID string) (int, error) {
	n := 0
	for _, s := range r.rows {
		if s.UserID == userID {
			n++
		}
	}
	return n, nil
}

func newPersonal(repo *fakeSavedRepo, rdb *goredis.Client) *service.Personal {
	return service.NewPersonal(repo, rdb, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// ── recent searches ──────────────────────────────────────────────────────────

// TestRecentSearchesAreCappedAtEight: the dropdown shows the last eight, and
// the ninth-oldest falls off rather than growing the panel.
func TestRecentSearchesAreCappedAtEight(t *testing.T) {
	rdb := testRedis(t)
	user := uniqueUser("recent")
	cleanupRedis(t, user)
	p := newPersonal(nil, rdb)
	ctx := context.Background()

	for i := 0; i < 10; i++ {
		if err := p.RecordRecentSearch(ctx, user, model.RecentSearch{Q: fmt.Sprintf("upit-%d", i)}); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}
	got, err := p.RecentSearches(ctx, user)
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if len(got) != model.MaxRecentSearches {
		t.Fatalf("kept %d searches, want %d", len(got), model.MaxRecentSearches)
	}
	if got[0].Q != "upit-9" {
		t.Fatalf("newest first, got %q", got[0].Q)
	}
}

// TestTheSameRecentSearchMovesInsteadOfDuplicating: searching the same thing
// twice must not fill eight slots with one search.
func TestTheSameRecentSearchMovesInsteadOfDuplicating(t *testing.T) {
	rdb := testRedis(t)
	user := uniqueUser("dedupe")
	cleanupRedis(t, user)
	p := newPersonal(nil, rdb)
	ctx := context.Background()

	for _, q := range []string{"bicikl", "stan", "iphone"} {
		if err := p.RecordRecentSearch(ctx, user, model.RecentSearch{
			Q: q, Filters: model.Filters{CategoryID: q},
		}); err != nil {
			t.Fatalf("record %s: %v", q, err)
		}
	}
	// The same search again (same query, same filters): it moves to the top.
	if err := p.RecordRecentSearch(ctx, user, model.RecentSearch{
		Q: "bicikl", Filters: model.Filters{CategoryID: "bicikl"},
	}); err != nil {
		t.Fatalf("re-record: %v", err)
	}
	got, err := p.RecentSearches(ctx, user)
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("list has %d entries, want 3 (a repeated search moves)", len(got))
	}
	if got[0].Q != "bicikl" || got[0].Filters.CategoryID != "bicikl" {
		t.Fatalf("the repeat did not move to the top with its filters: %+v", got[0])
	}
}

// TestClearingRecentsEmptiesTheList.
func TestClearingRecentsEmptiesTheList(t *testing.T) {
	rdb := testRedis(t)
	user := uniqueUser("clear")
	cleanupRedis(t, user)
	p := newPersonal(nil, rdb)
	ctx := context.Background()

	if err := p.RecordRecentSearch(ctx, user, model.RecentSearch{Q: "bicikl"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := p.ClearRecentSearches(ctx, user); err != nil {
		t.Fatalf("clear: %v", err)
	}
	got, err := p.RecentSearches(ctx, user)
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("after clearing there are still %d entries", len(got))
	}
}

// TestAnEmptySearchIsNotRecorded: opening /search with nothing set is not a
// search somebody wants offered back.
func TestAnEmptySearchIsNotRecorded(t *testing.T) {
	rdb := testRedis(t)
	user := uniqueUser("empty")
	cleanupRedis(t, user)
	p := newPersonal(nil, rdb)
	ctx := context.Background()

	if err := p.RecordRecentSearch(ctx, user, model.RecentSearch{Q: "   "}); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := p.RecordRecentSearch(ctx, user, model.RecentSearch{}); err != nil {
		t.Fatalf("record: %v", err)
	}
	got, err := p.RecentSearches(ctx, user)
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("recorded %d empty searches", len(got))
	}
}

// TestRecentsArePerUser: one person's history is not another's.
func TestRecentsArePerUser(t *testing.T) {
	rdb := testRedis(t)
	mine := uniqueUser("mine")
	theirs := uniqueUser("theirs")
	cleanupRedis(t, mine)
	cleanupRedis(t, theirs)
	p := newPersonal(nil, rdb)
	ctx := context.Background()

	if err := p.RecordRecentSearch(ctx, mine, model.RecentSearch{Q: "moj bicikl"}); err != nil {
		t.Fatalf("record: %v", err)
	}
	got, err := p.RecentSearches(ctx, theirs)
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("another user's search leaked: %+v", got)
	}
}

// ── saved searches ───────────────────────────────────────────────────────────

// TestSavedSearchRefusesAnEmptySearch: a reminder for "everything" would mail
// the whole catalogue.
func TestSavedSearchRefusesAnEmptySearch(t *testing.T) {
	p := newPersonal(newSavedRepo(), nil)
	_, err := p.CreateSavedSearch(context.Background(), "usr-1", "", "   ", model.Filters{})
	if err == nil {
		t.Fatal("an unfiltered reminder was accepted")
	}
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("err = %v, want invalid_input", err)
	}
}

// TestSavedSearchIsIdempotentByFingerprint: pressing "remind me" twice is one
// reminder, not two letters.
func TestSavedSearchIsIdempotentByFingerprint(t *testing.T) {
	repo := newSavedRepo()
	p := newPersonal(repo, nil)
	ctx := context.Background()
	f := model.Filters{CategoryID: "bicycles", PriceMax: eurosPtr(300)}

	first, err := p.CreateSavedSearch(ctx, "usr-1", "Bicikl · do 300 €", "bicikl", f)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := p.CreateSavedSearch(ctx, "usr-1", "Bicikli do 300", "bicikl", f)
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("the same search created two reminders: %s and %s", first.ID, second.ID)
	}
	if second.Name != "Bicikli do 300" {
		t.Fatalf("the second press did not refresh the name: %q", second.Name)
	}
	// A different search is a different reminder.
	other, err := p.CreateSavedSearch(ctx, "usr-1", "Bicikl · Zagreb", "bicikl", model.Filters{LocationID: "zagreb"})
	if err != nil {
		t.Fatalf("third: %v", err)
	}
	if other.ID == first.ID {
		t.Fatal("two different searches collapsed into one reminder")
	}
}

// TestSavedSearchCapHoldsButResavingIsFree: ten reminders, and the eleventh
// explains itself — while re-saving one of the ten is not an eleventh.
func TestSavedSearchCapHoldsButResavingIsFree(t *testing.T) {
	repo := newSavedRepo()
	p := newPersonal(repo, nil)
	ctx := context.Background()

	var lastQ string
	for i := 0; i < model.MaxSavedSearches; i++ {
		lastQ = fmt.Sprintf("upit-%d", i)
		if _, err := p.CreateSavedSearch(ctx, "usr-1", lastQ, lastQ, model.Filters{CategoryID: lastQ}); err != nil {
			t.Fatalf("reminder %d: %v", i, err)
		}
	}
	if _, err := p.CreateSavedSearch(ctx, "usr-1", "jedanaesti", "jedanaesti", model.Filters{CategoryID: "jedanaesti"}); err == nil {
		t.Fatal("the 11th reminder was accepted")
	} else {
		var appErr *sharederrors.AppError
		if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
			t.Fatalf("err = %v, want conflict", err)
		}
		if !strings.Contains(appErr.Message, fmt.Sprint(model.MaxSavedSearches)) {
			t.Fatalf("the message does not say what the limit is: %q", appErr.Message)
		}
	}
	// Re-saving an existing one stays at ten.
	if _, err := p.CreateSavedSearch(ctx, "usr-1", lastQ+" (opet)", lastQ, model.Filters{CategoryID: lastQ}); err != nil {
		t.Fatalf("re-saving an existing reminder failed: %v", err)
	}
}

// TestPausingAndRenamingAReminder, and that another user's reminder is not
// reachable by id.
func TestPausingAndRenamingAReminder(t *testing.T) {
	repo := newSavedRepo()
	p := newPersonal(repo, nil)
	ctx := context.Background()

	saved, err := p.CreateSavedSearch(ctx, "usr-1", "Bicikl", "bicikl", model.Filters{CategoryID: "bicycles"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	name := "Bicikli u Zagrebu"
	paused := true
	updated, err := p.UpdateSavedSearch(ctx, saved.ID, "usr-1", &name, &paused)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != name || !updated.AlertsPaused {
		t.Fatalf("update = %+v", updated)
	}
	// A blank name is refused rather than stored.
	blank := "   "
	if _, err := p.UpdateSavedSearch(ctx, saved.ID, "usr-1", &blank, nil); err == nil {
		t.Fatal("an empty name was accepted")
	}
	// Somebody else cannot touch it.
	if _, err := p.UpdateSavedSearch(ctx, saved.ID, "usr-2", &name, nil); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("another user's update = %v, want not found", err)
	}
	if ok, err := p.DeleteSavedSearch(ctx, saved.ID, "usr-2"); err != nil || ok {
		t.Fatalf("another user deleted a reminder (ok=%v, err=%v)", ok, err)
	}
	if ok, err := p.DeleteSavedSearch(ctx, saved.ID, "usr-1"); err != nil || !ok {
		t.Fatalf("the owner could not delete it (ok=%v, err=%v)", ok, err)
	}
}

func eurosPtr(v int64) *int64 { return &v }
