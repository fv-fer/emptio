package repository_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The token table and the columns the e-mail flows write. Everything here is
// about what the DATABASE guarantees: single use, expiry, invalidation of the
// previous link, and the two facts the JWT carries (verified, token version).

func tokenPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("token pool: %v", err)
	}
	t.Cleanup(pool.Close)
	ctx := context.Background()
	_, _ = pool.Exec(ctx, `DELETE FROM auth_tokens WHERE user_id LIKE 'test-email-%'`)
	_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'test-email-%'`)
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM auth_tokens WHERE user_id LIKE 'test-email-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'test-email-%'`)
	})
	return pool
}

// mkUser inserts an unverified account the way registration does.
func mkUser(t *testing.T, pool *pgxpool.Pool, id, email string) string {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, email, password_hash, name, account_type, created_at, email_verified_at)
		 VALUES ($1, $2, 'x', 'Test', 'person', NOW(), NULL)
		 ON CONFLICT (id) DO UPDATE SET email = EXCLUDED.email, email_verified_at = NULL`,
		id, email); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	return id
}

func hashOf(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// TestTokenIsSingleUseAndInvalidatesThePreviousOne is the whole safety story of
// the table: the hash stored is not the token, a token can be spent once, and
// issuing a new one kills the old one (so "send it again" cannot leave two live
// links in two inboxes).
func TestTokenIsSingleUseAndInvalidatesThePreviousOne(t *testing.T) {
	repo, pool := newTestRepo(t), tokenPool(t)
	ctx := context.Background()
	userID := mkUser(t, pool, "test-email-user-1", "test-email-1@example.com")

	first := "tok-first-abc"
	if err := repo.CreateToken(ctx, &model.AuthToken{
		ID: "test-email-tok-1", UserID: userID, Purpose: model.TokenPurposeVerifyEmail,
		TokenHash: hashOf(first), Email: "test-email-1@example.com",
		ExpiresAt: time.Now().UTC().Add(time.Hour), CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := repo.TokenByHash(ctx, hashOf(first))
	if err != nil || got == nil {
		t.Fatalf("lookup by hash: %v (%v)", got, err)
	}
	if got.TokenHash == first {
		t.Fatal("the plaintext token must never be stored")
	}
	if !got.Usable(time.Now().UTC()) {
		t.Fatal("a fresh token must be usable")
	}
	if _, err := repo.TokenByHash(ctx, first); err != nil {
		t.Fatalf("lookup: %v", err)
	} else if g2, _ := repo.TokenByHash(ctx, first); g2 != nil {
		t.Fatal("the plaintext must not match any row")
	}

	// Spending it works exactly once.
	if ok, err := repo.ConsumeToken(ctx, got.ID); err != nil || !ok {
		t.Fatalf("consume = %v (%v), want true", ok, err)
	}
	if ok, _ := repo.ConsumeToken(ctx, got.ID); ok {
		t.Fatal("a token must not be spendable twice")
	}
	spent, _ := repo.TokenByHash(ctx, hashOf(first))
	if spent.Usable(time.Now().UTC()) {
		t.Fatal("a spent token must not read as usable")
	}

	// A new token of the same purpose invalidates the unused older one.
	second := "tok-second-abc"
	if err := repo.CreateToken(ctx, &model.AuthToken{
		ID: "test-email-tok-2", UserID: userID, Purpose: model.TokenPurposeVerifyEmail,
		TokenHash: hashOf(second), Email: "test-email-1@example.com",
		ExpiresAt: time.Now().UTC().Add(time.Hour), CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("create second: %v", err)
	}
	if old, _ := repo.TokenByHash(ctx, hashOf(first)); old == nil || old.Usable(time.Now().UTC()) {
		t.Fatal("issuing a new link must retire the previous one")
	}
	if fresh, _ := repo.TokenByHash(ctx, hashOf(second)); fresh == nil || !fresh.Usable(time.Now().UTC()) {
		t.Fatal("the new link must be usable")
	}

	// An expired token is not usable, whatever else is true of it.
	expired := "tok-expired-abc"
	if err := repo.CreateToken(ctx, &model.AuthToken{
		ID: "test-email-tok-3", UserID: userID, Purpose: model.TokenPurposeResetPassword,
		TokenHash: hashOf(expired), Email: "test-email-1@example.com",
		ExpiresAt: time.Now().UTC().Add(-time.Minute), CreatedAt: time.Now().UTC().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("create expired: %v", err)
	}
	if tk, _ := repo.TokenByHash(ctx, hashOf(expired)); tk == nil || tk.Usable(time.Now().UTC()) {
		t.Fatal("an expired token must not be usable")
	}

	// The rate-limit counter sees what was issued in the window.
	n, err := repo.CountTokensSince(ctx, "test-email-1@example.com", model.TokenPurposeVerifyEmail, time.Now().UTC().Add(-time.Minute))
	if err != nil || n != 2 {
		t.Fatalf("count = %d (%v), want 2 in the last minute", n, err)
	}
	n, _ = repo.CountTokensSince(ctx, "test-email-1@example.com", model.TokenPurposeVerifyEmail, time.Now().UTC().Add(-time.Hour*24))
	if n != 2 {
		t.Fatalf("count over a day = %d, want 2", n)
	}
}

// TestEmailVerificationAndPasswordWrites: the three columns the flows move, and
// the fact that a reset bumps the token version (which is what ends sessions).
func TestEmailVerificationAndPasswordWrites(t *testing.T) {
	repo, pool := newTestRepo(t), tokenPool(t)
	ctx := context.Background()
	userID := mkUser(t, pool, "test-email-user-2", "test-email-2@example.com")

	before, err := repo.GetUserByID(ctx, userID)
	if err != nil || before == nil {
		t.Fatalf("get: %v (%v)", before, err)
	}
	if before.EmailVerified() {
		t.Fatal("the fixture must start unverified")
	}

	verified, err := repo.MarkEmailVerified(ctx, userID)
	if err != nil || verified == nil {
		t.Fatalf("mark verified: %v (%v)", verified, err)
	}
	if !verified.EmailVerified() {
		t.Fatal("the account must read as verified")
	}
	firstAt := *verified.EmailVerifiedAt
	// A second call changes nothing: the timestamp is the FIRST confirmation.
	again, _ := repo.MarkEmailVerified(ctx, userID)
	if again == nil || !again.EmailVerifiedAt.Equal(firstAt) {
		t.Fatal("a repeated verification must not move the timestamp")
	}

	// A reset writes the hash AND bumps the version.
	reset, err := repo.SetPasswordHash(ctx, userID, "new-hash")
	if err != nil || reset == nil {
		t.Fatalf("set password: %v (%v)", reset, err)
	}
	if reset.PasswordHash != "new-hash" {
		t.Fatalf("hash = %q", reset.PasswordHash)
	}
	if reset.TokenVersion != before.TokenVersion+1 {
		t.Fatalf("token_version = %d, want %d — a reset must retire older tokens",
			reset.TokenVersion, before.TokenVersion+1)
	}
	if v, err := repo.TokenVersion(ctx, userID); err != nil || v != reset.TokenVersion {
		t.Fatalf("TokenVersion = %d (%v), want %d", v, err, reset.TokenVersion)
	}

	// The address change: pending first, applied only with the expected value.
	pending, err := repo.SetPendingEmail(ctx, userID, "test-email-new@example.com")
	if err != nil || pending == nil {
		t.Fatalf("set pending: %v (%v)", pending, err)
	}
	if pending.PendingEmail != "test-email-new@example.com" || pending.Email != "test-email-2@example.com" {
		t.Fatalf("pending = %q, email = %q — the account keeps its current address", pending.PendingEmail, pending.Email)
	}
	// A stale link (the pending address has changed since) applies nothing.
	if wrong, err := repo.ApplyPendingEmail(ctx, userID, "test-email-other@example.com"); err != nil {
		t.Fatalf("apply stale: %v", err)
	} else if wrong != nil {
		t.Fatal("a stale confirmation must not apply anything")
	}
	applied, err := repo.ApplyPendingEmail(ctx, userID, "test-email-new@example.com")
	if err != nil || applied == nil {
		t.Fatalf("apply: %v (%v)", applied, err)
	}
	if applied.Email != "test-email-new@example.com" || applied.PendingEmail != "" {
		t.Fatalf("user = %+v, want the new address applied and nothing pending", applied)
	}
	if !applied.EmailVerified() {
		t.Fatal("a confirmed address is a verified address")
	}
}

// TestBootingDoesNotVerifyAnybody pins the thing that is easy to reintroduce.
// initSchema runs on EVERY start (dbutil.InitSchema executes the whole slice),
// so anything in it has to be safe to run again — and "mark the unverified as
// verified" is not, however idempotent its WHERE clause looks. An account that
// had never confirmed its address used to be confirmed by the next restart of
// this service, which dissolved the gate it belongs to; this test fails if that
// comes back.
func TestBootingDoesNotVerifyAnybody(t *testing.T) {
	pool := tokenPool(t) // the raw pool: the row has to exist BEFORE the schema runs
	ctx := context.Background()
	email := fmt.Sprintf("test-unverified-%d@example.com", time.Now().UnixNano())
	// A row the way an unconfirmed e-mail signup leaves it.
	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, email, name, account_type, created_at, email_verified_at)
		 VALUES ($1, $2, 'Old', 'person', NOW() - INTERVAL '90 days', NULL)
		 ON CONFLICT (id) DO UPDATE SET email_verified_at = NULL`,
		"test-unverified-boot", email); err != nil {
		t.Fatalf("insert: %v", err)
	}

	repo := newTestRepo(t) // ← this boots the schema, which is what is under test

	u, err := repo.GetUserByID(ctx, "test-unverified-boot")
	if err != nil || u == nil {
		t.Fatalf("get: %v (%v)", u, err)
	}
	if u.EmailVerified() {
		t.Fatal("booting verified an account that never confirmed its address")
	}
}

