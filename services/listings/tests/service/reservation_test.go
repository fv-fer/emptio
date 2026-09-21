package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/service"
)

// The reservation half of the shared mockRepo (its fields are declared beside
// the others in service_test.go).
//
// The mock mirrors the repository's SEMANTICS rather than its SQL: the two
// partial unique indexes, the guarded accept that re-checks the listing, and the
// deadline written onto the listing in the same breath. A mock that only
// recorded calls would let a service bug through — the rules under test ARE the
// guards, so the mock has to have them.

func (m *mockRepo) resIndex(id string) int {
	for i := range m.reservations {
		if m.reservations[i].ID == id {
			return i
		}
	}
	return -1
}

func (m *mockRepo) CreateReservation(_ context.Context, res *model.Reservation) error {
	if m.reservationErr != nil {
		return m.reservationErr
	}
	for _, r := range m.reservations {
		if r.ListingID != res.ListingID {
			continue
		}
		if r.Status == model.ReservationActive {
			return sharederrors.ErrConflict // uq_reservations_active
		}
		if r.Status == model.ReservationRequested && r.BuyerID == res.BuyerID {
			return sharederrors.ErrConflict // uq_reservations_pending
		}
	}
	m.reservations = append(m.reservations, *res)
	return nil
}

func (m *mockRepo) GetReservation(_ context.Context, id string) (*model.Reservation, error) {
	if m.reservationErr != nil {
		return nil, m.reservationErr
	}
	if i := m.resIndex(id); i >= 0 {
		cp := m.reservations[i]
		return &cp, nil
	}
	return nil, nil
}

func (m *mockRepo) ActiveReservation(_ context.Context, listingID string) (*model.Reservation, error) {
	for i := range m.reservations {
		if m.reservations[i].ListingID == listingID && m.reservations[i].Status == model.ReservationActive {
			cp := m.reservations[i]
			return &cp, nil
		}
	}
	return nil, m.reservationErr
}

func (m *mockRepo) ReservationForBuyer(_ context.Context, listingID, buyerID string) (*model.Reservation, error) {
	for i := range m.reservations {
		r := m.reservations[i]
		if r.ListingID == listingID && r.BuyerID == buyerID && !r.Terminal() {
			cp := r
			return &cp, nil
		}
	}
	return nil, m.reservationErr
}

func (m *mockRepo) ListReservations(_ context.Context, listingID string) ([]model.Reservation, error) {
	var out []model.Reservation
	for _, r := range m.reservations {
		if r.ListingID == listingID && !r.Terminal() {
			out = append(out, r)
		}
	}
	return out, m.reservationErr
}

// ReservationCounts is the badge's read: the outstanding rows per listing, in
// one go — which is why the mock answers for a whole page at once.
func (m *mockRepo) ReservationCounts(_ context.Context, listingIDs []string) (map[string]int, error) {
	if m.reservationErr != nil {
		return nil, m.reservationErr
	}
	wanted := map[string]bool{}
	for _, id := range listingIDs {
		wanted[id] = true
	}
	out := map[string]int{}
	for _, r := range m.reservations {
		if r.Terminal() || !wanted[r.ListingID] {
			continue
		}
		out[r.ListingID]++
	}
	return out, nil
}

func (m *mockRepo) CountPendingReservations(_ context.Context, listingID string) (int, error) {
	n := 0
	for _, r := range m.reservations {
		if r.ListingID == listingID && r.Status == model.ReservationRequested {
			n++
		}
	}
	return n, m.reservationErr
}

func (m *mockRepo) AcceptReservation(_ context.Context, id string, endsAt time.Time, _ *time.Time) (*model.Reservation, bool, error) {
	if m.reservationErr != nil {
		return nil, false, m.reservationErr
	}
	i := m.resIndex(id)
	if i < 0 || m.reservations[i].Status != model.ReservationRequested {
		return nil, false, nil
	}
	// The statement's guard: the listing must still be on offer at this instant.
	if m.listing == nil || m.listing.ID != m.reservations[i].ListingID || m.listing.Status != model.StatusActive {
		return nil, false, nil
	}
	if m.listing.ExpiresAt != nil && !m.listing.ExpiresAt.After(time.Now()) {
		return nil, false, nil
	}
	for _, r := range m.reservations {
		if r.ListingID == m.reservations[i].ListingID && r.Status == model.ReservationActive {
			return nil, false, nil // the unique index refuses a second hold
		}
	}
	now := time.Now()
	m.reservations[i].Status = model.ReservationActive
	m.reservations[i].DecidedAt = &now
	m.reservations[i].EndsAt = &endsAt
	m.mutate(func(l *model.Listing) { l.ReservedUntil = &endsAt })
	cp := m.reservations[i]
	return &cp, true, nil
}

