package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/mail"
	"strings"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"golang.org/x/crypto/bcrypt"
)

// --- e-mail verification, password resets and address changes ---------------
//
// All three: mint a one-time token, mail a link, spend the token when the link comes back —
// single-use, expiring, and a new one kills the previous one. Detail: docs/flows/accounts-and-sessions.md.

const (
	// How long each link lives. Verification is a "when you get to it" action;
	// a reset link is a live credential, so it is minutes.
	verifyTokenTTL = 24 * time.Hour
	resetTokenTTL  = 30 * time.Minute
	changeTokenTTL = 24 * time.Hour

	// Rate limits, per address, counted from the tokens themselves: no extra
	// table, and an expired window is just a WHERE clause.
	resendPerMinute = 1
	resendPerDay    = 5
	forgotPerHour   = 3
)

// normalizeEmail is the single place an address is canonicalized: trimmed and
// lower-cased, so "Ana@Example.hr" and "ana@example.hr" are one account and not
// two (the column is UNIQUE, but compared byte for byte).
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// validEmail is the address check, and it is deliberately a PARSER rather than a substring
// search: "contains an @" accepted "ana@example.com\r\nBcc: victim@x.com" — header injection,
// and the mailer now refuses such a recipient, so the account would never get its link.
func validEmail(email string) bool {
	a, err := mail.ParseAddress(email)
	return err == nil && a.Address == email
}

// errBadToken is the ONE sentence every unusable link gets. Saying which part
// failed (unknown? used? expired?) tells an attacker which of their guesses was
// closest, and tells a legitimate visitor nothing they can act on.
var errBadToken = sharederrors.ErrInvalidInput("poveznica je istekala ili je već iskorištena")

// issueToken mints a token for a purpose, stores its hash, and returns the
// plaintext — which exists from here to the letter and nowhere else.
func (s *Service) issueToken(ctx context.Context, userID, purpose, email string, ttl time.Duration) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	if err := s.repo.CreateToken(ctx, &model.AuthToken{
		ID:        idgen.NewID(),
		UserID:    userID,
		Purpose:   purpose,
		TokenHash: hex.EncodeToString(sum[:]),
		Email:     email,
		ExpiresAt: time.Now().UTC().Add(ttl),
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		return "", err
	}
	return token, nil
}

// spendToken looks a token up, checks it is still usable, marks it used and
// returns it. The mark is a guarded UPDATE, so two clicks on one link cannot
// both succeed.
func (s *Service) spendToken(ctx context.Context, purpose, token string) (*model.AuthToken, error) {
	sum := sha256.Sum256([]byte(token))
	t, err := s.repo.TokenByHash(ctx, hex.EncodeToString(sum[:]))
	if err != nil {
		return nil, err
	}
	if t == nil || t.Purpose != purpose || !t.Usable(time.Now().UTC()) {
		return nil, errBadToken
	}
	ok, err := s.repo.ConsumeToken(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errBadToken
	}
	return t, nil
}

// sendVerification mints a fresh verification token and mails it. Best-effort by
// design: the account exists either way, and a failed send is a letter the
// person can ask for again rather than a registration that half-happened.
func (s *Service) sendVerification(ctx context.Context, u *model.User) {
	token, err := s.issueToken(ctx, u.ID, model.TokenPurposeVerifyEmail, u.Email, verifyTokenTTL)
	if err != nil {
		s.logger.Error("issue verification token", "user_id", u.ID, "error", err)
		return
	}
	if s.notifier == nil {
		return
	}
	if err := s.notifier.VerifyEmail(ctx, u.ID, u.Email, u.Name, token); err != nil {
		s.logger.Error("send verification letter", "user_id", u.ID, "error", err)
	}
}

// VerifyEmail confirms an address from a mailed link. It publishes users.updated
// because the account's state genuinely changed.
func (s *Service) VerifyEmail(ctx context.Context, token string) (*model.User, error) {
	t, err := s.spendToken(ctx, model.TokenPurposeVerifyEmail, token)
	if err != nil {
		return nil, err
	}
	u, err := s.repo.MarkEmailVerified(ctx, t.UserID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, sharederrors.ErrNotFound
	}
	s.publishUpdated(ctx, u)
	return u, nil
}

// ResendVerification mails another link, at most once a minute and five times a
// day. The limits are checked BEFORE minting, so a refused request costs nothing.
func (s *Service) ResendVerification(ctx context.Context, userID string) error {
	u, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if u == nil {
		return sharederrors.ErrNotFound
	}
	if u.EmailVerified() {
		// Nothing to do, and saying so is kinder than sending a pointless letter.
		return sharederrors.ErrConflictMsg("e-pošta je već potvrđena")
	}
	now := time.Now().UTC()
	minute, err := s.repo.CountTokensSince(ctx, u.Email, model.TokenPurposeVerifyEmail, now.Add(-time.Minute))
	if err != nil {
		return err
	}
	day, err := s.repo.CountTokensSince(ctx, u.Email, model.TokenPurposeVerifyEmail, now.Add(-24*time.Hour))
	if err != nil {
		return err
	}
	if minute >= resendPerMinute || day >= resendPerDay {
		return sharederrors.ErrConflictMsg("link je već poslan — provjerite e-poštu i pokušajte ponovno za koju minutu")
	}
	s.sendVerification(ctx, u)
	return nil
}

