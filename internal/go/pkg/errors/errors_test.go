package errors_test

import (
	"errors"
	"net/http"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
)

func TestHTTPStatusMapping(t *testing.T) {
	cases := []struct {
		err  *sharederrors.AppError
		want int
	}{
		{sharederrors.ErrInvalidInput("bad"), http.StatusBadRequest},
		{sharederrors.ErrNotFound, http.StatusNotFound},
		{sharederrors.ErrConflict, http.StatusConflict},
		{&sharederrors.AppError{Code: sharederrors.ErrCodeInternal, Message: "x"}, http.StatusInternalServerError},
		{&sharederrors.AppError{Code: sharederrors.ErrCodeInvalidInput, Message: "x", Status: http.StatusUnprocessableEntity}, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		if got := c.err.HTTPStatus(); got != c.want {
			t.Errorf("%v → %d, want %d", c.err, got, c.want)
		}
	}
}

func TestErrInvalidInputIsConstructor(t *testing.T) {
	err := sharederrors.ErrInvalidInput("bad")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatal("errors.As failed")
	}
	if errors.Is(err, sharederrors.ErrInvalidInput("other")) {
		t.Fatal("ErrInvalidInput must not be a sentinel")
	}
}
