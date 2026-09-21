package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/cardattrs"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// Saving a listing, and the card chips the saved page needs to look like every
// other page. The two live in one file because they landed together and because
// the second exists for the first: the saved page is what made the missing
// card_attrs visible.

const (
	// maxSavedListings is how many listings one account may keep. Beyond it a
	// save is refused with a sentence rather than silently dropping the oldest:
	// a bookmark that disappears on its own is worse than a button that says no.
	maxSavedListings = 500
	// defaultSavedPage / maxSavedPage bound one page of the saved list. 50 fits
	// a phone twice over; 100 is the ceiling a client may ask for.
	defaultSavedPage = 50
	maxSavedPage     = 100
	// maxSavedIDLookup bounds ?ids= on the saved-ids route: it exists so a grid
	// can draw its hearts in one request, so the bound is "a page of cards" and
	// not "a catalogue walk".
	maxSavedIDLookup = 100
)

// SaveListing keeps a listing for later. Idempotent by construction (the insert
// is `ON CONFLICT DO NOTHING`), so pressing the heart twice is a 204 and not a
// conflict — the client is optimistic and a retry must not look like a failure.
func (s *Service) SaveListing(ctx context.Context, userID, listingID string) error {
	created, err := s.repo.InsertSaved(ctx, userID, listingID, maxSavedListings)
	if err != nil {
		return err
	}
	if created {
		return nil
	}
	// The insert did nothing, which means one of two things: the listing was
	// already saved (fine — 204, the button was pressed twice), or the account is
	// at its cap (a sentence, because the alternative is a heart that fills and
	// then empties itself).
	saved, err := s.repo.SavedByUser(ctx, userID, listingID)
	if err != nil {
		return err
	}
	if saved {
		return nil
	}
	return sharederrors.ErrConflictMsg(fmt.Sprintf(
		"već imate %d sačuvanih oglasa; uklonite neki prije nego što dodate novi", maxSavedListings))
}

// UnsaveListing removes a bookmark, idempotently: removing one that is not there
// is a 204, not a 404.
func (s *Service) UnsaveListing(ctx context.Context, userID, listingID string) error {
	_, err := s.repo.DeleteSaved(ctx, userID, listingID)
	return err
}

// SavedListings returns one page of the caller's saved listings, most recently
// saved first.
//
// Every row is a full listing payload — state and card_attrs included — because
// it goes through the same JOIN read as everything else, which is what lets the
// page render a removed listing as title + price + "Uklonjeno" without a
// snapshot table and without asking the index anything.
func (s *Service) SavedListings(ctx context.Context, userID string, limit int, cursor string) (*model.SavedPage, error) {
	if limit <= 0 || limit > maxSavedPage {
		limit = defaultSavedPage
	}
	before, beforeID, err := parseSavedCursor(cursor)
	if err != nil {
		return nil, err
	}
	// One extra row tells us whether there is a next page without a second
	// query, and it never reaches the client.
	rows, err := s.repo.ListSaved(ctx, userID, limit+1, before, beforeID)
	if err != nil {
		return nil, err
	}
	// An empty list is an ARRAY: `"items": null` makes every client guard for a
	// case that has no meaning, and a fresh account saving nothing is the most
	// ordinary state there is.
	page := &model.SavedPage{Items: []model.SavedListing{}}
	now := time.Now()
	listings := make([]*model.Listing, 0, len(rows))
	for i := range rows {
		// What the reader may see is decided here, the same way Get decides it:
		// a removed listing is title + price + state to anybody who is not its
		// seller, photos and text gone. The saved page invents no rule of its
		// own for a state the rest of the API already has one for — which is
		// also why there is no snapshot table anywhere in this feature.
		rows[i].Derive(now)
		if rows[i].State == model.StatusRemoved && userID != rows[i].SellerID {
			stripContent(&rows[i].Listing)
		}
		listings = append(listings, &rows[i].Listing)
	}
	if err := s.enrichCardAttrs(ctx, listings); err != nil {
		return nil, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		page.NextCursor = formatSavedCursor(last.SavedAt, last.ID)
	}
	if len(rows) > 0 {
		page.Items = rows
	}
	return page, nil
}

// SavedIDs answers which of the given listings this account has saved, and in
// what state each of them is. It is what lets a grid of cards draw forty hearts
// from one request.
//
// The ids come from the client and are only ever a filter — the account is what
// selects the rows — so the answer can never contain somebody else's bookmark.
func (s *Service) SavedIDs(ctx context.Context, userID string, listingIDs []string) ([]model.SavedID, error) {
	if len(listingIDs) > maxSavedIDLookup {
		return nil, sharederrors.ErrInvalidInput(
			fmt.Sprintf("at most %d ids per request", maxSavedIDLookup))
	}
	saved, err := s.repo.SavedIDs(ctx, userID, listingIDs)
	if err != nil {
		return nil, err
	}
	// The caller's own order is kept, so a client can zip the answer back onto
	// the cards it asked about without re-sorting anything.
	out := make([]model.SavedID, 0, len(saved))
	for _, id := range listingIDs {
		if state, ok := saved[id]; ok {
			out = append(out, model.SavedID{ID: id, State: state})
		}
	}
	return out, nil
}