func (m *mockRepo) CloseReservation(_ context.Context, id, status, reason string, from []string, clearHold bool) (*model.Reservation, bool, error) {
	if m.reservationErr != nil {
		return nil, false, m.reservationErr
	}
	i := m.resIndex(id)
	if i < 0 {
		return nil, false, nil
	}
	allowed := false
	for _, s := range from {
		if m.reservations[i].Status == s {
			allowed = true
		}
	}
	if !allowed {
		return nil, false, nil
	}
	now := time.Now()
	wasActive := m.reservations[i].Status == model.ReservationActive
	m.reservations[i].Status = status
	m.reservations[i].Reason = reason
	m.reservations[i].DecidedAt = &now
	if clearHold && wasActive {
		m.mutate(func(l *model.Listing) { l.ReservedUntil = nil })
	}
	cp := m.reservations[i]
	return &cp, true, nil
}

func (m *mockRepo) ClosePendingReservations(_ context.Context, listingID, keepID, status, reason string) ([]model.Reservation, error) {
	if m.reservationErr != nil {
		return nil, m.reservationErr
	}
	now := time.Now()
	var out []model.Reservation
	for i := range m.reservations {
		r := &m.reservations[i]
		if r.ListingID != listingID || r.ID == keepID || r.Status != model.ReservationRequested {
			continue
		}
		r.Status, r.Reason, r.DecidedAt = status, reason, &now
		out = append(out, *r)
	}
	return out, nil
}

func (m *mockRepo) EndHoldsForListing(_ context.Context, listingID, reason string) ([]model.Reservation, error) {
	if m.reservationErr != nil {
		return nil, m.reservationErr
	}
	now := time.Now()
	var out []model.Reservation
	for i := range m.reservations {
		r := &m.reservations[i]
		if r.ListingID != listingID || r.Terminal() {
			continue
		}
		r.Status, r.Reason, r.DecidedAt = model.ReservationEnded, reason, &now
		out = append(out, *r)
	}
	if len(out) > 0 {
		m.mutate(func(l *model.Listing) { l.ReservedUntil = nil })
	}
	return out, nil
}

func (m *mockRepo) EndDueReservations(_ context.Context, now *time.Time, _ int) ([]model.Reservation, error) {
	if m.reservationErr != nil {
		return nil, m.reservationErr
	}
	at := time.Now()
	if now != nil {
		at = *now
	}
	var out []model.Reservation
	for i := range m.reservations {
		r := &m.reservations[i]
		if r.Status != model.ReservationActive || r.EndsAt == nil || r.EndsAt.After(at) {
			continue
		}
		r.Status, r.Reason, r.DecidedAt = model.ReservationEnded, model.ReasonExpired, &at
		out = append(out, *r)
		m.sweeps = append(m.sweeps, "reservation-expired")
	}
	return out, nil
}

func (m *mockRepo) ExpireDueRequests(_ context.Context, now *time.Time, ttl time.Duration, _ int) ([]model.Reservation, error) {
	if m.reservationErr != nil {
		return nil, m.reservationErr
	}
	at := time.Now()
	if now != nil {
		at = *now
	}
	var out []model.Reservation
	for i := range m.reservations {
		r := &m.reservations[i]
		if r.Status != model.ReservationRequested || r.RequestedAt.Add(ttl).After(at) {
			continue
		}
		r.Status, r.Reason, r.DecidedAt = model.ReservationEnded, model.ReasonRequestExpired, &at
		out = append(out, *r)
	}
	return out, nil
}

func (m *mockRepo) EndOrphanedReservations(_ context.Context, now *time.Time, _ int) ([]model.Reservation, error) {
	if m.reservationErr != nil {
		return nil, m.reservationErr
	}
	at := time.Now()
	if now != nil {
		at = *now
	}
	if m.listing == nil {
		return nil, nil
	}
	onOffer := m.listing.Status == model.StatusActive &&
		(m.listing.ExpiresAt == nil || m.listing.ExpiresAt.After(at))
	if onOffer {
		return nil, nil
	}
	var out []model.Reservation
	for i := range m.reservations {
		r := &m.reservations[i]
		if r.ListingID != m.listing.ID || r.Terminal() {
			continue
		}
		r.Status, r.Reason, r.DecidedAt = model.ReservationEnded, model.ReasonListingGone, &at
		out = append(out, *r)
	}
	return out, nil
}

