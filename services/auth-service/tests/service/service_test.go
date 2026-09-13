package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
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
	linkAt         *time.Time

	// Settings writes: each records the last call and answers with the row the
	// test wants returned (updatedUser), or with the error it was given.
	updateErr       error
	updateUser      *model.User
	updateCalls     int
	updateName      *string
	updatePhone     *string
	updateShowPhone *bool

	passwordErr  error
	passwordID   string
	passwordHash string
	passwordCall int

	setLinkErr        error
	setLinkUser       *model.User
	setLinkProvider   string
	setLinkProviderID string
	setLinkEmail      string
	setLinkAt         *time.Time

	clearErr          error
	clearUser         *model.User
	clearProvider     string
	clearProviderCall int

	// Verified-sales projection read (the public seller card): the count to
	// answer and the seller id it was asked about.
	verifiedSaleCount int
	verifiedSaleErr   error
	verifiedSaleID    string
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

func (m *mockRepo) LinkProvider(_ context.Context, email, provider, providerID string, linkedAt time.Time) error {
	m.linkEmail = email
	m.linkProvider = provider
	m.linkProviderID = providerID
	m.linkAt = &linkedAt
	return m.linkErr
}

func (m *mockRepo) UpdateProfile(_ context.Context, _ string, name, phone *string, showPhone *bool) (*model.User, error) {
	m.updateCalls++
	m.updateName, m.updatePhone, m.updateShowPhone = name, phone, showPhone
	return m.updateUser, m.updateErr
}

func (m *mockRepo) UpdatePassword(_ context.Context, id, passwordHash string) error {
	m.passwordCall++
	m.passwordID, m.passwordHash = id, passwordHash
	return m.passwordErr
}

func (m *mockRepo) SetProviderLink(_ context.Context, _, provider, providerID, email string, linkedAt time.Time) (*model.User, error) {
	m.setLinkProvider, m.setLinkProviderID, m.setLinkEmail, m.setLinkAt = provider, providerID, email, &linkedAt
	return m.setLinkUser, m.setLinkErr
}

func (m *mockRepo) ClearProviderLink(_ context.Context, _, provider string) (*model.User, error) {
	m.clearProviderCall++
	m.clearProvider = provider
	return m.clearUser, m.clearErr
}

func (m *mockRepo) VerifiedSaleCount(_ context.Context, sellerID string) (int, error) {
	m.verifiedSaleID = sellerID
	return m.verifiedSaleCount, m.verifiedSaleErr
}

// mockVerifier returns a canned identity for the configured provider, or
// oauth.ErrInvalidToken for empty tokens (simulating a provider rejection).
type mockVerifier struct {
	identity oauth.Identity
	err      error
	calls    int
}

func (m *mockVerifier) Verify(_ context.Context, provider, accessToken string) (oauth.Identity, error) {
	m.calls++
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
	updated    []model.UserEvent
	updatedErr error
}

func (m *mockPub) PublishCreated(_ context.Context, evt model.UserEvent) error {
	if m.publishErr != nil {
		return m.publishErr
	}
	m.published = append(m.published, evt)
	return nil
}

func (m *mockPub) PublishUpdated(_ context.Context, evt model.UserEvent) error {
	if m.updatedErr != nil {
		return m.updatedErr
	}
	m.updated = append(m.updated, evt)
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

// --- account settings: profile ---

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

// wantAppError asserts the error is an *AppError with the given code and, when
// message is non-empty, that the message contains it (the Croatian sentences are
// shown to the user verbatim, so their wording is part of the contract).
func wantAppError(t *testing.T, err error, code sharederrors.Code, status int, message string) *sharederrors.AppError {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("expected *AppError, got %T (%v)", err, err)
	}
	if appErr.Code != code {
		t.Errorf("code = %q, want %q", appErr.Code, code)
	}
	if appErr.HTTPStatus() != status {
		t.Errorf("status = %d, want %d", appErr.HTTPStatus(), status)
	}
	if message != "" && !strings.Contains(appErr.Message, message) {
		t.Errorf("message = %q, want it to contain %q", appErr.Message, message)
	}
	return appErr
}

