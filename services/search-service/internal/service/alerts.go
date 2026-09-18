package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/search-service/internal/model"
)

// The sweep's numbers. They live here, not in the environment, because they are
// the feature's promises rather than a deployment's taste: one alert per search
// per five minutes, five per day, six cards in a letter.
const (
	// AlertMinInterval is the least time between two LETTERS for one search,
	// whatever the tick rate is (a deployment may sweep every 20 seconds).
	AlertMinInterval = 5 * time.Minute
	// AlertGrace is how stale a check has to be for a sweep to look again. It
	// is the ticker's slack, not a rate limit: a reminder set a second ago must
	// be checked by the next tick, or "obavijesti me" waits five minutes before
	// it starts watching.
	AlertGrace = 30 * time.Second
	// AlertDailyCap is the most letters one saved search may produce in a day.
	AlertDailyCap = 5
	// AlertMaxListings caps the cards in one letter. More than six is a page,
	// and a page belongs in the browser.
	AlertMaxListings = 6
	// alertFetchLimit is how many matches one run asks the index for. It bounds
	// the work per search; the letter's total comes from the index's own count,
	// so a burst beyond this is still reported honestly ("6 od 37").
	alertFetchLimit = 20
	// alertWindowLimit caps how many saved searches one run looks at.
	alertWindowLimit = 200
	// alertedRetention is how long "we already reported this listing" is kept.
	alertedRetention = 90 * 24 * time.Hour
)

// AlertRepository is the sweep's view of storage.
type AlertRepository interface {
	// DueSavedSearches takes two instants: how stale a CHECK may be, and how
	// long ago the last LETTER went out. They are separate because one gate
	// serving both purposes delays a new reminder by the full rate limit.
	DueSavedSearches(ctx context.Context, checkedBefore, alertedBefore time.Time, limit int) ([]model.SavedSearch, error)
	AdvanceSavedSearch(ctx context.Context, id string, checkedAt time.Time, alertSent bool) error
	AlertedListings(ctx context.Context, searchID string, ids []string) (map[string]bool, error)
	MarkAlerted(ctx context.Context, searchID string, ids []string) error
	PruneAlerted(ctx context.Context, before time.Time) (int64, error)
}

// AlertPublisher publishes search_alert_matched.
type AlertPublisher interface {
	PublishAlert(ctx context.Context, alert model.SearchAlert) error
}

// AlertSearcher is the query layer the sweep matches with (the same one the
// search page uses — a reminder matches what the page would show).
type AlertSearcher interface {
	Search(ctx context.Context, query string, f sharedsearch.Filters) ([]map[string]any, int64, error)
}

// Sweeper turns saved searches into alerts.
//
// Matching is a SWEEP, not a fan-out on listings.created: matching every new
// listing against every saved search is O(listings × searches) with no index to
// help, and one burst of publishes would become one burst of letters. Here each
// search asks the index "what appeared since I last looked", which is a single
// numeric range filter, and the answer is batched into one letter.
type Sweeper struct {
	searches AlertSearcher
	repo     AlertRepository
	pub      AlertPublisher
	baseURL  string
	interval time.Duration
	quiet    QuietHours
	logger   *slog.Logger
	now      func() time.Time
	// lastPrune keeps the retention pass to once a day rather than once a tick.
	lastPrune time.Time
}

// QuietHours is the window in which no alert is published (22:00–07:00 by
// default, Europe/Zagreb). A listing published at 03:00 is reported by the
// 07:00 sweep — the window moves the LETTER, never the match.
type QuietHours struct {
	From int // inclusive local hour
	To   int // exclusive local hour
	Loc  *time.Location
}

// Quiet reports whether now falls inside the window.
func (q QuietHours) Quiet(now time.Time) bool {
	if q.Loc == nil {
		return false
	}
	h := now.In(q.Loc).Hour()
	if q.From == q.To {
		return false
	}
	if q.From < q.To {
		return h >= q.From && h < q.To
	}
	// The window crosses midnight (22 → 7).
	return h >= q.From || h < q.To
}

