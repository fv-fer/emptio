// Package service implements the auth business logic: registration, login, token
// refresh, the e-mail and phone verification flows, and account settings.
package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/fv-fer/emptio/services/auth-service/internal/oauth"
	"golang.org/x/crypto/bcrypt"
)

// Repository persists users.
type Repository interface {
	CreateUser(ctx context.Context, u *model.User) error
	GetUserByEmail(ctx context.Context, email string) (*model.User, error)
	GetUserByID(ctx context.Context, id string) (*model.User, error)
	GetUserByGoogleID(ctx context.Context, googleID string) (*model.User, error)
	GetUserByFacebookID(ctx context.Context, facebookID string) (*model.User, error)
	LinkProvider(ctx context.Context, email, provider, providerID string, linkedAt time.Time) error
	UpdateProfile(ctx context.Context, id string, name, phone *string, showPhone *bool) (*model.User, error)
	UpdatePassword(ctx context.Context, id, passwordHash string) error
	SetProviderLink(ctx context.Context, id, provider, providerID, email string, linkedAt time.Time) (*model.User, error)
	ClearProviderLink(ctx context.Context, id, provider string) (*model.User, error)
	// VerifiedSaleCount is the read half of the verified-sales projection the
	// sales.confirmed consumer fills; the consumer holds the repository directly,
	// because the DISTINCT-buyer rule is the table's primary key.
	VerifiedSaleCount(ctx context.Context, sellerID string) (int, error)
	// One-time tokens: verification links, password resets, address changes.
	// The service mints the token and keeps the plaintext; the repository only
	// ever sees its SHA-256.
	CreateToken(ctx context.Context, t *model.AuthToken) error
	TokenByHash(ctx context.Context, hash string) (*model.AuthToken, error)
	ConsumeToken(ctx context.Context, id string) (bool, error)
	CountTokensSince(ctx context.Context, email, purpose string, since time.Time) (int, error)
	// The phone-code flow: a bcrypt hash cannot be looked up, so the live code is
	// found by (user, number), failures are counted in SQL, the rate limit is per
	// NUMBER, and verification writes the number and its timestamp together.
	LivePhoneToken(ctx context.Context, userID, phone string) (*model.AuthToken, error)
	FailPhoneToken(ctx context.Context, id string) (int, error)
	CountPhoneCodesSince(ctx context.Context, phone string, since time.Time) (int, error)
	MarkPhoneVerified(ctx context.Context, userID, phone string) (*model.User, error)
	MarkEmailVerified(ctx context.Context, userID string) (*model.User, error)
	SetPasswordHash(ctx context.Context, userID, hash string) (*model.User, error)
	SetPendingEmail(ctx context.Context, userID, email string) (*model.User, error)
	ApplyPendingEmail(ctx context.Context, userID, email string) (*model.User, error)
}

// OAuthVerifier validates provider access tokens and returns the verified
// identity. Implemented by internal/oauth for Google/Facebook; tests mock it.
type OAuthVerifier interface {
	Verify(ctx context.Context, provider, accessToken string) (oauth.Identity, error)
}

// Publisher emits auth-domain events to Kafka.
type Publisher interface {
	PublishCreated(ctx context.Context, evt model.UserEvent) error
	// PublishUpdated carries a committed profile/phone/provider change to
	// users.updated, so a consumer (the seller data in the search index is the
	// next one) sees account changes without polling.
	PublishUpdated(ctx context.Context, evt model.UserEvent) error
}

// Deps is everything the service needs. A struct rather than a parameter list
// because the list kept growing and two of these are strings that read the same
// at the call site (jwtSecret, adminEmails — a swap would have been silent).
type Deps struct {
	Repo     Repository
	Pub      Publisher
	Verifier OAuthVerifier
	Notifier Notifier
	Logger   *slog.Logger
	// JWTSecret signs access and refresh tokens.
	JWTSecret string
	// AdminEmails is the comma-separated ADMIN_EMAILS list: the role is derived
	// from the address at issue time.
	AdminEmails string
}