func TestUpdateProfileAppliesNamePhoneAndSwitch(t *testing.T) {
	stored := &model.User{ID: "usr-1", Email: "alice@example.com", Name: "Alice", Phone: "+385912345678"}
	repo := &mockRepo{userByID: stored, updateUser: stored}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	u, err := svc.UpdateProfile(context.Background(), "usr-1", strPtr("  Alice  "), strPtr("+385 91 234-5678"), boolPtr(false))
	if err != nil {
		t.Fatalf("update profile: %v", err)
	}
	if u == nil || u.ID != "usr-1" {
		t.Fatalf("unexpected user: %+v", u)
	}
	if repo.updateCalls != 1 {
		t.Fatalf("UpdateProfile called %d times, want 1", repo.updateCalls)
	}
	if repo.updateName == nil || *repo.updateName != "Alice" {
		t.Errorf("name = %v, want the trimmed Alice", repo.updateName)
	}
	if repo.updatePhone == nil || *repo.updatePhone != "+385912345678" {
		t.Errorf("phone = %v, want the normalized +385912345678", repo.updatePhone)
	}
	if repo.updateShowPhone == nil || *repo.updateShowPhone {
		t.Errorf("show_phone = %v, want false", repo.updateShowPhone)
	}
	if len(pub.updated) != 1 {
		t.Fatalf("expected 1 users.updated event, got %d", len(pub.updated))
	}
	if evt := pub.updated[0]; evt.ID != "usr-1" || evt.Email != "alice@example.com" {
		t.Errorf("unexpected event: %+v", evt)
	}
}

// TestUpdateProfileClearPhone: "" is how a client clears the number, and it must
// reach the repository as an explicit empty value (the repo turns it into NULL).
func TestUpdateProfileClearPhone(t *testing.T) {
	repo := &mockRepo{updateUser: &model.User{ID: "usr-1"}}
	svc := newSvc(repo, &mockPub{})

	if _, err := svc.UpdateProfile(context.Background(), "usr-1", nil, strPtr(""), nil); err != nil {
		t.Fatalf("clear phone: %v", err)
	}
	if repo.updatePhone == nil || *repo.updatePhone != "" {
		t.Errorf("phone = %v, want an explicit empty string", repo.updatePhone)
	}
	if repo.updateName != nil || repo.updateShowPhone != nil {
		t.Errorf("absent fields must stay untouched: name=%v show_phone=%v", repo.updateName, repo.updateShowPhone)
	}
}

func TestUpdateProfileRequiresAField(t *testing.T) {
	repo := &mockRepo{}
	svc := newSvc(repo, &mockPub{})

	_, err := svc.UpdateProfile(context.Background(), "usr-1", nil, nil, nil)
	wantAppError(t, err, sharederrors.ErrCodeInvalidInput, 400, "at least one of")
	if repo.updateCalls != 0 {
		t.Errorf("no write may happen on an empty edit, got %d", repo.updateCalls)
	}
}

func TestUpdateProfileInvalidInput(t *testing.T) {
	cases := []struct {
		name      string
		value     *string
		wantInMsg string
	}{
		{"empty name", strPtr(""), "name must be 1-120 characters"},
		{"whitespace name", strPtr("   "), "name must be 1-120 characters"},
		{"name too long", strPtr(strings.Repeat("a", 121)), "name must be 1-120 characters"},
		{"phone without prefix", strPtr("0912345678"), "phone must be an international number"},
		{"phone garbage", strPtr("not-a-phone"), "phone must be an international number"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{}
			svc := newSvc(repo, &mockPub{})

			name, phone := (*string)(nil), (*string)(nil)
			if tc.name == "empty name" || tc.name == "whitespace name" || tc.name == "name too long" {
				name = tc.value
			} else {
				phone = tc.value
			}
			_, err := svc.UpdateProfile(context.Background(), "usr-1", name, phone, nil)
			wantAppError(t, err, sharederrors.ErrCodeInvalidInput, 400, tc.wantInMsg)
			if repo.updateCalls != 0 {
				t.Errorf("invalid input must not be written, got %d calls", repo.updateCalls)
			}
		})
	}
}

