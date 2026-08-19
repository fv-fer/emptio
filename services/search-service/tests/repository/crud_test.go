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
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM user_category_views WHERE user_id LIKE 'test-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM user_location_views WHERE user_id LIKE 'test-%'`)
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
