package service_test

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/cardattrs"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/service"
)

// The saved-listing half of the shared mockRepo (its fields are declared beside
// the others in service_test.go), and the tests for both saving a listing and
// the card chips every listing read now carries.

func (m *mockRepo) CategoryCardAttrs(_ context.Context, _ string) ([]string, error) {
	return m.cardAttrs, m.savedErr
}

// SavedUserIDs is the fan-out's question: who saved this listing? The mock keeps
// the real statement's two rules — newest save first, and the excluded person
// left out.
func (m *mockRepo) SavedUserIDs(_ context.Context, listingID string, limit int, excludeUserID string) ([]string, error) {
	if m.savedErr != nil {
		return nil, m.savedErr
	}
	type saver struct {
		id string
		at time.Time
	}
	var savers []saver
	for userID, listings := range m.saved {
		at, ok := listings[listingID]
		if !ok || userID == excludeUserID {
			continue
		}
		savers = append(savers, saver{id: userID, at: at})
	}
	sort.Slice(savers, func(i, j int) bool { return savers[i].at.After(savers[j].at) })
	out := []string{}
	for _, sv := range savers {
		if len(out) >= limit {
			break
		}
		out = append(out, sv.id)
	}
	return out, nil
}

func (m *mockRepo) InsertSaved(_ context.Context, userID, listingID string, limit int) (bool, error) {
	if m.savedErr != nil {
		return false, m.savedErr
	}
	// The listing must exist — the real statement's foreign key is what refuses
	// a bookmark to nothing, and the mock keeps the same answer.
	if m.listing == nil || m.listing.ID != listingID {
		return false, sharederrors.ErrNotFound
	}
	if m.saved == nil {
		m.saved = map[string]map[string]time.Time{}
	}
	if m.saved[userID] == nil {
		m.saved[userID] = map[string]time.Time{}
	}
	if _, ok := m.saved[userID][listingID]; ok {
		return false, nil // ON CONFLICT DO NOTHING
	}
	if limit > 0 && len(m.saved[userID]) >= limit {
		return false, nil // the WHERE clause of the guarded INSERT
	}
	m.saved[userID][listingID] = time.Now()
	return true, nil
}

func (m *mockRepo) DeleteSaved(_ context.Context, userID, listingID string) (bool, error) {
	if m.savedErr != nil {
		return false, m.savedErr
	}
	if _, ok := m.saved[userID][listingID]; !ok {
		return false, nil
	}
	delete(m.saved[userID], listingID)
	return true, nil
}

func (m *mockRepo) SavedByUser(_ context.Context, userID, listingID string) (bool, error) {
	if m.savedErr != nil {
		return false, m.savedErr
	}
	_, ok := m.saved[userID][listingID]
	return ok, nil
}

func (m *mockRepo) ListSaved(_ context.Context, userID string, limit int, before *time.Time, beforeID string) ([]model.SavedListing, error) {
	if m.savedErr != nil {
		return nil, m.savedErr
	}
	var out []model.SavedListing
	for id, at := range m.saved[userID] {
		if m.listing == nil || m.listing.ID != id {
			continue
		}
		if before != nil && !at.Before(*before) {
			continue
		}
		l := *m.listing
		out = append(out, model.SavedListing{Listing: l, SavedAt: at})
	}
	_ = beforeID
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *mockRepo) SavedIDs(_ context.Context, userID string, listingIDs []string) (map[string]string, error) {
	if m.savedErr != nil {
		return nil, m.savedErr
	}
	out := map[string]string{}
	for _, id := range listingIDs {
		if _, ok := m.saved[userID][id]; ok {
			state := model.StatusActive
			if m.listing != nil && m.listing.ID == id {
				m.listing.Derive(time.Now())
				state = m.listing.State
			}
			out[id] = state
		}
	}
	return out, nil
}

// SaveCounts counts ROWS, like the real statement: every account that holds this
// listing, whoever is asking. The pre-seeding of 0 is the LEFT JOIN — an id
// nobody saved is answered, not omitted.
func (m *mockRepo) SaveCounts(_ context.Context, listingIDs []string) (map[string]int64, error) {
	if m.savedErr != nil {
		return nil, m.savedErr
	}
	out := make(map[string]int64, len(listingIDs))
	for _, id := range listingIDs {
		out[id] = 0
	}
	for _, listings := range m.saved {
		for id := range listings {
			if _, asked := out[id]; asked {
				out[id]++
			}
		}
	}
	return out, nil
}

// ── tests ──────────────────────────────────────────────────────────────────