// TestUpdateProfileAccepts120CharName: 120 characters is the documented limit,
// so the boundary itself is valid (and counted in runes: "Ž" is two bytes).
func TestUpdateProfileAccepts120CharName(t *testing.T) {
	repo := &mockRepo{updateUser: &model.User{ID: "usr-1"}}
	svc := newSvc(repo, &mockPub{})

	name := strings.Repeat("Ž", 120)
	if _, err := svc.UpdateProfile(context.Background(), "usr-1", &name, nil, nil); err != nil {
		t.Fatalf("120-rune name must be accepted, got %v", err)
	}
}

func TestUpdateProfileUserGone(t *testing.T) {
	// The row disappeared between the read and the write: the repository reports
	// (nil, nil) and the service must answer not found.
	repo := &mockRepo{updateUser: nil}
	svc := newSvc(repo, &mockPub{})

	_, err := svc.UpdateProfile(context.Background(), "usr-1", strPtr("Alice"), nil, nil)
	if !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestUpdateProfilePublishFailureIsLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{updateUser: &model.User{ID: "usr-1", Email: "a@b.com"}}
	pub := &mockPub{updatedErr: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	u, err := svc.UpdateProfile(context.Background(), "usr-1", strPtr("Alice"), nil, nil)
	if err != nil {
		t.Fatalf("the save must survive a publish failure, got %v", err)
	}
	if u == nil {
		t.Fatal("expected the updated user")
	}
}

// --- account settings: password ---

func TestChangePasswordWithExistingHash(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", PasswordHash: hashPassword(t, "oldpassword")}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	if err := svc.UpdatePassword(context.Background(), "usr-1", "oldpassword", "newpassword123"); err != nil {
		t.Fatalf("change password: %v", err)
	}
	if repo.passwordCall != 1 || repo.passwordID != "usr-1" {
		t.Fatalf("UpdatePassword called %d times for %q", repo.passwordCall, repo.passwordID)
	}
	if bcrypt.CompareHashAndPassword([]byte(repo.passwordHash), []byte("newpassword123")) != nil {
		t.Error("stored value must be a bcrypt hash of the new password")
	}
	if len(pub.updated) != 0 {
		t.Errorf("a password change is not seller data and must not publish users.updated, got %d", len(pub.updated))
	}
}

func TestChangePasswordWrongCurrent(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", PasswordHash: hashPassword(t, "oldpassword")}}
	svc := newSvc(repo, &mockPub{})

	err := svc.UpdatePassword(context.Background(), "usr-1", "wrong-password", "newpassword123")
	wantAppError(t, err, "unauthorized", 401, "current password is incorrect")
	if repo.passwordCall != 0 {
		t.Error("the hash must not be touched when the current password is wrong")
	}
}

func TestChangePasswordMissingCurrentOnPasswordAccount(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", PasswordHash: hashPassword(t, "oldpassword")}}
	svc := newSvc(repo, &mockPub{})

	err := svc.UpdatePassword(context.Background(), "usr-1", "", "newpassword123")
	wantAppError(t, err, "unauthorized", 401, "current password is incorrect")
	if repo.passwordCall != 0 {
		t.Error("a password account must not be re-keyed without the current password")
	}
}

// TestChangePasswordOAuthOnlySetsFirstPassword: an OAuth-only account has
// nothing to prove, which is what makes "Postavi lozinku" possible at all.
func TestChangePasswordOAuthOnlySetsFirstPassword(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", GoogleID: "google-sub-1"}}
	svc := newSvc(repo, &mockPub{})

	if err := svc.UpdatePassword(context.Background(), "usr-1", "", "firstpassword"); err != nil {
		t.Fatalf("setting a first password must not require the current one, got %v", err)
	}
	if bcrypt.CompareHashAndPassword([]byte(repo.passwordHash), []byte("firstpassword")) != nil {
		t.Error("stored value must be a bcrypt hash of the first password")
	}
}