func (m *mockRepo) ClearStaleReservedUntil(_ context.Context) (int, error) {
	if m.reservationErr != nil {
		return 0, m.reservationErr
	}
	if m.listing == nil || m.listing.ReservedUntil == nil {
		return 0, nil
	}
	for _, r := range m.reservations {
		if r.ListingID == m.listing.ID && r.Status == model.ReservationActive {
			return 0, nil
		}
	}
	cleared := 1
	m.mutate(func(l *model.Listing) { l.ReservedUntil = nil })
	return cleared, nil
}

// ── the tests ──────────────────────────────────────────────────────────────

// reservationFixture is one active listing, a seller and a buyer.
func reservationFixture(t *testing.T) (*mockRepo, *mockPub, *service.Service) {
	t.Helper()
	expires := time.Now().Add(20 * 24 * time.Hour)
	repo := &mockRepo{
		catExists: ptr(true),
		locExists: true,
		listing: &model.Listing{
			ID: "listing-1", SellerID: "seller-1", Title: "Bicikl", PriceCents: 15000,
			CategoryID: "bicycles", LocationID: "zagreb", Status: model.StatusActive,
			ExpiresAt: &expires, VisibleUntil: &expires, Attributes: map[string]string{},
			CreatedAt: time.Now(), UpdatedAt: time.Now(),
		},
	}
	pub := &mockPub{}
	return repo, pub, newSvc(repo, pub)
}

func newReservation(t *testing.T, repo *mockRepo, pub *mockPub, svc *service.Service, buyer string, days int) *model.Reservation {
	t.Helper()
	res, err := svc.RequestReservation(context.Background(), buyer, "listing-1", days)
	if err != nil {
		t.Fatalf("request reservation: %v", err)
	}
	return res
}

func TestRequestReservationHappyPath(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 2)

	if res.Status != model.ReservationRequested {
		t.Fatalf("status = %q, want requested", res.Status)
	}
	if res.Days != 2 || res.SellerID != "seller-1" || res.BuyerID != "buyer-1" {
		t.Fatalf("reservation = %+v", res)
	}
	if res.EndsAt != nil {
		t.Fatal("a request that nobody has answered has no deadline yet")
	}
	// A request freezes nothing: the clock starts at the acceptance.
	if repo.listing.ReservedUntil != nil {
		t.Fatal("a pending request must not set the listing's deadline")
	}
	if len(pub.reservationEvents) != 1 || pub.reservationEvents[0].Status != model.ReservationRequested {
		t.Fatalf("events = %+v, want one requested", pub.reservationEvents)
	}
}

func TestRequestReservationRejectsOwnListing(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	_, err := svc.RequestReservation(context.Background(), "seller-1", "listing-1", 1)
	if !isInvalidInput(err) {
		t.Fatalf("err = %v, want invalid_input", err)
	}
	if len(repo.reservations) != 0 {
		t.Fatal("nothing must be written")
	}
	_ = pub
}

func TestRequestReservationRejectsBadDays(t *testing.T) {
	_, _, svc := reservationFixture(t)
	for _, days := range []int{0, 4, -1, 48} {
		if _, err := svc.RequestReservation(context.Background(), "buyer-1", "listing-1", days); !isInvalidInput(err) {
			t.Fatalf("days=%d: err = %v, want invalid_input", days, err)
		}
	}
}

