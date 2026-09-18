package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/model"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
)

// ── fakes ────────────────────────────────────────────────────────────────────

// fakeIndex is the sweep's view of Meilisearch: it answers with whatever the
// test says is new, and records the filter it was asked with — which is how the
// "a reminder set now does not report yesterday's listing" promise is tested.
type fakeIndex struct {
	mu      sync.Mutex
	hits    []map[string]any
	total   int64
	err     error
	queries []sharedsearch.Filters
}

func (f *fakeIndex) Search(_ context.Context, _ string, filters sharedsearch.Filters) ([]map[string]any, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, filters)
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.hits, f.total, nil
}

func (f *fakeIndex) lastFilter(t *testing.T) sharedsearch.Filters {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queries) == 0 {
		t.Fatal("the index was never queried")
	}
	return f.queries[len(f.queries)-1]
}

// fakeAlertRepo is the saved-search storage the sweep uses, in memory.
type fakeAlertRepo struct {
	mu        sync.Mutex
	searches  []model.SavedSearch
	alerted   map[string]map[string]bool
	advanced  map[string]int
	published int
	markErr   error
}

func newAlertRepo(searches ...model.SavedSearch) *fakeAlertRepo {
	return &fakeAlertRepo{searches: searches, alerted: map[string]map[string]bool{}, advanced: map[string]int{}}
}

func (r *fakeAlertRepo) DueSavedSearches(_ context.Context, checkedBefore, alertedBefore time.Time, limit int) ([]model.SavedSearch, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []model.SavedSearch{}
	for _, s := range r.searches {
		if s.AlertsPaused || !s.LastCheckedAt.Before(checkedBefore) {
			continue
		}
		if !s.LastAlertedAt.IsZero() && !s.LastAlertedAt.Before(alertedBefore) {
			// Rate-limited: checked too recently to be written to again.
			continue
		}
		out = append(out, s)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (r *fakeAlertRepo) AdvanceSavedSearch(_ context.Context, id string, checkedAt time.Time, alertSent bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.advanced[id]++
	if alertSent {
		r.published++
	}
	for i := range r.searches {
		if r.searches[i].ID == id {
			r.searches[i].LastCheckedAt = checkedAt
			if alertSent {
				r.searches[i].LastAlertedAt = checkedAt
				r.searches[i].AlertsToday++
			}
		}
	}
	return nil
}

func (r *fakeAlertRepo) AlertedListings(_ context.Context, searchID string, ids []string) (map[string]bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]bool{}
	for _, id := range ids {
		if r.alerted[searchID][id] {
			out[id] = true
		}
	}
	return out, nil
}

func (r *fakeAlertRepo) MarkAlerted(_ context.Context, searchID string, ids []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.markErr != nil {
		return r.markErr
	}
	if r.alerted[searchID] == nil {
		r.alerted[searchID] = map[string]bool{}
	}
	for _, id := range ids {
		r.alerted[searchID][id] = true
	}
	return nil
}

func (r *fakeAlertRepo) PruneAlerted(context.Context, time.Time) (int64, error) { return 0, nil }

// fakeAlerts records what was published.
type fakeAlerts struct {
	mu     sync.Mutex
	alerts []model.SearchAlert
	err    error
}

func (p *fakeAlerts) PublishAlert(_ context.Context, a model.SearchAlert) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	p.alerts = append(p.alerts, a)
	return nil
}

func (p *fakeAlerts) all() []model.SearchAlert {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]model.SearchAlert(nil), p.alerts...)
}

func discardingLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// savedSearch is a reminder somebody set ten minutes ago.
func savedSearch(id string) model.SavedSearch {
	return savedSearchAt(id, time.Now().UTC().Add(-10*time.Minute))
}

// savedSearchAt is the same reminder with an explicit watermark, for tests that
// stand at a chosen instant instead of at the real clock.
func savedSearchAt(id string, checked time.Time) model.SavedSearch {
	return model.SavedSearch{
		ID:            id,
		UserID:        "usr-1",
		Name:          "Bicikl · Zagreb · do 300 €",
		Q:             "bicikl",
		Filters:       model.Filters{CategoryID: "bicycles", PriceMax: euros(300)},
		LastCheckedAt: checked,
	}
}

// euros is a tiny helper: money in a saved search is EUR, in the index cents.
func euros(v int64) *int64 { return &v }

