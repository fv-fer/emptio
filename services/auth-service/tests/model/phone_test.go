package model_test

import (
	"testing"

	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

// TestNormalizePhone is the contract of the stored phone number: one canonical
// "+<country><digits>" form, and a refusal — never a guess — for anything that
// is not an international number.
func TestNormalizePhone(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		// The forms a seller actually types.
		{"spaced and dashed", "+385 91 234-5678", "+385912345678", true},
		{"compact", "+385912345678", "+385912345678", true},
		{"parentheses", "+385 (91) 234 5678", "+385912345678", true},
		{"dots", "+385.91.234.5678", "+385912345678", true},
		{"leading and trailing space", "  +385 91 234 5678  ", "+385912345678", true},
		// 00385… is the same number written the other way, so it is rewritten to
		// the one canonical form rather than rejected.
		{"international 00 prefix", "00385 91 234 5678", "+385912345678", true},
		{"international 00 prefix compact", "00385912345678", "+385912345678", true},
		// The length bounds are E.164's.
		{"shortest accepted", "+12345678", "+12345678", true},
		{"longest accepted", "+123456789012345", "+123456789012345", true},

		// A national form is rejected: the country cannot be guessed.
		{"national form without plus", "0912345678", "", false},
		{"national form with separators", "091 234 5678", "", false},
		// "+00385…" would mean a country code starting with 0, which does not exist.
		{"plus then double zero", "+00385912345678", "", false},
		{"too short", "+385912", "", false},
		{"one digit short", "+1234567", "", false},
		{"too long", "+3859123456789012", "", false},
		{"one digit long", "+1234567890123456", "", false},
		{"garbage", "not-a-phone", "", false},
		{"letters at the end", "+385912345678abc", "", false},
		{"tel uri", "tel:+385912345678", "", false},
		{"double plus", "++385912345678", "", false},
		{"unsupported separator", "+385-91/234-5678", "", false},

		// Empty means "no number", which is a valid state: the switch and the
		// phone are independent, and clearing the phone must not be an error.
		{"empty", "", "", true},
		{"separators only", "   - () ", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := model.NormalizePhone(tc.in)
			if ok != tc.ok {
				t.Fatalf("NormalizePhone(%q) ok = %v, want %v (got %q)", tc.in, ok, tc.ok, got)
			}
			if got != tc.want {
				t.Errorf("NormalizePhone(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestNormalizePhoneCollapsesWritings pins the point of normalizing at all: two
// writings of one number must end up as one stored value, or the same seller
// looks like two.
func TestNormalizePhoneCollapsesWritings(t *testing.T) {
	writings := []string{"+385 91 234-5678", "+385912345678", "00385 91 234 5678", "+385 (91) 234.5678"}
	for _, w := range writings {
		got, ok := model.NormalizePhone(w)
		if !ok {
			t.Fatalf("NormalizePhone(%q) rejected", w)
		}
		if got != "+385912345678" {
			t.Errorf("NormalizePhone(%q) = %q, want +385912345678", w, got)
		}
	}
}
