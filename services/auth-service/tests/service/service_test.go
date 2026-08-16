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
	"github.com/fv-fer/emptio/services/auth-service/internal/oauth"
	"github.com/fv-fer/emptio/services/auth-service/internal/service"
	"golang.org/x/crypto/bcrypt"
)

const testJWTSecret = "test-secret"

// --- mocks ---

type mockRepo struct {
	createErr      error
	userByEmail    *model.User
	userByID       *model.User
	userByGoogle   *model.User
	userByFb       *model.User
	createCount    int
	createdUsers   []*model.User
	linkErr        error
	linkEmail      string
	linkProvider   string
	linkProviderID string
}

func (m *mockRepo) CreateUser(_ context.Context, u *model.User) error {
	m.createCount++
	m.createdUsers = append(m.createdUsers, u)
	return m.createErr
}

func (m *mockRepo) GetUserByEmail(_ context.Context, _ string) (*model.User, error) {
	return m.userByEmail, nil
}

func (m *mockRepo) GetUserByID(_ context.Context, _ string) (*model.User, error) {
	return m.userByID, nil
}

func (m *mockRepo) GetUserByGoogleID(_ context.Context, _ string) (*model.User, error) {
	return m.userByGoogle, nil
}

func (m *mockRepo) GetUserByFacebookID(_ context.Context, _ string) (*model.User, error) {
	return m.userByFb, nil
}

func (m *mockRepo) LinkProvider(_ context.Context, email, provider, providerID string) error {
	m.linkEmail = email
	m.linkProvider = provider
	m.linkProviderID = providerID
	return m.linkErr
}

// mockVerifier returns a canned identity for the configured provider, or
// oauth.ErrInvalidToken for empty tokens (simulating a provider rejection).
type mockVerifier struct {
	identity oauth.Identity
	err      error
}

func (m *mockVerifier) Verify(_ context.Context, provider, accessToken string) (oauth.Identity, error) {
	if accessToken == "" {
		return oauth.Identity{}, oauth.ErrInvalidToken
	}
	if m.err != nil {
		return oauth.Identity{}, m.err
	}
	ident := m.identity
	ident.Provider = provider
	return ident, nil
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
	return service.New(repo, pub, &mockVerifier{}, slog.New(slog.NewTextHandler(io.Discard, nil)), testJWTSecret, "")
}

func newSvcWithVerifier(repo *mockRepo, pub *mockPub, verifier service.OAuthVerifier) *service.Service {
	return service.New(repo, pub, verifier, slog.New(slog.NewTextHandler(io.Discard, nil)), testJWTSecret, "")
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

	user, tokens, err := svc.Register(context.Background(), "alice@example.com", "password123", "Alice", "")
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

			user, tokens, err := svc.Register(context.Background(), tc.email, tc.password, tc.username, "")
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

	user, tokens, err := svc.Register(context.Background(), "alice@example.com", "password123", "Alice", "")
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

func TestRegisterBusinessAccountType(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	user, tokens, err := svc.Register(context.Background(), "biz@example.com", "password123", "Biz", "business")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if user.AccountType != sharedauth.AccountTypeBusiness {
		t.Fatalf("account_type = %q, want business", user.AccountType)
	}
	// Token claims carry act=business.
	u, err := sharedauth.ValidateUser(testJWTSecret, tokens.AccessToken, sharedauth.TokenAccess)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if u.AccountType != sharedauth.AccountTypeBusiness || u.Role != sharedauth.RoleUser {
		t.Fatalf("claims = %+v, want business/user", u)
	}
	// Event carries account_type.
	if len(pub.published) != 1 || pub.published[0].AccountType != sharedauth.AccountTypeBusiness {
		t.Fatalf("event = %+v, want account_type business", pub.published)
	}
}

func TestRegisterDefaultAccountTypePerson(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	user, _, err := svc.Register(context.Background(), "person@example.com", "password123", "Person", "")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if user.AccountType != sharedauth.AccountTypePerson {
		t.Fatalf("account_type = %q, want person (default)", user.AccountType)
	}
}

func TestRegisterInvalidAccountType(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, _, err := svc.Register(context.Background(), "x@example.com", "password123", "X", "corp")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("want invalid_input, got %v", err)
	}
}

func TestRegisterAdminEmailGetsAdminRole(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := service.New(repo, pub, &mockVerifier{}, slog.New(slog.NewTextHandler(io.Discard, nil)), testJWTSecret, "boss@example.com, other@example.com")

	_, tokens, err := svc.Register(context.Background(), "boss@example.com", "password123", "Boss", "")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	u, err := sharedauth.ValidateUser(testJWTSecret, tokens.AccessToken, sharedauth.TokenAccess)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if u.Role != sharedauth.RoleAdmin {
		t.Fatalf("role = %q, want admin", u.Role)
	}

	// A non-admin email in the same service stays user.
	_, tokens2, err := svc.Register(context.Background(), "worker@example.com", "password123", "Worker", "")
	if err != nil {
		t.Fatalf("register worker: %v", err)
	}
	u2, err := sharedauth.ValidateUser(testJWTSecret, tokens2.AccessToken, sharedauth.TokenAccess)
	if err != nil {
		t.Fatalf("validate worker: %v", err)
	}
	if u2.Role != sharedauth.RoleUser {
		t.Fatalf("worker role = %q, want user", u2.Role)
	}
}