func hit(id, title string, price int64) map[string]any {
	return map[string]any{
		"id": id, "title": title, "price_cents": float64(price),
		"location_name": "Zagreb", "image_urls": []interface{}{"https://emptio.test/i/" + id + ".webp"},
	}
}

// ── tests ────────────────────────────────────────────────────────────────────

// TestAReminderSetNowDoesNotReportTheBacklog: last_checked_at defaults to the
// moment the reminder was set, and the sweep asks the index for listings
// published after it. That single instant is the whole promise of "remind me
// about NEW listings".
func TestAReminderSetNowDoesNotReportTheBacklog(t *testing.T) {
	ss := savedSearch("srch-1")
	repo := newAlertRepo(ss)
	index := &fakeIndex{hits: []map[string]any{}, total: 0}
	pub := &fakeAlerts{}
	now := time.Now().UTC()

	sweeper := service.NewSweeper(index, repo, pub, "https://emptio.test",
		5*time.Minute, service.QuietHours{Loc: time.UTC}, discardingLogger())
	published, err := sweeper.SweepOnce(context.Background(), now)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if published != 0 || len(pub.all()) != 0 {
		t.Fatalf("published %d alerts for a search with no matches", published)
	}
	if got := index.lastFilter(t).CreatedAfter; got != ss.LastCheckedAt.Unix() {
		t.Fatalf("created_at bound = %d, want the watermark %d", got, ss.LastCheckedAt.Unix())
	}
	// The watermark still moves, so the next window is the next five minutes
	// and not "everything since the reminder was set".
	if repo.advanced["srch-1"] != 1 {
		t.Fatalf("watermark advances = %d, want 1", repo.advanced["srch-1"])
	}
}

// TestOneWindowIsOneAlert: three listings published in the same window are one
// letter with three cards, not three letters.
func TestOneWindowIsOneAlert(t *testing.T) {
	repo := newAlertRepo(savedSearch("srch-1"))
	index := &fakeIndex{hits: []map[string]any{
		hit("lst-1", "Trek Marlin 5", 30000),
		hit("lst-2", "Cube Aim", 25000),
		hit("lst-3", "Giant Talon", 28000),
	}, total: 3}
	pub := &fakeAlerts{}

	sweeper := service.NewSweeper(index, repo, pub, "https://emptio.test",
		5*time.Minute, service.QuietHours{Loc: time.UTC}, discardingLogger())
	published, err := sweeper.SweepOnce(context.Background(), time.Now().UTC())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if published != 1 {
		t.Fatalf("published %d alerts, want 1", published)
	}
	alerts := pub.all()
	if len(alerts[0].Listings) != 3 {
		t.Fatalf("one alert carries %d cards, want 3", len(alerts[0].Listings))
	}
	if alerts[0].Title != "Bicikl · Zagreb · do 300 €" {
		t.Fatalf("the alert's title is the search's own name, got %q", alerts[0].Title)
	}
	if alerts[0].QueryURL == "" || alerts[0].UserID != "usr-1" {
		t.Fatalf("alert = %+v", alerts[0])
	}
	if alerts[0].Listings[0].PriceCents != 30000 || alerts[0].Listings[0].Title != "Trek Marlin 5" {
		t.Fatalf("card = %+v", alerts[0].Listings[0])
	}
}

// TestASweepRunTwiceProducesOneLetter: the sweep is idempotent, which is what
// makes it safe to run on a ticker, to re-run by hand, and to survive a restart
// that re-runs the same window.
func TestASweepRunTwiceProducesOneLetter(t *testing.T) {
	repo := newAlertRepo(savedSearch("srch-1"))
	index := &fakeIndex{hits: []map[string]any{hit("lst-1", "Trek Marlin 5", 30000)}, total: 1}
	pub := &fakeAlerts{}
	sweeper := service.NewSweeper(index, repo, pub, "https://emptio.test",
		5*time.Minute, service.QuietHours{Loc: time.UTC}, discardingLogger())
	ctx := context.Background()

	if _, err := sweeper.SweepOnce(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("first sweep: %v", err)
	}
	// Rewind the watermark to simulate the same window being looked at again.
	repo.mu.Lock()
	repo.searches[0].LastCheckedAt = time.Now().UTC().Add(-10 * time.Minute)
	repo.mu.Unlock()

	if _, err := sweeper.SweepOnce(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("second sweep: %v", err)
	}
	if got := len(pub.all()); got != 1 {
		t.Fatalf("published %d letters over two sweeps of one window, want 1", got)
	}
}