// TestRequestReservationNamesTheState: the refusal has to say what the listing
// is, because "conflict" on its own is not a sentence the screen can show.
func TestRequestReservationNamesTheState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(l *model.Listing)
		want   string
	}{
		{name: "sold", mutate: func(l *model.Listing) { l.Status = model.StatusSold }, want: "sold"},
		{name: "expired", mutate: func(l *model.Listing) {
			past := time.Now().Add(-time.Hour)
			l.ExpiresAt = &past
		}, want: "expired"},
		{name: "paused", mutate: func(l *model.Listing) {
			until := time.Now().Add(24 * time.Hour)
			l.Status, l.PausedUntil = model.StatusPaused, &until
		}, want: "paused"},
		{name: "suspended", mutate: func(l *model.Listing) { l.Status = model.StatusSuspended }, want: "suspended"},
		{name: "removed", mutate: func(l *model.Listing) { l.Status = model.StatusRemoved }, want: "removed"},
		{name: "held by somebody else", mutate: func(l *model.Listing) {
			until := time.Now().Add(24 * time.Hour)
			l.ReservedUntil = &until
		}, want: "reserved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _, svc := reservationFixture(t)
			tc.mutate(repo.listing)
			_, err := svc.RequestReservation(context.Background(), "buyer-1", "listing-1", 1)
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
				t.Fatalf("err = %v, want conflict", err)
			}
			if !contains(appErr.Message, tc.want) {
				t.Fatalf("message %q does not name the state %q", appErr.Message, tc.want)
			}
		})
	}
}

func TestRequestReservationTwiceIsAConflict(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	newReservation(t, repo, pub, svc, "buyer-1", 1)
	_, err := svc.RequestReservation(context.Background(), "buyer-1", "listing-1", 3)
	if !isConflict(err) {
		t.Fatalf("err = %v, want conflict", err)
	}
}

func TestRequestReservationCapsThePendingList(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	for i := 0; i < model.MaxPendingReservations(); i++ {
		newReservation(t, repo, pub, svc, "buyer-"+string(rune('a'+i)), 1)
	}
	_, err := svc.RequestReservation(context.Background(), "buyer-late", "listing-1", 1)
	if !isConflict(err) {
		t.Fatalf("err = %v, want conflict on the 11th request", err)
	}
}

func TestRequestReservationUnknownListing(t *testing.T) {
	repo, _, svc := reservationFixture(t)
	repo.listing = nil
	if _, err := svc.RequestReservation(context.Background(), "buyer-1", "listing-1", 1); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("err = %v, want not_found", err)
	}
}

// TestAcceptStartsTheClock: the deadline is now + the days asked for, the
// listing carries it, and the row becomes the truth for who.
func TestAcceptStartsTheClock(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 2)

	activated, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", res.ID)
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if activated.Status != model.ReservationActive || activated.EndsAt == nil {
		t.Fatalf("activated = %+v", activated)
	}
	if until := repo.listing.ReservedUntil; until == nil || !until.Equal(*activated.EndsAt) {
		t.Fatalf("listing deadline = %v, want %v", until, activated.EndsAt)
	}
	// Two days from now, within a second of it.
	want := time.Now().AddDate(0, 0, 2)
	if d := activated.EndsAt.Sub(want); d > time.Second || d < -time.Second {
		t.Fatalf("ends_at = %v, want about %v", activated.EndsAt, want)
	}
	// The listing reads reserved from here on, with no sweeper involved.
	repo.listing.Derive(time.Now())
	if repo.listing.State != model.StatusReserved {
		t.Fatalf("state = %q, want reserved", repo.listing.State)
	}
	if len(pub.updatedEvents) == 0 {
		t.Fatal("accepting a hold must republish the listing for the search projection")
	}
	if got := pub.reservationEvents[len(pub.reservationEvents)-1].Status; got != model.ReservationActive {
		t.Fatalf("last event status = %q, want active", got)
	}
}

// TestAcceptDeclinesEverybodyElse: many requests, one hold.
func TestAcceptDeclinesEverybodyElse(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	first := newReservation(t, repo, pub, svc, "buyer-1", 1)
	second := newReservation(t, repo, pub, svc, "buyer-2", 1)

	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", first.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	secondRow, err := repo.GetReservation(context.Background(), second.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if secondRow.Status != model.ReservationDeclined || secondRow.Reason != model.ReasonDeclined {
		t.Fatalf("second request = %+v, want declined", secondRow)
	}
}

func TestAcceptRefusesASecondHold(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	first := newReservation(t, repo, pub, svc, "buyer-1", 1)
	// A second request cannot even be made while the first is pending... so the
	// race the unique index catches is exercised through the repository mock
	// directly: a buyer who asked before the acceptance.
	repo.reservations = append(repo.reservations, model.Reservation{
		ID: "res-2", ListingID: "listing-1", SellerID: "seller-1", BuyerID: "buyer-2",
		Days: 1, Status: model.ReservationRequested, RequestedAt: time.Now(),
	})
	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", first.ID); err != nil {
		t.Fatalf("first accept: %v", err)
	}
	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", "res-2"); !isConflict(err) {
		t.Fatalf("err = %v, want conflict", err)
	}
}

