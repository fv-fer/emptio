package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/fv-fer/emptio/services/auth-service/internal/service"
	"golang.org/x/crypto/bcrypt"
)

const testJWTSecret = "test-secret"

// --- mocks ---

type mockRepo struct {
	createErr   error
	userByEmail *model.User
	userByID    *model.User
	createCount int
}

func (m *mockRepo) CreateUser(_ context.Context, _ *model.User) error {
	m.createCount++
	return m.createErr
}

func (m *mockRepo) GetUserByEmail(_ context.Context, _ string) (*model.User, error) {
	return m.userByEmail, nil
}

func (m *mockRepo) GetUserByID(_ context.Context, _ string) (*model.User, error) {
	return m.userByID, nil
}

type mockPub struct {
	published  []model.UserEvent
	publishErr error
}

func (m *mockPub) PublishCreated(_ context.Context, evt model.UserEvent) error {
	if m.publishErr != nil {
		return m.publishErr
	}
	m.published = append(m.published, evt)
	return nil
}

func newSvc(repo *mockRepo, pub *mockPub) *service.Service {
	return service.New(repo, pub, slog.New(slog.NewTextHandler(io.Discard, nil)), testJWTSecret)
}

func hashPassword(t *testing.T, pw string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	return string(h)
}

// --- register ---

func TestRegisterSuccess(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	user, tokens, err := svc.Register(context.Background(), "alice@example.com", "password123", "Alice")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if user == nil {
		t.Fatal("register returned nil user")
	}
	if user.ID == "" {
		t.Error("user ID must be generated")
	}
	if user.Email != "alice@example.com" || user.Name != "Alice" {
		t.Errorf("unexpected user: %+v", user)
	}
	if user.PasswordHash == "" || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte("password123")) != nil {
		t.Error("password must be stored as a valid bcrypt hash")
	}
	if user.CreatedAt.IsZero() {
		t.Error("created_at must be set")
	}
	if tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Errorf("tokens must be non-empty: %+v", tokens)
	}
	if repo.createCount != 1 {
		t.Errorf("CreateUser called %d times, want 1", repo.createCount)
	}
	if len(pub.published) != 1 {
		t.Fatalf("expected 1 published event, got %d", len(pub.published))
	}
	evt := pub.published[0]
	if evt.ID != user.ID || evt.Email != user.Email || evt.Name != user.Name {
		t.Errorf("event mismatch: %+v", evt)
	}
}

func TestRegisterInvalidInput(t *testing.T) {
	cases := []struct {
		name     string
		email    string
		password string
		username string
	}{
		{"empty email", "", "password123", "Alice"},
		{"email without @", "not-an-email", "password123", "Alice"},
		{"short password", "alice@example.com", "short", "Alice"},
		{"empty name", "alice@example.com", "password123", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{}
			pub := &mockPub{}
			svc := newSvc(repo, pub)

			user, tokens, err := svc.Register(context.Background(), tc.email, tc.password, tc.username)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) {
				t.Fatalf("expected *AppError, got %T", err)
			}
			if appErr.Code != sharederrors.ErrCodeInvalidInput {
				t.Errorf("code = %q, want %q", appErr.Code, sharederrors.ErrCodeInvalidInput)
			}
			if user != nil {
				t.Errorf("expected nil user, got %+v", user)
			}
			if tokens != (model.Tokens{}) {
				t.Errorf("expected empty tokens, got %+v", tokens)
			}
			if repo.createCount != 0 {
				t.Errorf("CreateUser must not be called on invalid input, called %d times", repo.createCount)
			}
			if len(pub.published) != 0 {
				t.Errorf("no event must be published on invalid input")
			}
		})
	}
}

func TestRegisterDuplicateEmail(t *testing.T) {
	repo := &mockRepo{createErr: sharederrors.ErrConflict}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	user, tokens, err := svc.Register(context.Background(), "alice@example.com", "password123", "Alice")
	if !errors.Is(err, sharederrors.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
	if user != nil || tokens != (model.Tokens{}) {
		t.Errorf("expected nil user and empty tokens on conflict")
	}
	if len(pub.published) != 0 {
		t.Errorf("no event must be published on duplicate email, got %d", len(pub.published))
	}
}

func TestRegisterPublishFailureIsLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{publishErr: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	user, tokens, err := svc.Register(context.Background(), "alice@example.com", "password123", "Alice")
	if err != nil {
		t.Fatalf("register must succeed despite publish failure, got %v", err)
	}
	if user == nil || tokens.AccessToken == "" {
		t.Fatalf("expected user and tokens: %+v %+v", user, tokens)
	}
	if repo.createCount != 1 {
		t.Errorf("CreateUser called %d times, want 1", repo.createCount)
	}
}

// --- login ---

func TestLoginSuccess(t *testing.T) {
	repo := &mockRepo{userByEmail: &model.User{
		ID: "usr-1", Email: "alice@example.com", Name: "Alice",
		PasswordHash: hashPassword(t, "password123"),
	}}
	svc := newSvc(repo, &mockPub{})

	user, tokens, err := svc.Login(context.Background(), "alice@example.com", "password123")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if user == nil || user.ID != "usr-1" {
		t.Errorf("unexpected user: %+v", user)
	}
	if tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Errorf("tokens must be non-empty: %+v", tokens)
	}
}