// TestAPausedReminderIsSilent: pausing is the difference between "stop the
// letters" and "delete my search".
func TestAPausedReminderIsSilent(t *testing.T) {
	ss := savedSearch("srch-1")
	ss.AlertsPaused = true
	repo := newAlertRepo(ss)
	index := &fakeIndex{hits: []map[string]any{hit("lst-1", "Trek Marlin 5", 30000)}, total: 1}
	pub := &fakeAlerts{}

	sweeper := service.NewSweeper(index, repo, pub, "https://emptio.test",
		5*time.Minute, service.QuietHours{Loc: time.UTC}, discardingLogger())
	if _, err := sweeper.SweepOnce(context.Background(), time.Now().UTC()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(pub.all()) != 0 {
		t.Fatal("a paused reminder published an alert")
	}
	if len(index.queries) != 0 {
		t.Fatal("a paused reminder was even matched")
	}
}

// TestTheDailyCapHolds: five letters a day per search, and after that the
// watermark still advances — the search stays alive, it is only quiet.
func TestTheDailyCapHolds(t *testing.T) {
	ss := savedSearch("srch-1")
	ss.AlertsToday = service.AlertDailyCap
	repo := newAlertRepo(ss)
	index := &fakeIndex{hits: []map[string]any{hit("lst-1", "Trek Marlin 5", 30000)}, total: 1}
	pub := &fakeAlerts{}

	sweeper := service.NewSweeper(index, repo, pub, "https://emptio.test",
		5*time.Minute, service.QuietHours{Loc: time.UTC}, discardingLogger())
	if _, err := sweeper.SweepOnce(context.Background(), time.Now().UTC()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(pub.all()) != 0 {
		t.Fatalf("published %d alerts past the daily cap", len(pub.all()))
	}
	if repo.advanced["srch-1"] != 1 {
		t.Fatal("the watermark must still advance at the cap, or the window grows forever")
	}
}

// TestQuietHoursMoveTheLetterNotTheMatch: nothing is published at night, and
// nothing is checked either — so the 07:00 sweep reports the whole night in one
// letter.
func TestQuietHoursMoveTheLetterNotTheMatch(t *testing.T) {
	zagreb, err := time.LoadLocation("Europe/Zagreb")
	if err != nil {
		t.Skipf("no tz database: %v", err)
	}
	night := time.Date(2026, 3, 10, 2, 30, 0, 0, zagreb).UTC()
	repo := newAlertRepo(savedSearchAt("srch-1", night.Add(-10*time.Minute)))
	index := &fakeIndex{hits: []map[string]any{hit("lst-1", "Trek Marlin 5", 30000)}, total: 1}
	pub := &fakeAlerts{}
	sweeper := service.NewSweeper(index, repo, pub, "https://emptio.test",
		5*time.Minute, service.QuietHours{From: 22, To: 7, Loc: zagreb}, discardingLogger())

	published, err := sweeper.SweepOnce(context.Background(), night)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if published != 0 || len(pub.all()) != 0 {
		t.Fatal("an alert went out at 02:30")
	}
	if len(index.queries) != 0 {
		t.Fatal("the night sweep matched listings: the 07:00 letter would then miss them")
	}

	morning := time.Date(2026, 3, 10, 7, 5, 0, 0, zagreb).UTC()
	// The window the morning sweep will ask about, captured before the sweep
	// moves the watermark.
	wantBound := repo.searches[0].LastCheckedAt.Unix()
	published, err = sweeper.SweepOnce(context.Background(), morning)
	if err != nil {
		t.Fatalf("morning sweep: %v", err)
	}
	if published != 1 {
		t.Fatalf("published %d alerts at 07:05, want 1", published)
	}
	// The window the morning sweep asks about is the night, not the last five
	// minutes: the watermark is where the search was left.
	if got := index.lastFilter(t).CreatedAfter; got != wantBound {
		t.Fatalf("created_at bound = %d, want the pre-night watermark %d", got, wantBound)
	}
}

// TestAPublishFailureDoesNotLoseTheWindow: publishing is the last step, and a
// failure leaves the watermark alone so the next pass reports the same window
// rather than silently dropping it.
func TestAPublishFailureDoesNotLoseTheWindow(t *testing.T) {
	repo := newAlertRepo(savedSearch("srch-1"))
	index := &fakeIndex{hits: []map[string]any{hit("lst-1", "Trek Marlin 5", 30000)}, total: 1}
	pub := &fakeAlerts{err: errors.New("kafka is down")}

	sweeper := service.NewSweeper(index, repo, pub, "https://emptio.test",
		5*time.Minute, service.QuietHours{Loc: time.UTC}, discardingLogger())
	published, err := sweeper.SweepOnce(context.Background(), time.Now().UTC())
	if err != nil {
		// One broken search must not stop the others, so the sweep as a whole
		// succeeds and the failure is logged.
		t.Fatalf("sweep: %v", err)
	}
	if published != 0 {
		t.Fatalf("published %d alerts, want 0", published)
	}
	if repo.advanced["srch-1"] != 0 {
		t.Fatal("the watermark moved even though nothing was published: the alert is lost")
	}
}

// TestABurstIsOneLetterWithSixCards: a burst bigger than one letter is reported
// honestly (six cards, the index's own total) instead of one letter per listing.
func TestABurstIsOneLetterWithSixCards(t *testing.T) {
	hits := make([]map[string]any, 0, 20)
	for i := 0; i < 20; i++ {
		hits = append(hits, hit("lst-"+string(rune('a'+i)), "Bike", 20000))
	}
	repo := newAlertRepo(savedSearch("srch-1"))
	index := &fakeIndex{hits: hits, total: 37}
	pub := &fakeAlerts{}

	sweeper := service.NewSweeper(index, repo, pub, "https://emptio.test",
		5*time.Minute, service.QuietHours{Loc: time.UTC}, discardingLogger())
	if _, err := sweeper.SweepOnce(context.Background(), time.Now().UTC()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	alerts := pub.all()
	if len(alerts) != 1 {
		t.Fatalf("published %d alerts for one window, want 1", len(alerts))
	}
	if len(alerts[0].Listings) != service.AlertMaxListings {
		t.Fatalf("the letter shows %d cards, want %d", len(alerts[0].Listings), service.AlertMaxListings)
	}
	if alerts[0].Total != 37 {
		t.Fatalf("total = %d, want the index's own count (37)", alerts[0].Total)
	}
}

// TestANewReminderIsDueWithinATickNotTheRateLimit: the same column cannot be
// both "what is new" and "how often may I write". When it was, a reminder set
// now waited the full five minutes before its first look — so "Obavijesti me"
// silently ignored the first listings after it, which is exactly the window a
// person is watching.
func TestANewReminderIsDueWithinATickNotTheRateLimit(t *testing.T) {
	now := time.Now().UTC()
	repo := newAlertRepo(savedSearchAt("srch-1", now))
	ctx := context.Background()

	due, err := repo.DueSavedSearches(ctx, now.Add(-service.AlertGrace), now.Add(-service.AlertMinInterval), 200)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if len(due) != 0 {
		t.Fatal("a reminder set a moment ago was swept twice within the tick")
	}

	// One tick later (a 5-minute ticker, a 30-second grace) it is looked at —
	// and the window it looks at still starts where the reminder was set, so
	// nothing from before it is reported.
	later := now.Add(service.AlertGrace + time.Second)
	due, err = repo.DueSavedSearches(ctx, later.Add(-service.AlertGrace), later.Add(-service.AlertMinInterval), 200)
	if err != nil {
		t.Fatalf("due later: %v", err)
	}
	if len(due) != 1 || due[0].ID != "srch-1" {
		t.Fatalf("a reminder set one tick ago is not due: %+v", due)
	}
	if !due[0].LastCheckedAt.Equal(now) {
		t.Fatalf("the watermark moved off the creation instant: %v", due[0].LastCheckedAt)
	}
	if service.AlertGrace >= service.AlertMinInterval {
		t.Fatal("the grace must be smaller than the rate limit, or a new reminder waits for one")
	}
}

// TestAJustAlertedSearchIsNotDue again, on the fake: the letter rate limit is
// its own gate.
func TestAJustAlertedSearchIsNotDue(t *testing.T) {
	now := time.Now().UTC()
	ss := savedSearchAt("srch-1", now.Add(-time.Hour))
	ss.LastAlertedAt = now.Add(-time.Minute)
	repo := newAlertRepo(ss)

	due, err := repo.DueSavedSearches(context.Background(),
		now.Add(-service.AlertGrace), now.Add(-service.AlertMinInterval), 200)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	if len(due) != 0 {
		t.Fatal("a search that alerted a minute ago is due again: two letters in a row")
	}
}
