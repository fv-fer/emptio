package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/media-service/internal/model"
	"github.com/fv-fer/emptio/services/media-service/internal/repository"
)

func newTestRepo(t *testing.T) *repository.PostgresRepository {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	repo, err := repository.NewPostgresRepository(ctx, dsn)
	if err != nil {
		t.Fatalf("new postgres repository: %v", err)
	}
	t.Cleanup(repo.Close)
	return repo
}

func newMedia(suffix int64) *model.Media {
	return &model.Media{
		ID:        fmt.Sprintf("med-%d", suffix),
		ListingID: fmt.Sprintf("lst-%d", suffix),
		OrigKey:   fmt.Sprintf("orig/med-%d", suffix),
		Status:    model.StatusProcessing,
		CreatedAt: time.Now().UTC(),
	}
}

func TestCreateAndGetRoundTrip(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	m := newMedia(time.Now().UnixNano())

	if err := repo.Create(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := repo.GetByID(ctx, m.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got == nil {
		t.Fatal("expected media, got nil")
	}
	if got.ID != m.ID || got.ListingID != m.ListingID || got.OrigKey != m.OrigKey {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	if got.Status != model.StatusProcessing {
		t.Fatalf("status = %q, want processing", got.Status)
	}
	if got.CreatedAt.IsZero() {
		t.Fatal("created_at zero")
	}
}

func TestGetByIDNotFoundReturnsNil(t *testing.T) {
	repo := newTestRepo(t)
	got, err := repo.GetByID(context.Background(), "no-such-id")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil, got %+v", got)
	}
}

func TestCreateWithoutListingIDRoundTrip(t *testing.T) {
	// Pre-creation uploads have no listing yet: an empty listing_id must
	// persist as NULL and come back as "" (pgx cannot scan NULL into string).
	repo := newTestRepo(t)
	ctx := context.Background()
	m := newMedia(time.Now().UnixNano())
	m.ListingID = ""

	if err := repo.Create(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := repo.GetByID(ctx, m.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got == nil {
		t.Fatal("expected media, got nil")
	}
	if got.ListingID != "" {
		t.Fatalf("listing_id = %q, want empty (NULL round-trip)", got.ListingID)
	}
}

func TestSetStatus(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	m := newMedia(time.Now().UnixNano())
	if err := repo.Create(ctx, m); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := repo.SetStatus(ctx, m.ID, model.StatusProcessed); err != nil {
		t.Fatalf("set status: %v", err)
	}
	got, err := repo.GetByID(ctx, m.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != model.StatusProcessed {
		t.Fatalf("status = %q, want processed", got.Status)
	}
}

func TestSetStatusUnknownIDReturnsNotFound(t *testing.T) {
	repo := newTestRepo(t)
	err := repo.SetStatus(context.Background(), "no-such-id", model.StatusFailed)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}
