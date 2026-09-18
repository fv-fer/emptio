package repository_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/search-service/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newTestRepo(t *testing.T) *repository.PostgresRepository {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	// Clean profile rows from previous runs before the repo creates its pool.
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("cleanup pool: %v", err)
	}
	_, _ = pool.Exec(ctx, `DELETE FROM user_category_views WHERE user_id LIKE 'test-%'`)
	_, _ = pool.Exec(ctx, `DELETE FROM user_location_views WHERE user_id LIKE 'test-%'`)
	_, _ = pool.Exec(ctx, `DELETE FROM user_attr_views WHERE user_id LIKE 'test-%'`)
	// Saved searches carry state a rerun must not inherit: alerts_today is a
	// counter and the watermark decides whether a sweep would look at the row at
	// all, so a leftover row turns a passing test red on its second run.
	cleanSaved := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM search_alert_sent WHERE saved_search_id IN
			(SELECT id FROM saved_searches WHERE user_id LIKE 'test-%')`)
		_, _ = pool.Exec(ctx, `DELETE FROM saved_searches WHERE user_id LIKE 'test-%'`)
	}
	cleanSaved()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM user_category_views WHERE user_id LIKE 'test-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM user_location_views WHERE user_id LIKE 'test-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM user_attr_views WHERE user_id LIKE 'test-%'`)
		cleanSaved()
		pool.Close()
	})

	repo, err := repository.NewPostgresRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("new repo: %v", err)
	}
	t.Cleanup(repo.Close)
	return repo
}

func TestIncrementAndTopCategories(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	userID := fmt.Sprintf("test-%d", time.Now().UnixNano())

	// 2 electronics + 3 vehicles → vehicles first.
	for i := 0; i < 2; i++ {
		if err := repo.IncrementCategoryView(ctx, userID, "electronics"); err != nil {
			t.Fatalf("increment electronics: %v", err)
		}
	}
	for i := 0; i < 3; i++ {
		if err := repo.IncrementCategoryView(ctx, userID, "vehicles"); err != nil {
			t.Fatalf("increment vehicles: %v", err)
		}
	}
	top, err := repo.TopCategories(ctx, userID, 3)
	if err != nil {
		t.Fatalf("top categories: %v", err)
	}
	if len(top) != 2 || top[0] != "vehicles" || top[1] != "electronics" {
		t.Fatalf("top = %v, want [vehicles electronics]", top)
	}
}

func TestIncrementAndTopLocations(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	userID := fmt.Sprintf("test-%d", time.Now().UnixNano())

	if err := repo.IncrementLocationView(ctx, userID, "zagreb"); err != nil {
		t.Fatalf("increment zagreb: %v", err)
	}
	if err := repo.IncrementLocationView(ctx, userID, "zagreb"); err != nil {
		t.Fatalf("increment zagreb again: %v", err)
	}
	if err := repo.IncrementLocationView(ctx, userID, "osijek"); err != nil {
		t.Fatalf("increment osijek: %v", err)
	}
	top, err := repo.TopLocations(ctx, userID, 2)
	if err != nil {
		t.Fatalf("top locations: %v", err)
	}
	if len(top) != 2 || top[0] != "zagreb" {
		t.Fatalf("top = %v, want [zagreb osijek]", top)
	}
}

func TestTopEmptyForUnknownUser(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	top, err := repo.TopCategories(ctx, fmt.Sprintf("test-%d", time.Now().UnixNano()), 3)
	if err != nil {
		t.Fatalf("top: %v", err)
	}
	if len(top) != 0 {
		t.Fatalf("top = %v, want empty", top)
	}
}

func TestIncrementAndTopAttrs(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	userID := fmt.Sprintf("test-%d", time.Now().UnixNano())

	// 2 BMW views + 1 Renault → make=BMW must rank first.
	for i := 0; i < 2; i++ {
		if err := repo.IncrementAttrView(ctx, userID, "vehicles", "make", "BMW"); err != nil {
			t.Fatalf("increment BMW: %v", err)
		}
	}
	if err := repo.IncrementAttrView(ctx, userID, "vehicles", "make", "Renault"); err != nil {
		t.Fatalf("increment Renault: %v", err)
	}
	// Other-category attrs are isolated from the vehicles query.
	if err := repo.IncrementAttrView(ctx, userID, "electronics", "make", "Apple"); err != nil {
		t.Fatalf("increment Apple: %v", err)
	}

	top, err := repo.TopAttrs(ctx, userID, "vehicles", 3)
	if err != nil {
		t.Fatalf("top attrs: %v", err)
	}
	if len(top) != 2 || top[0].Key != "make" || top[0].Value != "BMW" || top[0].Count != 2 {
		t.Fatalf("top = %+v, want make=BMW count=2 first", top)
	}
	if top[1].Value != "Renault" {
		t.Fatalf("top[1] = %+v, want Renault", top[1])
	}

	topElec, err := repo.TopAttrs(ctx, userID, "electronics", 3)
	if err != nil {
		t.Fatalf("top electronics attrs: %v", err)
	}
	if len(topElec) != 1 || topElec[0].Value != "Apple" {
		t.Fatalf("top electronics = %+v, want Apple", topElec)
	}
}
