package model_test

import (
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

func TestUserFields(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	u := model.User{
		ID:           "usr-1",
		Email:        "alice@example.com",
		PasswordHash: "$2a$10$abcdefghijklmnopqrstuv",
		Name:         "Alice",
		CreatedAt:    now,
	}
	if u.ID != "usr-1" || u.Email != "alice@example.com" {
		t.Fatalf("unexpected user identity: %+v", u)
	}
	if u.PasswordHash == "" || u.Name != "Alice" {
		t.Fatalf("unexpected user profile: %+v", u)
	}
	if !u.CreatedAt.Equal(now) {
		t.Fatalf("created_at = %v, want %v", u.CreatedAt, now)
	}
}

func TestTokensFields(t *testing.T) {
	tk := model.Tokens{AccessToken: "access-1", RefreshToken: "refresh-1"}
	if tk.AccessToken != "access-1" || tk.RefreshToken != "refresh-1" {
		t.Fatalf("unexpected tokens: %+v", tk)
	}
}

func TestUserEventFields(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	evt := model.UserEvent{
		ID:        "usr-1",
		Email:     "alice@example.com",
		Name:      "Alice",
		CreatedAt: now,
	}
	if evt.ID != "usr-1" || evt.Email != "alice@example.com" || evt.Name != "Alice" {
		t.Fatalf("unexpected user event: %+v", evt)
	}
	if !evt.CreatedAt.Equal(now) {
		t.Fatalf("created_at = %v, want %v", evt.CreatedAt, now)
	}
}