// NewSweeper builds the sweep. interval 0 means off, which is what a deployment
// without alerts wants — but then nothing publicises the reminders either, so
// the default is five minutes.
func NewSweeper(searches AlertSearcher, repo AlertRepository, pub AlertPublisher, baseURL string, interval time.Duration, quiet QuietHours, logger *slog.Logger) *Sweeper {
	return &Sweeper{
		searches: searches, repo: repo, pub: pub, baseURL: baseURL,
		interval: interval, quiet: quiet, logger: logger,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// Run sweeps on a ticker until ctx is cancelled.
func (s *Sweeper) Run(ctx context.Context) {
	if s.interval <= 0 {
		s.logger.Info("search alert sweep disabled (SEARCH_ALERT_INTERVAL=0)")
		return
	}
	s.logger.Info("search alert sweep started", "interval", s.interval.String(),
		"quiet_hours", fmt.Sprintf("%02d:00-%02d:00 %s", s.quiet.From, s.quiet.To, s.quiet.Loc))
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.SweepOnce(ctx, s.now()); err != nil {
				s.logger.Error("search alert sweep", "error", err)
			}
		}
	}
}

// SweepOnce runs one pass and reports how many alerts it published. It is
// exported so a test (and a future admin button) can run exactly one pass.
func (s *Sweeper) SweepOnce(ctx context.Context, now time.Time) (int, error) {
	if s.quiet.Quiet(now) {
		// Nothing is published at night, and nothing is *checked* either: the
		// watermarks stay where they are, so the 07:00 pass reports the whole
		// night's matches in one letter instead of one letter per listing.
		s.logger.Debug("search alerts quiet hours, skipping", "local", now.In(s.quiet.Loc).Format(time.RFC3339))
		return 0, nil
	}
	due, err := s.repo.DueSavedSearches(ctx, now.Add(-AlertGrace), now.Add(-AlertMinInterval), alertWindowLimit)
	if err != nil {
		return 0, err
	}
	published := 0
	for _, ss := range due {
		sent, err := s.sweepOne(ctx, ss, now)
		if err != nil {
			// One broken search must not stop the sweep: advance nothing (so it
			// is retried next tick) and keep going.
			s.logger.Error("search alert", "error", err, "search_id", ss.ID, "user_id", ss.UserID)
			continue
		}
		if sent {
			published++
		}
	}
	s.prune(ctx, now)
	return published, nil
}

