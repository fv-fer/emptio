// Package httphelper provides shared HTTP utilities: JSON encoding, error
// responses, method guards, and path helpers.
package httphelper

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ErrorJSON writes {"code","message"} with the given status.
func ErrorJSON(w http.ResponseWriter, code, message string, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": message})
}

func EncodeJSON(w http.ResponseWriter, v any) error {
	return EncodeJSONStatus(w, v, http.StatusOK)
}

func EncodeJSONStatus(w http.ResponseWriter, v any, status int) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

// MethodNotAllowed writes a 405 with the Allow header.
func MethodNotAllowed(w http.ResponseWriter, methods ...string) {
	w.Header().Set("Allow", strings.Join(methods, ", "))
	ErrorJSON(w, "method_not_allowed", "method not allowed", http.StatusMethodNotAllowed)
}

// AllowedMethods wraps h so any method outside methods yields 405.
func AllowedMethods(h http.HandlerFunc, methods ...string) http.HandlerFunc {
	allowed := make(map[string]bool, len(methods))
	for _, m := range methods {
		allowed[m] = true
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowed[r.Method] {
			MethodNotAllowed(w, methods...)
			return
		}
		h(w, r)
	}
}

// PathSegment returns the first path segment after prefix, or "".
// e.g. PathSegment("/api/v1/listings/abc123", "/api/v1/listings/") == "abc123"
func PathSegment(path, prefix string) string {
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(path, prefix)
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

// ParseTime parses an RFC3339 timestamp; returns zero time on failure.
func ParseTime(s string) (time.Time, error) {
	return time.Parse(time.RFC3339, s)
}

// ParseInt parses s as int64, returning 0 on empty or invalid input.
func ParseInt(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// ParseFloat parses s as float64, returning 0 on empty or invalid input.
func ParseFloat(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}