// TestEmailBackfillLowersAddressesAndSkipsCollisions: the one-time statement that
// brings rows written before normalization into line. It must bring a mixed-case
// address down to its canonical form, and it must NOT take the service down over
// two accounts that differ only in case — that is a human decision, so the
// colliding pair is left exactly as it is and initSchema survives the boot.
func TestEmailBackfillLowersAddressesAndSkipsCollisions(t *testing.T) {
	repo, pool := newTestRepo(t), tokenPool(t)
	ctx := context.Background()

	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, email, name, account_type, created_at) VALUES
		   ('test-email-mixed', 'Test.Email.Backfill@Example.COM', 'Mixed', 'person', NOW()),
		   ('test-email-dup-a', 'Dup@example.com', 'DupA', 'person', NOW()),
		   ('test-email-dup-b', 'dup@example.com', 'DupB', 'person', NOW())
		 ON CONFLICT (id) DO UPDATE SET email = EXCLUDED.email`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// The same statement initSchema runs, verbatim in behaviour.
	if _, err := pool.Exec(ctx,
		`UPDATE users SET email = lower(email)
		  WHERE email <> lower(email)
		    AND NOT EXISTS (
		      SELECT 1 FROM users u2
		       WHERE u2.id <> users.id AND lower(u2.email) = lower(users.email)
		    )`); err != nil {
		t.Fatalf("the backfill must not fail on a colliding pair: %v", err)
	}

	lowered, err := repo.GetUserByEmail(ctx, "test.email.backfill@example.com")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if lowered == nil {
		t.Fatal("the mixed-case address was not lowered, so login could never find it")
	}
	// Both colliding rows survive, untouched: one of them is still mixed-case-ish
	// and only a human may merge them.
	var n int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM users WHERE id IN ('test-email-dup-a', 'test-email-dup-b')`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 2 {
		t.Fatalf("the colliding pair lost a row (%d left) — the backfill must skip, not delete", n)
	}
}
