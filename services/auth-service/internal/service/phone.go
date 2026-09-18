package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"golang.org/x/crypto/bcrypt"
)

// The phone-code flow's shape. A code is a weaker secret than a link, so
// everything around it is tighter: ten minutes instead of a day, five guesses
// instead of unlimited, and one message a minute because every message costs
// money.
const (
	// phoneCodeTTL is short on purpose. Six digits is a million possibilities —
	// nothing to an attacker with time and no rate limit — and the two things
	// that make it safe to send by SMS are that it dies in minutes and that it
	// dies after a handful of wrong guesses.
	phoneCodeTTL = 10 * time.Minute
	// phoneCodeAttempts is how many wrong codes burn it.
	phoneCodeAttempts = 5
	// phoneCodeDigits is six: unguessable in five tries, still short enough to
	// read off a lock screen and retype.
	phoneCodeDigits = 6

	// Rate limits, per NUMBER, counted from the token rows themselves — no extra
	// table, exactly like the e-mail flow. The minute one is the important one:
	// this endpoint spends money, and an unthrottled "send me a code" is how an
	// attacker turns somebody else's SMS account into their own revenue.
	phoneCodePerMinute = 1
	phoneCodePerHour   = 5
)

// errBadCode is ONE sentence for every unusable code, for the same reason
// errBadToken is one sentence for every unusable link: saying whether the code
// was wrong, expired or already spent tells a guesser which guess was closest.
var errBadCode = sharederrors.ErrInvalidInput("kod nije ispravan ili je istekao")

// RequestPhoneCode sends a code to a number the signed-in person says is
// theirs. It does NOT store the number: `users.phone` becomes this number only
// when the code comes back, so a typo cannot leave a wrong number on a profile —
// and, through show_phone, on every listing that person has.
//
// This is the endpoint that spends money, so it is the one with the limits, and
// they are checked before anything is minted.
func (s *Service) RequestPhoneCode(ctx context.Context, userID, phone string) error {
	u, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if u == nil {
		return sharederrors.ErrNotFound
	}
	normalized, ok := model.NormalizePhone(phone)
	if !ok || normalized == "" {
		// NormalizePhone answers ("", true) for an empty field, because on a
		// settings screen that means "clear the number". Here it means "text a
		// code to nobody", so the one caller that must not accept it is this one.
		return sharederrors.ErrInvalidInput("phone must be an international number such as +385 91 234 5678")
	}
	if u.PhoneVerified() && u.Phone == normalized {
		// Nothing to prove, and saying so is kinder than a pointless SMS.
		return sharederrors.ErrConflictMsg("broj je već potvrđen")
	}

	now := time.Now().UTC()
	minute, err := s.repo.CountPhoneCodesSince(ctx, normalized, now.Add(-time.Minute))
	if err != nil {
		return err
	}
	hour, err := s.repo.CountPhoneCodesSince(ctx, normalized, now.Add(-time.Hour))
	if err != nil {
		return err
	}
	if minute >= phoneCodePerMinute || hour >= phoneCodePerHour {
		return sharederrors.ErrConflictMsg("kod je već poslan — provjerite poruke i pokušajte ponovno za koju minutu")
	}

	code, hash, err := newPhoneCode()
	if err != nil {
		return err
	}
	// Creating the token retires any earlier live code for this user, so the
	// message that arrives second is the one that works.
	if err := s.repo.CreateToken(ctx, &model.AuthToken{
		ID:        idgen.NewID(),
		UserID:    userID,
		Purpose:   model.TokenPurposeVerifyPhone,
		TokenHash: hash,
		Phone:     normalized,
		ExpiresAt: now.Add(phoneCodeTTL),
		CreatedAt: now,
	}); err != nil {
		return err
	}

	if s.notifier == nil {
		// A deployment with no notifier (or a test) would otherwise report
		// success for a message nobody will ever send.
		return fmt.Errorf("phone code: no notifier configured")
	}
	if err := s.notifier.VerifyPhone(ctx, userID, normalized, u.Name, code); err != nil {
		// The failure is returned rather than swallowed: the person is waiting
		// for a message that did not go out, and a silent success is worse than
		// an error. It also consumes the rate-limit slot, deliberately — a
		// gateway that is broken must not be pumpable either.
		s.logger.Error("send phone code", "user_id", userID, "error", err)
		return err
	}
	return nil
}

// VerifyPhoneCode checks a code and, when it is right, makes that number the
// account's number and marks it verified. The code is spent exactly once: the
// row is consumed with a guarded UPDATE, so two requests racing on the same
// code cannot both claim it.
func (s *Service) VerifyPhoneCode(ctx context.Context, userID, phone, code string) (*model.User, error) {
	u, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, sharederrors.ErrNotFound
	}
	normalized, ok := model.NormalizePhone(phone)
	if !ok || normalized == "" {
		// See RequestPhoneCode: empty is a valid "clear it" for a profile and
		// never a number a code could have been sent to.
		return nil, sharederrors.ErrInvalidInput("phone must be an international number such as +385 91 234 5678")
	}
	code = strings.TrimSpace(code)
	if len(code) != phoneCodeDigits {
		return nil, errBadCode
	}

	t, err := s.repo.LivePhoneToken(ctx, userID, normalized)
	if err != nil {
		return nil, err
	}
	if t == nil {
		// No live code for this number: never asked, already spent, or past its
		// ten minutes. All three are the same sentence.
		return nil, errBadCode
	}
	if bcrypt.CompareHashAndPassword([]byte(t.TokenHash), []byte(code)) != nil {
		attempts, err := s.repo.FailPhoneToken(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		if attempts >= phoneCodeAttempts {
			// Out of guesses: the code is dead, and the next attempt needs a new
			// message. Without this a six-digit code is just a slower password.
			if _, err := s.repo.ConsumeToken(ctx, t.ID); err != nil {
				return nil, err
			}
			s.logger.Warn("phone code burned after too many attempts", "user_id", userID)
		}
		return nil, errBadCode
	}

	spent, err := s.repo.ConsumeToken(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if !spent {
		return nil, errBadCode
	}
	user, err := s.repo.MarkPhoneVerified(ctx, userID, normalized)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, sharederrors.ErrNotFound
	}
	// The account's stored number changed, so users.updated carries it — the
	// same contract a profile edit follows. The number itself is not logged:
	// the delivery log is where a phone number belongs, and it already has it.
	s.publishUpdated(ctx, user)
	s.logger.Info("phone verified", "user_id", userID)
	return user, nil
}

// newPhoneCode draws a six-digit code and returns it with its bcrypt hash. The
// plaintext exists from here to the SMS and nowhere else.
//
// crypto/rand rather than math/rand: the latter is seeded predictably enough
// that a few observed codes narrow the next one, which for a six-digit secret is
// most of the security gone.
func newPhoneCode() (code, hash string, err error) {
	limit := big.NewInt(1)
	for i := 0; i < phoneCodeDigits; i++ {
		limit.Mul(limit, big.NewInt(10))
	}
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return "", "", fmt.Errorf("phone code: %w", err)
	}
	// Left-padded: "004821" is a six-digit code, not a four-digit one.
	code = fmt.Sprintf("%0*d", phoneCodeDigits, n.Int64())
	h, err := bcrypt.GenerateFromPassword([]byte(code), bcrypt.DefaultCost)
	if err != nil {
		return "", "", fmt.Errorf("phone code: %w", err)
	}
	return code, string(h), nil
}
