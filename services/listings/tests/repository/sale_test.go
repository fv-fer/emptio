package repository_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The SQL half of selling: who the seller named, who confirmed, and the
// take-down quota.
//
// The other half of the sale rule — one verified sale per (seller, buyer) pair,
// so five sales to two people is two verified sales and not five — is enforced
// and tested where it is STORED: auth-service projects every confirmation into
// its verified_sales table, whose PRIMARY KEY (seller_id, buyer_id) is the rule
// (services/auth-service/tests/repository/verified_sales_test.go). Computing
// the same DISTINCT count here as well was the rule implemented twice, with no
// production caller on this side.

func TestSetSoldRecordsTheNamedBuyer(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	named := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, named.ID, "buyer-9"); err != nil || !applied {
		t.Fatalf("sell: %v (applied %v)", err, applied)
	}
	if got := psqlString(t, pool, `SELECT sold_to_user_id FROM listings WHERE id = $1`, named.ID); got != "buyer-9" {
		t.Fatalf("sold_to_user_id = %q, want buyer-9", got)
	}

	// "Sold to somebody else" is NULL, not an empty string: one unambiguous
	// reading of "nobody was named".
	unnamed := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, unnamed.ID, ""); err != nil || !applied {
		t.Fatalf("sell unnamed: %v", err)
	}
	var buyer *string
	if err := pool.QueryRow(ctx, `SELECT sold_to_user_id FROM listings WHERE id = $1`, unnamed.ID).Scan(&buyer); err != nil {
		t.Fatalf("read: %v", err)
	}
	if buyer != nil {
		t.Fatalf("sold_to_user_id = %q, want NULL", *buyer)
	}
}

// TestConfirmSaleIsGuardedAndIdempotent: the confirmation is a single guarded
// statement, so a wrong buyer cannot confirm, and the named buyer cannot confirm
// twice — the second call reports "not applied" instead of moving the timestamp.
func TestConfirmSaleIsGuardedAndIdempotent(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	l := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, l.ID, "buyer-9"); err != nil || !applied {
		t.Fatalf("sell: %v", err)
	}

	for _, who := range []string{"buyer-99", "seller-1", ""} {
		applied, err := repo.ConfirmSale(ctx, l.ID, who)
		if err != nil {
			t.Fatalf("confirm as %q: %v", who, err)
		}
		if applied {
			t.Fatalf("%q confirmed somebody else's sale", who)
		}
	}
	applied, err := repo.ConfirmSale(ctx, l.ID, "buyer-9")
	if err != nil || !applied {
		t.Fatalf("confirm: %v (applied %v)", err, applied)
	}
	first := psqlTime(t, pool, `SELECT sale_confirmed_at FROM listings WHERE id = $1`, l.ID)

	applied, err = repo.ConfirmSale(ctx, l.ID, "buyer-9")
	if err != nil {
		t.Fatalf("repeat confirm: %v", err)
	}
	if applied {
		t.Fatal("a repeated confirmation reported that it applied again")
	}
	if second := psqlTime(t, pool, `SELECT sale_confirmed_at FROM listings WHERE id = $1`, l.ID); !second.Equal(first) {
		t.Fatalf("the confirmation timestamp moved: %v → %v", first, second)
	}
}

func TestConfirmedSalesSince(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	l := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, l.ID, "buyer-a"); err != nil || !applied {
		t.Fatalf("sell: %v", err)
	}
	if applied, err := repo.ConfirmSale(ctx, l.ID, "buyer-a"); err != nil || !applied {
		t.Fatalf("confirm: %v", err)
	}
	sales, err := repo.ConfirmedSalesSince(ctx, "seller-1", time.Time{})
	if err != nil {
		t.Fatalf("sales: %v", err)
	}
	if len(sales) != 1 || sales[0].ListingID != l.ID || sales[0].BuyerID != "buyer-a" {
		t.Fatalf("sales = %+v", sales)
	}
	if sales[0].Title == "" {
		t.Fatal("the sales list must carry the ad's title")
	}
	// The poll's `since` is what makes the confetti fire once.
	newer, err := repo.ConfirmedSalesSince(ctx, "seller-1", time.Now().Add(time.Minute))
	if err != nil {
		t.Fatalf("sales since: %v", err)
	}
	if len(newer) != 0 {
		t.Fatalf("a future `since` returned %d sales", len(newer))
	}
}