func savedFixture(t *testing.T) (*mockRepo, *mockPub, *service.Service) {
	t.Helper()
	repo, pub, _ := reservationFixture(t)
	// Sorted BY KEY, which is how the real repository returns them (the
	// recursive CTE orders by key): the order matters, because the derived
	// fallback picks the first three searchable non-booleans it walks past.
	repo.attrDefs = []model.AttributeDef{
		{Key: "brand", Label: "Marka", Type: model.AttrTypeString, Searchable: true},
		{Key: "mileage_km", Label: "Kilometraža", Unit: "km", Type: model.AttrTypeNumber, Searchable: true},
		{Key: "registered", Label: "Registriran", Type: model.AttrTypeBoolean, Searchable: true},
		{Key: "year", Label: "Godina", Type: model.AttrTypeNumber, Searchable: true},
	}
	repo.listing.Attributes = map[string]string{
		"brand": "Renault", "year": "2019", "mileage_km": "132000.50", "registered": "true",
	}
	return repo, pub, newSvc(repo, pub)
}

func TestSaveIsIdempotent(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	ctx := context.Background()
	if err := svc.SaveListing(ctx, "user-1", "listing-1"); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := svc.SaveListing(ctx, "user-1", "listing-1"); err != nil {
		t.Fatalf("saving twice must be a 204, not a conflict: %v", err)
	}
	if len(repo.saved["user-1"]) != 1 {
		t.Fatalf("saved = %+v", repo.saved)
	}
	_ = pub
}

func TestSaveUnknownListingIsNotFound(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	repo.listing = nil
	if err := svc.SaveListing(context.Background(), "user-1", "listing-1"); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("err = %v, want not_found — a bookmark to nothing is a broken row", err)
	}
	_ = pub
}

func TestSaveRefusesAtTheCap(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	// The account is at the cap: the guarded INSERT writes nothing, and the
	// listing is not already saved, so the answer is a sentence rather than a
	// heart that fills and empties itself.
	repo.saved = map[string]map[string]time.Time{"user-1": {}}
	for i := 0; i < 500; i++ {
		repo.saved["user-1"][string(rune(i))+"-filler"] = time.Now()
	}
	err := svc.SaveListing(context.Background(), "user-1", "listing-1")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
		t.Fatalf("err = %v, want a conflict with a sentence", err)
	}
	_ = pub
}

func TestUnsaveIsIdempotent(t *testing.T) {
	repo, _, svc := savedFixture(t)
	ctx := context.Background()
	if err := svc.SaveListing(ctx, "user-1", "listing-1"); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := svc.UnsaveListing(ctx, "user-1", "listing-1"); err != nil {
		t.Fatalf("unsave: %v", err)
	}
	if err := svc.UnsaveListing(ctx, "user-1", "listing-1"); err != nil {
		t.Fatalf("unsaving twice must be a 204: %v", err)
	}
	if len(repo.saved["user-1"]) != 0 {
		t.Fatalf("saved = %+v", repo.saved)
	}
}