// SaveCounts answers how many people have saved each of these listings — the
// number beside the heart on a card.
//
// It is a PUBLIC read, and that is the difference between it and SavedIDs above:
// SavedIDs answers for the caller (their own bookmarks, behind auth), this one
// answers for the listing, identically for everybody. Who saved something stays
// private; how many people did is the listing's own standing, and a marketplace
// where that number is visible is one where a card can say "12 people want this"
// without anybody learning WHO.
//
// Every id asked about comes back, with 0 when nobody has saved it, so a grid
// can zip the answer straight onto its cards instead of defaulting each one.
func (s *Service) SaveCounts(ctx context.Context, listingIDs []string) ([]model.SaveCount, error) {
	if len(listingIDs) > maxSavedIDLookup {
		return nil, sharederrors.ErrInvalidInput(
			fmt.Sprintf("at most %d ids per request", maxSavedIDLookup))
	}
	counts, err := s.repo.SaveCounts(ctx, listingIDs)
	if err != nil {
		return nil, err
	}
	out := make([]model.SaveCount, 0, len(listingIDs))
	for _, id := range listingIDs {
		out = append(out, model.SaveCount{ID: id, Saves: counts[id]})
	}
	return out, nil
}

// parseSavedCursor decodes the opaque page cursor: "<RFC3339Nano>|<listing id>".// An empty cursor is the first page. A malformed one is a 400 rather than a
// silent first page — a client that mangles the cursor should be told, not shown
// page one again forever.
func parseSavedCursor(cursor string) (*time.Time, string, error) {
	cursor = strings.TrimSpace(cursor)
	if cursor == "" {
		return nil, "", nil
	}
	at, id, ok := strings.Cut(cursor, "|")
	if !ok || id == "" {
		return nil, "", sharederrors.ErrInvalidInput("invalid cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, "", sharederrors.ErrInvalidInput("invalid cursor")
	}
	return &t, id, nil
}

// formatSavedCursor is the inverse, with the time in UTC so the string is the
// same wherever the service runs.
func formatSavedCursor(savedAt time.Time, listingID string) string {
	return savedAt.UTC().Format(time.RFC3339Nano) + "|" + listingID
}

// ── card_attrs ─────────────────────────────────────────────────────────────

// categoryCards is one category's card material, resolved once per request.
type categoryCards struct {
	defs    []cardattrs.Def
	curated []string
}

// enrichCardAttrs stamps the card chips onto the listings a read is about to
// return.
//
// It is called by every read that hands listings to a client — not because the
// chips are always drawn, but because "some payloads have them and some do not"
// is exactly the difference a person notices: the recently-viewed row showed
// chips when you were signed in (it came from the search index) and none when
// you were not (it came from here).
//
// The schema is resolved ONCE per category per request and remembered for the
// length of the call: GetCategoryAttributes is a recursive CTE, and a page of 24
// cars must not run it 24 times. The memo deliberately does not outlive the
// request — a cache would need invalidating on taxonomy.changed, and the
// taxonomy seed is a command somebody runs by hand.
func (s *Service) enrichCardAttrs(ctx context.Context, listings []*model.Listing) error {
	if len(listings) == 0 {
		return nil
	}
	memo := make(map[string]*categoryCards, 4)
	for _, l := range listings {
		cards, ok := memo[l.CategoryID]
		if !ok {
			defs, err := s.repo.GetCategoryAttributes(ctx, l.CategoryID)
			if err != nil {
				return err
			}
			curated, err := s.repo.CategoryCardAttrs(ctx, l.CategoryID)
			if err != nil {
				return err
			}
			cards = &categoryCards{defs: cardDefs(defs), curated: curated}
			memo[l.CategoryID] = cards
		}
		l.CardAttrs = cardattrs.Pairs(attrValue(l.Attributes), cards.defs, cards.curated)
	}
	return nil
}

// enrichAll is enrichCardAttrs for a slice a caller already holds, in place.
func (s *Service) enrichAll(ctx context.Context, list []model.Listing) error {
	if len(list) == 0 {
		return nil
	}
	ptrs := make([]*model.Listing, len(list))
	for i := range list {
		ptrs[i] = &list[i]
	}
	return s.enrichCardAttrs(ctx, ptrs)
}

// attrValue hands the shared renderer this listing's own values, as the strings
// the attributes column holds. The renderer types them from the schema, which is
// what keeps this path and the index's path byte-identical.
func attrValue(attrs map[string]string) cardattrs.Value {
	return func(key string) (any, bool) {
		v, ok := attrs[key]
		return v, ok
	}
}

// cardDefs maps this service's attribute definitions onto the shape the shared
// card rules take.
func cardDefs(defs []model.AttributeDef) []cardattrs.Def {
	out := make([]cardattrs.Def, 0, len(defs))
	for _, d := range defs {
		out = append(out, cardattrs.Def{
			Key:        d.Key,
			Label:      d.Label,
			Unit:       d.Unit,
			Type:       cardattrs.Type(d.Type),
			Searchable: d.Searchable,
		})
	}
	return out
}