func TestLoginWrongPassword(t *testing.T) {
	repo := &mockRepo{userByEmail: &model.User{
		ID: "usr-1", Email: "alice@example.com", Name: "Alice",
		PasswordHash: hashPassword(t, "password123"),
	}}
	svc := newSvc(repo, &mockPub{})

	user, tokens, err := svc.Login(context.Background(), "alice@example.com", "wrong-password")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *AppError, got %T", err)
	}
	if string(appErr.Code) != "unauthorized" || appErr.HTTPStatus() != 401 {
		t.Errorf("expected unauthorized/401, got %q/%d", appErr.Code, appErr.HTTPStatus())
	}
	if user != nil || tokens != (model.Tokens{}) {
		t.Errorf("expected nil user and empty tokens")
	}
}

func TestLoginUnknownEmail(t *testing.T) {
	repo := &mockRepo{} // GetUserByEmail returns nil user
	svc := newSvc(repo, &mockPub{})

	user, tokens, err := svc.Login(context.Background(), "ghost@example.com", "password123")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || string(appErr.Code) != "unauthorized" || appErr.HTTPStatus() != 401 {
		t.Fatalf("expected unauthorized/401, got %v", err)
	}
	if user != nil || tokens != (model.Tokens{}) {
		t.Errorf("expected nil user and empty tokens")
	}
}

// --- refresh ---

func TestRefreshWithGarbageToken(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, err := svc.Refresh(context.Background(), "not-a-jwt")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || string(appErr.Code) != "unauthorized" || appErr.HTTPStatus() != 401 {
		t.Fatalf("expected unauthorized/401, got %v", err)
	}
}

func TestRefreshRotatesTokens(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, oldRefresh, err := sharedauth.GenerateTokens(testJWTSecret, "usr-1")
	if err != nil {
		t.Fatalf("generate tokens: %v", err)
	}

	// Shared GenerateTokens stamps claims with second precision, so a token
	// minted in the same second is byte-identical. Cross a second boundary to
	// observe actual rotation.
	time.Sleep(time.Until(time.Unix(time.Now().Unix()+1, 0).Add(50 * time.Millisecond)))

	tokens, err := svc.Refresh(context.Background(), oldRefresh)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Fatalf("expected rotated tokens, got %+v", tokens)
	}
	if tokens.RefreshToken == oldRefresh {
		t.Error("refresh token must rotate")
	}
	userID, err := sharedauth.ValidateToken(testJWTSecret, tokens.AccessToken, sharedauth.TokenAccess)
	if err != nil {
		t.Fatalf("validate rotated access token: %v", err)
	}
	if userID != "usr-1" {
		t.Errorf("rotated access token user = %q, want usr-1", userID)
	}
}

func TestRefreshRejectsAccessToken(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	access, _, err := sharedauth.GenerateTokens(testJWTSecret, "usr-1")
	if err != nil {
		t.Fatalf("generate tokens: %v", err)
	}
	_, err = svc.Refresh(context.Background(), access)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || string(appErr.Code) != "unauthorized" {
		t.Fatalf("expected unauthorized for access token used as refresh, got %v", err)
	}
}

// --- get user ---

func TestGetUserByIDSuccess(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", Email: "alice@example.com", Name: "Alice"}}
	svc := newSvc(repo, &mockPub{})

	u, err := svc.GetUserByID(context.Background(), "usr-1")
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if u == nil || u.ID != "usr-1" {
		t.Errorf("unexpected user: %+v", u)
	}
}

func TestGetUserByIDNotFound(t *testing.T) {
	repo := &mockRepo{} // returns nil user
	svc := newSvc(repo, &mockPub{})

	u, err := svc.GetUserByID(context.Background(), "ghost")
	if !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if u != nil {
		t.Errorf("expected nil user, got %+v", u)
	}
}