func TestChangePasswordShortNew(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1"}}
	svc := newSvc(repo, &mockPub{})

	err := svc.UpdatePassword(context.Background(), "usr-1", "", "short")
	wantAppError(t, err, sharederrors.ErrCodeInvalidInput, 400, "at least 8 characters")
	if repo.passwordCall != 0 {
		t.Error("a rejected password must not be written")
	}
}

func TestChangePasswordUserGone(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	err := svc.UpdatePassword(context.Background(), "usr-1", "", "newpassword123")
	if !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- account settings: provider links ---

func linkSvc(repo *mockRepo, pub *mockPub) *service.Service {
	return newSvcWithVerifier(repo, pub, &mockVerifier{identity: oauth.Identity{
		ProviderID: "google-sub-1", Email: "alice@gmail.com", Name: "Alice",
	}})
}

func TestLinkProviderStoresVerifiedIdentity(t *testing.T) {
	linked := &model.User{ID: "usr-1", Email: "alice@example.com", PasswordHash: "hash", GoogleID: "google-sub-1"}
	repo := &mockRepo{
		userByID:    &model.User{ID: "usr-1", Email: "alice@example.com", PasswordHash: "hash"},
		setLinkUser: linked,
	}
	pub := &mockPub{}
	svc := linkSvc(repo, pub)

	u, err := svc.LinkProvider(context.Background(), "usr-1", "google", "tok-1")
	if err != nil {
		t.Fatalf("link provider: %v", err)
	}
	if u == nil || u.GoogleID != "google-sub-1" {
		t.Fatalf("unexpected user: %+v", u)
	}
	if repo.setLinkProvider != "google" || repo.setLinkProviderID != "google-sub-1" {
		t.Errorf("stored link = %q/%q, want google/google-sub-1", repo.setLinkProvider, repo.setLinkProviderID)
	}
	if repo.setLinkEmail != "alice@gmail.com" {
		t.Errorf("stored provider email = %q, want the verified one", repo.setLinkEmail)
	}
	if repo.setLinkAt == nil || repo.setLinkAt.IsZero() {
		t.Error("linked_at must be stamped")
	}
	if len(pub.updated) != 1 || pub.updated[0].ID != "usr-1" {
		t.Fatalf("expected one users.updated event, got %+v", pub.updated)
	}
}

// TestLinkProviderIdentityOwnedByAnotherUser is the first half of D10: an
// identity that already signs somebody else in is refused, and no account is
// merged.
func TestLinkProviderIdentityOwnedByAnotherUser(t *testing.T) {
	repo := &mockRepo{
		userByID:     &model.User{ID: "usr-1", Email: "alice@example.com", PasswordHash: "hash"},
		userByGoogle: &model.User{ID: "usr-2", Email: "bob@example.com", GoogleID: "google-sub-1"},
	}
	pub := &mockPub{}
	svc := linkSvc(repo, pub)

	_, err := svc.LinkProvider(context.Background(), "usr-1", "google", "tok-1")
	wantAppError(t, err, sharederrors.ErrCodeConflict, 409, "povezan s drugim korisnikom")
	if repo.setLinkProvider != "" {
		t.Error("nothing may be written when the identity belongs to another user")
	}
	if len(pub.updated) != 0 {
		t.Error("a refused link must not publish an event")
	}
}

// TestLinkProviderDifferentIdentitySameProvider is the second half of D10.
func TestLinkProviderDifferentIdentitySameProvider(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{
		ID: "usr-1", Email: "alice@example.com", PasswordHash: "hash", GoogleID: "google-old",
	}}
	pub := &mockPub{}
	svc := linkSvc(repo, pub)

	_, err := svc.LinkProvider(context.Background(), "usr-1", "google", "tok-1")
	wantAppError(t, err, sharederrors.ErrCodeConflict, 409, "Već imate povezan Google račun")
	if repo.setLinkProvider != "" {
		t.Error("a different identity for the same provider must not be stored")
	}
	if len(pub.updated) != 0 {
		t.Error("a refused link must not publish an event")
	}
}

