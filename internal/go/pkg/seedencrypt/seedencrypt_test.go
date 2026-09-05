package seedencrypt_test

import (
	"bytes"
	"strings"
	"testing"

	seedencrypt "github.com/fv-fer/emptio/internal/pkg/seedencrypt"
)

const pass = "correct horse battery staple"

func TestRoundTrip(t *testing.T) {
	plain := []byte(`{"locations":[{"id":"hr","type":"country"}]}`)
	ct, err := seedencrypt.Encrypt(plain, pass)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if !seedencrypt.IsEncrypted(ct) {
		t.Fatal("ciphertext must carry the magic header")
	}
	if bytes.Contains(ct, plain) {
		t.Fatal("ciphertext must not contain the plaintext")
	}
	got, err := seedencrypt.Decrypt(ct, pass)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip mismatch: got %q want %q", got, plain)
	}
}

func TestRandomizedSaltAndNonce(t *testing.T) {
	plain := []byte("same payload")
	a, err := seedencrypt.Encrypt(plain, pass)
	if err != nil {
		t.Fatal(err)
	}
	b, err := seedencrypt.Encrypt(plain, pass)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) {
		t.Fatal("two encryptions of the same payload must differ (random salt/nonce)")
	}
}

func TestWrongPassphrase(t *testing.T) {
	ct, err := seedencrypt.Encrypt([]byte("secret"), pass)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seedencrypt.Decrypt(ct, "wrong"); err == nil {
		t.Fatal("decrypt with wrong passphrase must fail")
	}
}

func TestEmptyPassphraseRejected(t *testing.T) {
	if _, err := seedencrypt.Encrypt([]byte("x"), ""); err == nil {
		t.Fatal("encrypt with empty passphrase must fail")
	}
	if _, err := seedencrypt.Decrypt([]byte(seedencrypt.Magic+"0000"), ""); err == nil {
		t.Fatal("decrypt with empty passphrase must fail")
	}
}

func TestNotEncryptedRejected(t *testing.T) {
	if _, err := seedencrypt.Decrypt([]byte(`{"plain": true}`), pass); err == nil {
		t.Fatal("decrypting plaintext must fail")
	}
	if seedencrypt.IsEncrypted([]byte(`{"plain": true}`)) {
		t.Fatal("plaintext must not look encrypted")
	}
}

func TestTamperedCiphertext(t *testing.T) {
	ct, err := seedencrypt.Encrypt([]byte("payload"), pass)
	if err != nil {
		t.Fatal(err)
	}
	// Flip one byte in the ciphertext body.
	ct[len(ct)-1] ^= 0x01
	if _, err := seedencrypt.Decrypt(ct, pass); err == nil {
		t.Fatal("tampered ciphertext must fail GCM authentication")
	}
}

func TestTruncatedRejected(t *testing.T) {
	ct, err := seedencrypt.Encrypt([]byte("payload"), pass)
	if err != nil {
		t.Fatal(err)
	}
	cut := ct[:seedencrypt.HeaderLen+2]
	if _, err := seedencrypt.Decrypt(cut, pass); err == nil {
		t.Fatal("truncated ciphertext must fail")
	}
}

func TestErrorMessagesMentionCauses(t *testing.T) {
	if _, err := seedencrypt.Decrypt([]byte("nope"), pass); err == nil || !strings.Contains(err.Error(), "magic") {
		t.Fatalf("want a 'missing magic' error, got %v", err)
	}
	if _, err := seedencrypt.Decrypt([]byte(seedencrypt.Magic), pass); err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("want a 'truncated' error, got %v", err)
	}
}
