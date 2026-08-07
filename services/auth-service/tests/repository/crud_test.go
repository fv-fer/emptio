package repository_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/fv-fer/emptio/services/auth-service/internal/repository"
)

func newTestRepo(t *testing.T) *repository.PostgresRepository {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	repo, err := repository.NewPostgresRepository(context.Background(), dsn)
	if err != nil {
		t.Fatalf("new postgres repository: %v", err)
	}
	t.Cleanup(repo.Close)
	return repo
}

func TestCreateUserAndGetByEmailRoundTrip(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	now := time.Now()
	suffix := now.UnixNano()
	u := model.User{
		ID:           fmt.Sprintf("usr-%d", suffix),
		Email:        fmt.Sprintf("alice-%d@example.com", suffix),
		PasswordHash: "$2a$10$abcdefghijklmnopqrstuv",
		Name:         "Alice",
		CreatedAt:    now.UTC().Truncate(time.Second),
	}
	if err := repo.CreateUser(ctx, &u); err != nil {
		t.Fatalf("create user: %v", err)
	}

	got, err := repo.GetUserByEmail(ctx, u.Email)
	if err != nil {
		t.Fatalf("get user by email: %v", err)
	}
	if got == nil {
		t.Fatal("get user by email returned nil")
	}
	if got.ID != u.ID || got.Email != u.Email || got.Name != u.Name || got.PasswordHash != u.PasswordHash {
		t.Fatalf("round trip mismatch: got %+v want %+v", got, u)
	}
	if !got.CreatedAt.Equal(u.CreatedAt) {
		t.Fatalf("created_at = %v, want %v", got.CreatedAt, u.CreatedAt)
	}

	byID, err := repo.GetUserByID(ctx, u.ID)
	if err != nil {
		t.Fatalf("get user by id: %v", err)
	}
	if byID == nil || byID.Email != u.Email {
		t.Fatalf("get user by id mismatch: %+v", byID)
	}
}

func TestCreateUserDuplicateEmail(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	now := time.Now()
	suffix := now.UnixNano()
	email := fmt.Sprintf("dup-%d@example.com", suffix)
	u1 := model.User{ID: fmt.Sprintf("usr-%d", suffix), Email: email, PasswordHash: "h", Name: "A", CreatedAt: now.UTC()}
	u2 := model.User{ID: fmt.Sprintf("usr-%d", suffix+1), Email: email, PasswordHash: "h", Name: "B", CreatedAt: now.UTC()}

	if err := repo.CreateUser(ctx, &u1); err != nil {
		t.Fatalf("create first user: %v", err)
	}
	if err := repo.CreateUser(ctx, &u2); !errors.Is(err, sharederrors.ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate email, got %v", err)
	}
}

func TestGetUserByEmailNotFound(t *testing.T) {
	repo := newTestRepo(t)
	got, err := repo.GetUserByEmail(context.Background(), fmt.Sprintf("nobody-%d@example.com", time.Now().UnixNano()))
	if err != nil {
		t.Fatalf("get user by email: %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil user, got %+v", got)
	}
}
