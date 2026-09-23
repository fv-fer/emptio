package model

import "time"

// ProviderLink is one connected sign-in provider as the settings page shows it:
// the provider's e-mail and when it was linked. The provider ID is deliberately
// absent — it is the login authority, not something a client can use.
type ProviderLink struct {
	Provider string     `json:"provider"`
	Email    string     `json:"email"`
	LinkedAt *time.Time `json:"linked_at,omitempty"`
}

// Profile is the owner's view of a user: GET /api/v1/auth/me and the answer to every
// settings write — the users row plus the facts a settings screen needs that are not
// columns. verified_sales is deliberately NOT here: it is a Kafka projection, while this
// payload derives from the users row alone. Why: docs/flows/accounts-and-sessions.md.
type Profile struct {
	ID            string         `json:"id"`
	Email         string         `json:"email"`
	Name          string         `json:"name"`
	AccountType   string         `json:"account_type"`
	CreatedAt     time.Time      `json:"created_at"`
	Phone         string         `json:"phone"`
	PhoneVerified bool           `json:"phone_verified"`
	ShowPhone     bool           `json:"show_phone"`
	HasPassword   bool           `json:"has_password"`
	ProviderLinks []ProviderLink `json:"provider_links"`
	// EmailVerified drives the banner: false only for an e-mail signup that has
	// not clicked its link. Provider signups are verified by the provider.
	EmailVerified bool `json:"email_verified"`
	// PendingEmail is an address change waiting for confirmation, so settings can
	// say "waiting: novi@adresa.hr" instead of pretending the change happened.
	PendingEmail string `json:"pending_email,omitempty"`
}

// NewProfile derives the owner's view of u. Phone is always present (empty when
// unset): it is the owner's own number, so there is nothing to hide from them —
// the public card is the view that has to be able to omit it, and it does.
func NewProfile(u *User) Profile {
	// An empty slice rather than nil: the client maps over these to render one
	// row per provider and should not have to special-case JSON null.
	links := []ProviderLink{}
	if u.GoogleID != "" {
		links = append(links, ProviderLink{Provider: "google", Email: u.GoogleEmail, LinkedAt: u.GoogleLinkedAt})
	}
	if u.FacebookID != "" {
		links = append(links, ProviderLink{Provider: "facebook", Email: u.FacebookEmail, LinkedAt: u.FacebookLinkedAt})
	}
	return Profile{
		ID:            u.ID,
		Email:         u.Email,
		Name:          u.Name,
		AccountType:   u.AccountType,
		CreatedAt:     u.CreatedAt,
		Phone:         u.Phone,
		PhoneVerified: u.PhoneVerifiedAt != nil,
		ShowPhone:     u.ShowPhone,
		HasPassword:   u.PasswordHash != "",
		ProviderLinks: links,
		EmailVerified: u.EmailVerified(),
		PendingEmail:  u.PendingEmail,
	}
}

// SellerProfile is the public seller card behind GET /api/v1/sellers/{id}: the
// only cross-user read in the product, reached from a listing page by a visitor
// who may have no account at all. A user's e-mail is never part of it.
type SellerProfile struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	MemberSince time.Time `json:"member_since"`
	// Phone is a pointer with omitempty on purpose: unless the seller published
	// the number the key is ABSENT from the JSON entirely, so no client can leak
	// a hidden number by reading a zero value it was handed.
	Phone *string `json:"phone,omitempty"`
	// VerifiedSales is how many DISTINCT people have confirmed buying from this seller. A plain
	// int with no omitempty: the key is ALWAYS there, so a seller with no confirmed sale reports
	// 0 rather than a missing one — a badge that renders only sometimes is how a number vanishes.
	VerifiedSales int `json:"verified_sales"`
}

// NewSellerProfile is the buyer-facing view, and this is where the show_phone
// switch is honoured — next to the type that can omit the field, instead of in a
// handler where a later caller could forget it. VerifiedSales stays 0: it belongs
// to the verified-sales projection, not to the user row handed in here.
func NewSellerProfile(u *User) SellerProfile {
	sp := SellerProfile{ID: u.ID, Name: u.Name, MemberSince: u.CreatedAt}
	if u.ShowPhone && u.Phone != "" {
		phone := u.Phone
		sp.Phone = &phone
	}
	return sp
}
