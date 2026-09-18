package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	gotEmailLookup []string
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

	// E-mail verification, resets and address changes: the tokens this repo
	// "stored" (in memory, so a test can read back the hash the service made),
	// and the row the write methods answer with.
	tokens        []*model.AuthToken
	tokenErr      error
	writeUser     *model.User
	writeUserErr  error
	lastPending   string
	lastPassword  string
	emailVerified int

	// The phone code: the number the verification wrote, and how many times it
	// was asked to.
	verifiedPhone string
	phoneVerified int
}

func (m *mockRepo) CreateUser(_ context.Context, u *model.User) error {
	m.createCount++
	m.createdUsers = append(m.createdUsers, u)
	return m.createErr
}

func (m *mockRepo) GetUserByEmail(_ context.Context, email string) (*model.User, error) {
	m.gotEmailLookup = append(m.gotEmailLookup, email)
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

// --- the token flows --------------------------------------------------------
//
// The in-memory stand-in keeps the tokens the service minted (by hash only: the
// service never hands the repository a plaintext one) so a test can spend the
// same link the letter carried.

func (m *mockRepo) CreateToken(_ context.Context, t *model.AuthToken) error {
	if m.tokenErr != nil {
		return m.tokenErr
	}
	// Issuing kills the unused tokens of the same purpose, exactly as the SQL does.
	for i, ex := range m.tokens {
		if ex.UserID == t.UserID && ex.Purpose == t.Purpose && ex.UsedAt == nil {
			used := time.Now().UTC()
			m.tokens[i].UsedAt = &used
		}
	}
	cp := *t
	m.tokens = append(m.tokens, &cp)
	return nil
}

func (m *mockRepo) TokenByHash(_ context.Context, hash string) (*model.AuthToken, error) {
	for _, t := range m.tokens {
		if t.TokenHash == hash {
			cp := *t
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *mockRepo) ConsumeToken(_ context.Context, id string) (bool, error) {
	for i, t := range m.tokens {
		if t.ID == id && t.UsedAt == nil {
			used := time.Now().UTC()
			m.tokens[i].UsedAt = &used
			return true, nil
		}
	}
	return false, nil
}

func (m *mockRepo) CountTokensSince(_ context.Context, email, purpose string, since time.Time) (int, error) {
	n := 0
	for _, t := range m.tokens {
		if t.Email == email && t.Purpose == purpose && !t.CreatedAt.Before(since) {
			n++
		}
	}
	return n, nil
}

// LivePhoneToken answers the newest live code for one (user, number), like the
// SQL does — a bcrypt hash cannot be looked up, so this is how the phone flow
// finds its row.
func (m *mockRepo) LivePhoneToken(_ context.Context, userID, phone string) (*model.AuthToken, error) {
	for i := len(m.tokens) - 1; i >= 0; i-- {
		t := m.tokens[i]
		if t.UserID == userID && t.Phone == phone && t.Purpose == model.TokenPurposeVerifyPhone &&
			t.UsedAt == nil && t.ExpiresAt.After(time.Now().UTC()) {
			cp := *t
			return &cp, nil
		}
	}
	return nil, nil
}

func (m *mockRepo) FailPhoneToken(_ context.Context, id string) (int, error) {
	for i, t := range m.tokens {
		if t.ID == id {
			m.tokens[i].Attempts++
			return m.tokens[i].Attempts, nil
		}
	}
	return 0, nil
}

func (m *mockRepo) CountPhoneCodesSince(_ context.Context, phone string, since time.Time) (int, error) {
	n := 0
	for _, t := range m.tokens {
		if t.Phone == phone && t.Purpose == model.TokenPurposeVerifyPhone && !t.CreatedAt.Before(since) {
			n++
		}
	}
	return n, nil
}

func (m *mockRepo) MarkPhoneVerified(_ context.Context, _, phone string) (*model.User, error) {
	if m.writeUserErr != nil {
		return nil, m.writeUserErr
	}
	m.phoneVerified++
	m.verifiedPhone = phone
	if u := m.writeUser; u != nil {
		now := time.Now().UTC()
		u.Phone = phone
		u.PhoneVerifiedAt = &now
	}
	return m.writeUser, nil
}

func (m *mockRepo) MarkEmailVerified(_ context.Context, _ string) (*model.User, error) {
	if m.writeUserErr != nil {
		return nil, m.writeUserErr
	}
	m.emailVerified++
	u := m.writeUser
	if u != nil && u.EmailVerifiedAt == nil {
		now := time.Now().UTC()
		u.EmailVerifiedAt = &now
	}
	return u, nil
}

func (m *mockRepo) SetPasswordHash(_ context.Context, _, hash string) (*model.User, error) {
	if m.writeUserErr != nil {
		return nil, m.writeUserErr
	}
	m.lastPassword = hash
	if u := m.writeUser; u != nil {
		u.PasswordHash = hash
		u.TokenVersion++
	}
	return m.writeUser, nil
}

func (m *mockRepo) SetPendingEmail(_ context.Context, _, email string) (*model.User, error) {
	if m.writeUserErr != nil {
		return nil, m.writeUserErr
	}
	m.lastPending = email
	if u := m.writeUser; u != nil {
		u.PendingEmail = email
	}
	return m.writeUser, nil
}

func (m *mockRepo) ApplyPendingEmail(_ context.Context, _, email string) (*model.User, error) {
	if m.writeUserErr != nil {
		return nil, m.writeUserErr
	}
	u := m.writeUser
	if u == nil || u.PendingEmail != email {
		return nil, nil // the pending address was replaced or cleared meanwhile
	}
	u.Email = email
	u.PendingEmail = ""
	if u.EmailVerifiedAt == nil {
		now := time.Now().UTC()
		u.EmailVerifiedAt = &now
	}
	return u, nil
}

// tokenHash mirrors the service's hashing, so a test can find the token it was
// handed by the same route the repository uses.
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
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
	return service.New(service.Deps{
		Repo: repo, Pub: pub, Verifier: &mockVerifier{}, Notifier: &mockNotifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), JWTSecret: testJWTSecret,
	})
}

func newSvcWithVerifier(repo *mockRepo, pub *mockPub, verifier service.OAuthVerifier) *service.Service {
	return service.New(service.Deps{
		Repo: repo, Pub: pub, Verifier: verifier, Notifier: &mockNotifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), JWTSecret: testJWTSecret,
	})
}

