// Package errors defines the service error contract: AppError carries a stable
// code, a message, and an HTTP status. ErrInvalidInput is a constructor (match
// with errors.As); ErrNotFound/ErrConflict are fixed-message sentinels.
package errors

import "net/http"

type Code string

const (
	ErrCodeInvalidInput Code = "invalid_input"
	ErrCodeNotFound     Code = "not_found"
	ErrCodeConflict     Code = "conflict"
	ErrCodeForbidden    Code = "forbidden"
	// ErrCodeEmailUnverified is the verification gate (publishing a listing,
	// sending a message) as a code of its own. It is a 403 like any other, but
	// it is the ONE refusal a client can fix by itself: the address may have
	// been confirmed since the access token was minted, and the token is what
	// carries the `ev` claim — so the answer is to trade the token in and try
	// the same call again, which is exactly what the web client does when it
	// sees this code. The message text is Croatian and may be reworded; a
	// client must never have to match on it.
	ErrCodeEmailUnverified Code = "email_unverified"
	// ErrCodeListingReserved is the other refusal with a sentence of its own: a
	// listing under an accepted hold may only be written about by the person
	// holding it (and by its seller). A 409 like any other conflict, but the one
	// a client renders as a REASON rather than as a failure — the composer stays
	// on screen, disabled, saying why. Like ErrCodeEmailUnverified it exists so
	// that a client never has to match on message text.
	ErrCodeListingReserved Code = "listing_reserved"
	ErrCodeInternal        Code = "internal"
)

type AppError struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"-"`
}

func (e *AppError) Error() string { return e.Message }

// HTTPStatus maps the code to a status when Status is unset.
func (e *AppError) HTTPStatus() int {
	if e.Status != 0 {
		return e.Status
	}
	switch e.Code {
	case ErrCodeInvalidInput:
		return http.StatusBadRequest
	case ErrCodeNotFound:
		return http.StatusNotFound
	case ErrCodeConflict, ErrCodeListingReserved:
		return http.StatusConflict
	case ErrCodeForbidden, ErrCodeEmailUnverified:
		return http.StatusForbidden
	default:
		return http.StatusInternalServerError
	}
}

// ErrInvalidInput is a constructor, not a sentinel — match with errors.As.
func ErrInvalidInput(msg string) *AppError {
	return &AppError{Code: ErrCodeInvalidInput, Message: msg}
}

// ErrConflictMsg is the conflict counterpart: a sentinel cannot carry a
// sentence, and some conflicts (a suspended listing, an edit that touches a
// field a published listing no longer accepts) have to explain themselves to
// the person reading the screen, in their language.
func ErrConflictMsg(msg string) *AppError {
	return &AppError{Code: ErrCodeConflict, Message: msg}
}

// ErrForbidden is the one 403 this product uses on purpose: the caller is
// identifiable and the action is theirs alone to take (only the named buyer of a
// listing may confirm that sale). Ownership failures on somebody else's listing
// stay 404s, because those must not confirm that an id exists.
func ErrForbidden(msg string) *AppError {
	return &AppError{Code: ErrCodeForbidden, Message: msg, Status: http.StatusForbidden}
}

// ErrEmailUnverified is the gate for the two writes that reach a stranger: you
// cannot publish a listing, and you cannot message a seller, until the address
// you signed up with has been confirmed. It is knowingly a separate code from
// ErrForbidden (see ErrCodeEmailUnverified) — same status, different meaning to
// a client.
func ErrEmailUnverified(msg string) *AppError {
	return &AppError{Code: ErrCodeEmailUnverified, Message: msg, Status: http.StatusForbidden}
}

var ErrNotFound = &AppError{Code: ErrCodeNotFound, Message: "not found"}

var ErrConflict = &AppError{Code: ErrCodeConflict, Message: "conflict"}

// ErrListingReserved is the freeze: somebody else holds this listing, so no
// other buyer may open a thread about it or write in one that already exists.
// The seller is never refused — they own the ad and may owe the other buyers a
// sentence — and neither is the person holding it.
//
// It is a 409 with its own code because the client does something specific with
// it: the compose box stays visible and disabled, with this sentence beside it.
// The server refuses regardless of what the client renders; the client's own
// disabled state is a courtesy on top of a rule, never the rule.
func ErrListingReserved(msg string) *AppError {
	return &AppError{Code: ErrCodeListingReserved, Message: msg, Status: http.StatusConflict}
}
