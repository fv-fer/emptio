package model

import (
	"strings"
	"unicode"
)

// Phone length bounds: E.164 allows at most 15 digits; 8 is the shortest number
// this marketplace can plausibly be given (a Croatian number is 9 national
// digits, i.e. 11 with its +385 prefix).
const (
	phoneMinDigits = 8
	phoneMaxDigits = 15
)

// NormalizePhone canonicalizes an international number to "+<country><number>" with every
// separator removed — the stored form, a tel: link, and one number rather than two writings
// of it. The prefix is REQUIRED: a national "091…" is rejected, not guessed. Empty is
// ("", true): "no number", not an error. Rules: docs/flows/accounts-and-sessions.md.
func NormalizePhone(raw string) (string, bool) {
	stripped := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || strings.ContainsRune("()-.", r) {
			return -1
		}
		return r
	}, raw)
	if stripped == "" {
		return "", true
	}
	// "00385…" and "+385…" are the same number.
	if rest, found := strings.CutPrefix(stripped, "00"); found {
		stripped = "+" + rest
	}
	digits, found := strings.CutPrefix(stripped, "+")
	if !found {
		return "", false
	}
	if len(digits) < phoneMinDigits || len(digits) > phoneMaxDigits {
		return "", false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	if digits[0] == '0' {
		return "", false
	}
	return "+" + digits, true
}
