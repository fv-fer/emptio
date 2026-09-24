package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// SetSold marks a listing sold: the offer ends but the advertising does not —
// visible_until becomes sold_at + the grace window, which keeps a sold ad in
// search for a day and then takes it out with no job involved.
//
// buyerID is the person the seller says bought it ("" = not saying) — recorded, not
// trusted. reserved_until is cleared here too: a hold on an ad that has just been sold is
// not a hold, and clearing it stops the deadline reviving if the listing is renewed. The
// reservation ROW is ended by the service, where the letters are.
func (r *PostgresRepository) SetSold(ctx context.Context, id, buyerID string) (bool, error) {
	return r.exec1(ctx, `sold`,
		`UPDATE listings SET status = 'sold',
		   sold_at = NOW(),
		   visible_until = NOW() + make_interval(secs => $2),
		   paused_until = NULL,
		   reserved_until = NULL,
		   sold_to_user_id = $3,
		   sale_confirmed_at = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status IN ('active', 'paused')`,
		id, int(model.SoldSearchGrace/time.Second), buyerParam(buyerID))
}

// SetPaused hides a listing for a holiday of the given days (1/3/7). The pause
// FREEZES the remaining duration: its length is known up front, so the deadline
// is extended by exactly the pause now, and a seller who takes a week off does not
// lose a week of their 30 days. An unlimited listing stays unlimited.
func (r *PostgresRepository) SetPaused(ctx context.Context, id string, days int) (bool, error) {
	return r.exec1(ctx, `pause`,
		`UPDATE listings SET status = 'paused',
		   paused_until = NOW() + make_interval(days => $2),
		   expires_at = CASE WHEN expires_at IS NULL THEN NULL
		                     ELSE expires_at + make_interval(days => $2) END,
		   visible_until = CASE WHEN expires_at IS NULL THEN NULL
		                        ELSE expires_at + make_interval(days => $2) END,
		   reserved_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'active'`,
		id, days)
}

// Resume returns a paused listing to active early, handing back the days the
// seller did not use: expires_at loses exactly the remainder of the pause, so the
// deadline lands within a second of where it was. The automatic resume in
// ResumeDue deliberately does NOT do this — the extension was applied at pause.
func (r *PostgresRepository) Resume(ctx context.Context, id string) (bool, error) {
	return r.exec1(ctx, `resume`,
		`UPDATE listings SET status = 'active',
		   expires_at = CASE WHEN expires_at IS NULL THEN NULL
		                     ELSE expires_at - GREATEST(paused_until - NOW(), INTERVAL '0') END,
		   visible_until = CASE WHEN expires_at IS NULL THEN NULL
		                        ELSE expires_at - GREATEST(paused_until - NOW(), INTERVAL '0') END,
		   paused_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'paused'`,
		id)
}

// SetRemoved takes a listing off the board for good: `removed` is terminal and the
// only state that leaves the search index, and the seller publishes a new listing
// instead — which is what keeps "ukljoneno" honest.
//
// `sold` is deliberately NOT accepted: a sold listing goes away on its own, and
// letting a seller delete the ad a buyer just confirmed would turn the confirmation
// into decoration. Any other row reports "not applied", which the service 409s.
func (r *PostgresRepository) SetRemoved(ctx context.Context, id string) (bool, error) {
	return r.exec1(ctx, `remove`,
		`UPDATE listings SET status = 'removed', paused_until = NULL, reserved_until = NULL, updated_at = NOW()
		 WHERE id = $1 AND status IN ('active', 'expired', 'paused')`,
		id)
}

// Renew publishes an expired listing again with a fresh duration, in one
// statement: status, the new deadline, the advertising deadline that follows it
// and the cleared sale/pause bookkeeping. `duration_days = 0` means unlimited,
// which is why both deadlines are written from the same CASE.
//
// Only an expired listing renews. The WHERE also accepts an `active` row whose
// deadline has already passed: between the deadline and the next sweeper tick such
// a listing reads as "istekao" to its seller, and refusing the button they are
// looking at would be a lie about what the API already told them.
func (r *PostgresRepository) Renew(ctx context.Context, id string, durationDays int) (bool, error) {
	return r.exec1(ctx, `renew`,
		`UPDATE listings SET status = 'active',
		   duration_days = $2,
		   expires_at = CASE WHEN $2::int = 0 THEN NULL
		                     ELSE NOW() + make_interval(days => $2::int) END,
		   visible_until = CASE WHEN $2::int = 0 THEN NULL
		                        ELSE NOW() + make_interval(days => $2::int) END,
		   paused_until = NULL,
		   sold_at = NULL,
		   reserved_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND (status = 'expired'
		   OR (status = 'active' AND expires_at IS NOT NULL AND expires_at <= NOW()))`,
		id, durationDays)
}

// Suspend puts a listing under moderation: it disappears from every read and its
// clock STOPS. expires_at is left exactly as it was, because the length of a review
// is not known in advance — the remaining duration is restored on approval instead.
// Only an active listing can be suspended: a paused or sold one is not on offer.
func (r *PostgresRepository) Suspend(ctx context.Context, id, reason string) (bool, error) {
	return r.exec1(ctx, `suspend`,
		`UPDATE listings SET status = 'suspended',
		   suspended_at = NOW(),
		   suspension_reason = $2,
		   paused_until = NULL,
		   reserved_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'active'`,
		id, reasonParam(reason))
}

