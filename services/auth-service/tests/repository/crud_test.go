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
		GoogleID:     fmt.Sprintf("google-%d", suffix),
		FacebookID:   fmt.Sprintf("fb-%d", suffix),
		AccountType:  "business",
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
	if got.GoogleID != u.GoogleID || got.FacebookID != u.FacebookID {
		t.Fatalf("provider ids mismatch: got %+v want %+v", got, u)
	}
	if got.AccountType != "business" {
		t.Fatalf("account_type = %q, want business", got.AccountType)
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

	byGoogle, err := repo.GetUserByGoogleID(ctx, u.GoogleID)
	if err != nil {
		t.Fatalf("get user by google id: %v", err)
	}
	if byGoogle == nil || byGoogle.ID != u.ID {
		t.Fatalf("get user by google id mismatch: %+v", byGoogle)
	}

	byFB, err := repo.GetUserByFacebookID(ctx, u.FacebookID)
	if err != nil {
		t.Fatalf("get user by facebook id: %v", err)
	}
	if byFB == nil || byFB.ID != u.ID {
		t.Fatalf("get user by facebook id mismatch: %+v", byFB)
	}
}

func TestProviderLookupsNotFound(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	byGoogle, err := repo.GetUserByGoogleID(ctx, fmt.Sprintf("no-such-google-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatalf("get user by google id: %v", err)
	}
	if byGoogle != nil {
		t.Fatalf("expected nil user, got %+v", byGoogle)
	}

	byFB, err := repo.GetUserByFacebookID(ctx, fmt.Sprintf("no-such-fb-%d", time.Now().UnixNano()))
	if err != nil {
		t.Fatalf("get user by facebook id: %v", err)
	}
	if byFB != nil {
		t.Fatalf("expected nil user, got %+v", byFB)
	}
}

func TestLinkProvider(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	now := time.Now()
	suffix := now.UnixNano()
	googleID := fmt.Sprintf("google-linked-%d", suffix)
	fbID := fmt.Sprintf("fb-linked-%d", suffix)
	u := model.User{
		ID:           fmt.Sprintf("usr-%d", suffix),
		Email:        fmt.Sprintf("link-%d@example.com", suffix),
		PasswordHash: "hash",
		Name:         "Alice",
		CreatedAt:    now.UTC(),
	}
	if err := repo.CreateUser(ctx, &u); err != nil {
		t.Fatalf("create user: %v", err)
	}

	if err := repo.LinkProvider(ctx, u.Email, "google", googleID); err != nil {
		t.Fatalf("link google: %v", err)
	}
	got, err := repo.GetUserByEmail(ctx, u.Email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if got.GoogleID != googleID || got.FacebookID != "" {
		t.Fatalf("after google link: %+v", got)
	}

	if err := repo.LinkProvider(ctx, u.Email, "facebook", fbID); err != nil {
		t.Fatalf("link facebook: %v", err)
	}
	got, err = repo.GetUserByEmail(ctx, u.Email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if got.GoogleID != googleID || got.FacebookID != fbID {
		t.Fatalf("after facebook link: %+v", got)
	}
}

func TestLinkProviderUnknownEmail(t *testing.T) {
	repo := newTestRepo(t)
	err := repo.LinkProvider(context.Background(), "nobody@example.com", "google", "g-1")
	if !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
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

// TestAccountTypeDefaultsToPerson verifies the DB default applies when the
// column is left empty.
func TestAccountTypeDefaultsToPerson(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	u := model.User{
		ID:        fmt.Sprintf("usr-def-%d", suffix),
		Email:     fmt.Sprintf("def-%d@example.com", suffix),
		Name:      "Default",
		CreatedAt: time.Now().UTC().Truncate(time.Second),
	}
	if err := repo.CreateUser(ctx, &u); err != nil {
		t.Fatalf("create user: %v", err)
	}
	got, err := repo.GetUserByID(ctx, u.ID)
	if err != nil || got == nil {
		t.Fatalf("get user: got=%+v err=%v", got, err)
	}
	if got.AccountType != "person" {
		t.Fatalf("account_type = %q, want person (default)", got.AccountType)
	}
}
