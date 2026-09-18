package errors_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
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

// TestEmailUnverifiedIsItsOwnCode: the web client acts on this code (it trades
// its access token in and retries the same call), so it must not collapse into
// the generic forbidden — and it must stay a 403, because the caller is
// authenticated and the action is theirs once the address is confirmed.
func TestEmailUnverifiedIsItsOwnCode(t *testing.T) {
	err := sharederrors.ErrEmailUnverified("potvrdite e-poštu prije slanja poruka")
	if err.Code != sharederrors.ErrCodeEmailUnverified {
		t.Fatalf("code = %q, want %q", err.Code, sharederrors.ErrCodeEmailUnverified)
	}
	if err.Code == sharederrors.ErrCodeForbidden {
		t.Fatal("the verification gate must not reuse the generic forbidden code")
	}
	if err.HTTPStatus() != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", err.HTTPStatus())
	}
	// The status survives a round trip through JSON, which is how the client
	// reads the code back.
	body, jsonErr := json.Marshal(err)
	if jsonErr != nil {
		t.Fatalf("marshal: %v", jsonErr)
	}
	if !strings.Contains(string(body), `"code":"email_unverified"`) {
		t.Fatalf("json = %s", body)
	}
}