// sweepOne looks at one saved search and reports whether it published an alert.
func (s *Sweeper) sweepOne(ctx context.Context, ss model.SavedSearch, now time.Time) (bool, error) {
	if ss.AlertsToday >= AlertDailyCap {
		// The cap is spent: move the watermark (so the window does not grow
		// forever) and stay silent.
		if err := s.repo.AdvanceSavedSearch(ctx, ss.ID, now, false); err != nil {
			return false, err
		}
		return false, nil
	}

	// The filter set the person saved, in the units the index stores: money is
	// EUR at the API boundary (and in the database) and cents in the index.
	f := sharedsearch.Filters{
		LocationID:   ss.Filters.LocationID,
		LocationIDs:  ss.Filters.LocationIDs,
		CategoryID:   ss.Filters.CategoryID,
		CategoryIDs:  ss.Filters.CategoryIDs,
		Condition:    ss.Filters.Condition,
		Lat:          ss.Filters.Lat,
		Lon:          ss.Filters.Lon,
		RadiusKm:     ss.Filters.RadiusKm,
		AttrMin:      ss.Filters.AttrMin,
		AttrMax:      ss.Filters.AttrMax,
		AttrEq:       ss.Filters.AttrEq,
		CreatedAfter: ss.LastCheckedAt.Unix(),
		Sort:         []string{"created_at:desc"},
		PerPage:      alertFetchLimit,
		Now:          now.Unix(),
	}
	if ss.Filters.PriceMin != nil {
		v := *ss.Filters.PriceMin * 100
		f.PriceMin = &v
	}
	if ss.Filters.PriceMax != nil {
		v := *ss.Filters.PriceMax * 100
		f.PriceMax = &v
	}

	hits, total, err := s.searches.Search(ctx, ss.Q, f)
	if err != nil {
		return false, fmt.Errorf("match: %w", err)
	}
	if len(hits) == 0 {
		return false, s.repo.AdvanceSavedSearch(ctx, ss.ID, now, false)
	}

	ids := make([]string, 0, len(hits))
	byID := make(map[string]map[string]any, len(hits))
	for _, h := range hits {
		id, _ := h["id"].(string)
		if id == "" {
			continue
		}
		ids = append(ids, id)
		byID[id] = h
	}
	alerted, err := s.repo.AlertedListings(ctx, ss.ID, ids)
	if err != nil {
		return false, err
	}
	fresh := make([]model.AlertListing, 0, len(ids))
	for _, id := range ids {
		if alerted[id] {
			continue
		}
		fresh = append(fresh, alertListing(byID[id]))
	}
	if len(fresh) == 0 {
		// Everything in the window was already reported (a re-run, or a listing
		// that was updated and matched again).
		return false, s.repo.AdvanceSavedSearch(ctx, ss.ID, now, false)
	}

	shown := fresh
	if len(shown) > AlertMaxListings {
		shown = shown[:AlertMaxListings]
	}
	alert := model.SearchAlert{
		SearchID:    ss.ID,
		UserID:      ss.UserID,
		Title:       ss.Name,
		QueryURL:    model.QueryURL(s.baseURL, ss.Q, ss.Filters),
		Listings:    shown,
		Total:       int(total),
		WindowStart: ss.LastCheckedAt,
		CreatedAt:   now,
	}
	if alert.Total < len(fresh) {
		alert.Total = len(fresh)
	}
	if err := s.pub.PublishAlert(ctx, alert); err != nil {
		// Publish-after-commit, failure logged not fatal — but the search is NOT
		// advanced, so the next pass tries again rather than losing the window.
		return false, fmt.Errorf("publish alert: %w", err)
	}
	// Every id in the window is marked, not just the six shown: the letter
	// counted them, so reporting them again next tick would be a second letter
	// about the same news.
	if err := s.repo.MarkAlerted(ctx, ss.ID, ids); err != nil {
		return false, err
	}
	if err := s.repo.AdvanceSavedSearch(ctx, ss.ID, now, true); err != nil {
		return false, err
	}
	s.logger.Info("search alert published", "search_id", ss.ID, "user_id", ss.UserID,
		"listings", len(shown), "matched", len(fresh), "total", alert.Total)
	return true, nil
}

// prune drops alert bookkeeping past its retention once a day.
func (s *Sweeper) prune(ctx context.Context, now time.Time) {
	if !s.lastPrune.IsZero() && now.Sub(s.lastPrune) < 24*time.Hour {
		return
	}
	s.lastPrune = now
	n, err := s.repo.PruneAlerted(ctx, now.Add(-alertedRetention))
	if err != nil {
		s.logger.Error("prune search alerts", "error", err)
		return
	}
	if n > 0 {
		s.logger.Info("pruned search alert bookkeeping", "rows", n)
	}
}

// alertListing projects a search hit into the four facts a letter shows.
func alertListing(hit map[string]any) model.AlertListing {
	l := model.AlertListing{}
	if hit == nil {
		return l
	}
	l.ID, _ = hit["id"].(string)
	l.Title, _ = hit["title"].(string)
	l.LocationName, _ = hit["location_name"].(string)
	switch v := hit["price_cents"].(type) {
	case float64:
		l.PriceCents = int64(v)
	case int64:
		l.PriceCents = v
	case int:
		l.PriceCents = int64(v)
	}
	if urls, ok := hit["image_urls"].([]interface{}); ok && len(urls) > 0 {
		l.ImageURL, _ = urls[0].(string)
	}
	return l
}
