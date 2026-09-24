package model

import "time"

// The reservation domain: a buyer asks a seller to hold a listing, the seller
// accepts, and a deadline that everybody compares at read time does the rest.
// The sweeper only makes the ROW agree and fires the letters — see
// docs/flows/listing-lifecycle.md.

// Reservation statuses. `requested` and `active` are the two live ones (the
// partial unique indexes in the repository are written against exactly those
// spellings); the other three are terminal.
const (
	// ReservationRequested is a buyer's unanswered ask.
	ReservationRequested = "requested"
	// ReservationActive is an accepted hold whose clock is running.
	ReservationActive = "active"
	// ReservationDeclined is the seller's "no" — explicit, or automatic when
	// another request on the same listing was accepted.
	ReservationDeclined = "declined"
	// ReservationCancelled is a hold or a request that was given up: the buyer
	// withdrew, or the seller changed their mind.
	ReservationCancelled = "cancelled"
	// ReservationEnded is a reservation that ran its course, for any reason that
	// is not somebody's decision: the deadline passed, the listing sold, or the
	// listing left the board.
	ReservationEnded = "ended"
)

// LiveReservationStatuses are the two statuses the database treats as
// outstanding: what the partial unique indexes and the "is this listing held"
// reads are written against.
var LiveReservationStatuses = []string{ReservationRequested, ReservationActive}

// Reasons. A status says how a reservation finished; the reason says why, which
// is what a letter, a log line and a moderator's question all need.
const (
	ReasonDeclined        = "declined"         // the seller said no
	ReasonRequestExpired  = "request_expired"  // nobody answered within the TTL
	ReasonWithdrawn       = "withdrawn"        // the buyer took the request back
	ReasonSellerCancelled = "seller_cancelled" // the seller ended their own hold
	ReasonExpired         = "expired"          // the hold ran its full length
	ReasonSold            = "sold"             // the listing was sold instead
	ReasonListingGone     = "listing_gone"     // expired, paused, suspended or removed
)

// Reservation sources. `instant` is a paid hold that nobody has to accept; it
// arrives with the coins/payments phase, and the column exists now so that phase
// does not have to migrate a live table to tell the two apart.
const (
	ReservationSourceRequest = "request"
	ReservationSourceInstant = "instant"
)

// Reservation is one row of listing_reservations.
//
// The rule that matters is about ROUTES, not fields: `buyer_id` reaches the
// seller and the buyer themselves, and no PUBLIC payload carries it — the public
// read of a hold has no ids in it at all.
type Reservation struct {
	ID        string `json:"id"`
	ListingID string `json:"listing_id"`
	SellerID  string `json:"seller_id"`
	BuyerID   string `json:"buyer_id"`
	// Days is the length the buyer asked for (1|2|3).
	Days int `json:"days"`
	// Status is requested|active|declined|cancelled|ended.
	Status string `json:"status"`
	// Reason explains a terminal row, and is empty while the row is live.
	Reason string `json:"reason,omitempty"`
	// Source is request|instant.
	Source string `json:"source"`
	// PriceCents is what the hold cost. 0 today — the UI reads it so it never
	// has to invent a currency.
	PriceCents  int64      `json:"price_cents"`
	RequestedAt time.Time  `json:"requested_at"`
	DecidedAt   *time.Time `json:"decided_at"`
	// EndsAt is NULL until the seller accepts: the clock starts at the
	// acceptance, so a request that waited two days does not eat the hold.
	EndsAt    *time.Time `json:"ends_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// Terminal reports whether the row is finished.
func (r Reservation) Terminal() bool {
	return r.Status != ReservationRequested && r.Status != ReservationActive
}

// ReservationRequest is the buyer's own outstanding row as the listing page
// shows it: their request, and nothing about anybody else's.
type ReservationRequest struct {
	ID     string     `json:"id"`
	Status string     `json:"status"`
	Days   int        `json:"days"`
	EndsAt *time.Time `json:"ends_at"`
}

// ReservationState is what GET /api/v1/listings/{id}/reservation answers: the
// public, viewer-aware view of a listing's hold — the listing's DERIVED state so
// a client renders the panel from the same word every other surface uses, when
// the running hold ends, whether the caller holds it, and the caller's own
// outstanding request so the page can say "waiting for the seller".
type ReservationState struct {
	State         string              `json:"state"`
	ReservedUntil *time.Time          `json:"reserved_until"`
	Mine          bool                `json:"mine"`
	MyRequest     *ReservationRequest `json:"my_request"`
}

// ReservationInbox is the seller's view of one listing's reservations: the hold
// that is running, and the requests waiting for an answer.
type ReservationInbox struct {
	Active   *Reservation  `json:"active"`
	Requests []Reservation `json:"requests"`
}

// ListingReservationEvent is the listings.reservation_changed payload
// (listings -> messaging, and anyone else who needs to know that a hold began or
// ended). One topic per fact: the batch of "available again" letters rides its
// own topic, because that is a different statement to a different audience.
type ListingReservationEvent struct {
	ListingID     string
	ReservationID string
	SellerID      string
	BuyerID       string
	Status        string
	Days          int
	EndsAt        time.Time
	Reason        string
	At            time.Time
}

// ── the letters ────────────────────────────────────────────────────────────

// The template names this service asks for. They are strings rather than an
// import because the letters live in another module: the name crosses the wire as
// its directory name, so it is spelled here once and named in
// notification-service's templates.Purpose.
const (
	TemplateReservationRequested = "reservation_requested"
	TemplateReservationAccepted  = "reservation_accepted"
	TemplateReservationDeclined  = "reservation_declined"
)

// NotificationRequest is one letter to ask for, in the shape
// notifications.requested carries.
//
// A typed struct here and an untyped map<string,string> of letter fields on the
// wire, deliberately: the envelope is worth a schema because every letter shares
// it, while a letter's own fields are not — a new letter must not need a
// schema-registry change. To is left EMPTY for e-mail.
type NotificationRequest struct {
	ID        string
	UserID    string
	Channel   string
	Template  string
	To        string
	Data      map[string]string
	DedupeKey string
	NotBefore time.Time
	At        time.Time
}

// ListingAvailableEvent is the listings -> notification batch: one hold ended on
// one listing, and these people saved it. UserIDs is bounded by the producer and
// carries no addresses or names — the notification service owns the directory.
type ListingAvailableEvent struct {
	ListingID     string
	ReservationID string
	Title         string
	PriceCents    int64
	ImageURL      string
	LocationName  string
	EndsAt        time.Time
	UserIDs       []string
	At            time.Time
}
