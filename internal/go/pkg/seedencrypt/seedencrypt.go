// Package seedencrypt symmetrically encrypts/decrypts seed data files at
// rest. Encrypted files carry the "emptio-seed-v1\n" magic header followed by
// salt(16) || nonce(12) || AES-256-GCM ciphertext; the key is derived from a
// passphrase via PBKDF2-HMAC-SHA256 (600k iterations). Only ciphertext is
// ever committed to the repo — the passphrase lives in the local .env
// (SEED_PASSPHRASE) and never in git.
//
// The format is deliberately tiny (stdlib + x/crypto/pbkdf2) so both the
// seeding containers and the host-side seed-crypt CLI share one code path.
package seedencrypt

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"

	"golang.org/x/crypto/pbkdf2"
)

const (
	// Magic is the file header marking an encrypted seed file.
	Magic = "emptio-seed-v1\n"

	saltLen    = 16
	nonceLen   = 12
	keyLen     = 32
	iterations = 600_000

	// HeaderLen = len(Magic) + saltLen + nonceLen.
	HeaderLen = len(Magic) + saltLen + nonceLen
)

// IsEncrypted reports whether data starts with the seed file magic.
func IsEncrypted(data []byte) bool {
	return bytes.HasPrefix(data, []byte(Magic))
}

// Encrypt seals plain with AES-256-GCM under the key derived from
// passphrase. The output is safe to commit: no plaintext material is
// recoverable without the passphrase.
func Encrypt(plain []byte, passphrase string) ([]byte, error) {
	if passphrase == "" {
		return nil, errors.New("seedencrypt: empty passphrase")
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("seedencrypt: salt: %w", err)
	}
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("seedencrypt: nonce: %w", err)
	}

	aead, err := newGCM(deriveKey(passphrase, salt))
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, HeaderLen+len(plain)+aead.Overhead())
	out = append(out, Magic...)
	out = append(out, salt...)
	out = append(out, nonce...)
	return aead.Seal(out, nonce, plain, nil), nil
}

// Decrypt opens an encrypted seed file. It fails on a missing magic header
// (not an encrypted file) and on any tampering/wrong passphrase (GCM tag
// mismatch).
func Decrypt(data []byte, passphrase string) ([]byte, error) {
	if !IsEncrypted(data) {
		return nil, errors.New("seedencrypt: not an encrypted seed file (missing magic)")
	}
	if passphrase == "" {
		return nil, errors.New("seedencrypt: empty passphrase")
	}
	if len(data) < HeaderLen {
		return nil, errors.New("seedencrypt: truncated seed file")
	}
	salt := data[len(Magic) : len(Magic)+saltLen]
	nonce := data[len(Magic)+saltLen : HeaderLen]
	ct := data[HeaderLen:]

	aead, err := newGCM(deriveKey(passphrase, salt))
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, errors.New("seedencrypt: decryption failed (wrong passphrase or corrupt data)")
	}
	return plain, nil
}

// ReadFile reads path and returns its plaintext bytes: decrypted when the
// file is encrypted, raw when it is plaintext. This lets seeding commands run
// against ciphertext in containers and against plaintext while editing.
func ReadFile(path, passphrase string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !IsEncrypted(data) {
		return data, nil
	}
	return Decrypt(data, passphrase)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("seedencrypt: new cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("seedencrypt: new gcm: %w", err)
	}
	return aead, nil
}

// deriveKey runs PBKDF2-HMAC-SHA256 (iterations, keyLen bytes).
func deriveKey(passphrase string, salt []byte) []byte {
	return pbkdf2.Key([]byte(passphrase), salt, iterations, keyLen, sha256.New)
}
