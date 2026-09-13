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

	if err := repo.LinkProvider(ctx, u.Email, "google", googleID, now.UTC()); err != nil {
		t.Fatalf("link google: %v", err)
	}
	got, err := repo.GetUserByEmail(ctx, u.Email)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if got.GoogleID != googleID || got.FacebookID != "" {
		t.Fatalf("after google link: %+v", got)
	}

	if err := repo.LinkProvider(ctx, u.Email, "facebook", fbID, now.UTC()); err != nil {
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
	err := repo.LinkProvider(context.Background(), "nobody@example.com", "google", "g-1", time.Now().UTC())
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

// newUser creates a throwaway user row and returns it, so the settings tests
// below start from a real row rather than a hand-written struct.
func newUser(t *testing.T, repo *repository.PostgresRepository, label string) model.User {
	t.Helper()
	suffix := time.Now().UnixNano()
	u := model.User{
		ID:           fmt.Sprintf("usr-%s-%d", label, suffix),
		Email:        fmt.Sprintf("%s-%d@example.com", label, suffix),
		PasswordHash: "hash",
		Name:         "Alice",
		CreatedAt:    time.Now().UTC().Truncate(time.Second),
	}
	if err := repo.CreateUser(context.Background(), &u); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

// TestShowPhoneDefaultsToTrue is D9 at the database level: CreateUser does not
// write the column, so the DEFAULT TRUE decides — a new account publishes its
// number unless it says otherwise.
func TestShowPhoneDefaultsToTrue(t *testing.T) {
	repo := newTestRepo(t)
	u := newUser(t, repo, "showphone")

	got, err := repo.GetUserByID(context.Background(), u.ID)
	if err != nil || got == nil {
		t.Fatalf("get user: got=%+v err=%v", got, err)
	}
	if !got.ShowPhone {
		t.Error("show_phone must default to true for a new account")
	}
	if got.Phone != "" || got.PhoneVerifiedAt != nil {
		t.Errorf("phone must start empty and unverified: %+v", got)
	}
}

func TestUpdateProfilePartialEdit(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	u := newUser(t, repo, "profile")

	// Only the phone: the name and the switch must survive untouched.
	phone := "+385912345678"
	got, err := repo.UpdateProfile(ctx, u.ID, nil, &phone, nil)
	if err != nil {
		t.Fatalf("update profile: %v", err)
	}
	if got == nil {
		t.Fatal("expected the updated row")
	}
	if got.Phone != phone || got.Name != u.Name || !got.ShowPhone {
		t.Fatalf("partial edit changed more than the phone: %+v", got)
	}

	// Now name and the switch.
	name, show := "Alice Cooper", false
	got, err = repo.UpdateProfile(ctx, u.ID, &name, nil, &show)
	if err != nil {
		t.Fatalf("update profile: %v", err)
	}
	if got.Name != name || got.ShowPhone || got.Phone != phone {
		t.Fatalf("unexpected row after second edit: %+v", got)
	}
}

// TestUpdateProfileClearsPhone: "" clears the number, and the cleared row reads
// back as "no phone" — which is the only thing the product can observe.
func TestUpdateProfileClearsPhone(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	u := newUser(t, repo, "clearphone")

	phone := "+385912345678"
	if _, err := repo.UpdateProfile(ctx, u.ID, nil, &phone, nil); err != nil {
		t.Fatalf("set phone: %v", err)
	}
	empty := ""
	got, err := repo.UpdateProfile(ctx, u.ID, nil, &empty, nil)
	if err != nil {
		t.Fatalf("clear phone: %v", err)
	}
	if got.Phone != "" {
		t.Fatalf("phone = %q, want it cleared", got.Phone)
	}
	reread, err := repo.GetUserByID(ctx, u.ID)
	if err != nil || reread == nil {
		t.Fatalf("get user: got=%+v err=%v", reread, err)
	}
	if reread.Phone != "" {
		t.Fatalf("phone = %q after re-read, want empty", reread.Phone)
	}
}

func TestUpdateProfileUnknownUser(t *testing.T) {
	repo := newTestRepo(t)
	name := "Ghost"
	got, err := repo.UpdateProfile(context.Background(), "no-such-user", &name, nil, nil)
	if err != nil {
		t.Fatalf("update profile: %v", err)
	}
	if got != nil {
		t.Fatalf("expected (nil, nil) for an unknown user, got %+v", got)
	}
}

func TestUpdatePassword(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	u := newUser(t, repo, "password")

	if err := repo.UpdatePassword(ctx, u.ID, "$2a$10$newhash"); err != nil {
		t.Fatalf("update password: %v", err)
	}
	got, err := repo.GetUserByID(ctx, u.ID)
	if err != nil || got == nil {
		t.Fatalf("get user: got=%+v err=%v", got, err)
	}
	if got.PasswordHash != "$2a$10$newhash" {
		t.Fatalf("password_hash = %q, want the new hash", got.PasswordHash)
	}

	if err := repo.UpdatePassword(ctx, "no-such-user", "hash"); !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for an unknown user, got %v", err)
	}
}

// TestSetProviderLinkAndClear covers the display half of a link: the identity,
// the provider e-mail and the timestamp are written and cleared together.
func TestSetProviderLinkAndClear(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	u := newUser(t, repo, "link")
	linkedAt := time.Now().UTC().Truncate(time.Microsecond)

	got, err := repo.SetProviderLink(ctx, u.ID, "google", "google-sub-"+u.ID, "alice@gmail.com", linkedAt)
	if err != nil {
		t.Fatalf("set provider link: %v", err)
	}
	if got == nil {
		t.Fatal("expected the updated row")
	}
	if got.GoogleID != "google-sub-"+u.ID || got.GoogleEmail != "alice@gmail.com" {
		t.Fatalf("unexpected link: %+v", got)
	}
	if got.GoogleLinkedAt == nil || !got.GoogleLinkedAt.Equal(linkedAt) {
		t.Fatalf("google_linked_at = %v, want %v", got.GoogleLinkedAt, linkedAt)
	}
	if got.FacebookID != "" {
		t.Errorf("the other provider must stay untouched: %+v", got)
	}

	cleared, err := repo.ClearProviderLink(ctx, u.ID, "google")
	if err != nil {
		t.Fatalf("clear provider link: %v", err)
	}
	if cleared.GoogleID != "" || cleared.GoogleEmail != "" || cleared.GoogleLinkedAt != nil {
		t.Fatalf("the link must be fully cleared: %+v", cleared)
	}
}

// TestSetProviderLinkIdentityAlreadyTaken: the UNIQUE column is what makes two
// concurrent links of one provider identity safe, and its violation has to reach
// the service as a conflict.
func TestSetProviderLinkIdentityAlreadyTaken(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	first := newUser(t, repo, "linka")
	second := newUser(t, repo, "linkb")
	providerID := "google-taken-" + first.ID

	if _, err := repo.SetProviderLink(ctx, first.ID, "google", providerID, "alice@gmail.com", time.Now().UTC()); err != nil {
		t.Fatalf("first link: %v", err)
	}
	_, err := repo.SetProviderLink(ctx, second.ID, "google", providerID, "bob@gmail.com", time.Now().UTC())
	if !errors.Is(err, sharederrors.ErrConflict) {
		t.Fatalf("expected ErrConflict when the identity is taken, got %v", err)
	}
}

// TestOAuthSignupWritesProviderDisplayColumns: a user created by an OAuth
// signup carries its provider e-mail and timestamp from the start, so the
// settings page never shows a connected account with no address.
func TestOAuthSignupWritesProviderDisplayColumns(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	linkedAt := time.Now().UTC().Truncate(time.Microsecond)
	u := model.User{
		ID:             fmt.Sprintf("usr-oauth-%d", suffix),
		Email:          fmt.Sprintf("oauth-%d@example.com", suffix),
		Name:           "OAuth User",
		CreatedAt:      time.Now().UTC().Truncate(time.Second),
		GoogleID:       fmt.Sprintf("google-oauth-%d", suffix),
		GoogleEmail:    fmt.Sprintf("oauth-%d@example.com", suffix),
		GoogleLinkedAt: &linkedAt,
	}
	if err := repo.CreateUser(ctx, &u); err != nil {
		t.Fatalf("create user: %v", err)
	}
	got, err := repo.GetUserByID(ctx, u.ID)
	if err != nil || got == nil {
		t.Fatalf("get user: got=%+v err=%v", got, err)
	}
	if got.GoogleEmail != u.GoogleEmail {
		t.Errorf("google_email = %q, want %q", got.GoogleEmail, u.GoogleEmail)
	}
	if got.GoogleLinkedAt == nil || !got.GoogleLinkedAt.Equal(linkedAt) {
		t.Errorf("google_linked_at = %v, want %v", got.GoogleLinkedAt, linkedAt)
	}
	if got.FacebookEmail != "" || got.FacebookLinkedAt != nil {
		t.Errorf("the unlinked provider must stay empty: %+v", got)
	}
}
