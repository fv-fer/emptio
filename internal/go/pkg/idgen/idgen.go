// Package idgen generates secure random hex IDs.
package idgen

import (
	"crypto/rand"
	"encoding/hex"
)

// NewID returns a 16-byte random hex string (32 chars).
func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("idgen: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b)
}