// newSvcWithNotifier is the same service with a notifier the test can inspect —
// what the verification tests assert on instead of a mail server.
func newSvcWithNotifier(repo *mockRepo, pub *mockPub, n service.Notifier) *service.Service {
	return service.New(service.Deps{
		Repo: repo, Pub: pub, Verifier: &mockVerifier{}, Notifier: n,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), JWTSecret: testJWTSecret,
	})
}

// mockNotifier records what the notification service would have been asked to
// send, and the tokens, which is the only place they exist in a test.
type mockNotifier struct {
	verifyTo, verifyToken []string
	resetTo, resetToken   []string
	changeTo, changeToken []string
	providerTo            []string
	phoneTo, phoneCode    []string
	err                   error
}

func (m *mockNotifier) VerifyEmail(_ context.Context, _, to, _, token string) error {
	m.verifyTo = append(m.verifyTo, to)
	m.verifyToken = append(m.verifyToken, token)
	return m.err
}

func (m *mockNotifier) ResetPassword(_ context.Context, _, to, _, token string) error {
	m.resetTo = append(m.resetTo, to)
	m.resetToken = append(m.resetToken, token)
	return m.err
}

func (m *mockNotifier) ChangeEmail(_ context.Context, _, to, _, token string) error {
	m.changeTo = append(m.changeTo, to)
	m.changeToken = append(m.changeToken, token)
	return m.err
}

func (m *mockNotifier) WrongProvider(_ context.Context, _, to, _, _ string) error {
	m.providerTo = append(m.providerTo, to)
	return m.err
}

func (m *mockNotifier) VerifyPhone(_ context.Context, _, to, _, code string) error {
	m.phoneTo = append(m.phoneTo, to)
	m.phoneCode = append(m.phoneCode, code)
	return m.err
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
		// A newline in the address ends the To line and starts a new header; the
		// mailer refuses such a recipient, so accepting it here would create an
		// account that can never receive its verification link.
		{"address with a newline", "ana@example.com\r\nBcc: victim@example.com", "password123", "Alice"},
		{"address with a space", "ana @example.com", "password123", "Alice"},
		{"address with two @", "ana@@example.com", "password123", "Alice"},
		{"two addresses", "ana@example.com, bob@example.com", "password123", "Alice"},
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
	svc := service.New(service.Deps{
		Repo: repo, Pub: pub, Verifier: &mockVerifier{}, Notifier: &mockNotifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), JWTSecret: testJWTSecret,
		AdminEmails: "boss@example.com, other@example.com",
	})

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
	svc := service.New(service.Deps{
		Repo: repo, Pub: &mockPub{}, Verifier: &mockVerifier{}, Notifier: &mockNotifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), JWTSecret: testJWTSecret,
		AdminEmails: "boss@example.com",
	})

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
	svc := service.New(service.Deps{
		Repo: repo, Pub: &mockPub{}, Verifier: &mockVerifier{}, Notifier: &mockNotifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), JWTSecret: testJWTSecret,
		AdminEmails: "boss@example.com",
	})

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