// Notifier asks the notification service to send the transactional letters (verification,
// reset, address change, phone code). An interface so the tests can assert on what was
// requested without a Kafka broker, and so the WHICH-letter decision stays here.
type Notifier interface {
	VerifyEmail(ctx context.Context, userID, to, name, token string) error
	ResetPassword(ctx context.Context, userID, to, name, token string) error
	ChangeEmail(ctx context.Context, userID, to, name, token string) error
	WrongProvider(ctx context.Context, userID, to, name, provider string) error
	// VerifyPhone sends a 6-digit code by SMS. A code rather than a link, because
	// the message arrives on the device it is proving.
	VerifyPhone(ctx context.Context, userID, to, name, code string) error
}

type Service struct {
	repo        Repository
	pub         Publisher
	verifier    OAuthVerifier
	notifier    Notifier
	logger      *slog.Logger
	jwtSecret   string
	adminEmails map[string]bool
}

// New builds the service. adminEmails is the comma-separated ADMIN_EMAILS
// config (may be empty); a user whose email is in the set is issued an admin
// role, derived at token issuance rather than stored.
func New(d Deps) *Service {
	set := map[string]bool{}
	for _, e := range strings.Split(d.AdminEmails, ",") {
		if e = strings.TrimSpace(strings.ToLower(e)); e != "" {
			set[e] = true
		}
	}
	return &Service{
		repo: d.Repo, pub: d.Pub, verifier: d.Verifier, notifier: d.Notifier,
		logger: d.Logger, jwtSecret: d.JWTSecret, adminEmails: set,
	}
}

// roleFor derives the JWT role from the user's email: admin when the email is
// in ADMIN_EMAILS, user otherwise. Re-login promotes/demotes.
func (s *Service) roleFor(email string) string {
	if s.adminEmails[strings.ToLower(email)] {
		return sharedauth.RoleAdmin
	}
	return sharedauth.RoleUser
}

// accountTypeFor validates and normalizes account_type (person|business).
func accountTypeFor(accountType string) string {
	if accountType == "" {
		return sharedauth.AccountTypePerson
	}
	if accountType == sharedauth.AccountTypePerson || accountType == sharedauth.AccountTypeBusiness {
		return accountType
	}
	return "" // invalid → caller rejects
}

var errUnauthorized = &sharederrors.AppError{
	Code:    "unauthorized",
	Message: "invalid email or password",
	Status:  http.StatusUnauthorized,
}

// errInvalidProviderToken is the 401 for a provider that refused the access
// token handed to the link endpoint — "invalid email or password" would be a
// lie about what failed.
var errInvalidProviderToken = &sharederrors.AppError{
	Code:    "unauthorized",
	Message: "invalid oauth token",
	Status:  http.StatusUnauthorized,
}

// errCurrentPassword is the 401 for a password change whose current password is
// missing or wrong. Both cases answer the same thing: the request did not prove
// it may replace the password.
var errCurrentPassword = &sharederrors.AppError{
	Code:    "unauthorized",
	Message: "current password is incorrect",
	Status:  http.StatusUnauthorized,
}

// Settings bounds. Name length is counted in runes, not bytes: Croatian names
// carry diacritics and a 4-letter "Šimun" is 6 bytes.
const (
	minPasswordChars = 8
	maxNameChars     = 120
)

// validProvider reports whether provider is one this service can link.
func validProvider(provider string) bool {
	return provider == "google" || provider == "facebook"
}

// providerName is the provider as the user reads it. The sentences below are
// shown verbatim on the settings page, so they are Croatian while validation
// messages stay English like the rest of the repo.
func providerName(provider string) string {
	if provider == "google" {
		return "Google"
	}
	return "Facebook"
}

// providerTaken is the refusal for a provider identity that already belongs to somebody
// else: explicit linking never merges accounts.
func providerTaken(provider string) *sharederrors.AppError {
	return sharederrors.ErrConflictMsg("Ovaj " + providerName(provider) + " račun je već povezan s drugim korisnikom.")
}

// providerDifferent refuses a second identity for a provider the account already uses:
// replacing it silently would change which account signs in.
func providerDifferent(provider string) *sharederrors.AppError {
	return sharederrors.ErrConflictMsg("Već imate povezan " + providerName(provider) +
		" račun. Odvojite ga prije povezivanja drugog.")
}

// linkedProviderID returns the identity linked for provider, or "" when that
// provider is not connected — the one place that knows the two links live in two
// column pairs.
func linkedProviderID(u *model.User, provider string) string {
	switch provider {
	case "google":
		return u.GoogleID
	case "facebook":
		return u.FacebookID
	default:
		return ""
	}
}