func TestAcceptByAStrangerIsNotFound(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	if _, err := svc.AcceptReservation(context.Background(), "somebody-else", "listing-1", res.ID); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("err = %v, want not_found (never 403: it must not confirm the row exists)", err)
	}
}

func TestAcceptAfterTheListingSoldChangesNothing(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	repo.listing.Status = model.StatusSold
	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", res.ID); !isConflict(err) {
		t.Fatalf("err = %v, want conflict", err)
	}
	if repo.listing.ReservedUntil != nil {
		t.Fatal("a hold must not be written onto a listing that is no longer on offer")
	}
}

func TestDeclineLeavesNothingFrozen(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	closed, err := svc.DeclineReservation(context.Background(), "seller-1", "listing-1", res.ID)
	if err != nil {
		t.Fatalf("decline: %v", err)
	}
	if closed.Status != model.ReservationDeclined || closed.Reason != model.ReasonDeclined {
		t.Fatalf("closed = %+v", closed)
	}
	if repo.listing.ReservedUntil != nil {
		t.Fatal("a declined request never froze anything")
	}
	if _, err := svc.DeclineReservation(context.Background(), "seller-1", "listing-1", res.ID); !isConflict(err) {
		t.Fatalf("second decline: err = %v, want conflict", err)
	}
}

func TestBuyerWithdrawsTheirRequest(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	closed, err := svc.WithdrawReservation(context.Background(), "buyer-1", "listing-1", res.ID)
	if err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	if closed.Status != model.ReservationCancelled || closed.Reason != model.ReasonWithdrawn {
		t.Fatalf("closed = %+v", closed)
	}
}

// TestSellerCancelsTheHold: the listing is free again in the same call, and the
// savers are NOT told (a seller changing their mind is not "available again").
func TestSellerCancelsTheHold(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 3)
	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	closed, err := svc.WithdrawReservation(context.Background(), "seller-1", "listing-1", res.ID)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if closed.Status != model.ReservationCancelled || closed.Reason != model.ReasonSellerCancelled {
		t.Fatalf("closed = %+v", closed)
	}
	if repo.listing.ReservedUntil != nil {
		t.Fatal("cancelling the hold must clear the listing's deadline")
	}
	repo.listing.Derive(time.Now())
	if repo.listing.State != model.StatusActive {
		t.Fatalf("state = %q, want active again", repo.listing.State)
	}
}

func TestStrangerCannotWithdraw(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	if _, err := svc.WithdrawReservation(context.Background(), "stranger", "listing-1", res.ID); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("err = %v, want not_found", err)
	}
}

// TestReservationStateDoesNotNameTheHolder: the public read says whether the
// hold is YOURS and when it ends, and nothing about who holds it.
func TestReservationStateDoesNotNameTheHolder(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)

	state, err := svc.ReservationState(context.Background(), "buyer-2", "listing-1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if state.State != model.StatusActive || state.Mine || state.MyRequest != nil {
		t.Fatalf("state for a stranger = %+v", state)
	}
	if state.ReservedUntil != nil {
		t.Fatal("nobody holds this listing yet")
	}

	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}

	holder, err := svc.ReservationState(context.Background(), "buyer-1", "listing-1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if holder.State != model.StatusReserved || !holder.Mine {
		t.Fatalf("state for the holder = %+v, want reserved and mine", holder)
	}
	if holder.MyRequest == nil || holder.MyRequest.Status != model.ReservationActive {
		t.Fatalf("my_request = %+v, want the caller's own row", holder.MyRequest)
	}

	other, err := svc.ReservationState(context.Background(), "buyer-2", "listing-1")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if other.Mine || other.MyRequest != nil {
		t.Fatalf("state for another buyer = %+v, want no claim on the hold", other)
	}
	if other.ReservedUntil == nil {
		t.Fatal("a running hold ends at a known instant, and the badge shows it")
	}
}

func TestReservationInboxIsTheSellersOnly(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	newReservation(t, repo, pub, svc, "buyer-1", 1)
	newReservation(t, repo, pub, svc, "buyer-2", 3)

	if _, err := svc.ReservationInbox(context.Background(), "buyer-1", "listing-1"); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("a buyer reading the seller's inbox: err = %v, want not_found", err)
	}
	inbox, err := svc.ReservationInbox(context.Background(), "seller-1", "listing-1")
	if err != nil {
		t.Fatalf("inbox: %v", err)
	}
	if inbox.Active != nil || len(inbox.Requests) != 2 {
		t.Fatalf("inbox = %+v, want two requests and no hold", inbox)
	}
}