// --- e-mail verification, resets and address changes ------------------------

// verifiedUser is a fresh e-mail signup: nothing confirmed yet.
func unverifiedUser() *model.User {
	return &model.User{ID: "u-1", Email: "ana@example.com", Name: "Ana", PasswordHash: "x", CreatedAt: time.Now().UTC()}
}

// TestRegisterMailsAVerificationLink: an e-mail signup is NOT verified, and the
// letter carries a token whose hash — and only its hash — is stored.
func TestRegisterMailsAVerificationLink(t *testing.T) {
	repo := &mockRepo{}
	n := &mockNotifier{}
	svc := newSvcWithNotifier(repo, &mockPub{}, n)

	u, _, err := svc.Register(context.Background(), "Ana@Example.com", "lozinka12345", "Ana", "person")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if u.EmailVerifiedAt != nil {
		t.Fatal("a fresh e-mail signup must not start out verified")
	}
	if u.Email != "ana@example.com" {
		t.Fatalf("email = %q, want the normalized address", u.Email)
	}
	if len(n.verifyTo) != 1 || n.verifyTo[0] != "ana@example.com" {
		t.Fatalf("letters = %v, want one to the new address", n.verifyTo)
	}
	if len(repo.tokens) != 1 {
		t.Fatalf("tokens = %d, want 1", len(repo.tokens))
	}
	stored := repo.tokens[0]
	if stored.TokenHash == n.verifyToken[0] {
		t.Fatal("the plaintext token must never be stored")
	}
	if stored.TokenHash != tokenHash(n.verifyToken[0]) {
		t.Fatal("the stored hash must be the SHA-256 of the mailed token")
	}
	if stored.Purpose != model.TokenPurposeVerifyEmail {
		t.Fatalf("purpose = %q", stored.Purpose)
	}
}

// TestVerifyEmailSpendsTheTokenOnce: the link works once, and the account is
// verified afterwards.
func TestVerifyEmailSpendsTheTokenOnce(t *testing.T) {
	u := unverifiedUser()
	repo := &mockRepo{writeUser: u}
	n := &mockNotifier{}
	svc := newSvcWithNotifier(repo, &mockPub{}, n)
	if _, _, err := svc.Register(context.Background(), u.Email, "lozinka12345", "Ana", "person"); err != nil {
		t.Fatalf("register: %v", err)
	}
	token := n.verifyToken[0]

	got, err := svc.VerifyEmail(context.Background(), token)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !got.EmailVerified() {
		t.Fatal("the account must be verified after the link is opened")
	}
	// The same link again: one sentence, no second success.
	if _, err := svc.VerifyEmail(context.Background(), token); err == nil {
		t.Fatal("a used link must not work twice")
	}
	if _, err := svc.VerifyEmail(context.Background(), "nonsense"); err == nil {
		t.Fatal("an unknown token must be refused")
	}
}

// TestResendIsRateLimitedAndRefusesVerifiedAccounts.
func TestResendIsRateLimitedAndRefusesVerifiedAccounts(t *testing.T) {
	u := unverifiedUser()
	repo := &mockRepo{writeUser: u, userByID: u}
	n := &mockNotifier{}
	svc := newSvcWithNotifier(repo, &mockPub{}, n)

	if err := svc.ResendVerification(context.Background(), u.ID); err != nil {
		t.Fatalf("first resend: %v", err)
	}
	if len(n.verifyTo) != 1 {
		t.Fatalf("letters = %d, want 1", len(n.verifyTo))
	}
	// A second one within the minute is refused (and sends nothing).
	if err := svc.ResendVerification(context.Background(), u.ID); err == nil {
		t.Fatal("a second resend within a minute must be refused")
	}
	if len(n.verifyTo) != 1 {
		t.Fatalf("a refused resend still sent a letter: %d", len(n.verifyTo))
	}
	// Somebody who has already verified gets a clear conflict, not a letter.
	now := time.Now().UTC()
	u.EmailVerifiedAt = &now
	if err := svc.ResendVerification(context.Background(), u.ID); err == nil {
		t.Fatal("a verified account has nothing to resend")
	}
}

