package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/fv-fer/emptio/services/trust-service/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	return dsn
}

func newTestRepo(t *testing.T) *repository.PostgresRepository {
	t.Helper()
	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, testDSN(t))
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	t.Cleanup(repo.Close)
	cleanPool(t)
	return repo
}

// cleanPool removes rows created by previous tests in this package. Test ids
// carry a "test-" prefix so they never collide with real data.
func cleanPool(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatalf("clean pool: %v", err)
	}
	defer pool.Close()
	_, _ = pool.Exec(ctx, `DELETE FROM scores WHERE listing_id LIKE 'test-lst-%'`)
	_, _ = pool.Exec(ctx, `DELETE FROM seen_listings WHERE id LIKE 'test-lst-%'`)
	_, _ = pool.Exec(ctx, `DELETE FROM category_stats WHERE category_id LIKE 'test-cat-%'`)
}

func listing(id, cat string, price int64, seller string, createdAt time.Time) model.Listing {
	return model.Listing{
		ID: id, SellerID: seller, Title: "t", PriceCents: price,
		CategoryID: cat, Status: "active", CreatedAt: createdAt,
	}
}

func TestRecordListingComputesMedian(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	cat := fmt.Sprintf("test-cat-%d", suffix)
	now := time.Now().UTC()

	for _, price := range []int64{10000, 20000, 30000} {
		id := fmt.Sprintf("test-lst-%d-%d", suffix, price)
		if err := repo.RecordListing(ctx, listing(id, cat, price, "seller-1", now)); err != nil {
			t.Fatalf("RecordListing: %v", err)
		}
	}

	median, count, err := repo.CategoryMedian(ctx, cat)
	if err != nil {
		t.Fatalf("CategoryMedian: %v", err)
	}
	if median != 20000 {
		t.Fatalf("median = %d, want 20000", median)
	}
	if count != 3 {
		t.Fatalf("count = %d, want 3", count)
	}
}

func TestRecordListingIdempotent(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	cat := fmt.Sprintf("test-cat-%d", suffix)
	now := time.Now().UTC()
	id := fmt.Sprintf("test-lst-%d", suffix)

	if err := repo.RecordListing(ctx, listing(id, cat, 10000, "seller-1", now)); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := repo.RecordListing(ctx, listing(id, cat, 10000, "seller-1", now)); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if err := repo.RecordListing(ctx, listing(fmt.Sprintf("test-lst-%d-b", suffix), cat, 30000, "seller-1", now)); err != nil {
		t.Fatalf("second: %v", err)
	}

	median, count, err := repo.CategoryMedian(ctx, cat)
	if err != nil {
		t.Fatalf("CategoryMedian: %v", err)
	}
	// Redelivery must not double-count: still 2 rows → median (10000+30000)/2.
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
	if median != 20000 {
		t.Fatalf("median = %d, want 20000", median)
	}
}

func TestSellerHourlyCount(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	cat := fmt.Sprintf("test-cat-%d", suffix)
	now := time.Now().UTC()

	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("test-lst-%d-%d", suffix, i)
		if err := repo.RecordListing(ctx, listing(id, cat, 10000, "seller-fast", now)); err != nil {
			t.Fatalf("RecordListing: %v", err)
		}
	}
	// A 2-hour-old listing must not count towards the hourly velocity.
	old := fmt.Sprintf("test-lst-%d-old", suffix)
	if err := repo.RecordListing(ctx, listing(old, cat, 10000, "seller-fast", now.Add(-2*time.Hour))); err != nil {
		t.Fatalf("RecordListing old: %v", err)
	}

	n, err := repo.SellerHourlyCount(ctx, "seller-fast")
	if err != nil {
		t.Fatalf("SellerHourlyCount: %v", err)
	}
	if n != 6 {
		t.Fatalf("hourly count = %d, want 6", n)
	}

	n, err = repo.SellerHourlyCount(ctx, "seller-quiet")
	if err != nil {
		t.Fatalf("SellerHourlyCount quiet: %v", err)
	}
	if n != 0 {
		t.Fatalf("hourly count = %d, want 0", n)
	}
}

func TestUpsertGetScoreRoundTrip(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	id := fmt.Sprintf("test-lst-%d", time.Now().UnixNano())

	want := model.Score{
		ListingID:         id,
		Score:             70,
		Reasons:           []string{"forbidden keyword 'bitcoin'", "listing has no images"},
		SuggestedCategory: "electronics",
		Confidence:        0.9,
		CreatedAt:         time.Now().UTC(),
	}
	if err := repo.UpsertScore(ctx, want); err != nil {
		t.Fatalf("UpsertScore: %v", err)
	}
	// Upsert again: update path must not error.
	if err := repo.UpsertScore(ctx, want); err != nil {
		t.Fatalf("UpsertScore second: %v", err)
	}

	got, err := repo.GetScore(ctx, id)
	if err != nil {
		t.Fatalf("GetScore: %v", err)
	}
	if got.Score != 70 || got.SuggestedCategory != "electronics" || got.Confidence != 0.9 {
		t.Fatalf("got %+v", got)
	}
	if len(got.Reasons) != 2 || got.Reasons[0] != "forbidden keyword 'bitcoin'" {
		t.Fatalf("reasons = %v", got.Reasons)
	}
}

func TestGetScoreNotFound(t *testing.T) {
	repo := newTestRepo(t)
	_, err := repo.GetScore(context.Background(), "test-lst-missing")
	if !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestCategoryMedianUnknownCategory(t *testing.T) {
	repo := newTestRepo(t)
	median, count, err := repo.CategoryMedian(context.Background(), "test-cat-unknown")
	if err != nil {
		t.Fatalf("CategoryMedian: %v", err)
	}
	if median != 0 || count != 0 {
		t.Fatalf("median=%d count=%d, want 0 0", median, count)
	}
}
