package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// ── selling: naming the buyer, and the buyer's confirmation ─────────────────

func activeListing() *mockRepo {
	deadline := time.Now().Add(20 * 24 * time.Hour)
	return &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "seller-1", Status: model.StatusActive,
		ExpiresAt: &deadline, VisibleUntil: &deadline, DurationDays: 30,
	}}
}

func TestSaleNamesTheBuyer(t *testing.T) {
	repo := activeListing()
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	l, err := svc.Sale(context.Background(), "seller-1", "lst-1", "buyer-9")
	if err != nil {
		t.Fatalf("sale: %v", err)
	}
	if l.Status != model.StatusSold || l.SoldAt == nil {
		t.Fatalf("listing = %+v, want sold", l)
	}
	if l.SoldToUserID == nil || *l.SoldToUserID != "buyer-9" {
		t.Fatalf("buyer = %v, want buyer-9", l.SoldToUserID)
	}
	if repo.gotBuyer != "buyer-9" {
		t.Fatalf("buyer passed to the repository = %q", repo.gotBuyer)
	}
	if l.SaleConfirmedAt != nil {
		t.Fatal("naming a buyer is not a confirmation")
	}
}

// TestSaleToSomebodyElse is the option the user asked for explicitly: the sale
// happened (over the phone, in person), just not with anybody who messaged.
func TestSaleToSomebodyElse(t *testing.T) {
	repo := activeListing()
	svc := newSvc(repo, &mockPub{})
	l, err := svc.Sale(context.Background(), "seller-1", "lst-1", "")
	if err != nil {
		t.Fatalf("sale: %v", err)
	}
	if l.Status != model.StatusSold || l.SoldToUserID != nil {
		t.Fatalf("listing = %+v, want sold with no buyer named", l)
	}
}

func TestSaleRefusals(t *testing.T) {
	deadline := time.Now().Add(time.Hour)
	cases := []struct {
		name   string
		seller string
		buyer  string
		status string
		want   sharederrors.Code
	}{
		{name: "another seller's listing is not found", seller: "other", status: model.StatusActive, want: sharederrors.ErrCodeNotFound},
		{name: "an expired listing cannot be sold", seller: "seller-1", status: model.StatusExpired, want: sharederrors.ErrCodeConflict},
		{name: "a sold listing cannot be sold again", seller: "seller-1", status: model.StatusSold, want: sharederrors.ErrCodeConflict},
		{name: "a suspended listing is under review", seller: "seller-1", status: model.StatusSuspended, want: sharederrors.ErrCodeConflict},
		{name: "the seller cannot be the buyer", seller: "seller-1", buyer: "seller-1", status: model.StatusActive, want: sharederrors.ErrCodeInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{listing: &model.Listing{
				ID: "lst-1", SellerID: "seller-1", Status: tc.status, ExpiresAt: &deadline,
			}}
			svc := newSvc(repo, &mockPub{})
			_, err := svc.Sale(context.Background(), tc.seller, "lst-1", tc.buyer)
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != tc.want {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
			if len(repo.transitions) != 0 {
				t.Fatalf("a refused sale reached the database: %v", repo.transitions)
			}
		})
	}
}

// TestConfirmSaleOnlyByTheNamedBuyer: the confirmation is what earns the seller
// a verified sale, so it must be impossible for anybody else to give it —
// including the seller themselves.
func TestConfirmSaleOnlyByTheNamedBuyer(t *testing.T) {
	repo := activeListing()
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	if _, err := svc.Sale(context.Background(), "seller-1", "lst-1", "buyer-9"); err != nil {
		t.Fatalf("sale: %v", err)
	}

	for _, who := range []string{"seller-1", "buyer-99"} {
		_, err := svc.ConfirmSale(context.Background(), who, "lst-1")
		var appErr *sharederrors.AppError
		if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeForbidden {
			t.Fatalf("%s confirming: got %v, want forbidden", who, err)
		}
	}
	if len(pub.saleEvents) != 0 {
		t.Fatal("a refused confirmation published an event")
	}

	l, err := svc.ConfirmSale(context.Background(), "buyer-9", "lst-1")
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if l.SaleConfirmedAt == nil {
		t.Fatal("confirmation not recorded")
	}
	if len(pub.saleEvents) != 1 {
		t.Fatalf("expected exactly one sales.confirmed event, got %d", len(pub.saleEvents))
	}
	evt := pub.saleEvents[0]
	if evt.ListingID != "lst-1" || evt.SellerID != "seller-1" || evt.BuyerID != "buyer-9" || evt.ConfirmedAt.IsZero() {
		t.Fatalf("unexpected event: %+v", evt)
	}

	// A double click must not become a second event: the pair (seller, buyer)
	// is one verified sale.
	if _, err := svc.ConfirmSale(context.Background(), "buyer-9", "lst-1"); err != nil {
		t.Fatalf("repeat confirm: %v", err)
	}
	if len(pub.saleEvents) != 1 {
		t.Fatalf("a repeated confirmation published again: %d events", len(pub.saleEvents))
	}
}