// TestForgotPasswordNeverRevealsWhetherAnAddressExists is the whole security
// property of that endpoint: unknown address, Google-only account and password
// account all return nil (the handler answers 202 for all three).
func TestForgotPasswordNeverRevealsWhetherAnAddressExists(t *testing.T) {
	n := &mockNotifier{}

	// Unknown address: no error, no letter.
	svc := newSvcWithNotifier(&mockRepo{}, &mockPub{}, n)
	if err := svc.ForgotPassword(context.Background(), "nobody@example.com"); err != nil {
		t.Fatalf("unknown address must be silent, got %v", err)
	}
	if len(n.resetTo) != 0 {
		t.Fatalf("letters = %v, want none", n.resetTo)
	}

	// Google-only account: a letter that explains, and still no error.
	google := &model.User{ID: "u-2", Email: "g@example.com", Name: "G", GoogleID: "g-1"}
	svc = newSvcWithNotifier(&mockRepo{userByEmail: google}, &mockPub{}, n)
	if err := svc.ForgotPassword(context.Background(), "g@example.com"); err != nil {
		t.Fatalf("google-only account must be silent: %v", err)
	}
	if len(n.providerTo) != 1 || n.providerTo[0] != "g@example.com" {
		t.Fatalf("provider letters = %v, want the explanatory one", n.providerTo)
	}
	if len(n.resetTo) != 0 {
		t.Fatal("a passwordless account must not receive a reset link")
	}
}

