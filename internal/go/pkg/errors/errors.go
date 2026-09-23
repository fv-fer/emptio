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
	// sending a message) as a code of its own: a 403 like any other, but the ONE
	// refusal a client can fix by itself, by trading the token in. A client must
	// never match on the message text.
	ErrCodeEmailUnverified Code = "email_unverified"
	// ErrCodeListingReserved is the other refusal with a sentence of its own: a
	// listing under an accepted hold may only be written about by the person
	// holding it and by its seller. Like the code above, a client renders it as a
	// REASON rather than as a failure, and never matches on message text.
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

// ErrConflictMsg is the conflict counterpart: a sentinel cannot carry a sentence,
// and some conflicts (a suspended listing, an edit a published listing no longer
// accepts) have to explain themselves to the person reading the screen.
func ErrConflictMsg(msg string) *AppError {
	return &AppError{Code: ErrCodeConflict, Message: msg}
}

// ErrForbidden is the one 403 this product uses on purpose: the caller is
// identifiable and the action is theirs alone to take. Ownership failures on
// somebody else's listing stay 404s, because those must not confirm an id exists.
func ErrForbidden(msg string) *AppError {
	return &AppError{Code: ErrCodeForbidden, Message: msg, Status: http.StatusForbidden}
}

// ErrEmailUnverified is the gate for the two writes that reach a stranger: you
// cannot publish a listing, nor message a seller, until the address you signed up
// with is confirmed. A separate code from ErrForbidden on purpose (same status,
// different meaning to a client).
func ErrEmailUnverified(msg string) *AppError {
	return &AppError{Code: ErrCodeEmailUnverified, Message: msg, Status: http.StatusForbidden}
}

var ErrNotFound = &AppError{Code: ErrCodeNotFound, Message: "not found"}

var ErrConflict = &AppError{Code: ErrCodeConflict, Message: "conflict"}

// ErrListingReserved is the freeze: somebody else holds this listing, so no other
// buyer may open a thread about it. The seller is never refused — they own the ad —
// and neither is the person holding it. Its own code because the client renders it
// as a disabled compose box; the server refuses regardless, and that is the rule.
func ErrListingReserved(msg string) *AppError {
	return &AppError{Code: ErrCodeListingReserved, Message: msg, Status: http.StatusConflict}
}
