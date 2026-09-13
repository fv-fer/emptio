package model

import (
	"strings"
	"unicode"
)

// Phone length bounds: E.164 allows at most 15 digits, and 8 is the shortest
// number this marketplace can plausibly be given (a Croatian number is 9
// national digits, i.e. 11 with its +385 prefix).
const (
	phoneMinDigits = 8
	phoneMaxDigits = 15
)

// NormalizePhone canonicalizes a user-entered phone number to "+<country><number>"
// with every separator removed, and reports ok=false when the input cannot be
// read as an international number. The returned form is what gets stored, what
// becomes a tel: link on a listing and what keeps two writings of one number
// from looking like two numbers.
//
// The rules, and why each exists:
//   - separators (whitespace, "(", ")", "-", ".") are stripped: they are typing
//     habits, not part of the number. Dots are in the set because Croatian
//     numbers are commonly written "091.234.5678" and rejecting a save over a
//     dot would be a bug report nobody can act on.
//   - the international prefix is REQUIRED, written either "+385…" or "00385…";
//     the second is rewritten to the first because it is the same number in its
//     other common spelling. A national form such as "091…" is REJECTED rather
//     than guessed: the country cannot be inferred from an account, and a wrong
//     guess means a buyer dialling a stranger.
//   - the digits after "+" must be 8–15 and must not start with "0" — that digit
//     is the country code, and no country code starts with 0 (which is also what
//     stops "+00385…" from sneaking through as a valid number).
//   - an empty (or separator-only) input means "no number": "" with ok=true, so
//     one call serves both "set it" and "clear it".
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