// TestResetPasswordBumpsTheTokenVersion: the point of the reset is not only a new
// hash, it is that every session issued before it stops being refreshable.
func TestResetPasswordBumpsTheTokenVersion(t *testing.T) {
	u := &model.User{ID: "u-1", Email: "ana@example.com", Name: "Ana", PasswordHash: "old", TokenVersion: 3}
	repo := &mockRepo{writeUser: u, userByEmail: u, userByID: u}
	n := &mockNotifier{}
	svc := newSvcWithNotifier(repo, &mockPub{}, n)

	if err := svc.ForgotPassword(context.Background(), "ana@example.com"); err != nil {
		t.Fatalf("forgot: %v", err)
	}
	if len(n.resetToken) != 1 {
		t.Fatalf("reset letters = %d, want 1", len(n.resetToken))
	}
	if err := svc.ResetPassword(context.Background(), n.resetToken[0], "novalozinka1"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if u.TokenVersion != 4 {
		t.Fatalf("token_version = %d, want 4 (a reset must retire older tokens)", u.TokenVersion)
	}
	if u.PasswordHash == "old" || u.PasswordHash == "" {
		t.Fatal("the password hash must have been replaced")
	}
	// A too-short password is refused before any token is spent.
	if err := svc.ResetPassword(context.Background(), n.resetToken[0], "kratko"); err == nil {
		t.Fatal("a short password must be refused")
	}
}

// TestChangeEmailWaitsForConfirmation: nothing about the account changes until
// the link mailed to the NEW address is opened.
func TestChangeEmailWaitsForConfirmation(t *testing.T) {
	u := &model.User{ID: "u-1", Email: "ana@example.com", Name: "Ana", PasswordHash: hashPassword(t, "lozinka12345"), CreatedAt: time.Now().UTC()}
	repo := &mockRepo{writeUser: u, userByID: u}
	n := &mockNotifier{}
	svc := newSvcWithNotifier(repo, &mockPub{}, n)

	// Wrong password: refused.
	if _, err := svc.RequestEmailChange(context.Background(), u.ID, "nova@example.com", "pogresna"); err == nil {
		t.Fatal("the current password is required")
	}
	// Taken by somebody else: a clear conflict.
	taken := &model.User{ID: "u-9", Email: "zauzeta@example.com"}
	repo.userByEmail = taken
	if _, err := svc.RequestEmailChange(context.Background(), u.ID, "zauzeta@example.com", "lozinka12345"); err == nil {
		t.Fatal("an address belonging to another account must be refused")
	}
	repo.userByEmail = nil

	got, err := svc.RequestEmailChange(context.Background(), u.ID, "Nova@Example.com", "lozinka12345")
	if err != nil {
		t.Fatalf("request change: %v", err)
	}
	if got.PendingEmail != "nova@example.com" {
		t.Fatalf("pending = %q, want the normalized new address", got.PendingEmail)
	}
	if got.Email != "ana@example.com" {
		t.Fatal("the account must keep using the old address until the link is opened")
	}
	if len(n.changeTo) != 1 || n.changeTo[0] != "nova@example.com" {
		t.Fatalf("the letter must go to the NEW address, got %v", n.changeTo)
	}

	// Confirmation applies it and marks the address verified — opening the link
	// IS the proof that the address exists.
	confirmed, err := svc.ConfirmEmailChange(context.Background(), n.changeToken[0])
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if confirmed.Email != "nova@example.com" || confirmed.PendingEmail != "" {
		t.Fatalf("user = %+v, want the new address applied", confirmed)
	}
	if !confirmed.EmailVerified() {
		t.Fatal("a confirmed address is a verified address")
	}
}

// TestLinkingAVerifiedProviderVerifiesTheAccount: the provider says "this person
// controls this mailbox", and the mailbox is the account's own — that is the same
// question the verification link asks, so the account stops being nagged.
func TestLinkingAVerifiedProviderVerifiesTheAccount(t *testing.T) {
	u := &model.User{ID: "u-1", Email: "ana@example.com", Name: "Ana", PasswordHash: "x", CreatedAt: time.Now().UTC()}
	// SetProviderLink answers with setLinkUser and MarkEmailVerified with
	// writeUser: the real repository returns the updated row from both.
	repo := &mockRepo{userByID: u, setLinkUser: u, writeUser: u}
	// The verifier only ever returns an identity the provider marked verified
	// (it refuses anything else), so the address here is a proved one.
	verifier := &mockVerifier{identity: oauth.Identity{
		Provider: "google", ProviderID: "g-1", Email: "ana@example.com",
	}}
	svc := newSvcWithVerifier(repo, &mockPub{}, verifier)

	got, err := svc.LinkProvider(context.Background(), u.ID, "google", "tok")
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if !got.EmailVerified() {
		t.Fatal("linking a provider that controls the account's own address must verify it")
	}
	if repo.emailVerified != 1 {
		t.Fatalf("MarkEmailVerified called %d times, want 1", repo.emailVerified)
	}

	// A DIFFERENT address (a second mailbox the person also owns) proves nothing
	// about this account's address.
	other := &model.User{ID: "u-2", Email: "posao@example.com", Name: "Ana", PasswordHash: "x", CreatedAt: time.Now().UTC()}
	repo2 := &mockRepo{userByID: other, setLinkUser: other, writeUser: other}
	verifier2 := &mockVerifier{identity: oauth.Identity{
		Provider: "google", ProviderID: "g-2", Email: "osobno@example.com",
	}}
	svc2 := newSvcWithVerifier(repo2, &mockPub{}, verifier2)
	got2, err := svc2.LinkProvider(context.Background(), other.ID, "google", "tok")
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if got2.EmailVerified() {
		t.Fatal("a provider address that is NOT the account's proves nothing about it")
	}
	if repo2.emailVerified != 0 {
		t.Fatal("the account must not have been marked verified")
	}
}

// TestLoginNormalizesTheAddress: addresses are stored lower-cased and the UNIQUE
// column compares them byte for byte, so a lookup that does not normalize is a
// lookup that fails for anybody who capitalizes differently than they signed up.
// It also decides whether a reset letter is sent at all: forgot-password looks the
// account up the same way.
func TestLoginNormalizesTheAddress(t *testing.T) {
	u := &model.User{ID: "u-1", Email: "ana@example.com", PasswordHash: hashPassword(t, "lozinka12345"), AccountType: "person"}
	repo := &mockRepo{userByEmail: u}
	svc := newSvc(repo, &mockPub{})

	if _, _, err := svc.Login(context.Background(), "  Ana@Example.COM  ", "lozinka12345"); err != nil {
		t.Fatalf("login with a differently-capitalized address: %v", err)
	}
	if len(repo.gotEmailLookup) != 1 || repo.gotEmailLookup[0] != "ana@example.com" {
		t.Fatalf("looked up %v, want the canonical form", repo.gotEmailLookup)
	}
}

// TestRegisterAndForgotUseTheSameCanonicalForm: one helper, three callers — a
// second spelling anywhere is how an account becomes unreachable.
func TestRegisterAndForgotUseTheSameCanonicalForm(t *testing.T) {
	repo := &mockRepo{}
	n := &mockNotifier{}
	svc := newSvcWithNotifier(repo, &mockPub{}, n)

	u, _, err := svc.Register(context.Background(), "Ana@Example.com", "lozinka12345", "Ana", "person")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if u.Email != "ana@example.com" {
		t.Fatalf("stored %q, want the canonical form", u.Email)
	}

	repo.userByEmail = u
	if err := svc.ForgotPassword(context.Background(), "ANA@example.com"); err != nil {
		t.Fatalf("forgot: %v", err)
	}
	last := repo.gotEmailLookup[len(repo.gotEmailLookup)-1]
	if last != "ana@example.com" {
		t.Fatalf("forgot looked up %q, want the canonical form", last)
	}
	if len(n.resetTo) != 1 {
		t.Fatalf("letters = %v, want one — a lookup that misses sends nothing", n.resetTo)
	}
}

// --- the phone code ----------------------------------------------------------
//
// The phone flow is the one place in this service where the secret is six
// digits rather than 256 bits, so the tests below are about the things that
// make six digits enough: the hash is slow, the code dies quickly, five wrong
// guesses burn it, and the number it proves is the number that gets stored.

// phoneUser is an account with a session but no verified number.
func phoneUser() *model.User {
	return &model.User{
		ID: "u-1", Email: "ana@example.com", Name: "Ana", PasswordHash: "x",
		Phone: "+385911111111", CreatedAt: time.Now().UTC(),
	}
}

func newPhoneSvc(t *testing.T, u *model.User, n service.Notifier) (*mockRepo, *mockPub, *service.Service) {
	t.Helper()
	repo := &mockRepo{userByID: u, writeUser: u}
	pub := &mockPub{}
	return repo, pub, newSvcWithNotifier(repo, pub, n)
}

// TestRequestPhoneCodeSendsSixDigitsAndStoresOnlyTheirBcryptHash: the code is
// drawn, sent, and never kept — what is stored must not be a plain digest of a
// million-possibility secret.
func TestRequestPhoneCodeSendsSixDigitsAndStoresOnlyTheirBcryptHash(t *testing.T) {
	u := phoneUser()
	n := &mockNotifier{}
	repo, _, svc := newPhoneSvc(t, u, n)

	if err := svc.RequestPhoneCode(context.Background(), u.ID, "+385 91 234 5678"); err != nil {
		t.Fatalf("request: %v", err)
	}
	if len(n.phoneTo) != 1 || n.phoneTo[0] != "+385912345678" {
		t.Fatalf("the code went to %v, want the NORMALIZED number", n.phoneTo)
	}
	code := n.phoneCode[0]
	if len(code) != 6 || strings.Trim(code, "0123456789") != "" {
		t.Fatalf("code = %q, want six digits", code)
	}
	// The number is NOT the account's yet: proving it is what makes it theirs.
	if u.Phone != "+385911111111" {
		t.Fatalf("phone = %q — the number must not be stored before it is proved", u.Phone)
	}
	if u.PhoneVerifiedAt != nil {
		t.Fatal("asking for a code must not verify anything")
	}

	if len(repo.tokens) != 1 {
		t.Fatalf("tokens = %d, want 1", len(repo.tokens))
	}
	stored := repo.tokens[0]
	if stored.TokenHash == code {
		t.Fatal("the code is in the database in plaintext")
	}
	sum := sha256.Sum256([]byte(code))
	if stored.TokenHash == hex.EncodeToString(sum[:]) {
		t.Fatal("a SHA-256 of a six-digit code is reversible in under a second; it must be bcrypt")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(stored.TokenHash), []byte(code)); err != nil {
		t.Fatalf("the stored hash does not match the code that was sent: %v", err)
	}
	if stored.Purpose != model.TokenPurposeVerifyPhone || stored.Phone != "+385912345678" {
		t.Fatalf("token = %+v", stored)
	}
	if stored.Email != "" {
		t.Fatalf("email = %q, want empty for a phone code", stored.Email)
	}
	if d := time.Until(stored.ExpiresAt); d > 10*time.Minute || d < 9*time.Minute {
		t.Fatalf("the code lives %v, want ten minutes", d)
	}
}

// TestTheCodeMakesTheNumberTheAccountsOwn: verification writes the number AND
// its timestamp, publishes users.updated, and the code cannot be replayed.
func TestTheCodeMakesTheNumberTheAccountsOwn(t *testing.T) {
	u := phoneUser()
	n := &mockNotifier{}
	repo, pub, svc := newPhoneSvc(t, u, n)
	ctx := context.Background()

	if err := svc.RequestPhoneCode(ctx, u.ID, "+385912345678"); err != nil {
		t.Fatalf("request: %v", err)
	}
	code := n.phoneCode[0]

	got, err := svc.VerifyPhoneCode(ctx, u.ID, "+385912345678", code)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !got.PhoneVerified() || got.Phone != "+385912345678" {
		t.Fatalf("user = %+v, want the number stored and verified", got)
	}
	if repo.phoneVerified != 1 || repo.verifiedPhone != "+385912345678" {
		t.Fatalf("MarkPhoneVerified calls = %d for %q", repo.phoneVerified, repo.verifiedPhone)
	}
	if len(pub.updated) != 1 {
		t.Fatalf("users.updated published %d times, want 1: the account changed", len(pub.updated))
	}
	// The same code again: it was spent once.
	if _, err := svc.VerifyPhoneCode(ctx, u.ID, "+385912345678", code); err == nil {
		t.Fatal("a spent code must not work twice")
	}
}

// TestFiveWrongCodesBurnIt: six digits with unlimited guesses is not a secret.
func TestFiveWrongCodesBurnIt(t *testing.T) {
	u := phoneUser()
	n := &mockNotifier{}
	_, _, svc := newPhoneSvc(t, u, n)
	ctx := context.Background()

	if err := svc.RequestPhoneCode(ctx, u.ID, "+385912345678"); err != nil {
		t.Fatalf("request: %v", err)
	}
	code := n.phoneCode[0]
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	for i := 1; i <= 5; i++ {
		if _, err := svc.VerifyPhoneCode(ctx, u.ID, "+385912345678", wrong); err == nil {
			t.Fatalf("attempt %d with a wrong code succeeded", i)
		}
	}
	// The sixth attempt is refused even with the RIGHT code: the fifth failure
	// burned it, and the person has to ask for another message.
	if _, err := svc.VerifyPhoneCode(ctx, u.ID, "+385912345678", code); err == nil {
		t.Fatal("the code survived five wrong guesses")
	}
	if u.PhoneVerifiedAt != nil {
		t.Fatal("nothing may be verified after five wrong codes")
	}
}

// TestAskingForAnotherCodeRetiresTheFirst: two live codes for one number would
// mean the message the person read first stops working.
func TestAskingForAnotherCodeRetiresTheFirst(t *testing.T) {
	u := phoneUser()
	n := &mockNotifier{}
	repo, _, svc := newPhoneSvc(t, u, n)
	ctx := context.Background()

	if err := svc.RequestPhoneCode(ctx, u.ID, "+385912345678"); err != nil {
		t.Fatalf("first request: %v", err)
	}
	first := n.phoneCode[0]
	// Backdate the stored code so the per-minute limit does not refuse the second
	// request: that limit is about spending money, not about what is being tested.
	repo.tokens[0].CreatedAt = time.Now().UTC().Add(-2 * time.Minute)
	if err := svc.RequestPhoneCode(ctx, u.ID, "+385912345678"); err != nil {
		t.Fatalf("second request: %v", err)
	}
	second := n.phoneCode[1]
	if first == second {
		t.Skip("the two codes collided by chance; the assertions below need them to differ")
	}

	if _, err := svc.VerifyPhoneCode(ctx, u.ID, "+385912345678", first); err == nil {
		t.Fatal("the retired code still works")
	}
	if _, err := svc.VerifyPhoneCode(ctx, u.ID, "+385912345678", second); err != nil {
		t.Fatalf("the newest code must be the one that works: %v", err)
	}
}

// TestAnExpiredOrUnknownCodeIsTheSameSentence: expired, never asked for, and
// already spent are one answer, because telling them apart tells a guesser which
// guess was closest.
func TestAnExpiredOrUnknownCodeIsTheSameSentence(t *testing.T) {
	u := phoneUser()
	repo := &mockRepo{userByID: u, writeUser: u, tokens: []*model.AuthToken{{
		ID: "t-1", UserID: u.ID, Purpose: model.TokenPurposeVerifyPhone, Phone: "+385912345678",
		TokenHash: "$2a$10$abcdefghijklmnopqrstuv", // never matches anything
		ExpiresAt: time.Now().UTC().Add(-time.Minute), CreatedAt: time.Now().UTC().Add(-11 * time.Minute),
	}}}
	svc := newSvcWithNotifier(repo, &mockPub{}, &mockNotifier{})
	ctx := context.Background()

	_, expired := svc.VerifyPhoneCode(ctx, u.ID, "+385912345678", "123456")
	_, unknown := svc.VerifyPhoneCode(ctx, u.ID, "+385999999999", "123456")
	if expired == nil || unknown == nil {
		t.Fatalf("expired = %v, unknown = %v", expired, unknown)
	}
	if expired.Error() != unknown.Error() {
		t.Fatalf("the two refusals differ: %q vs %q", expired, unknown)
	}
}

// TestTheSameNumberCannotBePumpedForMessages: this endpoint spends money, so a
// second request inside the minute is refused — and sends nothing.
func TestTheSameNumberCannotBePumpedForMessages(t *testing.T) {
	u := phoneUser()
	n := &mockNotifier{}
	_, _, svc := newPhoneSvc(t, u, n)
	ctx := context.Background()

	if err := svc.RequestPhoneCode(ctx, u.ID, "+385912345678"); err != nil {
		t.Fatalf("first request: %v", err)
	}
	err := svc.RequestPhoneCode(ctx, u.ID, "+385912345678")
	if err == nil {
		t.Fatal("a second message inside the minute must be refused")
	}
	if len(n.phoneTo) != 1 {
		t.Fatalf("messages = %d, want 1: a refused request must cost nothing", len(n.phoneTo))
	}
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.HTTPStatus() != 409 {
		t.Fatalf("err = %v, want a 409 the page can show", err)
	}
}

// TestAnAlreadyVerifiedNumberIsAConflict: nothing to prove, and no message sent.
func TestAnAlreadyVerifiedNumberIsAConflict(t *testing.T) {
	verified := time.Now().UTC()
	u := phoneUser()
	u.Phone = "+385912345678"
	u.PhoneVerifiedAt = &verified
	n := &mockNotifier{}
	_, _, svc := newPhoneSvc(t, u, n)

	err := svc.RequestPhoneCode(context.Background(), u.ID, "+385 91 234 5678")
	if err == nil {
		t.Fatal("asking to verify an already-verified number is a conflict")
	}
	if len(n.phoneTo) != 0 {
		t.Fatalf("messages = %d, want 0", len(n.phoneTo))
	}
	// A DIFFERENT number on the same account is a normal request.
	if err := svc.RequestPhoneCode(context.Background(), u.ID, "+385919999999"); err != nil {
		t.Fatalf("a new number must be verifiable: %v", err)
	}
}

// TestAnUnusableNumberIsRefusedBeforeAnythingIsSent: normalization is the
// domain rule, and a number that cannot be dialled must not cost a message.
func TestAnUnusableNumberIsRefusedBeforeAnythingIsSent(t *testing.T) {
	u := phoneUser()
	n := &mockNotifier{}
	repo, _, svc := newPhoneSvc(t, u, n)

	for _, bad := range []string{"", "091 234 5678", "not a number", "+385 91 234 56789012345"} {
		if err := svc.RequestPhoneCode(context.Background(), u.ID, bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
	if len(n.phoneTo) != 0 || len(repo.tokens) != 0 {
		t.Fatal("nothing may be minted or sent for a number that cannot be dialled")
	}
}

// TestAFailedSendIsReported: a code that was never delivered must not look like
// a success, or the person waits for a message that does not exist.
func TestAFailedSendIsReported(t *testing.T) {
	u := phoneUser()
	n := &mockNotifier{err: errors.New("gateway is down")}
	_, _, svc := newPhoneSvc(t, u, n)

	if err := svc.RequestPhoneCode(context.Background(), u.ID, "+385912345678"); err == nil {
		t.Fatal("a failed send must be an error")
	}
}

// TestAVerifyWithoutASessionIsNotFound: the handler gates on the JWT, and the
// service still refuses an account it cannot find rather than writing to nobody.
func TestAVerifyWithoutASessionIsNotFound(t *testing.T) {
	repo := &mockRepo{}
	svc := newSvcWithNotifier(repo, &mockPub{}, &mockNotifier{})
	if _, err := svc.VerifyPhoneCode(context.Background(), "ghost", "+385912345678", "123456"); err == nil {
		t.Fatal("an unknown account must be a 404, not a silent success")
	}
}