// TestRemovalQuotaLedger: the count is per seller and per window, which is what
// the 5-a-month rule is built on.
func TestRemovalQuotaLedger(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	before, err := repo.CountRemovalsSince(ctx, "seller-quota", time.Now().Add(-30*24*time.Hour))
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := repo.RecordRemoval(ctx, "seller-quota", fmt.Sprintf("test-lst-quota-%d", i)); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}
	after, err := repo.CountRemovalsSince(ctx, "seller-quota", time.Now().Add(-30*24*time.Hour))
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if after != before+3 {
		t.Fatalf("count = %d, want %d", after, before+3)
	}
	// Somebody else's removals are not the seller's problem.
	other, err := repo.CountRemovalsSince(ctx, "seller-other", time.Now().Add(-30*24*time.Hour))
	if err != nil {
		t.Fatalf("count other: %v", err)
	}
	if other != 0 {
		t.Fatalf("another seller's removals leaked into the count: %d", other)
	}
	// And the window is a window: an old removal does not count.
	aged, err := repo.CountRemovalsSince(ctx, "seller-quota", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("count aged: %v", err)
	}
	if aged != 0 {
		t.Fatalf("removals outside the window counted: %d", aged)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM listing_removals WHERE seller_id = 'seller-quota'`); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
}

// TestRemoveStaleSold retires exactly the sold listings whose retention window
// has passed — not fresh sales, and nothing that is not sold.
func TestRemoveStaleSold(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	old := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, old.ID, "buyer-a"); err != nil || !applied {
		t.Fatalf("sell old: %v", err)
	}
	fresh := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, fresh.ID, "buyer-b"); err != nil || !applied {
		t.Fatalf("sell fresh: %v", err)
	}
	live := createWithDuration(t, repo, 30)

	// The aged sale happened 40 days ago.
	if _, err := pool.Exec(ctx,
		`UPDATE listings SET sold_at = NOW() - INTERVAL '40 days',
		   visible_until = NOW() - INTERVAL '39 days' WHERE id = $1`, old.ID); err != nil {
		t.Fatalf("age: %v", err)
	}

	retired, err := repo.RemoveStaleSold(ctx, nil, 30*24*time.Hour, 500)
	if err != nil {
		t.Fatalf("retire: %v", err)
	}
	if !containsID(retired, old.ID) {
		t.Fatalf("the aged sale was not retired: %v", retired)
	}
	if containsID(retired, fresh.ID) || containsID(retired, live.ID) {
		t.Fatalf("retired something it should not have: %v", retired)
	}
	if status := psqlString(t, pool, `SELECT status FROM listings WHERE id = $1`, old.ID); status != model.StatusRemoved {
		t.Fatalf("aged sale status = %q, want removed", status)
	}
	if status := psqlString(t, pool, `SELECT status FROM listings WHERE id = $1`, fresh.ID); status != model.StatusSold {
		t.Fatalf("fresh sale status = %q, want sold (its window has not passed)", status)
	}
	// The cleanup is not the seller's doing, so it must not spend their quota.
	used, err := repo.CountRemovalsSince(ctx, "seller-1", time.Now().Add(-30*24*time.Hour))
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if used != 0 {
		t.Fatalf("the automatic cleanup wrote %d rows into the take-down quota", used)
	}
}

// TestTheSaleIsVisibleThroughGetByID: the service's confirm-sale guard reads the
// listing back with GetByID and compares the stored SoldToUserID against the
// caller (anything else is a 403), and the event is built from that same row. So
// both sale columns have to survive this read — the whole authorization of "who
// may confirm" is this one query.
func TestTheSaleIsVisibleThroughGetByID(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	l := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, l.ID, "buyer-a"); err != nil || !applied {
		t.Fatalf("sell: %v", err)
	}
	got, err := repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got == nil || got.Status != model.StatusSold {
		t.Fatalf("listing = %+v, want status sold", got)
	}
	if got.SoldToUserID == nil || *got.SoldToUserID != "buyer-a" {
		t.Fatalf("GetByID lost the named buyer: %+v", got.SoldToUserID)
	}
	if got.SaleConfirmedAt != nil {
		t.Fatalf("nobody confirmed yet, but SaleConfirmedAt = %v", got.SaleConfirmedAt)
	}
	if applied, err := repo.ConfirmSale(ctx, l.ID, "buyer-a"); err != nil || !applied {
		t.Fatalf("confirm: %v", err)
	}
	got, err = repo.GetByID(ctx, l.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got == nil || got.SaleConfirmedAt == nil {
		t.Fatal("the confirmation is not visible through GetByID")
	}
}

func containsID(ids []string, id string) bool {
	for _, got := range ids {
		if got == id {
			return true
		}
	}
	return false
}

// psqlString and psqlTime read one column of one row for the assertions above:
// some claims are about stored state, not about what the API chose to say.
func psqlString(t *testing.T, pool *pgxpool.Pool, query string, args ...any) string {
	t.Helper()
	var out string
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&out); err != nil {
		t.Fatalf("read %q: %v", query, err)
	}
	return out
}

func psqlTime(t *testing.T, pool *pgxpool.Pool, query string, args ...any) time.Time {
	t.Helper()
	var out time.Time
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&out); err != nil {
		t.Fatalf("read %q: %v", query, err)
	}
	return out
}

// TestSoldListingCannotBeRemovedByHand is the database half of the rule the UI
// shows: a sold listing has no take-down button, and the statement refuses it
// too — the record of a sale somebody confirmed must not be erasable.
func TestSoldListingCannotBeRemovedByHand(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	l := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, l.ID, "buyer-a"); err != nil || !applied {
		t.Fatalf("sell: %v", err)
	}
	applied, err := repo.SetRemoved(ctx, l.ID)
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if applied {
		t.Fatal("a sold listing was removed by hand")
	}
	if status := psqlString(t, pool, `SELECT status FROM listings WHERE id = $1`, l.ID); status != model.StatusSold {
		t.Fatalf("status = %q, want sold", status)
	}

	// ...while the retention pass is exactly what does take it off the board,
	// and the seller's quota is untouched by it.
	if _, err := pool.Exec(ctx,
		`UPDATE listings SET sold_at = NOW() - INTERVAL '40 days' WHERE id = $1`, l.ID); err != nil {
		t.Fatalf("age: %v", err)
	}
	retired, err := repo.RemoveStaleSold(ctx, nil, 30*24*time.Hour, 500)
	if err != nil || !containsID(retired, l.ID) {
		t.Fatalf("the aged sale was not retired: %v (%v)", retired, err)
	}
}

// TestBrowseBySellerIsPublicAndFiltered covers what a seller's public page
// reads: that seller's ADVERTISED listings only — the same visibility rule as
// any other browse, so an expired or hidden ad of theirs stays invisible here
// too.
func TestBrowseBySellerIsPublicAndFiltered(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	mine := createWithDuration(t, repo, 30)
	mine.SellerID = "seller-page-owner"
	other := createWithDuration(t, repo, 30)
	other.SellerID = "seller-page-other"
	for _, l := range []*model.Listing{mine, other} {
		if _, err := testPool(t).Exec(ctx, `UPDATE listings SET seller_id = $2 WHERE id = $1`, l.ID, l.SellerID); err != nil {
			t.Fatalf("reassign seller: %v", err)
		}
	}

	got, err := repo.List(ctx, model.BrowseQuery{SellerID: "seller-page-owner", Now: time.Now(), Limit: 100})
	if err != nil {
		t.Fatalf("list by seller: %v", err)
	}
	if len(got) != 1 || got[0].ID != mine.ID {
		t.Fatalf("seller page returned %d listings, want exactly the owner's one", len(got))
	}

	// Make it invisible and it must leave the page, like it leaves every other
	// public read.
	if applied, err := repo.SetRemoved(ctx, mine.ID); err != nil || !applied {
		t.Fatalf("remove: %v", err)
	}
	after, err := repo.List(ctx, model.BrowseQuery{SellerID: "seller-page-owner", Now: time.Now(), Limit: 100})
	if err != nil {
		t.Fatalf("list by seller: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("a removed listing still shows on the seller page: %+v", after)
	}
}