// Approve restores a suspended listing with exactly the days it had when the
// review started: nothing was ticking while it was hidden, so a listing suspended
// with five days left comes back with five days left however long the review took.
func (r *PostgresRepository) Approve(ctx context.Context, id string) (bool, error) {
	return r.exec1(ctx, `approve`,
		`UPDATE listings SET status = 'active',
		   expires_at = CASE WHEN expires_at IS NULL THEN NULL
		                     ELSE NOW() + (expires_at - suspended_at) END,
		   visible_until = CASE WHEN expires_at IS NULL THEN NULL
		                        ELSE NOW() + (expires_at - suspended_at) END,
		   suspended_at = NULL,
		   suspension_reason = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'suspended' AND suspended_at IS NOT NULL`,
		id)
}

// Reject ends a review by removing the listing. The moderator's reason is kept so
// the seller is told why, while suspended_at is cleared: the row is no longer under
// review, it is gone.
func (r *PostgresRepository) Reject(ctx context.Context, id, reason string) (bool, error) {
	return r.exec1(ctx, `reject`,
		`UPDATE listings SET status = 'removed',
		   suspended_at = NULL,
		   suspension_reason = COALESCE($2, suspension_reason),
		   reserved_until = NULL,
		   updated_at = NOW()
		 WHERE id = $1 AND status = 'suspended'`,
		id, reasonParam(reason))
}

// defaultSweepBatch caps how many rows one statement flips.
const defaultSweepBatch = 500

// ExpireDue flips up to limit due `active` listings to `expired` and returns
// their ids. A nil now means "the database decides" (production: one clock); a
// pinned now is how tests run a sweep weeks into the future without waiting.
func (r *PostgresRepository) ExpireDue(ctx context.Context, now *time.Time, limit int) ([]string, error) {
	if limit <= 0 {
		limit = defaultSweepBatch
	}
	rows, err := r.pool.Query(ctx,
		`WITH due AS (
		   SELECT id FROM listings
		    WHERE status = 'active' AND expires_at IS NOT NULL
		      AND expires_at <= COALESCE($1::timestamptz, NOW())
		    ORDER BY expires_at
		    LIMIT $2
		    FOR UPDATE SKIP LOCKED
		 )
		 UPDATE listings l SET status = 'expired', reserved_until = NULL, updated_at = NOW()
		   FROM due WHERE l.id = due.id
		 RETURNING l.id`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("expire due listings: %w", err)
	}
	return collectIDs(rows)
}

// ResumeDue ends holidays that are over. It deliberately does NOT touch
// expires_at — the pause extension was applied when the pause started, and doing
// it here would extend the listing twice.
func (r *PostgresRepository) ResumeDue(ctx context.Context, now *time.Time, limit int) ([]string, error) {
	if limit <= 0 {
		limit = defaultSweepBatch
	}
	rows, err := r.pool.Query(ctx,
		`WITH due AS (
		   SELECT id FROM listings
		    WHERE status = 'paused' AND paused_until IS NOT NULL
		      AND paused_until <= COALESCE($1::timestamptz, NOW())
		    ORDER BY paused_until
		    LIMIT $2
		    FOR UPDATE SKIP LOCKED
		 )
		 UPDATE listings l SET status = 'active', paused_until = NULL, updated_at = NOW()
		   FROM due WHERE l.id = due.id
		 RETURNING l.id`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("resume due listings: %w", err)
	}
	return collectIDs(rows)
}

// sweepLockKey is this service's advisory-lock key (an arbitrary constant that
// must never change while an old replica could still hold it).
const sweepLockKey int64 = 0x656d7074696f

// TrySweepLock takes a session-level advisory lock so only one replica sweeps at
// a time. (nil, false, nil) means another replica is already sweeping and this tick
// should be skipped, which is not an error.
//
// The lock is held on one pooled connection for the pass and released explicitly;
// a crashed sweeper drops the connection with it, so a dead process cannot block
// the next tick.
func (r *PostgresRepository) TrySweepLock(ctx context.Context) (func(context.Context), bool, error) {
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire sweep connection: %w", err)
	}
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, sweepLockKey).Scan(&got); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("try advisory lock: %w", err)
	}
	if !got {
		conn.Release()
		return nil, false, nil
	}
	release := func(ctx context.Context) {
		// Unlock on the SAME connection, then hand it back to the pool. A
		// failure here is not fatal: releasing the connection ends the session
		// lock anyway once the pool closes it.
		_, _ = conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, sweepLockKey)
		conn.Release()
	}
	return release, true, nil
}

// DocCounts counts, per root category, the listings that own a search document
// (every row that is not removed — the projection mirrors hidden states rather
// than deleting them). `make verify-search` compares these with the index.
func (r *PostgresRepository) DocCounts(ctx context.Context) (map[string]int, error) {
	rows, err := r.pool.Query(ctx, `
		WITH RECURSIVE roots(id, parent_id, root) AS (
			SELECT id, parent_id, id FROM categories WHERE parent_id IS NULL
			UNION ALL
			SELECT c.id, c.parent_id, r.root FROM categories c JOIN roots r ON c.parent_id = r.id
		)
		SELECT roots.root, count(*)
		FROM listings l
		JOIN roots ON roots.id = l.category_id
		WHERE l.status <> 'removed'
		GROUP BY roots.root
		ORDER BY roots.root`)
	if err != nil {
		return nil, fmt.Errorf("doc counts: %w", err)
	}
	defer rows.Close()

	out := map[string]int{}
	for rows.Next() {
		var root string
		var n int
		if err := rows.Scan(&root, &n); err != nil {
			return nil, fmt.Errorf("scan doc count: %w", err)
		}
		out[root] = n
	}
	return out, rows.Err()
}
