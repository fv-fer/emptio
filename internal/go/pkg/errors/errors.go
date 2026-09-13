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
	ErrCodeInternal     Code = "internal"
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
	case ErrCodeConflict:
		return http.StatusConflict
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

var ErrNotFound = &AppError{Code: ErrCodeNotFound, Message: "not found"}

var ErrConflict = &AppError{Code: ErrCodeConflict, Message: "conflict"}
