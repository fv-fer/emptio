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

// Profile is the owner's view of a user: GET /api/v1/auth/me and the answer to
// every settings write. It carries the user plus the facts a settings screen
// needs that are not columns — phone_verified (there is no SMS provider in this
// stack, so it is false rather than a fake checkmark), has_password (which
// decides between "Postavi lozinku" and "Promijeni lozinku") and the connected
// accounts.
//
// verified_sales is deliberately NOT here. This payload is the echo of every
// settings write (name, phone, provider link), and it is derived from the users
// row alone: a counter that changes through a Kafka projection would arrive in
// the answer to a phone-number save, making each of those responses a snapshot
// of a number the write never touched — a second place the same figure is
// published from, with different freshness than the seller card. The owner
// reads their own count from the public seller card, which they can fetch for
// their own id.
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
	// Phone is a pointer with omitempty on purpose (D9): unless the seller
	// published the number the key is ABSENT from the JSON entirely, so no
	// client can leak a hidden number by reading a zero value it was handed.
	Phone *string `json:"phone,omitempty"`
	// VerifiedSales is how many DISTINCT people have confirmed buying from this
	// seller. It sits next to the name because that is where the buyer reads it
	// ("5 sales to 2 people is 2"), and it is a plain int with no omitempty: the
	// key is ALWAYS in the payload, so a seller with no confirmed sale reports
	// 0 instead of a missing key a client would have to guess about — and a
	// badge that renders only sometimes is how a number disappears.
	VerifiedSales int `json:"verified_sales"`
}

// NewSellerProfile is the buyer-facing view, and this is where the show_phone
// switch is honoured — next to the type that can omit the field, instead of in
// a handler where a later caller could forget it.
//
// VerifiedSales stays 0 here on purpose: it is not a property of the user row
// this function is handed but of the verified-sales projection, so the caller
// that can reach that table fills it in rather than a builder silently
// inventing a zero for a seller who has confirmed sales.
func NewSellerProfile(u *User) SellerProfile {
	sp := SellerProfile{ID: u.ID, Name: u.Name, MemberSince: u.CreatedAt}
	if u.ShowPhone && u.Phone != "" {
		phone := u.Phone
		sp.Phone = &phone
	}
	return sp
}
