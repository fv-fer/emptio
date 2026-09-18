package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/search-service/internal/model"
	"github.com/fv-fer/emptio/services/search-service/internal/service"
)

// The saved-search tables against a real Postgres. These tests exist for the
// things a fake cannot tell you: the UNIQUE (user_id, fingerprint) that makes
// the button idempotent, the JSONB column that has to round-trip, the DATE
// column the Go type has to match, and the UPDATE ... RETURNING that reads and
// resets the daily counter in one statement.

func savedSearch(userID, name, q, category string) model.SavedSearch {
	f := model.Filters{CategoryID: category, PriceMax: ptrInt64(300)}
	return model.SavedSearch{
		ID:          "srch-" + userID + "-" + category,
		UserID:      userID,
		Name:        name,
		Q:           q,
		Filters:     f,
		Fingerprint: model.Fingerprint(q, f),
	}
}

func ptrInt64(v int64) *int64 { return &v }

func TestSavedSearchRoundTrip(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	user := "test-saved-roundtrip"

	saved, err := repo.CreateSavedSearch(ctx, savedSearch(user, "Bicikl · do 300 €", "bicikl", "bicycles"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if saved.ID == "" || saved.Name != "Bicikl · do 300 €" {
		t.Fatalf("created = %+v", saved)
	}
	if saved.AlertsPaused {
		t.Fatal("a new reminder must not start paused")
	}
	if saved.AlertsToday != 0 {
		t.Fatalf("alerts_today = %d", saved.AlertsToday)
	}
	// The JSONB round-trip: a filter that comes back as {} would silently match
	// everything.
	if saved.Filters.CategoryID != "bicycles" {
		t.Fatalf("filters lost their category: %+v", saved.Filters)
	}
	if saved.Filters.PriceMax == nil || *saved.Filters.PriceMax != 300 {
		t.Fatalf("filters lost their price: %+v", saved.Filters)
	}
	if saved.LastCheckedAt.IsZero() {
		t.Fatal("last_checked_at must default to now: it is the promise that the backlog is not mailed")
	}

	// The second press converges on the same row and refreshes the name.
	again, err := repo.CreateSavedSearch(ctx, savedSearch(user, "Bicikli do 300", "bicikl", "bicycles"))
	if err != nil {
		t.Fatalf("second create: %v", err)
	}
	if again.ID != saved.ID {
		t.Fatalf("the same search created a second row: %s vs %s", saved.ID, again.ID)
	}
	if again.Name != "Bicikli do 300" {
		t.Fatalf("the name was not refreshed: %q", again.Name)
	}

	list, err := repo.ListSavedSearches(ctx, user)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("list has %d rows, want 1", len(list))
	}

	// PATCH is really a patch: pausing leaves the name alone and vice versa.
	paused := true
	updated, err := repo.UpdateSavedSearch(ctx, saved.ID, user, nil, &paused)
	if err != nil {
		t.Fatalf("pause: %v", err)
	}
	if !updated.AlertsPaused || updated.Name != "Bicikli do 300" {
		t.Fatalf("paused = %+v", updated)
	}
	name := "Bicikli u Zagrebu"
	renamed, err := repo.UpdateSavedSearch(ctx, saved.ID, user, &name, nil)
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if renamed.Name != name || !renamed.AlertsPaused {
		t.Fatalf("renamed = %+v", renamed)
	}

	if _, err := repo.GetSavedSearch(ctx, saved.ID, "somebody-else"); err == nil {
		t.Fatal("another user could read this reminder")
	}
	ok, err := repo.DeleteSavedSearch(ctx, saved.ID, user)
	if err != nil || !ok {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if n, err := repo.CountSavedSearches(ctx, user); err != nil || n != 0 {
		t.Fatalf("count after delete = %d, %v", n, err)
	}
}

// TestDueSavedSearchesRespectsPauseAndWatermark: the sweep's query is where
// "paused means silent" and "not before the interval" are enforced.
func TestDueSavedSearchesRespectsPauseAndWatermark(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	user := "test-saved-due"

	due, err := repo.CreateSavedSearch(ctx, savedSearch(user, "Dosljedna", "bicikl", "bicycles"))
	if err != nil {
		t.Fatalf("create due: %v", err)
	}
	paused, err := repo.CreateSavedSearch(ctx, savedSearch(user, "Pauzirana", "stan", "apartments"))
	if err != nil {
		t.Fatalf("create paused: %v", err)
	}
	if _, err := repo.UpdateSavedSearch(ctx, paused.ID, user, nil, ptrBool(true)); err != nil {
		t.Fatalf("pause: %v", err)
	}

	// The sweep's own query: due means "checked longer ago than the sweep's
	// slack, and not written to within the rate limit", and paused means never.
	checkedBefore := time.Now().UTC().Add(-service.AlertGrace)
	alertedBefore := time.Now().UTC().Add(-service.AlertMinInterval)
	list, err := repo.DueSavedSearches(ctx, checkedBefore, alertedBefore, 200)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	for _, s := range list {
		if s.ID == due.ID {
			t.Fatal("a reminder set a moment ago came back as due")
		}
		if s.ID == paused.ID {
			t.Fatal("a paused reminder came back as due")
		}
	}

	// An old watermark makes it due (this is what happens five minutes later).
	if err := repo.AdvanceSavedSearch(ctx, due.ID, time.Now().UTC().Add(-time.Hour), false); err != nil {
		t.Fatalf("rewind: %v", err)
	}
	list, err = repo.DueSavedSearches(ctx, checkedBefore, alertedBefore, 200)
	if err != nil {
		t.Fatalf("due: %v", err)
	}
	found := false
	for _, s := range list {
		if s.ID == due.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("an un-paused reminder with an old watermark is not due")
	}

	// Advancing it (with an alert) takes it out of the due set again.
	if err := repo.AdvanceSavedSearch(ctx, due.ID, time.Now().UTC(), true); err != nil {
		t.Fatalf("advance: %v", err)
	}
	list, err = repo.DueSavedSearches(ctx, checkedBefore, alertedBefore, 200)
	if err != nil {
		t.Fatalf("due after advance: %v", err)
	}
	for _, s := range list {
		if s.ID == due.ID {
			t.Fatal("the watermark did not move")
		}
	}
	current, err := repo.GetSavedSearch(ctx, due.ID, user)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if current.AlertsToday != 1 {
		t.Fatalf("alerts_today = %d, want 1 (the alert was counted)", current.AlertsToday)
	}
	if current.AlertsDay.IsZero() {
		t.Fatal("alerts_day is not a date this code can read")
	}
	if current.LastAlertedAt.IsZero() {
		t.Fatal("last_alerted_at was not recorded: the rate limit would not hold")
	}
	// The rate limit is a separate column from the window: a search that just
	// alerted is not due again until five minutes have passed, even though it
	// was just checked.
	list, err = repo.DueSavedSearches(ctx, time.Now().UTC().Add(time.Hour), alertedBefore, 200)
	if err != nil {
		t.Fatalf("due within the rate limit: %v", err)
	}
	for _, s := range list {
		if s.ID == due.ID {
			t.Fatal("a search that just alerted came back as due: two letters in a row")
		}
	}
}

func ptrBool(v bool) *bool { return &v }

// TestAlertedListingsAreRemembered: one (search, listing) pair, once — this is
// what makes a second sweep of the same window silent.
func TestAlertedListingsAreRemembered(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	user := "test-saved-alerted"
	saved, err := repo.CreateSavedSearch(ctx, savedSearch(user, "Bicikl", "bicikl", "bicycles"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	alerted, err := repo.AlertedListings(ctx, saved.ID, []string{"lst-1", "lst-2"})
	if err != nil {
		t.Fatalf("alerted: %v", err)
	}
	if len(alerted) != 0 {
		t.Fatalf("a fresh reminder has alerted rows: %v", alerted)
	}
	if err := repo.MarkAlerted(ctx, saved.ID, []string{"lst-1"}); err != nil {
		t.Fatalf("mark: %v", err)
	}
	// Marking the same listing again is not an error (the sweep may retry).
	if err := repo.MarkAlerted(ctx, saved.ID, []string{"lst-1"}); err != nil {
		t.Fatalf("re-mark: %v", err)
	}
	alerted, err = repo.AlertedListings(ctx, saved.ID, []string{"lst-1", "lst-2"})
	if err != nil {
		t.Fatalf("alerted: %v", err)
	}
	if !alerted["lst-1"] || alerted["lst-2"] {
		t.Fatalf("alerted = %v", alerted)
	}
	// Another search has its own bookkeeping: two people watching the same
	// category each get their own letter.
	other, err := repo.CreateSavedSearch(ctx, savedSearch("test-saved-alerted-2", "Bicikl", "bicikl", "bicycles"))
	if err != nil {
		t.Fatalf("create other: %v", err)
	}
	alerted, err = repo.AlertedListings(ctx, other.ID, []string{"lst-1"})
	if err != nil {
		t.Fatalf("alerted other: %v", err)
	}
	if alerted["lst-1"] {
		t.Fatal("one search's alert suppressed another's")
	}
	if n, err := repo.PruneAlerted(ctx, time.Now().UTC().Add(time.Hour)); err != nil || n == 0 {
		t.Fatalf("prune = %d, %v; want it to remove the rows just written", n, err)
	}
}