func TestLoginAdminEmailGetsAdminRole(t *testing.T) {
	repo := &mockRepo{userByEmail: &model.User{ID: "u-1", Email: "boss@example.com", PasswordHash: hashPassword(t, "password123"), AccountType: "person"}}
	svc := service.New(repo, &mockPub{}, &mockVerifier{}, slog.New(slog.NewTextHandler(io.Discard, nil)), testJWTSecret, "boss@example.com")

	_, tokens, err := svc.Login(context.Background(), "boss@example.com", "password123")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	u, err := sharedauth.ValidateUser(testJWTSecret, tokens.AccessToken, sharedauth.TokenAccess)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if u.Role != sharedauth.RoleAdmin {
		t.Fatalf("role = %q, want admin", u.Role)
	}
}

func TestRefreshDerivesAdminRole(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "u-1", Email: "boss@example.com", AccountType: "person"}}
	svc := service.New(repo, &mockPub{}, &mockVerifier{}, slog.New(slog.NewTextHandler(io.Discard, nil)), testJWTSecret, "boss@example.com")

	_, oldRefresh, err := sharedauth.GenerateTokensBasic(testJWTSecret, "u-1")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	// Cross a second boundary so the rotated token differs.
	time.Sleep(time.Until(time.Unix(time.Now().Unix()+1, 0).Add(50 * time.Millisecond)))

	tokens, err := svc.Refresh(context.Background(), oldRefresh)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	u, err := sharedauth.ValidateUser(testJWTSecret, tokens.AccessToken, sharedauth.TokenAccess)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if u.Role != sharedauth.RoleAdmin {
		t.Fatalf("role = %q, want admin (derived on refresh)", u.Role)
	}
}

func TestRegisterPublishFailureIsLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{publishErr: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	user, tokens, err := svc.Register(context.Background(), "alice@example.com", "password123", "Alice", "")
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

func TestLoginOAuthOnlyUserRejected(t *testing.T) {
	// OAuth-only account has no password hash: password login must fail.
	repo := &mockRepo{userByEmail: &model.User{
		ID: "usr-1", Email: "alice@example.com", Name: "Alice",
		GoogleID: "google-1", // no PasswordHash
	}}
	svc := newSvc(repo, &mockPub{})

	user, tokens, err := svc.Login(context.Background(), "alice@example.com", "password123")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || string(appErr.Code) != "unauthorized" || appErr.HTTPStatus() != 401 {
		t.Fatalf("expected unauthorized/401, got %v", err)
	}
	if user != nil || tokens != (model.Tokens{}) {
		t.Errorf("expected nil user and empty tokens")
	}
}

// --- oauth ---

func TestOAuthLoginCreatesNewUser(t *testing.T) {
	repo := &mockRepo{} // no existing provider/user rows
	pub := &mockPub{}
	verifier := &mockVerifier{identity: oauth.Identity{
		ProviderID: "google-sub-1", Email: "alice@gmail.com", Name: "Alice",
	}}
	svc := newSvcWithVerifier(repo, pub, verifier)

	user, tokens, err := svc.OAuthLogin(context.Background(), "google", "tok-1")
	if err != nil {
		t.Fatalf("oauth login: %v", err)
	}
	if user == nil {
		t.Fatal("expected user")
	}
	if user.GoogleID != "google-sub-1" || user.Email != "alice@gmail.com" || user.Name != "Alice" {
		t.Errorf("unexpected user: %+v", user)
	}
	if user.PasswordHash != "" {
		t.Error("oauth user must have no password hash")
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
	if pub.published[0].Email != "alice@gmail.com" {
		t.Errorf("published event email = %q", pub.published[0].Email)
	}
}

func TestOAuthLoginExistingUser(t *testing.T) {
	repo := &mockRepo{userByGoogle: &model.User{
		ID: "usr-1", Email: "alice@gmail.com", Name: "Alice", GoogleID: "google-sub-1",
	}}
	pub := &mockPub{}
	verifier := &mockVerifier{identity: oauth.Identity{ProviderID: "google-sub-1", Email: "alice@gmail.com", Name: "Alice"}}
	svc := newSvcWithVerifier(repo, pub, verifier)

	user, _, err := svc.OAuthLogin(context.Background(), "google", "tok-1")
	if err != nil {
		t.Fatalf("oauth login: %v", err)
	}
	if user == nil || user.ID != "usr-1" {
		t.Fatalf("expected existing user, got %+v", user)
	}
	if repo.createCount != 0 {
		t.Errorf("CreateUser must not be called for existing user, called %d times", repo.createCount)
	}
	if len(pub.published) != 0 {
		t.Errorf("no event must be published for existing user, got %d", len(pub.published))
	}
}

func TestOAuthLoginInvalidToken(t *testing.T) {
	repo := &mockRepo{}
	// Provider rejects the (non-empty) token — e.g. expired or revoked.
	verifier := &mockVerifier{err: oauth.ErrInvalidToken}
	svc := newSvcWithVerifier(repo, &mockPub{}, verifier)

	user, tokens, err := svc.OAuthLogin(context.Background(), "google", "expired-tok")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || string(appErr.Code) != "unauthorized" || appErr.HTTPStatus() != 401 {
		t.Fatalf("expected unauthorized/401, got %v", err)
	}
	if user != nil || tokens != (model.Tokens{}) {
		t.Errorf("expected nil user and empty tokens")
	}
	if repo.createCount != 0 {
		t.Errorf("CreateUser must not be called on invalid token")
	}
}

func TestOAuthLoginUnknownProvider(t *testing.T) {
	verifier := &mockVerifier{err: oauth.ErrUnknownProvider}
	svc := newSvcWithVerifier(&mockRepo{}, &mockPub{}, verifier)

	user, tokens, err := svc.OAuthLogin(context.Background(), "twitter", "tok-1")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || string(appErr.Code) != "unauthorized" || appErr.HTTPStatus() != 401 {
		t.Fatalf("expected unauthorized/401, got %v", err)
	}
	if user != nil || tokens != (model.Tokens{}) {
		t.Errorf("expected nil user and empty tokens")
	}
}

func TestOAuthLoginMissingAccessToken(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})

	user, tokens, err := svc.OAuthLogin(context.Background(), "google", "")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || string(appErr.Code) != "invalid_input" {
		t.Fatalf("expected invalid_input, got %v", err)
	}
	if user != nil || tokens != (model.Tokens{}) {
		t.Errorf("expected nil user and empty tokens")
	}
}