// ForgotPassword mails a reset link to a password account. It NEVER reports whether the address
// exists: the handler answers 202 whatever happens here, so the only thing an outsider can
// measure is whether a letter arrives — and a Google-only account gets the explaining letter.
func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	u, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		return err
	}
	if u == nil {
		return nil
	}
	hour, err := s.repo.CountTokensSince(ctx, u.Email, model.TokenPurposeResetPassword, time.Now().UTC().Add(-time.Hour))
	if err != nil {
		return err
	}
	if hour >= forgotPerHour {
		// Rate-limited: still silent, still 202 — otherwise the limit itself
		// becomes the oracle that says the address exists.
		return nil
	}
	if s.notifier == nil {
		return nil
	}
	if u.PasswordHash == "" {
		provider := "Google"
		if u.GoogleID == "" {
			provider = "Facebook"
		}
		return s.notifier.WrongProvider(ctx, u.ID, u.Email, u.Name, provider)
	}
	token, err := s.issueToken(ctx, u.ID, model.TokenPurposeResetPassword, u.Email, resetTokenTTL)
	if err != nil {
		return err
	}
	return s.notifier.ResetPassword(ctx, u.ID, u.Email, u.Name, token)
}

// ResetPassword sets a new password from a mailed link and bumps token_version,
// which is what ends every other session — checked at refresh rather than on every
// request, so no authenticated call pays for a database read.
func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	if len(password) < minPasswordChars {
		return sharederrors.ErrInvalidInput("password must be at least 8 characters")
	}
	t, err := s.spendToken(ctx, model.TokenPurposeResetPassword, token)
	if err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	u, err := s.repo.SetPasswordHash(ctx, t.UserID, string(hash))
	if err != nil {
		return err
	}
	if u == nil {
		return sharederrors.ErrNotFound
	}
	// A reset proves control of the mailbox: it is as good as a verification.
	if !u.EmailVerified() {
		if u, err = s.repo.MarkEmailVerified(ctx, u.ID); err != nil {
			return err
		}
	}
	s.publishUpdated(ctx, u)
	return nil
}

// RequestEmailChange records an address change and mails the NEW address. The
// account keeps using the old one until that link is opened, so a typo cannot
// lock anybody out. The current password is required when there is one.
func (s *Service) RequestEmailChange(ctx context.Context, userID, newEmail, password string) (*model.User, error) {
	newEmail = strings.ToLower(strings.TrimSpace(newEmail))
	if !validEmail(newEmail) {
		return nil, sharederrors.ErrInvalidInput("email is required and must be valid")
	}
	u, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, sharederrors.ErrNotFound
	}
	if u.PasswordHash != "" && bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		return nil, sharederrors.ErrInvalidInput("lozinka nije ispravna")
	}
	if newEmail == u.Email {
		return nil, sharederrors.ErrInvalidInput("to je već vaša adresa")
	}
	// Taken by somebody else? Ask the repository, which is the authority (the
	// UNIQUE constraint) — and say so plainly, because "this address is already
	// in use" is the one thing a person needs to know.
	if other, err := s.repo.GetUserByEmail(ctx, newEmail); err != nil {
		return nil, err
	} else if other != nil {
		return nil, sharederrors.ErrConflictMsg("ta adresa je već povezana s drugim računom")
	}
	token, err := s.issueToken(ctx, u.ID, model.TokenPurposeChangeEmail, newEmail, changeTokenTTL)
	if err != nil {
		return nil, err
	}
	updated, err := s.repo.SetPendingEmail(ctx, u.ID, newEmail)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, sharederrors.ErrNotFound
	}
	if s.notifier != nil {
		if err := s.notifier.ChangeEmail(ctx, u.ID, newEmail, u.Name, token); err != nil {
			s.logger.Error("send change-address letter", "user_id", u.ID, "error", err)
		}
	}
	return updated, nil
}

// ConfirmEmailChange applies the pending address. It re-checks that the address
// is still free: between the request and the click, somebody else may have taken
// it — and the UNIQUE constraint would otherwise fail deep in a driver error.
func (s *Service) ConfirmEmailChange(ctx context.Context, token string) (*model.User, error) {
	t, err := s.spendToken(ctx, model.TokenPurposeChangeEmail, token)
	if err != nil {
		return nil, err
	}
	if other, err := s.repo.GetUserByEmail(ctx, t.Email); err != nil {
		return nil, err
	} else if other != nil && other.ID != t.UserID {
		return nil, sharederrors.ErrConflictMsg("ta adresa je u međuvremenu povezana s drugim računom")
	}
	u, err := s.repo.ApplyPendingEmail(ctx, t.UserID, t.Email)
	if err != nil {
		return nil, err
	}
	if u == nil {
		// The pending address was replaced or cleared meanwhile: the link is
		// simply stale, which is the same answer as any other unusable link.
		return nil, errBadToken
	}
	s.publishUpdated(ctx, u)
	return u, nil
}