// TestLinkProviderSameIdentityAgainIsIdempotent: re-linking the identity the
// account already has is a retry, not a conflict — it refreshes the stored
// e-mail/timestamp instead.
func TestLinkProviderSameIdentityAgainIsIdempotent(t *testing.T) {
	repo := &mockRepo{
		userByID:     &model.User{ID: "usr-1", GoogleID: "google-sub-1", GoogleEmail: "old@gmail.com"},
		userByGoogle: &model.User{ID: "usr-1", GoogleID: "google-sub-1"},
		setLinkUser:  &model.User{ID: "usr-1", GoogleID: "google-sub-1", GoogleEmail: "alice@gmail.com"},
	}
	pub := &mockPub{}
	svc := linkSvc(repo, pub)

	u, err := svc.LinkProvider(context.Background(), "usr-1", "google", "tok-1")
	if err != nil {
		t.Fatalf("re-linking the same identity must succeed, got %v", err)
	}
	if u == nil || u.GoogleEmail != "alice@gmail.com" {
		t.Fatalf("unexpected user: %+v", u)
	}
	if len(pub.updated) != 1 {
		t.Errorf("expected one users.updated event, got %d", len(pub.updated))
	}
}

// TestLinkProviderLosesTheRaceToTheUniqueConstraint: the check above is not
// atomic, so the UNIQUE column has to be the authority and its violation has to
// surface as the same explanation, not as a 500.
func TestLinkProviderLosesTheRaceToTheUniqueConstraint(t *testing.T) {
	repo := &mockRepo{
		userByID:    &model.User{ID: "usr-1", Email: "alice@example.com", PasswordHash: "hash"},
		setLinkErr:  sharederrors.ErrConflict,
		setLinkUser: nil,
	}
	svc := linkSvc(repo, &mockPub{})

	_, err := svc.LinkProvider(context.Background(), "usr-1", "google", "tok-1")
	wantAppError(t, err, sharederrors.ErrCodeConflict, 409, "povezan s drugim korisnikom")
}

func TestLinkProviderInvalidToken(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", PasswordHash: "hash"}}
	pub := &mockPub{}
	svc := newSvcWithVerifier(repo, pub, &mockVerifier{err: oauth.ErrInvalidToken})

	_, err := svc.LinkProvider(context.Background(), "usr-1", "google", "expired-tok")
	wantAppError(t, err, "unauthorized", 401, "invalid oauth token")
	if repo.setLinkProvider != "" {
		t.Error("an unverified token must not attach an identity")
	}
	if len(pub.updated) != 0 {
		t.Error("a refused link must not publish an event")
	}
}

func TestLinkProviderUnknownProvider(t *testing.T) {
	verifier := &mockVerifier{identity: oauth.Identity{ProviderID: "tw-1"}}
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", PasswordHash: "hash"}}
	svc := newSvcWithVerifier(repo, &mockPub{}, verifier)

	_, err := svc.LinkProvider(context.Background(), "usr-1", "twitter", "tok-1")
	wantAppError(t, err, sharederrors.ErrCodeInvalidInput, 400, "google or facebook")
	if verifier.calls != 0 {
		t.Error("an unknown provider must be rejected before the provider is called")
	}
}

func TestLinkProviderMissingAccessToken(t *testing.T) {
	svc := linkSvc(&mockRepo{userByID: &model.User{ID: "usr-1"}}, &mockPub{})
	_, err := svc.LinkProvider(context.Background(), "usr-1", "google", "")
	wantAppError(t, err, sharederrors.ErrCodeInvalidInput, 400, "access_token is required")
}

func TestLinkProviderPublishFailureIsLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{
		userByID:    &model.User{ID: "usr-1", Email: "a@b.com", PasswordHash: "hash"},
		setLinkUser: &model.User{ID: "usr-1", Email: "a@b.com", GoogleID: "google-sub-1"},
	}
	svc := linkSvc(repo, &mockPub{updatedErr: errors.New("kafka down")})

	if _, err := svc.LinkProvider(context.Background(), "usr-1", "google", "tok-1"); err != nil {
		t.Fatalf("the link must survive a publish failure, got %v", err)
	}
}

func TestUnlinkProviderLastSignInMethod(t *testing.T) {
	// No password, no other provider: removing this one would lock the user out.
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", GoogleID: "google-sub-1"}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.UnlinkProvider(context.Background(), "usr-1", "google")
	wantAppError(t, err, sharederrors.ErrCodeConflict, 409, "jedini način prijave")
	if repo.clearProviderCall != 0 {
		t.Error("the last sign-in method must not be cleared")
	}
	if len(pub.updated) != 0 {
		t.Error("a refused unlink must not publish an event")
	}
}

func TestUnlinkProviderOneOfTwo(t *testing.T) {
	repo := &mockRepo{
		userByID:  &model.User{ID: "usr-1", Email: "a@b.com", GoogleID: "google-sub-1", FacebookID: "fb-1"},
		clearUser: &model.User{ID: "usr-1", Email: "a@b.com", FacebookID: "fb-1"},
	}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	u, err := svc.UnlinkProvider(context.Background(), "usr-1", "google")
	if err != nil {
		t.Fatalf("unlink one of two: %v", err)
	}
	if u == nil || u.GoogleID != "" || u.FacebookID != "fb-1" {
		t.Fatalf("unexpected user after unlink: %+v", u)
	}
	if repo.clearProvider != "google" {
		t.Errorf("cleared %q, want google", repo.clearProvider)
	}
	if len(pub.updated) != 1 || pub.updated[0].ID != "usr-1" {
		t.Fatalf("expected one users.updated event, got %+v", pub.updated)
	}
}

// TestUnlinkProviderKeepsLastProviderWhenPasswordExists: the rule is about the
// last way IN, not about the last provider.
func TestUnlinkProviderKeepsLastProviderWhenPasswordExists(t *testing.T) {
	repo := &mockRepo{
		userByID:  &model.User{ID: "usr-1", PasswordHash: hashPassword(t, "password123"), GoogleID: "google-sub-1"},
		clearUser: &model.User{ID: "usr-1", PasswordHash: hashPassword(t, "password123")},
	}
	svc := newSvc(repo, &mockPub{})

	if _, err := svc.UnlinkProvider(context.Background(), "usr-1", "google"); err != nil {
		t.Fatalf("a password is still a way in, so the unlink must succeed: %v", err)
	}
	if repo.clearProviderCall != 1 {
		t.Errorf("ClearProviderLink called %d times, want 1", repo.clearProviderCall)
	}
}

func TestUnlinkProviderNotLinked(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", FacebookID: "fb-1"}}
	svc := newSvc(repo, &mockPub{})

	_, err := svc.UnlinkProvider(context.Background(), "usr-1", "google")
	wantAppError(t, err, sharederrors.ErrCodeConflict, 409, "nije povezan")
	if repo.clearProviderCall != 0 {
		t.Error("nothing to clear")
	}
}

func TestUnlinkProviderUnknownProvider(t *testing.T) {
	svc := newSvc(&mockRepo{userByID: &model.User{ID: "usr-1"}}, &mockPub{})
	_, err := svc.UnlinkProvider(context.Background(), "usr-1", "twitter")
	wantAppError(t, err, sharederrors.ErrCodeInvalidInput, 400, "google or facebook")
}

// --- public seller profile ---

func TestGetSellerProfileHidesPhoneWhenSwitchIsOff(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{
		ID: "usr-1", Email: "alice@example.com", Name: "Alice", Phone: "+385912345678", ShowPhone: false,
	}}
	svc := newSvc(repo, &mockPub{})

	sp, err := svc.GetSellerProfile(context.Background(), "usr-1")
	if err != nil {
		t.Fatalf("seller profile: %v", err)
	}
	if sp.Phone != nil {
		t.Fatalf("phone = %q, want nil for a hidden number", *sp.Phone)
	}
	if sp.Name != "Alice" || sp.ID != "usr-1" {
		t.Errorf("unexpected seller profile: %+v", sp)
	}
}

