// Package service implements the auth business logic: registration, login,
// token refresh, and user lookup.
package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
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
	// sales.confirmed consumer fills (RecordVerifiedSale is its write half; the
	// consumer holds the repository directly, because the DISTINCT-buyer rule
	// is the table's primary key and not a decision this service makes).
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

// Service orchestrates auth flows.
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

// Notifier asks the notification service to send the transactional letters
// (verification, reset, address change). It is an interface so the service
// tests can assert on what was requested without a Kafka broker — and so the
// decision about WHICH letter somebody gets stays in this service, where the
// tokens and their purposes live.
//
// The userID travels with every letter: it is what the delivery log is keyed
// by, and what makes "what did we send this person" a question with an answer.
type Notifier interface {
	VerifyEmail(ctx context.Context, userID, to, name, token string) error
	ResetPassword(ctx context.Context, userID, to, name, token string) error
	ChangeEmail(ctx context.Context, userID, to, name, token string) error
	WrongProvider(ctx context.Context, userID, to, name, provider string) error
	// VerifyPhone sends a 6-digit code by SMS. It is a code rather than a link
	// because the message arrives on the device it is proving.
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
// role. The role is derived at token issuance, not stored.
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

// providerTaken is the D10 refusal for a provider identity that already belongs
// to somebody else: explicit linking never merges accounts.
func providerTaken(provider string) *sharederrors.AppError {
	return sharederrors.ErrConflictMsg("Ovaj " + providerName(provider) + " račun je već povezan s drugim korisnikom.")
}

// providerDifferent refuses a second identity for a provider the account
// already uses: replacing it silently would change which account signs in.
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
		// the address yet. The account works immediately (browsing, reading), and
		// the two writes that attract abuse — publishing and messaging — are
		// gated until the link is opened.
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

	// Find the account linked to this provider account.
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

// createOAuthUser creates a user from a verified provider identity. If the
// email already belongs to a password-registered account (or the other
// provider), the provider ID is linked to that account instead of creating a
// duplicate.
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
	// The display e-mail and the link timestamp are written with the identity:
	// they are what the settings page shows for a connected account, and a new
	// OAuth signup would otherwise sit at NULL until the next restart ran the
	// schema backfill.
	// The provider asserted the address AND that it is verified (the verifier
	// refuses anything else), so this account is verified by construction — which
	// is what makes "no verification needed with Google" true in the data and not
	// only in the UI.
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
// re-derived from the user's email so a newly added admin email promotes on
// the next refresh (no DB hit for account_type? there is — we load the user).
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
	// A password reset bumps token_version, which retires every token issued
	// before it. Checking here (and NOT in the gateway or in each service) is the
	// deliberate trade: a stolen access token survives at most its 15-minute
	// life, and no authenticated request pays for a database read.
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
// absent and zero are different things on a settings screen: nil means "this
// section did not touch it" and "" for phone means "clear it". It returns the
// user as it now stands so the caller can answer with the fresh profile.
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

// UpdatePassword sets or replaces the account password. The current password is
// required only once there IS one: an OAuth-only account setting its first
// password ("Postavi lozinku") has nothing to prove, and demanding one would
// make the account unable to ever gain a password.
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
// Unlike the login path (createOAuthUser, where joining an account you can
// already sign into is the intent), this NEVER merges accounts: D10 requires the
// identity to be free and forbids replacing a different identity for the same
// provider.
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
		// never reach the UNIQUE column: '' is a value to Postgres, so the
		// second such link would collide with the first instead of being an
		// obvious failure.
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
	// proof of that mailbox: the verifier refuses any identity the provider does
	// not mark verified, and Google or Facebook saying "this person controls
	// ana@example.com" answers exactly the question the verification link asks.
	// Without this, somebody who signed up by e-mail and then connected Google
	// would keep being nagged to confirm an address they demonstrably control.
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

// UnlinkProvider detaches a provider from the signed-in account and clears its
// display e-mail and timestamp with it. Removing the LAST sign-in method is
// refused (D10): a misclick there locks the user out of their own account, and
// no support tool in this stack could undo it.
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

// GetSellerProfile is the public seller card behind GET /api/v1/sellers/{id} —
// the only cross-user read in the product, reached by visitors without a
// session. It hands back the buyer-facing view, which cannot carry an e-mail and
// omits the phone unless the seller published it.
//
// verified_sales is read from the projection table and is the number of
// DISTINCT buyers who confirmed a sale with this seller — not the number of
// sales, and not the number of events that arrived. A failed count is an error,
// not a zero: this number is a seller's reputation, and answering 0 because a
// query broke would quietly call an established seller brand new.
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

// --- e-mail verification, password resets and address changes ---------------
//
// The shape of all three: the service mints a one-time token, mails a link, and
// spends the token when the link comes back. The token itself never touches the
// database (only its SHA-256 does), it is single-use, it expires, and issuing a
// new one kills the previous one for that purpose.

const (
	// How long each link lives. Verification is a "when you get to it" action;
	// a reset link is a live credential, so it is minutes.
	verifyTokenTTL = 24 * time.Hour
	resetTokenTTL  = 30 * time.Minute
	changeTokenTTL = 24 * time.Hour

	// Rate limits, per address, counted from the tokens themselves: no extra
	// table, and an expired window is just a WHERE clause.
	resendPerMinute = 1
	resendPerDay    = 5
	forgotPerHour   = 3
)

// normalizeEmail is the single place an address is canonicalized: trimmed and
// lower-cased, so "Ana@Example.hr" and "ana@example.hr" are one account and not
// two (the column is UNIQUE, but compared byte for byte).
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// validEmail is the address check, and it is deliberately a PARSER rather than a
// substring search. "contains an @" accepted "ana@example.com\r\nBcc:
// victim@x.com", which is a header injection waiting for a letter to be written:
// the mailer now refuses such a recipient, so the account would simply never
// receive its verification link, with nothing on screen to explain why.
//
// Compared against the parsed address rather than merely parsed, so a display
// form ("Ana <ana@example.com>") is rejected too — this field holds an address,
// not a mailbox. Surrounding whitespace is already gone by the time this runs.
func validEmail(email string) bool {
	a, err := mail.ParseAddress(email)
	return err == nil && a.Address == email
}

// errBadToken is the ONE sentence every unusable link gets. Saying which part
// failed (unknown? used? expired?) tells an attacker which of their guesses was
// closest, and tells a legitimate visitor nothing they can act on.
var errBadToken = sharederrors.ErrInvalidInput("poveznica je istekala ili je već iskorištena")

// issueToken mints a token for a purpose, stores its hash, and returns the
// plaintext — which exists from here to the letter and nowhere else.
func (s *Service) issueToken(ctx context.Context, userID, purpose, email string, ttl time.Duration) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	if err := s.repo.CreateToken(ctx, &model.AuthToken{
		ID:        idgen.NewID(),
		UserID:    userID,
		Purpose:   purpose,
		TokenHash: hex.EncodeToString(sum[:]),
		Email:     email,
		ExpiresAt: time.Now().UTC().Add(ttl),
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		return "", err
	}
	return token, nil
}

// spendToken looks a token up, checks it is still usable, marks it used and
// returns it. The mark is a guarded UPDATE, so two clicks on one link cannot
// both succeed.
func (s *Service) spendToken(ctx context.Context, purpose, token string) (*model.AuthToken, error) {
	sum := sha256.Sum256([]byte(token))
	t, err := s.repo.TokenByHash(ctx, hex.EncodeToString(sum[:]))
	if err != nil {
		return nil, err
	}
	if t == nil || t.Purpose != purpose || !t.Usable(time.Now().UTC()) {
		return nil, errBadToken
	}
	ok, err := s.repo.ConsumeToken(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errBadToken
	}
	return t, nil
}

// sendVerification mints a fresh verification token and mails it. Best-effort by
// design: the account exists either way, and a failed send is a letter the
// person can ask for again rather than a registration that half-happened.
func (s *Service) sendVerification(ctx context.Context, u *model.User) {
	token, err := s.issueToken(ctx, u.ID, model.TokenPurposeVerifyEmail, u.Email, verifyTokenTTL)
	if err != nil {
		s.logger.Error("issue verification token", "user_id", u.ID, "error", err)
		return
	}
	if s.notifier == nil {
		return
	}
	if err := s.notifier.VerifyEmail(ctx, u.ID, u.Email, u.Name, token); err != nil {
		s.logger.Error("send verification letter", "user_id", u.ID, "error", err)
	}
}

// VerifyEmail confirms an address from a mailed link. It publishes users.updated
// because the account's state genuinely changed.
func (s *Service) VerifyEmail(ctx context.Context, token string) (*model.User, error) {
	t, err := s.spendToken(ctx, model.TokenPurposeVerifyEmail, token)
	if err != nil {
		return nil, err
	}
	u, err := s.repo.MarkEmailVerified(ctx, t.UserID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publishUpdated(ctx, u)
	return u, nil
}

// ResendVerification mails another link, at most once a minute and five times a
// day. The limits are checked BEFORE minting, so a refused request costs nothing.
func (s *Service) ResendVerification(ctx context.Context, userID string) error {
	u, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if u == nil {
		return sharederrors.ErrNotFound
	}
	if u.EmailVerified() {
		// Nothing to do, and saying so is kinder than sending a pointless letter.
		return sharederrors.ErrConflictMsg("e-pošta je već potvrđena")
	}
	now := time.Now().UTC()
	minute, err := s.repo.CountTokensSince(ctx, u.Email, model.TokenPurposeVerifyEmail, now.Add(-time.Minute))
	if err != nil {
		return err
	}
	day, err := s.repo.CountTokensSince(ctx, u.Email, model.TokenPurposeVerifyEmail, now.Add(-24*time.Hour))
	if err != nil {
		return err
	}
	if minute >= resendPerMinute || day >= resendPerDay {
		return sharederrors.ErrConflictMsg("link je već poslan — provjerite e-poštu i pokušajte ponovno za koju minutu")
	}
	s.sendVerification(ctx, u)
	return nil
}

// ForgotPassword mails a reset link to a password account.
//
// It NEVER reports whether the address exists: the handler answers 202 whatever
// happens here, and the only difference an outsider could measure is whether a
// letter arrives. A Google-only account gets a different letter explaining why
// there is no reset link, which is useful to its owner and useless to a guesser.
func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	u, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		return err
	}
	if u == nil {
		return nil
	}
	hour, err := s.repo.CountTokensSince(ctx, u.Email, model.TokenPurposeResetPassword, time.Now().UTC().Add(-time.Hour))
	if err != nil {
		return err
	}
	if hour >= forgotPerHour {
		// Rate-limited: still silent, still 202 — otherwise the limit itself
		// becomes the oracle that says the address exists.
		return nil
	}
	if s.notifier == nil {
		return nil
	}
	if u.PasswordHash == "" {
		provider := "Google"
		if u.GoogleID == "" {
			provider = "Facebook"
		}
		return s.notifier.WrongProvider(ctx, u.ID, u.Email, u.Name, provider)
	}
	token, err := s.issueToken(ctx, u.ID, model.TokenPurposeResetPassword, u.Email, resetTokenTTL)
	if err != nil {
		return err
	}
	return s.notifier.ResetPassword(ctx, u.ID, u.Email, u.Name, token)
}