// TestSweepEndsTheHoldAndTellsTheWorld: the deadline passes, the row agrees, the
// listing's deadline is cleared and both facts are published.
func TestSweepEndsTheHoldAndTellsTheWorld(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	pub.reservationEvents = nil

	if _, _, err := svc.SweepDue(context.Background(), time.Now().Add(4*24*time.Hour)); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	row, err := repo.GetReservation(context.Background(), res.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if row.Status != model.ReservationEnded || row.Reason != model.ReasonExpired {
		t.Fatalf("row = %+v, want ended/expired", row)
	}
	if repo.listing.ReservedUntil != nil {
		t.Fatal("the listing's deadline must be cleared by the same pass")
	}
	if len(pub.reservationEvents) == 0 || pub.reservationEvents[0].Status != model.ReservationEnded {
		t.Fatalf("events = %+v, want an ended event", pub.reservationEvents)
	}
}

// TestSweepExpiresAnUnansweredRequest: 48 hours of silence is an answer.
func TestSweepExpiresAnUnansweredRequest(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 2)
	repo.reservations[0].RequestedAt = time.Now().Add(-49 * time.Hour)

	if _, _, err := svc.SweepDue(context.Background(), time.Now()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	row, _ := repo.GetReservation(context.Background(), res.ID)
	if row.Status != model.ReservationEnded || row.Reason != model.ReasonRequestExpired {
		t.Fatalf("row = %+v, want ended/request_expired", row)
	}
	_ = pub
}

// TestSellingTheListingEndsItsHold: a hold on an ad that has just been sold is
// not a hold, and the seller's "prodano" is what ends it.
func TestSellingTheListingEndsItsHold(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 3)
	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, err := svc.SetStatus(context.Background(), "seller-1", "listing-1", model.StatusSold, nil); err != nil {
		t.Fatalf("set sold: %v", err)
	}
	row, _ := repo.GetReservation(context.Background(), res.ID)
	if row.Status != model.ReservationEnded || row.Reason != model.ReasonSold {
		t.Fatalf("row = %+v, want ended/sold", row)
	}
	if repo.listing.ReservedUntil != nil {
		t.Fatal("a sold listing carries no hold")
	}
}

func TestSuspendingEndsTheHold(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 1)
	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if _, err := svc.Moderate(context.Background(), "listing-1", "suspend", "fraud"); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	row, _ := repo.GetReservation(context.Background(), res.ID)
	if row.Status != model.ReservationEnded || row.Reason != model.ReasonListingGone {
		t.Fatalf("row = %+v, want ended/listing_gone", row)
	}
}

// TestSweepPassOrder: the orphan pass looks at the listings table, so it has to
// run after the expiry that flips a row into `expired` — one tick, not two. The
// hold here is longer than the listing has left, so by the deadline the ad is
// gone and the hold is not the reason it ended.
func TestSweepPassOrder(t *testing.T) {
	repo, pub, svc := reservationFixture(t)
	res := newReservation(t, repo, pub, svc, "buyer-1", 3)
	if _, err := svc.AcceptReservation(context.Background(), "seller-1", "listing-1", res.ID); err != nil {
		t.Fatalf("accept: %v", err)
	}
	// The listing's own duration is nearly over: two hours left, three days of
	// hold.
	soon := time.Now().Add(2 * time.Hour)
	repo.listing.ExpiresAt, repo.listing.VisibleUntil = &soon, &soon

	if _, _, err := svc.SweepDue(context.Background(), time.Now().Add(3*time.Hour)); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	row, _ := repo.GetReservation(context.Background(), res.ID)
	if row.Status != model.ReservationEnded || row.Reason != model.ReasonListingGone {
		t.Fatalf("row = %+v, want the hold ended in the same tick as the expiry", row)
	}
}

// ── small helpers ──────────────────────────────────────────────────────────

func isInvalidInput(err error) bool {
	var appErr *sharederrors.AppError
	return errors.As(err, &appErr) && appErr.Code == sharederrors.ErrCodeInvalidInput
}

func isConflict(err error) bool {
	var appErr *sharederrors.AppError
	return errors.As(err, &appErr) && appErr.Code == sharederrors.ErrCodeConflict
}