func TestGetSellerProfilePublishesPhone(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{
		ID: "usr-1", Name: "Alice", Phone: "+385912345678", ShowPhone: true,
	}}
	svc := newSvc(repo, &mockPub{})

	sp, err := svc.GetSellerProfile(context.Background(), "usr-1")
	if err != nil {
		t.Fatalf("seller profile: %v", err)
	}
	if sp.Phone == nil || *sp.Phone != "+385912345678" {
		t.Fatalf("phone = %v, want the published number", sp.Phone)
	}
}

func TestGetSellerProfileUnknownID(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})

	_, err := svc.GetSellerProfile(context.Background(), "ghost")
	if !errors.Is(err, sharederrors.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// TestGetSellerProfileCarriesVerifiedSalesCount: the count comes from the
// sales.confirmed projection and lands on the card for THIS seller — the read
// is asked about the id in the path, never about the caller.
func TestGetSellerProfileCarriesVerifiedSalesCount(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", Name: "Alice"}, verifiedSaleCount: 2}
	svc := newSvc(repo, &mockPub{})

	sp, err := svc.GetSellerProfile(context.Background(), "usr-1")
	if err != nil {
		t.Fatalf("seller profile: %v", err)
	}
	if sp.VerifiedSales != 2 {
		t.Fatalf("verified_sales = %d, want 2", sp.VerifiedSales)
	}
	if repo.verifiedSaleID != "usr-1" {
		t.Errorf("count asked about %q, want usr-1", repo.verifiedSaleID)
	}
}

// TestGetSellerProfileNoSalesReportsZero: a seller nobody has confirmed a sale
// with reports 0 — the buyer reads "no confirmed sales yet", not a blank.
func TestGetSellerProfileNoSalesReportsZero(t *testing.T) {
	svc := newSvc(&mockRepo{userByID: &model.User{ID: "usr-1", Name: "Alice"}}, &mockPub{})

	sp, err := svc.GetSellerProfile(context.Background(), "usr-1")
	if err != nil {
		t.Fatalf("seller profile: %v", err)
	}
	if sp.VerifiedSales != 0 {
		t.Fatalf("verified_sales = %d, want 0", sp.VerifiedSales)
	}
}

// TestGetSellerProfileCountErrorIsNotZero: a broken count query must fail the
// call rather than publish 0 — the number is a seller's reputation, and a
// silent zero would tell buyers an established seller has never sold anything.
func TestGetSellerProfileCountErrorIsNotZero(t *testing.T) {
	repo := &mockRepo{
		userByID:        &model.User{ID: "usr-1", Name: "Alice"},
		verifiedSaleErr: errors.New("db down"),
	}
	svc := newSvc(repo, &mockPub{})

	sp, err := svc.GetSellerProfile(context.Background(), "usr-1")
	if err == nil {
		t.Fatalf("want error, got profile %+v with verified_sales %d", sp, sp.VerifiedSales)
	}
}

// TestLinkProviderEmptyIdentityRejected: an empty string is a value to
// Postgres, so an identity-less profile must never be written into the UNIQUE
// column — the second such link would collide with the first.
func TestLinkProviderEmptyIdentityRejected(t *testing.T) {
	repo := &mockRepo{userByID: &model.User{ID: "usr-1", PasswordHash: "hash"}}
	pub := &mockPub{}
	svc := newSvcWithVerifier(repo, pub, &mockVerifier{identity: oauth.Identity{Email: "alice@gmail.com"}})

	_, err := svc.LinkProvider(context.Background(), "usr-1", "google", "tok-1")
	wantAppError(t, err, "unauthorized", 401, "invalid oauth token")
	if repo.setLinkProvider != "" {
		t.Error("nothing may be stored without a provider identity")
	}
}