// TestSavedPageCarriesTheCard: the saved page is the ordinary listing payload,
// state and chips included — that is what makes a removed row renderable as
// title + price + "Uklonjeno" without a snapshot table.
func TestSavedPageCarriesTheCard(t *testing.T) {
	_, _, svc := savedFixture(t)
	ctx := context.Background()
	if err := svc.SaveListing(ctx, "user-1", "listing-1"); err != nil {
		t.Fatalf("save: %v", err)
	}
	page, err := svc.SavedListings(ctx, "user-1", 0, "")
	if err != nil {
		t.Fatalf("saved page: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("items = %+v, want one", page.Items)
	}
	item := page.Items[0]
	if item.State != model.StatusActive || item.SavedAt.IsZero() {
		t.Fatalf("item = %+v", item)
	}
	// The chips the shared rules produce, in the schema's order (brand,
	// mileage_km, year — the first three searchable non-booleans, with the
	// boolean dropped by the three-chip cap). search-service's
	// TestRunCardAttrsMatchTheListingsSide asserts these same three pairs for
	// the same listing.
	want := []cardattrs.Pair{
		{Key: "brand", Label: "Marka", Value: "Renault"},
		{Key: "mileage_km", Label: "Kilometraža", Value: "132000.5", Unit: "km"},
		{Key: "year", Label: "Godina", Value: "2019"},
	}
	if len(item.CardAttrs) != len(want) {
		t.Fatalf("card_attrs = %+v, want %+v", item.CardAttrs, want)
	}
	for i := range want {
		if item.CardAttrs[i] != want[i] {
			t.Fatalf("card_attrs[%d] = %+v, want %+v", i, item.CardAttrs[i], want[i])
		}
	}
	if page.NextCursor != "" {
		t.Fatalf("next_cursor = %q, want none for a single page", page.NextCursor)
	}
}

// TestSavedPageBadCursorIsRejected: a mangled cursor is a 400, not page one
// again forever.
func TestSavedPageBadCursorIsRejected(t *testing.T) {
	_, _, svc := savedFixture(t)
	for _, cursor := range []string{"nonsense", "2026-03-01T10:00:00Z", "|listing-1", "not-a-time|listing-1"} {
		if _, err := svc.SavedListings(context.Background(), "user-1", 0, cursor); !isInvalidInput(err) {
			t.Fatalf("cursor %q: err = %v, want invalid_input", cursor, err)
		}
	}
}

// TestSavedIDsKeepsTheCallersOrder: the client zips the answer back onto the
// cards it asked about, so the order it sent is the order it gets.
func TestSavedIDsKeepsTheCallersOrder(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	ctx := context.Background()
	if err := svc.SaveListing(ctx, "user-1", "listing-1"); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := svc.SavedIDs(ctx, "user-1", []string{"other", "listing-1"})
	if err != nil {
		t.Fatalf("saved ids: %v", err)
	}
	if len(got) != 1 || got[0].ID != "listing-1" || got[0].State != model.StatusActive {
		t.Fatalf("ids = %+v, want only the listing this account saved", got)
	}
	// Somebody else's bookmarks are not in the answer, ever.
	if _, err := svc.SavedIDs(ctx, "user-2", []string{"listing-1"}); err != nil {
		t.Fatalf("saved ids: %v", err)
	}
	other, _ := svc.SavedIDs(ctx, "user-2", []string{"listing-1"})
	if len(other) != 0 {
		t.Fatalf("ids for another account = %+v, want none", other)
	}
	_ = repo
	_ = pub
}

func TestSavedIDsIsBounded(t *testing.T) {
	_, _, svc := savedFixture(t)
	ids := make([]string, maxSavedIDLookupProbe+1)
	for i := range ids {
		ids[i] = "listing"
	}
	if _, err := svc.SavedIDs(context.Background(), "user-1", ids); !isInvalidInput(err) {
		t.Fatalf("err = %v, want invalid_input past the bound", err)
	}
}

// maxSavedIDLookupProbe mirrors the service's own bound: a page of cards, not a
// catalogue walk.
const maxSavedIDLookupProbe = 100

// TestSaveCountsCountsOtherPeoplesHearts is the whole point of the feature: the
// number beside a heart is about the LISTING, so it counts every account that
// saved it — not the caller's own bookmarks (which is what SavedIDs answers),
// and not the caller's at all: there is no user id in the read.
func TestSaveCountsCountsOtherPeoplesHearts(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	ctx := context.Background()
	for _, u := range []string{"user-1", "user-2", "user-3"} {
		if err := svc.SaveListing(ctx, u, "listing-1"); err != nil {
			t.Fatalf("save as %s: %v", u, err)
		}
	}
	// One of them changes their mind: the count is the row count, so unsaving is
	// as visible as saving.
	if err := svc.UnsaveListing(ctx, "user-3", "listing-1"); err != nil {
		t.Fatalf("unsave: %v", err)
	}
	got, err := svc.SaveCounts(ctx, []string{"listing-1"})
	if err != nil {
		t.Fatalf("save counts: %v", err)
	}
	if len(got) != 1 || got[0].ID != "listing-1" || got[0].Saves != 2 {
		t.Fatalf("counts = %+v, want listing-1 = 2", got)
	}
	_ = repo
	_ = pub
}

// TestSaveCountsAnswersEveryID: an id nobody saved comes back as 0 rather than
// going missing, so a grid can zip the answer onto its cards instead of
// defaulting each one. The order is the caller's, like SavedIDs.
func TestSaveCountsAnswersEveryID(t *testing.T) {
	_, _, svc := savedFixture(t)
	if err := svc.SaveListing(context.Background(), "user-2", "listing-1"); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := svc.SaveCounts(context.Background(), []string{"unheard-of", "listing-1"})
	if err != nil {
		t.Fatalf("save counts: %v", err)
	}
	want := []model.SaveCount{{ID: "unheard-of", Saves: 0}, {ID: "listing-1", Saves: 1}}
	if len(got) != len(want) {
		t.Fatalf("counts = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("counts[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestSaveCountsIsBounded: the public route is a page of cards, not a way to
// walk somebody's catalogue of ids through the gateway.
func TestSaveCountsIsBounded(t *testing.T) {
	_, _, svc := savedFixture(t)
	ids := make([]string, maxSavedIDLookupProbe+1)
	for i := range ids {
		ids[i] = "listing"
	}
	if _, err := svc.SaveCounts(context.Background(), ids); !isInvalidInput(err) {
		t.Fatalf("err = %v, want invalid_input past the bound", err)
	}
}

// TestRemovedSavedListingLosesItsContent: the saved page inherits the ONE rule
// the rest of the API already has for a removed listing — title, price and state
// stay, the photos and the text go. It is also why there is no snapshot table.
func TestRemovedSavedListingLosesItsContent(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	ctx := context.Background()
	if err := svc.SaveListing(ctx, "user-1", "listing-1"); err != nil {
		t.Fatalf("save: %v", err)
	}
	repo.listing.Status = model.StatusRemoved
	repo.listing.ImageURLs = []string{"https://cdn.example/photo.webp"}

	page, err := svc.SavedListings(ctx, "user-1", 0, "")
	if err != nil {
		t.Fatalf("saved page: %v", err)
	}
	item := page.Items[0]
	if item.State != model.StatusRemoved {
		t.Fatalf("state = %q, want removed", item.State)
	}
	if len(item.ImageURLs) != 0 || item.Description != "" || len(item.Attributes) != 0 {
		t.Fatalf("a removed listing still shows its content to a stranger: %+v", item)
	}
	if item.Title == "" || item.PriceCents == 0 {
		t.Fatal("title and price stay: the row has to explain itself")
	}
	if len(item.CardAttrs) != 0 {
		t.Fatalf("card_attrs = %+v, want none once the attributes are stripped", item.CardAttrs)
	}
	_ = pub
}

// TestEveryListingReadCarriesCardAttrs is the point of putting the enrichment in
// one place: a card looks the same whichever endpoint handed it over. The
// recently-viewed row showed chips when signed in (search) and none when signed
// out (listings) — this is the assertion that keeps that from coming back.
func TestEveryListingReadCarriesCardAttrs(t *testing.T) {
	repo, pub, svc := savedFixture(t)
	ctx := context.Background()

	get, err := svc.Get(ctx, "", "listing-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(get.CardAttrs) == 0 {
		t.Fatal("Get must carry card_attrs")
	}

	repo.listings = []model.Listing{*repo.listing}
	list, err := svc.List(ctx, model.BrowseQuery{Now: time.Now()})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || len(list[0].CardAttrs) != len(get.CardAttrs) {
		t.Fatalf("List card_attrs = %+v, want the same as Get", list)
	}

	mine, err := svc.ListMine(ctx, "seller-1")
	if err != nil {
		t.Fatalf("mine: %v", err)
	}
	if len(mine) != 1 || len(mine[0].CardAttrs) == 0 {
		t.Fatalf("ListMine card_attrs = %+v", mine)
	}
	_ = pub
}

// TestCardAttrsMatchTheIndexProjection is the anti-drift fixture: the same
// listing, rendered by the shared rules with the strings this service stores and
// with the typed values the search consumer holds, has to come out identical.
// The consumer's own test asserts the same expected pairs from its side.
func TestCardAttrsMatchTheIndexProjection(t *testing.T) {
	defs := []cardattrs.Def{
		{Key: "brand", Label: "Marka", Type: cardattrs.TypeString, Searchable: true},
		{Key: "mileage_km", Label: "Kilometraža", Unit: "km", Type: cardattrs.TypeNumber, Searchable: true},
		{Key: "registered", Label: "Registriran", Type: cardattrs.TypeBoolean, Searchable: true},
		{Key: "year", Label: "Godina", Type: cardattrs.TypeNumber, Searchable: true},
	}
	curated := []string{"year", "mileage_km"}

	// What listings-service holds: the JSONB attributes column, as strings.
	stored := map[string]string{"year": "2019", "mileage_km": "132000.50", "brand": "Renault", "registered": "true"}
	// What the index consumer holds: the same values, typed by the schema.
	typed := map[string]any{"year": float64(2019), "mileage_km": 132000.5, "brand": "Renault", "registered": true}

	fromStore := cardattrs.Pairs(func(k string) (any, bool) { v, ok := stored[k]; return v, ok }, defs, curated)
	fromIndex := cardattrs.Pairs(func(k string) (any, bool) { v, ok := typed[k]; return v, ok }, defs, curated)
	if len(fromStore) != len(fromIndex) {
		t.Fatalf("the two writers disagree: %+v vs %+v", fromStore, fromIndex)
	}
	for i := range fromStore {
		if fromStore[i] != fromIndex[i] {
			t.Fatalf("chip %d: listings says %+v, the index says %+v", i, fromStore[i], fromIndex[i])
		}
	}
	if fromStore[0].Value != "2019" || fromStore[1].Value != "132000.5" {
		t.Fatalf("pairs = %+v", fromStore)
	}
}
