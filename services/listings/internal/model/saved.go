package model

import "time"

// Saving a listing: a signed-in account keeps a listing for later.
//
// The rows live in THIS service, beside the listings they point at, and that is
// the decision the whole feature turns on. A saved SEARCH is a query — its
// vocabulary is search-service's, and its alerts can only come from the index
// sweep. A saved LISTING is a reference to a listing, and everything the saved
// page must render (the six states, the derived state, what a stranger may see
// of a removed row, the hold) is this service's knowledge. The index is built
// not to answer "show me this listing anyway": it deletes removed documents and
// filters the other hidden states out of every query — so the saved page reads
// the same JOIN every other listing read uses, and nothing gains a way to look
// past the filter.

// SavedListing is one row of the saved page: the listing exactly as any other
// read returns it (state and card_attrs included), plus when it was saved — the
// page's own order, and the keyset its paging walks.
type SavedListing struct {
	Listing
	SavedAt time.Time `json:"saved_at"`
}

// SavedPage is one page of saved listings. NextCursor is opaque to the client:
// it echoes it back and gets the next page. Empty means "that was the last one".
type SavedPage struct {
	Items      []SavedListing `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

// SavedID is one entry of the saved-ids answer: which of the ids a grid is
// rendering are already saved, and what state each of them is in.
//
// The endpoint exists so a page of forty cards can draw forty hearts from ONE
// request instead of forty, which is why the payload carries no card fields —
// the client already has the cards, it only needs to know which hearts are
// filled.
type SavedID struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

// SaveCount is how many people have saved one listing — the number beside the
// heart on a card.
//
// It is PUBLIC, unlike everything else about bookmarks: who saved a listing is
// nobody's business, how many people did is the listing's own standing, and it
// is the same number for every reader. That is also why it is not part of
// SavedID above: that answer is the CALLER's, this one is everybody's.
type SaveCount struct {
	ID    string `json:"id"`
	Saves int64  `json:"saves"`
}
