package model_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

func linkedAt() time.Time { return time.Date(2026, 5, 1, 10, 30, 0, 0, time.UTC) }

// TestNewProfileDerivesSettingsFacts covers the fields a settings page needs
// that are not columns: phone_verified (always false in this stack — there is
// no SMS provider), has_password and the connected providers.
func TestNewProfileDerivesSettingsFacts(t *testing.T) {
	linked := linkedAt()
	u := &model.User{
		ID:             "usr-1",
		Email:          "alice@example.com",
		Name:           "Alice",
		PasswordHash:   "$2a$10$hash",
		AccountType:    "person",
		CreatedAt:      time.Now().UTC(),
		Phone:          "+385912345678",
		ShowPhone:      true,
		GoogleID:       "google-sub-1",
		GoogleEmail:    "alice@gmail.com",
		GoogleLinkedAt: &linked,
	}

	p := model.NewProfile(u)
	if p.ID != "usr-1" || p.Email != "alice@example.com" || p.Name != "Alice" {
		t.Errorf("identity fields lost: %+v", p)
	}
	if p.Phone != "+385912345678" || !p.ShowPhone {
		t.Errorf("contact fields wrong: %+v", p)
	}
	if p.PhoneVerified {
		t.Error("phone_verified must be false: there is no verification provider in this stack")
	}
	if !p.HasPassword {
		t.Error("has_password must be true for an account with a hash")
	}
	if len(p.ProviderLinks) != 1 {
		t.Fatalf("provider_links = %+v, want one entry", p.ProviderLinks)
	}
	link := p.ProviderLinks[0]
	if link.Provider != "google" || link.Email != "alice@gmail.com" {
		t.Errorf("unexpected provider link: %+v", link)
	}
	if link.LinkedAt == nil || !link.LinkedAt.Equal(linked) {
		t.Errorf("linked_at = %v, want %v", link.LinkedAt, linked)
	}
}

// TestNewProfileWithoutProviderLinksEmptyArray: the client maps over this list,
// so "nothing connected" has to be [] and not null.
func TestNewProfileWithoutProviderLinksEmptyArray(t *testing.T) {
	p := model.NewProfile(&model.User{ID: "usr-1", Email: "a@b.com", Name: "A"})

	if p.HasPassword {
		t.Error("has_password must be false without a hash (OAuth-only account)")
	}
	if p.ProviderLinks == nil {
		t.Fatal("provider_links must be an empty slice, not nil")
	}
	if len(p.ProviderLinks) != 0 {
		t.Errorf("provider_links = %+v, want empty", p.ProviderLinks)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal profile: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal profile: %v", err)
	}
	links, ok := body["provider_links"].([]any)
	if !ok {
		t.Fatalf("provider_links JSON = %v, want []", body["provider_links"])
	}
	if len(links) != 0 {
		t.Errorf("provider_links JSON = %v, want []", links)
	}
	if _, present := body["password_hash"]; present {
		t.Error("password_hash must never be serialized")
	}
}

// TestNewProfileBothProviders covers the two-link case, and that a Facebook
// account with no e-mail (some are phone-only) still lists as connected.
func TestNewProfileBothProviders(t *testing.T) {
	u := &model.User{
		ID: "usr-1", Email: "a@b.com", Name: "A",
		GoogleID: "g-1", GoogleEmail: "a@gmail.com",
		FacebookID: "fb-1",
	}
	p := model.NewProfile(u)
	if len(p.ProviderLinks) != 2 {
		t.Fatalf("provider_links = %+v, want two entries", p.ProviderLinks)
	}
	if p.ProviderLinks[0].Provider != "google" || p.ProviderLinks[1].Provider != "facebook" {
		t.Errorf("unexpected provider order: %+v", p.ProviderLinks)
	}
	if p.ProviderLinks[1].Email != "" || p.ProviderLinks[1].LinkedAt != nil {
		t.Errorf("facebook link without e-mail/timestamp = %+v", p.ProviderLinks[1])
	}
}

// TestNewSellerProfileHidesUnpublishedPhone is the D9 rule at the type level:
// the phone key must be absent, not empty and not null, so no client can leak a
// number its owner hid.
func TestNewSellerProfileHidesUnpublishedPhone(t *testing.T) {
	hidden := []struct {
		name string
		user *model.User
	}{
		{"switch off", &model.User{ID: "usr-1", Name: "Alice", Phone: "+385912345678", ShowPhone: false}},
		{"no phone", &model.User{ID: "usr-1", Name: "Alice", ShowPhone: true}},
		{"switch off and no phone", &model.User{ID: "usr-1", Name: "Alice"}},
	}
	for _, tc := range hidden {
		t.Run(tc.name, func(t *testing.T) {
			sp := model.NewSellerProfile(tc.user)
			if sp.Phone != nil {
				t.Fatalf("phone = %q, want nil", *sp.Phone)
			}
			raw, err := json.Marshal(sp)
			if err != nil {
				t.Fatalf("marshal seller profile: %v", err)
			}
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatalf("unmarshal seller profile: %v", err)
			}
			if _, present := body["phone"]; present {
				t.Errorf("phone key must be absent from %s", raw)
			}
			if _, present := body["email"]; present {
				t.Errorf("email must never be part of the public seller card: %s", raw)
			}
			if body["id"] != tc.user.ID || body["name"] != tc.user.Name {
				t.Errorf("unexpected seller card: %s", raw)
			}
			if _, present := body["member_since"]; !present {
				t.Errorf("member_since missing: %s", raw)
			}
		})
	}
}

func TestNewSellerProfilePublishesPhone(t *testing.T) {
	created := time.Date(2024, 3, 2, 8, 0, 0, 0, time.UTC)
	sp := model.NewSellerProfile(&model.User{
		ID: "usr-1", Name: "Alice", Phone: "+385912345678", ShowPhone: true, CreatedAt: created,
	})

	if sp.Phone == nil || *sp.Phone != "+385912345678" {
		t.Fatalf("phone = %v, want +385912345678", sp.Phone)
	}
	if !sp.MemberSince.Equal(created) {
		t.Errorf("member_since = %v, want %v", sp.MemberSince, created)
	}
	raw, err := json.Marshal(sp)
	if err != nil {
		t.Fatalf("marshal seller profile: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal seller profile: %v", err)
	}
	if body["phone"] != "+385912345678" {
		t.Errorf("phone JSON = %v, want the published number", body["phone"])
	}
}