// ResetPassword sets a new password from a mailed link and bumps token_version,
// which is what ends every other session (checked at refresh, not on every
// request — see the plan).
func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	if len(password) < minPasswordChars {
		return sharederrors.ErrInvalidInput("password must be at least 8 characters")
	}
	t, err := s.spendToken(ctx, model.TokenPurposeResetPassword, token)
	if err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	u, err := s.repo.SetPasswordHash(ctx, t.UserID, string(hash))
	if err != nil {
		return err
	}
	if u == nil {
		return sharederrors.ErrNotFound
	}
	// A reset proves control of the mailbox: it is as good as a verification.
	if !u.EmailVerified() {
		if u, err = s.repo.MarkEmailVerified(ctx, u.ID); err != nil {
			return err
		}
	}
	s.publishUpdated(ctx, u)
	return nil
}

// RequestEmailChange records an address change and mails the NEW address. The
// account keeps using the old one until that link is opened, so a typo cannot
// lock anybody out. The current password is required when there is one.
func (s *Service) RequestEmailChange(ctx context.Context, userID, newEmail, password string) (*model.User, error) {
	newEmail = strings.ToLower(strings.TrimSpace(newEmail))
	if !validEmail(newEmail) {
		return nil, sharederrors.ErrInvalidInput("email is required and must be valid")
	}
	u, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, sharederrors.ErrNotFound
	}
	if u.PasswordHash != "" && bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		return nil, sharederrors.ErrInvalidInput("lozinka nije ispravna")
	}
	if newEmail == u.Email {
		return nil, sharederrors.ErrInvalidInput("to je već vaša adresa")
	}
	// Taken by somebody else? Ask the repository, which is the authority (the
	// UNIQUE constraint) — and say so plainly, because "this address is already
	// in use" is the one thing a person needs to know.
	if other, err := s.repo.GetUserByEmail(ctx, newEmail); err != nil {
		return nil, err
	} else if other != nil {
		return nil, sharederrors.ErrConflictMsg("ta adresa je već povezana s drugim računom")
	}
	token, err := s.issueToken(ctx, u.ID, model.TokenPurposeChangeEmail, newEmail, changeTokenTTL)
	if err != nil {
		return nil, err
	}
	updated, err := s.repo.SetPendingEmail(ctx, u.ID, newEmail)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, sharederrors.ErrNotFound
	}
	if s.notifier != nil {
		if err := s.notifier.ChangeEmail(ctx, u.ID, newEmail, u.Name, token); err != nil {
			s.logger.Error("send change-address letter", "user_id", u.ID, "error", err)
		}
	}
	return updated, nil
}

// ConfirmEmailChange applies the pending address. It re-checks that the address
// is still free: between the request and the click, somebody else may have taken
// it — and the UNIQUE constraint would otherwise fail deep in a driver error.
func (s *Service) ConfirmEmailChange(ctx context.Context, token string) (*model.User, error) {
	t, err := s.spendToken(ctx, model.TokenPurposeChangeEmail, token)
	if err != nil {
		return nil, err
	}
	if other, err := s.repo.GetUserByEmail(ctx, t.Email); err != nil {
		return nil, err
	} else if other != nil && other.ID != t.UserID {
		return nil, sharederrors.ErrConflictMsg("ta adresa je u međuvremenu povezana s drugim računom")
	}
	u, err := s.repo.ApplyPendingEmail(ctx, t.UserID, t.Email)
	if err != nil {
		return nil, err
	}
	if u == nil {
		// The pending address was replaced or cleared meanwhile: the link is
		// simply stale, which is the same answer as any other unusable link.
		return nil, errBadToken
	}
	s.publishUpdated(ctx, u)
	return u, nil
}