// Register validates input, creates the user (bcrypt-hashed password), emits a
// users.created event (best-effort), and issues the token pair. accountType is
// person|business; empty defaults to person.
func (s *Service) Register(ctx context.Context, email, password, name, accountType string) (*model.User, model.Tokens, error) {
	if !validEmail(normalizeEmail(email)) {
		return nil, model.Tokens{}, sharederrors.ErrInvalidInput("email is required and must be valid")
	}
	if len(password) < minPasswordChars {
		return nil, model.Tokens{}, sharederrors.ErrInvalidInput("password must be at least 8 characters")
	}
	if name == "" {
		return nil, model.Tokens{}, sharederrors.ErrInvalidInput("name is required")
	}
	accountType = accountTypeFor(accountType)
	if accountType == "" {
		return nil, model.Tokens{}, sharederrors.ErrInvalidInput("account_type must be person or business")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, model.Tokens{}, err
	}

	u := &model.User{
		ID:           idgen.NewID(),
		Email:        normalizeEmail(email),
		PasswordHash: string(hash),
		Name:         name,
		AccountType:  accountType,
		CreatedAt:    time.Now().UTC(),
		// EmailVerifiedAt stays NULL: an e-mail signup has proved nothing about
		// the address yet. The account works immediately; the two writes that
		// attract abuse, publishing and messaging, are gated until the link.
	}
	if err := s.repo.CreateUser(ctx, u); err != nil {
		// Duplicate email surfaces as sharederrors.ErrConflict from the repo.
		return nil, model.Tokens{}, err
	}

	// Publish-after-commit: a failed publish is logged, never fatal.
	if err := s.pub.PublishCreated(ctx, eventFor(u)); err != nil {
		s.logger.Error("publish user created", "user_id", u.ID, "error", err)
	}

	// The letter is best-effort: the account exists either way, and "send it
	// again" is one click away on the banner.
	s.sendVerification(ctx, u)

	access, refresh, err := sharedauth.GenerateTokensVersioned(s.jwtSecret, u.ID, s.roleFor(u.Email), u.AccountType, u.EmailVerified(), u.TokenVersion)
	if err != nil {
		return nil, model.Tokens{}, err
	}
	return u, model.Tokens{AccessToken: access, RefreshToken: refresh}, nil
}

// Login verifies the credentials and issues a token pair.
func (s *Service) Login(ctx context.Context, email, password string) (*model.User, model.Tokens, error) {
	// The same canonical form registration stores: addresses are compared byte for
	// byte by a UNIQUE column, so a lookup that does not normalize is a lookup
	// that fails for anybody who capitalizes differently than they signed up.
	u, err := s.repo.GetUserByEmail(ctx, normalizeEmail(email))
	if err != nil {
		return nil, model.Tokens{}, err
	}
	if u == nil {
		return nil, model.Tokens{}, errUnauthorized
	}
	if u.PasswordHash == "" {
		// OAuth-only account (or provider-linked without a password): no
		// password was ever set, so password login cannot succeed.
		return nil, model.Tokens{}, errUnauthorized
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return nil, model.Tokens{}, errUnauthorized
	}

	access, refresh, err := sharedauth.GenerateTokensVersioned(s.jwtSecret, u.ID, s.roleFor(u.Email), u.AccountType, u.EmailVerified(), u.TokenVersion)
	if err != nil {
		return nil, model.Tokens{}, err
	}
	return u, model.Tokens{AccessToken: access, RefreshToken: refresh}, nil
}

// OAuthLogin verifies a provider access token, finds the linked user (creating
// one on first login), and issues a token pair.
func (s *Service) OAuthLogin(ctx context.Context, provider, accessToken string) (*model.User, model.Tokens, error) {
	if accessToken == "" {
		return nil, model.Tokens{}, sharederrors.ErrInvalidInput("access_token is required")
	}
	ident, err := s.verifier.Verify(ctx, provider, accessToken)
	if err != nil {
		return nil, model.Tokens{}, errUnauthorized
	}

	u, err := s.userByProviderID(ctx, provider, ident.ProviderID)
	if err != nil {
		return nil, model.Tokens{}, err
	}
	if u == nil {
		u, err = s.createOAuthUser(ctx, ident)
		if err != nil {
			return nil, model.Tokens{}, err
		}
	}

	access, refresh, err := sharedauth.GenerateTokensVersioned(s.jwtSecret, u.ID, s.roleFor(u.Email), u.AccountType, u.EmailVerified(), u.TokenVersion)
	if err != nil {
		return nil, model.Tokens{}, err
	}
	return u, model.Tokens{AccessToken: access, RefreshToken: refresh}, nil
}

