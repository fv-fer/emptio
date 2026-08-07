// Package auth provides JWT access/refresh token generation, validation, and
// HTTP middleware that injects the authenticated user ID into the request
// context.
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

type TokenType string

const (
	TokenAccess  TokenType = "access"
	TokenRefresh TokenType = "refresh"
)

type claims struct {
	UserID    string    `json:"uid"`
	TokenType TokenType `json:"ttp"`
	jwt.RegisteredClaims
}

// GenerateTokens issues a short-lived access token and a long-lived refresh
// token for the user.
func GenerateTokens(secret, userID string) (access, refresh string, err error) {
	access, err = sign(secret, userID, TokenAccess, AccessTTL)
	if err != nil {
		return "", "", err
	}
	refresh, err = sign(secret, userID, TokenRefresh, RefreshTTL)
	return access, refresh, err
}

// ValidateToken parses and verifies a token of the given type, returning the
// user ID.
func ValidateToken(secret, tokenStr string, want TokenType) (string, error) {
	c := &claims{}
	_, err := jwt.ParseWithClaims(tokenStr, c, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(secret), nil
	})
	if err != nil {
		return "", err
	}
	if c.TokenType != want || c.UserID == "" {
		return "", errors.New("invalid token type")
	}
	return c.UserID, nil
}

func sign(secret, userID string, tt TokenType, ttl time.Duration) (string, error) {
	now := time.Now()
	c := claims{
		UserID:    userID,
		TokenType: tt,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte(secret))
}

type ctxKey struct{}

// AuthMiddleware validates the Bearer access token and injects the user ID
// into the request context. Rejects with 401 on missing/invalid tokens.
func AuthMiddleware(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			userID, err := userIDFromHeader(secret, r)
			if err != nil {
				httphelper.ErrorJSON(w, "unauthorized", "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, userID)))
		})
	}
}

func userIDFromHeader(secret string, r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return "", errors.New("missing bearer token")
	}
	return ValidateToken(secret, strings.TrimPrefix(h, "Bearer "), TokenAccess)
}

// UserIDFromContext returns the authenticated user ID, or "" when absent.
func UserIDFromContext(ctx context.Context) string {
	uid, _ := ctx.Value(ctxKey{}).(string)
	return uid
}

// WithUserID attaches a user ID to the request context (test helper).
func WithUserID(r *http.Request, userID string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, userID))
}