func TestConfirmSaleNeedsASoldListing(t *testing.T) {
	deadline := time.Now().Add(time.Hour)
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "seller-1", Status: model.StatusActive, ExpiresAt: &deadline}}
	svc := newSvc(repo, &mockPub{})
	_, err := svc.ConfirmSale(context.Background(), "buyer-9", "lst-1")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
		t.Fatalf("got %v, want a conflict", err)
	}
}

func TestMySalesFiltersBySince(t *testing.T) {
	old := time.Now().Add(-48 * time.Hour)
	recent := time.Now().Add(-time.Hour)
	repo := &mockRepo{sales: []model.ConfirmedSale{
		{ListingID: "a", Title: "Old", BuyerID: "b1", ConfirmedAt: old},
		{ListingID: "b", Title: "New", BuyerID: "b2", ConfirmedAt: recent},
	}}
	svc := newSvc(repo, &mockPub{})
	all, err := svc.MySales(context.Background(), "seller-1", time.Time{})
	if err != nil {
		t.Fatalf("my sales: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("got %d sales, want 2", len(all))
	}
	since, err := svc.MySales(context.Background(), "seller-1", time.Now().Add(-2*time.Hour))
	if err != nil {
		t.Fatalf("my sales (since): %v", err)
	}
	if len(since) != 1 || since[0].ListingID != "b" {
		t.Fatalf("since filter returned %+v, want only the new one", since)
	}
}

// ── the take-down quota ─────────────────────────────────────────────────────

func TestRemovalQuotaReportsAndRefuses(t *testing.T) {
	repo := activeListing()
	svc := newSvc(repo, &mockPub{})

	q, err := svc.RemovalQuota(context.Background(), "seller-1")
	if err != nil {
		t.Fatalf("quota: %v", err)
	}
	if q.Limit != 5 || q.Used != 0 || q.Remaining != 5 || q.WindowDays != 30 {
		t.Fatalf("quota = %+v, want 0 of 5 used in a 30-day window", q)
	}

	// Five removals in the window: the sixth is refused with a sentence that
	// names the alternative, because that is the point of the rule.
	used := 5
	repo.removalCount = &used
	_, err = svc.SetStatus(context.Background(), "seller-1", "lst-1", model.StatusRemoved, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
		t.Fatalf("got %v, want a conflict", err)
	}
	if appErr.Message == "" || !contains(appErr.Message, "prodano") {
		t.Fatalf("the refusal must point at 'prodano', got %q", appErr.Message)
	}
	if len(repo.transitions) != 0 {
		t.Fatalf("a quota-refused removal reached the database: %v", repo.transitions)
	}

	// Four used: allowed, and the ledger records it.
	used = 4
	repo2 := activeListing()
	repo2.removalCount = &used
	svc2 := newSvc(repo2, &mockPub{})
	if _, err := svc2.SetStatus(context.Background(), "seller-1", "lst-1", model.StatusRemoved, nil); err != nil {
		t.Fatalf("removal under the quota: %v", err)
	}
	if len(repo2.removals) != 1 || repo2.removals[0] != "lst-1" {
		t.Fatalf("the removal was not recorded: %v", repo2.removals)
	}
}

// TestSweepRetiresStaleSold closes the "there is no logic to remove the sold
// listing" gap: the pass exists, and the rows it retires are republished so the
// search index drops them too.
func TestSweepRetiresStaleSold(t *testing.T) {
	repo := &mockRepo{
		retireIDs: []string{"old-sale"},
		listings:  []model.Listing{{ID: "old-sale", Status: model.StatusRemoved}},
	}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	if _, _, err := svc.SweepDue(context.Background(), time.Now()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	retired := false
	for _, s := range repo.sweeps {
		if s == "retire" {
			retired = true
		}
	}
	if !retired {
		t.Fatalf("the retention pass did not run: %v", repo.sweeps)
	}
	if len(pub.statusEvents) != 1 || pub.statusEvents[0].ID != "old-sale" {
		t.Fatalf("retired listings must be republished so the document goes away: %+v", pub.statusEvents)
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