// createOAuthUser creates a user from a verified provider identity. If the email
// already belongs to a password-registered account (or the other provider), the
// provider ID is linked to that account instead of creating a duplicate.
func (s *Service) createOAuthUser(ctx context.Context, ident oauth.Identity) (*model.User, error) {
	if ident.Email == "" {
		return nil, sharederrors.ErrInvalidInput("provider account has no email")
	}
	now := time.Now().UTC()
	u := &model.User{
		ID:          idgen.NewID(),
		Email:       ident.Email,
		Name:        ident.Name,
		AccountType: sharedauth.AccountTypePerson,
		CreatedAt:   now,
	}
	// The display e-mail and the link timestamp are written with the identity: the
	// settings page shows them, and a new OAuth signup would otherwise sit at NULL.
	// The provider asserted the address AND that it is verified (the verifier refuses
	// anything else), so this account is verified by construction.
	u.EmailVerifiedAt = &now
	if ident.Provider == "google" {
		u.GoogleID = ident.ProviderID
		u.GoogleEmail = ident.Email
		u.GoogleLinkedAt = &now
	} else {
		u.FacebookID = ident.ProviderID
		u.FacebookEmail = ident.Email
		u.FacebookLinkedAt = &now
	}
	err := s.repo.CreateUser(ctx, u)
	if errors.Is(err, sharederrors.ErrConflict) {
		// Email already exists: link this provider to the existing account.
		existing, getErr := s.repo.GetUserByEmail(ctx, ident.Email)
		if getErr != nil {
			return nil, getErr
		}
		if existing == nil {
			return nil, sharederrors.ErrConflict
		}
		if err := s.repo.LinkProvider(ctx, ident.Email, ident.Provider, ident.ProviderID, now); err != nil {
			return nil, err
		}
		u = existing
		if ident.Provider == "google" {
			u.GoogleID = ident.ProviderID
			u.GoogleEmail = ident.Email
			u.GoogleLinkedAt = &now
		} else {
			u.FacebookID = ident.ProviderID
			u.FacebookEmail = ident.Email
			u.FacebookLinkedAt = &now
		}
		return u, nil
	}
	if err != nil {
		return nil, err
	}

	// Publish-after-commit: a failed publish is logged, never fatal.
	if err := s.pub.PublishCreated(ctx, eventFor(u)); err != nil {
		s.logger.Error("publish user created", "user_id", u.ID, "error", err)
	}
	return u, nil
}

// Refresh validates the refresh token and rotates the token pair. The role is
// re-derived from the user's email, so a newly added admin email promotes on the
// next refresh.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (model.Tokens, error) {
	userID, err := sharedauth.ValidateToken(s.jwtSecret, refreshToken, sharedauth.TokenRefresh)
	if err != nil {
		return model.Tokens{}, errUnauthorized
	}
	u, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return model.Tokens{}, err
	}
	if u == nil {
		return model.Tokens{}, errUnauthorized
	}
	// A password reset bumps token_version, which retires every token issued before
	// it. Checking here — and NOT in the gateway or in each service — is the
	// deliberate trade: a stolen access token survives at most its 15-minute life,
	// and no authenticated request pays for a database read.
	if fromToken, err := sharedauth.ValidateUser(s.jwtSecret, refreshToken, sharedauth.TokenRefresh); err == nil &&
		fromToken.TokenVersion != u.TokenVersion {
		return model.Tokens{}, errUnauthorized
	}
	access, refresh, err := sharedauth.GenerateTokensVersioned(s.jwtSecret, userID, s.roleFor(u.Email), u.AccountType, u.EmailVerified(), u.TokenVersion)
	if err != nil {
		return model.Tokens{}, err
	}
	return model.Tokens{AccessToken: access, RefreshToken: refresh}, nil
}

