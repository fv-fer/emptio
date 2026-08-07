// Package service implements the auth business logic: registration, login,
// token refresh, and user lookup.
package service

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"golang.org/x/crypto/bcrypt"
)

// Repository persists users.
type Repository interface {
	CreateUser(ctx context.Context, u *model.User) error
	GetUserByEmail(ctx context.Context, email string) (*model.User, error)
	GetUserByID(ctx context.Context, id string) (*model.User, error)
}

// Publisher emits auth-domain events to Kafka.
type Publisher interface {
	PublishCreated(ctx context.Context, evt model.UserEvent) error
}

// Service orchestrates auth flows.
type Service struct {
	repo      Repository
	pub       Publisher
	logger    *slog.Logger
	jwtSecret string
}

// New builds the service.
func New(repo Repository, pub Publisher, logger *slog.Logger, jwtSecret string) *Service {
	return &Service{repo: repo, pub: pub, logger: logger, jwtSecret: jwtSecret}
}

var errUnauthorized = &sharederrors.AppError{
	Code:    "unauthorized",
	Message: "invalid email or password",
	Status:  http.StatusUnauthorized,
}

// Register validates input, creates the user (bcrypt-hashed password), emits a
// users.created event (best-effort), and issues the token pair.
func (s *Service) Register(ctx context.Context, email, password, name string) (*model.User, model.Tokens, error) {
	if email == "" || !strings.Contains(email, "@") {
		return nil, model.Tokens{}, sharederrors.ErrInvalidInput("email is required and must be valid")
	}
	if len(password) < 8 {
		return nil, model.Tokens{}, sharederrors.ErrInvalidInput("password must be at least 8 characters")
	}
	if name == "" {
		return nil, model.Tokens{}, sharederrors.ErrInvalidInput("name is required")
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
		CreatedAt:    time.Now().UTC(),
	}
	if err := s.repo.CreateUser(ctx, u); err != nil {
		// Duplicate email surfaces as sharederrors.ErrConflict from the repo.
		return nil, model.Tokens{}, err
	}

	// Publish-after-commit: a failed publish is logged, never fatal.
	if err := s.pub.PublishCreated(ctx, model.UserEvent{
		ID: u.ID, Email: u.Email, Name: u.Name, CreatedAt: u.CreatedAt,
	}); err != nil {
		s.logger.Error("publish user created", "user_id", u.ID, "error", err)
	}

	access, refresh, err := sharedauth.GenerateTokens(s.jwtSecret, u.ID)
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
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return nil, model.Tokens{}, errUnauthorized
	}

	access, refresh, err := sharedauth.GenerateTokens(s.jwtSecret, u.ID)
	if err != nil {
		return nil, model.Tokens{}, err
	}
	return u, model.Tokens{AccessToken: access, RefreshToken: refresh}, nil
}

// Refresh validates the refresh token and rotates the token pair.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (model.Tokens, error) {
	userID, err := sharedauth.ValidateToken(s.jwtSecret, refreshToken, sharedauth.TokenRefresh)
	if err != nil {
		return model.Tokens{}, errUnauthorized
	}
	access, refresh, err := sharedauth.GenerateTokens(s.jwtSecret, userID)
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
