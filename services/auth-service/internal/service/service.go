// Package service implements the auth business logic: registration, login,
// token refresh, and user lookup.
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
	LinkProvider(ctx context.Context, email, provider, providerID string) error
}

// OAuthVerifier validates provider access tokens and returns the verified
// identity. Implemented by internal/oauth for Google/Facebook; tests mock it.
type OAuthVerifier interface {
	Verify(ctx context.Context, provider, accessToken string) (oauth.Identity, error)
}

// Publisher emits auth-domain events to Kafka.
type Publisher interface {
	PublishCreated(ctx context.Context, evt model.UserEvent) error
}

// Service orchestrates auth flows.
type Service struct {
	repo        Repository
	pub         Publisher
	verifier    OAuthVerifier
	logger      *slog.Logger
	jwtSecret   string
	adminEmails map[string]bool
}

// New builds the service. adminEmails is the comma-separated ADMIN_EMAILS
// config (may be empty); a user whose email is in the set is issued an admin
// role. The role is derived at token issuance, not stored.
func New(repo Repository, pub Publisher, verifier OAuthVerifier, logger *slog.Logger, jwtSecret, adminEmails string) *Service {
	set := map[string]bool{}
	for _, e := range strings.Split(adminEmails, ",") {
		if e = strings.TrimSpace(strings.ToLower(e)); e != "" {
			set[e] = true
		}
	}
	return &Service{repo: repo, pub: pub, verifier: verifier, logger: logger, jwtSecret: jwtSecret, adminEmails: set}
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

// Register validates input, creates the user (bcrypt-hashed password), emits a
// users.created event (best-effort), and issues the token pair. accountType is
// person|business; empty defaults to person.
func (s *Service) Register(ctx context.Context, email, password, name, accountType string) (*model.User, model.Tokens, error) {
	if email == "" || !strings.Contains(email, "@") {
		return nil, model.Tokens{}, sharederrors.ErrInvalidInput("email is required and must be valid")
	}
	if len(password) < 8 {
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
		Email:        email,
		PasswordHash: string(hash),
		Name:         name,
		AccountType:  accountType,
		CreatedAt:    time.Now().UTC(),
	}
	if err := s.repo.CreateUser(ctx, u); err != nil {
		// Duplicate email surfaces as sharederrors.ErrConflict from the repo.
		return nil, model.Tokens{}, err
	}

	// Publish-after-commit: a failed publish is logged, never fatal.
	if err := s.pub.PublishCreated(ctx, model.UserEvent{
		ID: u.ID, Email: u.Email, Name: u.Name, AccountType: u.AccountType, CreatedAt: u.CreatedAt,
	}); err != nil {
		s.logger.Error("publish user created", "user_id", u.ID, "error", err)
	}

	access, refresh, err := sharedauth.GenerateTokens(s.jwtSecret, u.ID, s.roleFor(u.Email), u.AccountType)
	if err != nil {
		return nil, model.Tokens{}, err
	}
	return u, model.Tokens{AccessToken: access, RefreshToken: refresh}, nil
}

// Login verifies the credentials and issues a token pair.
func (s *Service) Login(ctx context.Context, email, password string) (*model.User, model.Tokens, error) {
	u, err := s.repo.GetUserByEmail(ctx, email)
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

	access, refresh, err := sharedauth.GenerateTokens(s.jwtSecret, u.ID, s.roleFor(u.Email), u.AccountType)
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
	var u *model.User
	switch provider {
	case "google":
		u, err = s.repo.GetUserByGoogleID(ctx, ident.ProviderID)
	case "facebook":
		u, err = s.repo.GetUserByFacebookID(ctx, ident.ProviderID)
	}
	if err != nil {
		return nil, model.Tokens{}, err
	}
	if u == nil {
		u, err = s.createOAuthUser(ctx, ident)
		if err != nil {
			return nil, model.Tokens{}, err
		}
	}

	access, refresh, err := sharedauth.GenerateTokens(s.jwtSecret, u.ID, s.roleFor(u.Email), u.AccountType)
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
	u := &model.User{
		ID:          idgen.NewID(),
		Email:       ident.Email,
		Name:        ident.Name,
		AccountType: sharedauth.AccountTypePerson,
		CreatedAt:   time.Now().UTC(),
	}
	if ident.Provider == "google" {
		u.GoogleID = ident.ProviderID
	} else {
		u.FacebookID = ident.ProviderID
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
		if err := s.repo.LinkProvider(ctx, ident.Email, ident.Provider, ident.ProviderID); err != nil {
			return nil, err
		}
		u = existing
		if ident.Provider == "google" {
			u.GoogleID = ident.ProviderID
		} else {
			u.FacebookID = ident.ProviderID
		}
		return u, nil
	}
	if err != nil {
		return nil, err
	}

	// Publish-after-commit: a failed publish is logged, never fatal.
	if err := s.pub.PublishCreated(ctx, model.UserEvent{
		ID: u.ID, Email: u.Email, Name: u.Name, AccountType: u.AccountType, CreatedAt: u.CreatedAt,
	}); err != nil {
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
	access, refresh, err := sharedauth.GenerateTokens(s.jwtSecret, userID, s.roleFor(u.Email), u.AccountType)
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
