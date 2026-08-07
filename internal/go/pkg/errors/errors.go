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

var ErrNotFound = &AppError{Code: ErrCodeNotFound, Message: "not found"}

var ErrConflict = &AppError{Code: ErrCodeConflict, Message: "conflict"}
