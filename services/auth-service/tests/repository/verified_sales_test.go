package repository_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// verifiedSalesPool opens a second connection to read the raw projection rows.
// The repository deliberately exposes only the count (that is all the seller
// card needs), so a test that wants to see that a redelivered confirmation did
// not MOVE confirmed_at has to look at the row itself. Requires the same
// TEST_DATABASE_URL as every other repository test in this package.
func verifiedSalesPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("verified sales pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// cleanVerifiedSales removes the rows this package's tests create, before and
// after: ids carry the test-verified- prefix so they never collide with real
// sellers in a developer's local database. It returns the raw reader, because
// the count alone cannot show that a duplicate confirmation left the stored row
// alone.
func cleanVerifiedSales(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := verifiedSalesPool(t)
	_, _ = pool.Exec(context.Background(), `DELETE FROM verified_sales WHERE seller_id LIKE 'test-verified-%'`)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM verified_sales WHERE seller_id LIKE 'test-verified-%'`)
	})
	return pool
}

// TestRecordVerifiedSaleCountsDistinctBuyers is the user's rule, in the
// database: "if one seller has 5 sales to 2 people the verified sales should be
// 2 and not 5". Five confirmations from two buyers are two rows, and repeating
// a pair — the same buyer confirming again, or the same event redelivered —
// changes nothing.
func TestRecordVerifiedSaleCountsDistinctBuyers(t *testing.T) {
	repo := newTestRepo(t)
	cleanVerifiedSales(t)
	ctx := context.Background()
	seller := fmt.Sprintf("test-verified-seller-%d", time.Now().UnixNano())
	t1 := time.Now().UTC().Truncate(time.Second)
	t2 := t1.Add(time.Hour)

	// Five sales: three to buyerA, two to buyerB.
	for i, sale := range []struct {
		buyer     string
		listing   string
		confirmed time.Time
	}{
		{"test-verified-buyer-a", "lst-1", t1},
		{"test-verified-buyer-a", "lst-2", t2},
		{"test-verified-buyer-a", "lst-3", t2},
		{"test-verified-buyer-b", "lst-4", t1},
		{"test-verified-buyer-b", "lst-5", t2},
	} {
		if err := repo.RecordVerifiedSale(ctx, seller, sale.buyer, sale.listing, sale.confirmed); err != nil {
			t.Fatalf("record sale %d: %v", i, err)
		}
	}

	count, err := repo.VerifiedSaleCount(ctx, seller)
	if err != nil {
		t.Fatalf("verified sale count: %v", err)
	}
	if count != 2 {
		t.Fatalf("verified_sales = %d, want 2 (5 sales to 2 people is 2, not 5)", count)
	}
}

// TestRecordVerifiedSaleIsIdempotent: a re-confirmation from the same buyer is a
// no-op, not an error and not a second row — and it must not move the pair's
// confirmed_at or listing_id, because the row records that these two completed
// a sale, not the last event that mentioned them.
func TestRecordVerifiedSaleIsIdempotent(t *testing.T) {
	repo := newTestRepo(t)
	pool := cleanVerifiedSales(t)
	ctx := context.Background()
	seller := fmt.Sprintf("test-verified-seller-%d", time.Now().UnixNano())
	buyer := "test-verified-buyer-a"
	first := time.Now().UTC().Truncate(time.Second)
	later := first.Add(48 * time.Hour)

	if err := repo.RecordVerifiedSale(ctx, seller, buyer, "lst-1", first); err != nil {
		t.Fatalf("record first sale: %v", err)
	}
	// The same pair again, with a different listing and timestamp — exactly what
	// a redelivered Kafka message or a re-confirmation looks like.
	if err := repo.RecordVerifiedSale(ctx, seller, buyer, "lst-2", later); err != nil {
		t.Fatalf("re-record sale must be a silent no-op, got %v", err)
	}

	count, err := repo.VerifiedSaleCount(ctx, seller)
	if err != nil {
		t.Fatalf("verified sale count: %v", err)
	}
	if count != 1 {
		t.Fatalf("verified_sales = %d, want 1 after a duplicate confirmation", count)
	}

	var rows int
	var listingID string
	var confirmedAt time.Time
	if err := pool.QueryRow(ctx,
		`SELECT count(*), min(listing_id), min(confirmed_at) FROM verified_sales WHERE seller_id = $1`, seller,
	).Scan(&rows, &listingID, &confirmedAt); err != nil {
		t.Fatalf("read raw row: %v", err)
	}
	if rows != 1 {
		t.Fatalf("rows = %d, want 1", rows)
	}
	if listingID != "lst-1" {
		t.Errorf("listing_id = %q, want the FIRST confirmation's lst-1", listingID)
	}
	if !confirmedAt.Equal(first) {
		t.Errorf("confirmed_at = %v, want the first confirmation %v", confirmedAt, first)
	}

	// A different buyer is a different person: the same seller counts again.
	if err := repo.RecordVerifiedSale(ctx, seller, "test-verified-buyer-b", "lst-3", later); err != nil {
		t.Fatalf("record second buyer: %v", err)
	}
	count, err = repo.VerifiedSaleCount(ctx, seller)
	if err != nil {
		t.Fatalf("verified sale count: %v", err)
	}
	if count != 2 {
		t.Fatalf("verified_sales = %d, want 2 after a second buyer", count)
	}
}

// TestVerifiedSaleCountIsPerSeller: the number is the seller's, so one seller's
// confirmations never appear on another's card.
func TestVerifiedSaleCountIsPerSeller(t *testing.T) {
	repo := newTestRepo(t)
	cleanVerifiedSales(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	sellerA := fmt.Sprintf("test-verified-seller-a-%d", suffix)
	sellerB := fmt.Sprintf("test-verified-seller-b-%d", suffix)
	now := time.Now().UTC().Truncate(time.Second)

	// The same buyer confirmed with both sellers: two different sales, one per
	// seller.
	for _, seller := range []string{sellerA, sellerB} {
		if err := repo.RecordVerifiedSale(ctx, seller, "test-verified-buyer-a", "lst-1", now); err != nil {
			t.Fatalf("record sale for %s: %v", seller, err)
		}
	}

	countA, err := repo.VerifiedSaleCount(ctx, sellerA)
	if err != nil {
		t.Fatalf("count seller A: %v", err)
	}
	if countA != 1 {
		t.Fatalf("seller A verified_sales = %d, want 1", countA)
	}
}

// TestVerifiedSaleCountWithoutRowsIsZero: a new seller has no rows and no error
// — 0 is the answer the public card publishes, not a missing key.
func TestVerifiedSaleCountWithoutRowsIsZero(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	count, err := repo.VerifiedSaleCount(ctx, fmt.Sprintf("test-verified-ghost-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatalf("verified sale count: %v", err)
	}
	if count != 0 {
		t.Fatalf("verified_sales = %d, want 0", count)
	}
}