// GetUserByID returns the user or sharederrors.ErrNotFound.
func (s *Service) GetUserByID(ctx context.Context, id string) (*model.User, error) {
	u, err := s.repo.GetUserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, sharederrors.ErrNotFound
	}
	return u, nil
}

// --- account settings ---

// UpdateProfile applies a partial profile edit. Each field is a pointer because
// absent and zero are different things on a settings screen: nil means "this section
// did not touch it" and "" for phone means "clear it".
func (s *Service) UpdateProfile(ctx context.Context, id string, name, phone *string, showPhone *bool) (*model.User, error) {
	if name == nil && phone == nil && showPhone == nil {
		// A body whose fields are all unknown is a client bug, and answering
		// 200 would hide it behind a save that silently did nothing.
		return nil, sharederrors.ErrInvalidInput("at least one of name, phone, show_phone is required")
	}
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		if trimmed == "" || len([]rune(trimmed)) > maxNameChars {
			return nil, sharederrors.ErrInvalidInput("name must be 1-120 characters")
		}
		name = &trimmed
	}
	if phone != nil {
		// Normalization is the domain rule (model.NormalizePhone): the stored
		// number is what becomes a tel: link and what keeps "+385 91 234-5678"
		// and "+385912345678" from looking like two different sellers.
		normalized, ok := model.NormalizePhone(*phone)
		if !ok {
			return nil, sharederrors.ErrInvalidInput("phone must be an international number such as +385 91 234 5678")
		}
		phone = &normalized
	}
	u, err := s.repo.UpdateProfile(ctx, id, name, phone, showPhone)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publishUpdated(ctx, u)
	return u, nil
}

// UpdatePassword sets or replaces the account password. The current password is required
// only once there IS one: an OAuth-only account setting its first password ("Postavi
// lozinku") has nothing to prove, and demanding one would make it unable to gain one.
func (s *Service) UpdatePassword(ctx context.Context, id, currentPassword, newPassword string) error {
	if len(newPassword) < minPasswordChars {
		return sharederrors.ErrInvalidInput("new_password must be at least 8 characters")
	}
	u, err := s.repo.GetUserByID(ctx, id)
	if err != nil {
		return err
	}
	if u == nil {
		return sharederrors.ErrNotFound
	}
	if u.PasswordHash != "" {
		if currentPassword == "" || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(currentPassword)) != nil {
			return errCurrentPassword
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := s.repo.UpdatePassword(ctx, id, string(hash)); err != nil {
		return err
	}
	// Deliberately no users.updated here: a password is not seller data, and an
	// event would have every consumer rewrite a projection over a change none of
	// them can see.
	return nil
}

// LinkProvider attaches a verified provider identity to the signed-in account.
// Unlike the login path, this NEVER merges accounts: the identity must be free,
// and a different identity for the same provider is refused.
func (s *Service) LinkProvider(ctx context.Context, id, provider, accessToken string) (*model.User, error) {
	if !validProvider(provider) {
		return nil, sharederrors.ErrInvalidInput("provider must be google or facebook")
	}
	if accessToken == "" {
		return nil, sharederrors.ErrInvalidInput("access_token is required")
	}
	ident, err := s.verifier.Verify(ctx, provider, accessToken)
	if err != nil {
		// The provider rejected the token (or could not be reached): nothing is
		// stored, so a forged token cannot attach an identity.
		return nil, errInvalidProviderToken
	}
	if ident.ProviderID == "" {
		// The verifier rejects an identity-less profile, but an empty id must
		// never reach the UNIQUE column: it is a value to Postgres, so the second
		// such link would collide with the first instead of failing obviously.
		return nil, errInvalidProviderToken
	}
	u, err := s.repo.GetUserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, sharederrors.ErrNotFound
	}
	if linked := linkedProviderID(u, provider); linked != "" && linked != ident.ProviderID {
		return nil, providerDifferent(provider)
	}
	owner, err := s.userByProviderID(ctx, provider, ident.ProviderID)
	if err != nil {
		return nil, err
	}
	if owner != nil && owner.ID != id {
		return nil, providerTaken(provider)
	}
	updated, err := s.repo.SetProviderLink(ctx, id, provider, ident.ProviderID, ident.Email, time.Now().UTC())
	if err != nil {
		// The UNIQUE constraint on the identity column is the real authority: a
		// link racing this one loses here, not in the check above.
		if errors.Is(err, sharederrors.ErrConflict) {
			return nil, providerTaken(provider)
		}
		return nil, err
	}
	if updated == nil {
		return nil, sharederrors.ErrNotFound
	}
	// Linking a provider whose VERIFIED address is the account's own address is
	// proof of that mailbox: the verifier refuses any identity the provider does not
	// mark verified. Without this, somebody who signed up by e-mail and then
	// connected Google keeps being nagged to confirm an address they control.
	if !updated.EmailVerified() && ident.Email != "" && strings.EqualFold(ident.Email, updated.Email) {
		verified, err := s.repo.MarkEmailVerified(ctx, updated.ID)
		if err != nil {
			return nil, err
		}
		if verified != nil {
			updated = verified
		}
	}
	s.publishUpdated(ctx, updated)
	return updated, nil
}

