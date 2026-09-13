// Package auth provides JWT access/refresh token generation, validation, and
// HTTP middleware that injects the authenticated user (ID + role + account
// type) into the request context.
package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/fv-fer/emptio/internal/pkg/httphelper"
	"github.com/golang-jwt/jwt/v5"
)

const (
	AccessTTL  = 15 * time.Minute
	RefreshTTL = 7 * 24 * time.Hour
)

// Roles and account types carried in the JWT.
const (
	RoleUser  = "user"
	RoleAdmin = "admin"

	AccountTypePerson   = "person"
	AccountTypeBusiness = "business"
)

type TokenType string

const (
	TokenAccess  TokenType = "access"
	TokenRefresh TokenType = "refresh"
)

type claims struct {
	UserID      string    `json:"uid"`
	TokenType   TokenType `json:"ttp"`
	Role        string    `json:"role"`
	AccountType string    `json:"act"`
	// EmailVerified travels with the token so the services that gate on it
	// (publishing a listing, messaging a seller) do not have to call
	// auth-service on a write path. It is a snapshot: a person who verifies
	// mid-session keeps the old claim until the access token refreshes, exactly
	// like `role`.
	EmailVerified bool `json:"ev"`
	// TokenVersion is the account's users.token_version at issue time. A password
	// reset bumps the column, so every token issued before it stops being
	// refreshable — which is what makes "I reset my password" mean "nobody else
	// is still signed in".
	TokenVersion int `json:"ver"`
	jwt.RegisteredClaims
}

// User is the authenticated identity: ID plus the role/account-type claims,
// whether the account's e-mail has been confirmed, and the token version it was
// issued with (which a password reset retires).
type User struct {
	ID            string
	Role          string
	AccountType   string
	EmailVerified bool
	TokenVersion  int
}

// GenerateTokens issues a short-lived access token and a long-lived refresh
// token for the user, embedding role and account type in both.
func GenerateTokens(secret, userID, role, accountType string, emailVerified bool) (access, refresh string, err error) {
	return GenerateTokensVersioned(secret, userID, role, accountType, emailVerified, 0)
}

// GenerateTokensVersioned issues a pair that also carries the account's token
// version, so a later password reset can retire it at refresh time.
func GenerateTokensVersioned(secret, userID, role, accountType string, emailVerified bool, tokenVersion int) (access, refresh string, err error) {
	access, err = sign(secret, userID, role, accountType, emailVerified, tokenVersion, TokenAccess, AccessTTL)
	if err != nil {
		return "", "", err
	}
	refresh, err = sign(secret, userID, role, accountType, emailVerified, tokenVersion, TokenRefresh, RefreshTTL)
	return access, refresh, err
}

// GenerateTokensBasic issues tokens with default role/account type (user,
// person) and a verified e-mail. Convenience wrapper for tests and callers that
// predate roles: an unverified fixture would have to be asked for explicitly.
func GenerateTokensBasic(secret, userID string) (access, refresh string, err error) {
	return GenerateTokens(secret, userID, RoleUser, AccountTypePerson, true)
}

// ValidateToken parses and verifies a token of the given type, returning the
// user ID. Thin wrapper over ValidateUser for callers that only need the ID.
func ValidateToken(secret, tokenStr string, want TokenType) (string, error) {
	u, err := ValidateUser(secret, tokenStr, want)
	if err != nil {
		return "", err
	}
	return u.ID, nil
}

// ValidateUser parses and verifies a token of the given type and returns the
// authenticated identity (ID, role, account type, e-mail verification and the
// token version it was issued with).
func ValidateUser(secret, tokenStr string, want TokenType) (*User, error) {
	c := &claims{}
	_, err := jwt.ParseWithClaims(tokenStr, c, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	if c.TokenType != want || c.UserID == "" {
		return nil, errors.New("invalid token type")
	}
	u := &User{
		ID: c.UserID, Role: c.Role, AccountType: c.AccountType,
		EmailVerified: c.EmailVerified, TokenVersion: c.TokenVersion,
	}
	if u.Role == "" {
		u.Role = RoleUser
	}
	if u.AccountType == "" {
		u.AccountType = AccountTypePerson
	}
	return u, nil
}

func sign(secret, userID, role, accountType string, emailVerified bool, tokenVersion int, tt TokenType, ttl time.Duration) (string, error) {
	now := time.Now()
	c := claims{
		UserID:        userID,
		TokenType:     tt,
		Role:          role,
		AccountType:   accountType,
		EmailVerified: emailVerified,
		TokenVersion:  tokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
}

type ctxKey struct{}

// AuthMiddleware validates the Bearer access token and injects the user
// identity into the request context. Rejects with 401 on missing/invalid
// tokens.
func AuthMiddleware(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, err := userFromHeader(secret, r)
			if err != nil {
				httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
		})
	}
}

// OptionalAuthMiddleware validates the Bearer access token when present and
// injects the identity into the request context. Requests without a token —
// or with an invalid one — pass through unauthenticated instead of 401, so
// handlers can serve public fallbacks (e.g. trending recommendations).
func OptionalAuthMiddleware(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if u, err := userFromHeader(secret, r); err == nil {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// AdminMiddleware requires a valid access token whose role is admin. Must be
// composed AFTER AuthMiddleware (it reads the identity from context). Rejects
// with 403 when the user is not an admin.
func AdminMiddleware(_ string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, ok := UserFromContext(r.Context())
			if !ok || u.Role != RoleAdmin {
				httphelper.ErrorJSON(w, "forbidden", "admin role required", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func userFromHeader(secret string, r *http.Request) (*User, error) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return nil, errors.New("missing bearer token")
	}
	return ValidateUser(secret, strings.TrimPrefix(h, "Bearer "), TokenAccess)
}

// UserFromContext returns the authenticated user, or (nil, false) when absent.
func UserFromContext(ctx context.Context) (*User, bool) {
	u, ok := ctx.Value(ctxKey{}).(*User)
	return u, ok
}

// UserIDFromContext returns the authenticated user ID, or "" when absent.
func UserIDFromContext(ctx context.Context) string {
	u, ok := UserFromContext(ctx)
	if !ok {
		return ""
	}
	return u.ID
}

// VerifiedFromContext answers the question the two gated writes ask: is there an
// authenticated user here, and has that account confirmed its e-mail?
//
// `present` is false for an unauthenticated request — which internal callers and
// tests legitimately are — and the caller must then decide for itself; the gate
// is about a KNOWN, unverified person, not about the absence of a token.
func VerifiedFromContext(ctx context.Context) (present, verified bool) {
	u, ok := UserFromContext(ctx)
	if !ok || u == nil {
		return false, false
	}
	return true, u.EmailVerified
}

// WithUserID attaches a user identity to the request context (test helper).
func WithUserID(r *http.Request, userID string) *http.Request {
	return WithUser(r, &User{ID: userID, Role: RoleUser, AccountType: AccountTypePerson, EmailVerified: true})
}

// WithUser attaches an explicit user identity to the request context (test
// helper, e.g. for admin tests).
func WithUser(r *http.Request, u *User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, u))
}