func TestOAuthLoginLinksToExistingEmailAccount(t *testing.T) {
	// The email already belongs to a password-registered account: the provider
	// ID must be linked to it, not a duplicate created.
	repo := &mockRepo{
		createErr:   sharederrors.ErrConflict,
		userByEmail: &model.User{ID: "usr-1", Email: "alice@gmail.com", Name: "Alice", PasswordHash: "hash"},
	}
	pub := &mockPub{}
	verifier := &mockVerifier{identity: oauth.Identity{ProviderID: "google-sub-1", Email: "alice@gmail.com", Name: "Alice"}}
	svc := newSvcWithVerifier(repo, pub, verifier)

	user, _, err := svc.OAuthLogin(context.Background(), "google", "tok-1")
	if err != nil {
		t.Fatalf("oauth login: %v", err)
	}
	if user == nil || user.ID != "usr-1" {
		t.Fatalf("expected linked existing user, got %+v", user)
	}
	if repo.linkProvider != "google" || repo.linkProviderID != "google-sub-1" || repo.linkEmail != "alice@gmail.com" {
		t.Errorf("link not called with expected args: %+v", repo)
	}
	if len(pub.published) != 0 {
		t.Errorf("no event must be published when linking, got %d", len(pub.published))
	}
}

func TestOAuthLoginConflictWithoutExistingEmail(t *testing.T) {
	// Email conflict but no existing account: surface the conflict.
	repo := &mockRepo{createErr: sharederrors.ErrConflict}
	verifier := &mockVerifier{identity: oauth.Identity{ProviderID: "google-sub-1", Email: "alice@gmail.com", Name: "Alice"}}
	svc := newSvcWithVerifier(repo, &mockPub{}, verifier)

	user, tokens, err := svc.OAuthLogin(context.Background(), "google", "tok-1")
	if !errors.Is(err, sharederrors.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
	if user != nil || tokens != (model.Tokens{}) {
		t.Errorf("expected nil user and empty tokens")
	}
}

func TestOAuthLoginNoProviderEmail(t *testing.T) {
	// Facebook may not return an email: creation is rejected.
	repo := &mockRepo{}
	verifier := &mockVerifier{identity: oauth.Identity{ProviderID: "fb-1", Name: "Bob"}}
	svc := newSvcWithVerifier(repo, &mockPub{}, verifier)

	user, tokens, err := svc.OAuthLogin(context.Background(), "facebook", "tok-1")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || string(appErr.Code) != "invalid_input" {
		t.Fatalf("expected invalid_input, got %v", err)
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
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", Email: "alice@example.com", AccountType: "person"}}
	svc := newSvc(repo, &mockPub{})
	_, oldRefresh, err := sharedauth.GenerateTokensBasic(testJWTSecret, "usr-1")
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
	access, _, err := sharedauth.GenerateTokensBasic(testJWTSecret, "usr-1")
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