// UnlinkProvider detaches a provider and clears its display e-mail and timestamp with it.
// Removing the LAST sign-in method is refused: a misclick there locks the user out of their
// own account, and no support tool in this stack could undo it.
func (s *Service) UnlinkProvider(ctx context.Context, id, provider string) (*model.User, error) {
	if !validProvider(provider) {
		return nil, sharederrors.ErrInvalidInput("provider must be google or facebook")
	}
	u, err := s.repo.GetUserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, sharederrors.ErrNotFound
	}
	if linkedProviderID(u, provider) == "" {
		return nil, sharederrors.ErrConflictMsg(providerName(provider) + " račun nije povezan s vašim profilom.")
	}
	if u.PasswordHash == "" && linkedProviderID(u, otherProvider(provider)) == "" {
		return nil, sharederrors.ErrConflictMsg("Ovo je vaš jedini način prijave. Postavite lozinku ili povežite drugi račun prije odvajanja.")
	}
	updated, err := s.repo.ClearProviderLink(ctx, id, provider)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publishUpdated(ctx, updated)
	return updated, nil
}

// GetSellerProfile is the public seller card behind GET /api/v1/sellers/{id} — the
// only cross-user read in the product, reached by visitors without a session. It hands
// back the buyer-facing view, which cannot carry an e-mail and omits the phone unless
// the seller published it. verified_sales is DISTINCT buyers; a failed count is never 0.
func (s *Service) GetSellerProfile(ctx context.Context, id string) (model.SellerProfile, error) {
	u, err := s.repo.GetUserByID(ctx, id)
	if err != nil {
		return model.SellerProfile{}, err
	}
	if u == nil {
		return model.SellerProfile{}, sharederrors.ErrNotFound
	}
	verifiedSales, err := s.repo.VerifiedSaleCount(ctx, id)
	if err != nil {
		return model.SellerProfile{}, err
	}
	profile := model.NewSellerProfile(u)
	profile.VerifiedSales = verifiedSales
	return profile, nil
}

// otherProvider is the provider a given one is not — used by the last-sign-in
// check, which asks whether ANY other way in remains.
func otherProvider(provider string) string {
	if provider == "google" {
		return "facebook"
	}
	return "google"
}

// userByProviderID returns the owner of a provider identity, or (nil, nil) when
// nothing is linked to it. One place knows which repository lookup belongs to
// which provider.
func (s *Service) userByProviderID(ctx context.Context, provider, providerID string) (*model.User, error) {
	switch provider {
	case "google":
		return s.repo.GetUserByGoogleID(ctx, providerID)
	case "facebook":
		return s.repo.GetUserByFacebookID(ctx, providerID)
	default:
		return nil, sharederrors.ErrInvalidInput("provider must be google or facebook")
	}
}

// eventFor builds the payload users.created and users.updated share, from the
// row as committed.
func eventFor(u *model.User) model.UserEvent {
	return model.UserEvent{
		ID: u.ID, Email: u.Email, Name: u.Name, AccountType: u.AccountType, CreatedAt: u.CreatedAt,
	}
}

// publishUpdated emits users.updated after a committed profile/phone/provider
// change. Publish-after-commit, logged not fatal — the same trade-off as
// users.created: a lost event costs a stale projection, never correctness.
func (s *Service) publishUpdated(ctx context.Context, u *model.User) {
	if err := s.pub.PublishUpdated(ctx, eventFor(u)); err != nil {
		s.logger.Error("publish user updated", "user_id", u.ID, "error", err)
	}
}
