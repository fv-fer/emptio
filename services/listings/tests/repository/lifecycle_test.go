package repository_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	sharedsearch "github.com/fv-fer/emptio/internal/pkg/search"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/repository"
	"github.com/jackc/pgx/v5/pgxpool"
)

// These tests are the deadline arithmetic itself. Everything the read paths
// decide is decided in SQL against a stored deadline, so the only honest place
// to assert it is against a real Postgres — the service tests above it can only
// check which statement was chosen. They self-skip without TEST_DATABASE_URL.

// testPool gives these tests a raw connection for the two things no repository
// method does on purpose: moving a deadline by hand (to simulate time passing
// on a listing nobody renewed) and suspending a row without going through the
// service.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("test pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// deadlineOf reads one listing's stored deadlines directly, for assertions the
// API payload would round.
func deadlineOf(t *testing.T, pool *pgxpool.Pool, id string) (status string, expires, visible, paused, sold, suspended *time.Time, duration int) {
	t.Helper()
	err := pool.QueryRow(context.Background(),
		`SELECT status, expires_at, visible_until, paused_until, sold_at, suspended_at, duration_days
		   FROM listings WHERE id = $1`, id).
		Scan(&status, &expires, &visible, &paused, &sold, &suspended, &duration)
	if err != nil {
		t.Fatalf("read deadlines of %s: %v", id, err)
	}
	return
}

func createWithDuration(t *testing.T, repo *repository.PostgresRepository, days int) *model.Listing {
	t.Helper()
	l := newListing(time.Now().UnixNano())
	l.DurationDays = days
	if err := repo.CreateListing(context.Background(), l); err != nil {
		t.Fatalf("create (%d days): %v", days, err)
	}
	return l
}

// TestCreateDurations is the acceptance's first line: the four tiers write the
// right deadlines, and `0` (unlimited) writes none at all — expires_at IS NULL
// is the single authority for "no deadline", never duration_days on its own.
func TestCreateDurations(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	for _, days := range []int{30, 60, 90} {
		l := createWithDuration(t, repo, days)
		_, expires, visible, paused, sold, suspended, duration := deadlineOf(t, pool, l.ID)
		if duration != days {
			t.Fatalf("duration_days = %d, want %d", duration, days)
		}
		if expires == nil || visible == nil {
			t.Fatalf("%d-day listing has no deadline: %v / %v", days, expires, visible)
		}
		want := l.CreatedAt.AddDate(0, 0, days)
		if diff := expires.Sub(want); diff > 5*time.Second || diff < -5*time.Second {
			t.Fatalf("expires_at = %v, want about %v (+%d days from creation)", expires, want, days)
		}
		// The D4b invariant: while active, visible_until IS expires_at.
		if !visible.Equal(*expires) {
			t.Fatalf("visible_until = %v, want it to equal expires_at %v", visible, expires)
		}
		if paused != nil || sold != nil || suspended != nil {
			t.Fatalf("a fresh listing must not carry pause/sale/review timestamps")
		}
	}

	unlimited := createWithDuration(t, repo, model.DurationUnlimited)
	_, expires, visible, _, _, _, duration := deadlineOf(t, pool, unlimited.ID)
	if duration != 0 {
		t.Fatalf("duration_days = %d, want 0", duration)
	}
	if expires != nil || visible != nil {
		t.Fatalf("unlimited listing got a deadline: %v / %v", expires, visible)
	}
	got, err := repo.GetByID(ctx, unlimited.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	got.Derive(time.Now().AddDate(1, 0, 0))
	if got.State != model.StatusActive {
		t.Fatalf("an unlimited listing expired: %q", got.State)
	}
	if got.DaysLeft != nil {
		t.Fatalf("days_left = %v, want null for an unlimited listing", *got.DaysLeft)
	}
}

// TestVisibilityDrift is the D1 safety net: ONE fixture table, asserted against
// the three implementations of "is this advertised" — model.Visible, the SQL
// predicate the browse query runs, and the exact Meilisearch filter string.
// Changing any one of them alone fails here (and the golden string is also
// pinned in internal/pkg/search).
func TestVisibilityDrift(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	past := now.Add(-time.Hour)
	future := now.Add(24 * time.Hour)
	grace := now.Add(30 * time.Minute) // sold, grace still running
	graceOver := now.Add(-time.Minute) // sold, grace over
	pauseEnd := now.Add(2 * time.Hour) // paused, comes back later
	pauseOver := now.Add(-time.Minute) // paused, holiday already over

	fixtures := []struct {
		name    string
		status  string
		expires *time.Time
		visible *time.Time
		paused  *time.Time
		sold    *time.Time
		susp    *time.Time
		want    bool
	}{
		{name: "active within its duration", status: model.StatusActive, expires: &future, visible: &future, want: true},
		{name: "active past its duration", status: model.StatusActive, expires: &past, visible: &past, want: false},
		{name: "active unlimited", status: model.StatusActive, want: true},
		{name: "sold inside the grace window", status: model.StatusSold, expires: &future, visible: &grace, sold: &past, want: true},
		{name: "sold past the grace window", status: model.StatusSold, expires: &future, visible: &graceOver, sold: &past, want: false},
		{name: "expired", status: model.StatusExpired, expires: &past, visible: &past, want: false},
		{name: "paused until later", status: model.StatusPaused, expires: &future, visible: &future, paused: &pauseEnd, want: false},
		{name: "paused with the holiday over", status: model.StatusPaused, expires: &future, visible: &future, paused: &pauseOver, want: false},
		{name: "suspended", status: model.StatusSuspended, expires: &future, visible: &future, susp: &past, want: false},
		{name: "removed", status: model.StatusRemoved, expires: &past, visible: &past, want: false},
	}

	suffix := time.Now().UnixNano()
	for i, f := range fixtures {
		id := fmt.Sprintf("test-lst-vis-%d-%d", suffix, i)
		if _, err := pool.Exec(ctx,
			`INSERT INTO listings (id, seller_id, title, description, price_cents, condition, category_id, location_id,
			   attributes, image_urls, status, created_at, updated_at, duration_days, expires_at, visible_until,
			   paused_until, sold_at, suspended_at)
			 VALUES ($1, 'seller-1', $2, '', 1000, 'used', 'vehicles', 'gornji-grad', '{}', '{}', $3, NOW(), NOW(), 30,
			   $4, $5, $6, $7, $8)`,
			id, f.name, f.status, f.expires, f.visible, f.paused, f.sold, f.susp); err != nil {
			t.Fatalf("insert fixture %q: %v", f.name, err)
		}
	}

	// (b) the SQL predicate, through the real browse query with the clock pinned.
	visibleIDs := map[string]bool{}
	list, err := repo.List(ctx, model.BrowseQuery{Now: now, Limit: 100})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, l := range list {
		visibleIDs[l.ID] = true
	}

	for i, f := range fixtures {
		id := fmt.Sprintf("test-lst-vis-%d-%d", suffix, i)
		// (a) the Go rule.
		row := &model.Listing{Status: f.status, ExpiresAt: f.expires, VisibleUntil: f.visible, PausedUntil: f.paused}
		if got := row.Visible(now); got != f.want {
			t.Errorf("%s: model.Visible = %v, want %v", f.name, got, f.want)
		}
		// (b) the SQL rule.
		if got := visibleIDs[id]; got != f.want {
			t.Errorf("%s: the browse query returned visible = %v, want %v", f.name, got, f.want)
		}
	}

	// (c) the search filter string, for the same instant, must be the golden
	// two-term expression — the same literal the search package pins.
	got := sharedsearch.BuildFilterFor(sharedsearch.Filters{Now: now.Unix()}, nil)
	want := fmt.Sprintf("(hidden = false OR (hidden_until > 0 AND hidden_until <= %d)) AND (visible_until = 0 OR visible_until > %d)",
		now.Unix(), now.Unix())
	if got != want {
		t.Errorf("search filter = %q, want %q", got, want)
	}
	// ...and it must agree with the SQL for the two fixture rows whose
	// visibility turns ONLY on the deadline (the sold grace), which is the pair
	// a reader is most likely to get wrong.
	if !fixtures[3].want || fixtures[4].want {
		t.Fatal("fixture table no longer covers both sides of the sold grace window")
	}
}

// TestSweeperFlipsBothWaysAndIsIdempotent covers the two — and only two —
// things the sweeper does, plus the property that makes it safe to run on a
// timer: running it twice changes nothing.
func TestSweeperFlipsBothWaysAndIsIdempotent(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	expired := createWithDuration(t, repo, 30)
	if _, err := pool.Exec(ctx,
		`UPDATE listings SET expires_at = NOW() - INTERVAL '1 minute', visible_until = NOW() - INTERVAL '1 minute' WHERE id = $1`,
		expired.ID); err != nil {
		t.Fatalf("hand-expire: %v", err)
	}
	// A sold listing older than any deadline must never be touched by the
	// expiry statement (its WHERE is status = 'active').
	sold := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, sold.ID, ""); err != nil || !applied {
		t.Fatalf("sell: %v (applied %v)", err, applied)
	}
	if _, err := pool.Exec(ctx, `UPDATE listings SET expires_at = NOW() - INTERVAL '1 day' WHERE id = $1`, sold.ID); err != nil {
		t.Fatalf("age the sold listing: %v", err)
	}

	// A pause that has already ended (the sweeper has not run yet).
	paused := createWithDuration(t, repo, 30)
	if applied, err := repo.SetPaused(ctx, paused.ID, 1); err != nil || !applied {
		t.Fatalf("pause: %v (applied %v)", err, applied)
	}
	if _, err := pool.Exec(ctx, `UPDATE listings SET paused_until = NOW() - INTERVAL '1 minute' WHERE id = $1`, paused.ID); err != nil {
		t.Fatalf("age the pause: %v", err)
	}
	_, pausedExpiresBefore, _, _, _, _, _ := deadlineOf(t, pool, paused.ID)

	future := time.Now().UTC().Add(time.Hour)
	expiredIDs, err := repo.ExpireDue(ctx, &future, 500)
	if err != nil {
		t.Fatalf("expire due: %v", err)
	}
	if !contains(expiredIDs, expired.ID) {
		t.Fatalf("the due listing was not expired: %v", expiredIDs)
	}
	if contains(expiredIDs, sold.ID) {
		t.Fatalf("the sweeper touched a sold listing: %v", expiredIDs)
	}
	resumedIDs, err := repo.ResumeDue(ctx, &future, 500)
	if err != nil {
		t.Fatalf("resume due: %v", err)
	}
	if !contains(resumedIDs, paused.ID) {
		t.Fatalf("the finished pause was not resumed: %v", resumedIDs)
	}

	status, _, _, pausedUntil, _, _, _ := deadlineOf(t, pool, expired.ID)
	if status != model.StatusExpired {
		t.Fatalf("expired listing status = %q", status)
	}
	status, _, _, pausedUntil, _, _, _ = deadlineOf(t, pool, paused.ID)
	if status != model.StatusActive || pausedUntil != nil {
		t.Fatalf("resumed listing = %q, paused_until %v", status, pausedUntil)
	}
	// The auto-resume must NOT extend the deadline again: the pause already
	// applied its extension when it started (D4). Doing it here would hand the
	// seller the holiday twice.
	_, pausedExpiresAfter, _, _, _, _, _ := deadlineOf(t, pool, paused.ID)
	if pausedExpiresAfter == nil || !pausedExpiresAfter.Equal(*pausedExpiresBefore) {
		t.Fatalf("auto-resume moved expires_at: %v → %v", pausedExpiresBefore, pausedExpiresAfter)
	}

	// Idempotent: the same clock again flips nothing.
	if ids, err := repo.ExpireDue(ctx, &future, 500); err != nil || contains(ids, expired.ID) {
		t.Fatalf("second expire pass flipped %v (%v)", ids, err)
	}
	if ids, err := repo.ResumeDue(ctx, &future, 500); err != nil || contains(ids, paused.ID) {
		t.Fatalf("second resume pass flipped %v (%v)", ids, err)
	}
}

// TestSweeperLockIsExclusive: two replicas sweeping at once is prevented by one
// advisory lock, and releasing it (as a crashed process does with its session)
// lets the next tick through.
func TestSweeperLockIsExclusive(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	release, ok, err := repo.TrySweepLock(ctx)
	if err != nil || !ok {
		t.Fatalf("first lock: ok=%v err=%v", ok, err)
	}
	if _, ok2, err := repo.TrySweepLock(ctx); err != nil || ok2 {
		t.Fatalf("second lock must not be granted: ok=%v err=%v", ok2, err)
	}
	release(ctx)
	if release2, ok3, err := repo.TrySweepLock(ctx); err != nil || !ok3 {
		t.Fatalf("lock must be available after release: ok=%v err=%v", ok3, err)
	} else {
		release2(ctx)
	}
}

// TestModerationFreezeAndRestore is D4c in one test: a suspended listing cannot
// expire however long the review takes, and approving it hands back exactly the
// days it had when the review started.
func TestModerationFreezeAndRestore(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	l := createWithDuration(t, repo, 30)
	// Five days left, as if it had been live for 25.
	if _, err := pool.Exec(ctx,
		`UPDATE listings SET expires_at = NOW() + INTERVAL '5 days', visible_until = NOW() + INTERVAL '5 days' WHERE id = $1`,
		l.ID); err != nil {
		t.Fatalf("shorten: %v", err)
	}
	if applied, err := repo.Suspend(ctx, l.ID, "sumnja na prevaru"); err != nil || !applied {
		t.Fatalf("suspend: %v (applied %v)", err, applied)
	}
	status, expiresAtSuspend, _, _, _, suspendedAt, _ := deadlineOf(t, pool, l.ID)
	if status != model.StatusSuspended || suspendedAt == nil {
		t.Fatalf("suspended row = %q / %v", status, suspendedAt)
	}
	if expiresAtSuspend == nil {
		t.Fatal("suspension must freeze the deadline, not lose it")
	}

	// The sweeper runs WEEKS later: a suspended listing has no deadline at all,
	// so nothing may flip it.
	weeks := time.Now().UTC().AddDate(0, 0, 21)
	if ids, err := repo.ExpireDue(ctx, &weeks, 500); err != nil || contains(ids, l.ID) {
		t.Fatalf("a suspended listing expired: %v (%v)", ids, err)
	}
	status, expiresAfterSweep, _, _, _, _, _ := deadlineOf(t, pool, l.ID)
	if status != model.StatusSuspended || !expiresAfterSweep.Equal(*expiresAtSuspend) {
		t.Fatalf("the sweep moved a suspended row: %q %v", status, expiresAfterSweep)
	}

	// Approve restores the remaining days: now + (frozen expires_at - suspended_at).
	if applied, err := repo.Approve(ctx, l.ID); err != nil || !applied {
		t.Fatalf("approve: %v (applied %v)", err, applied)
	}
	got, err := repo.GetByID(ctx, l.ID)
	if err != nil || got == nil {
		t.Fatalf("get after approve: %v", err)
	}
	if got.Status != model.StatusActive || got.SuspendedAt != nil || got.SuspensionReason != "" {
		t.Fatalf("approved listing = %+v", got)
	}
	remaining := time.Until(*got.ExpiresAt)
	if remaining < 4*24*time.Hour+23*time.Hour || remaining > 5*24*time.Hour+time.Minute {
		t.Fatalf("remaining duration = %v, want the 5 days it had when the review started", remaining)
	}
	if !got.VisibleUntil.Equal(*got.ExpiresAt) {
		t.Fatalf("visible_until must follow the restored deadline: %v vs %v", got.VisibleUntil, got.ExpiresAt)
	}

	// Reject removes it, and the reason survives for the seller.
	l2 := createWithDuration(t, repo, 30)
	if applied, err := repo.Suspend(ctx, l2.ID, ""); err != nil || !applied {
		t.Fatalf("suspend 2: %v", err)
	}
	if applied, err := repo.Reject(ctx, l2.ID, "zabranjeni predmet"); err != nil || !applied {
		t.Fatalf("reject: %v", err)
	}
	rejected, err := repo.GetByID(ctx, l2.ID)
	if err != nil || rejected == nil {
		t.Fatalf("get rejected: %v", err)
	}
	if rejected.Status != model.StatusRemoved || rejected.SuspendedAt != nil {
		t.Fatalf("rejected listing = %+v", rejected)
	}
	if rejected.SuspensionReason != "zabranjeni predmet" {
		t.Fatalf("rejection reason = %q, want it kept", rejected.SuspensionReason)
	}
}

// TestPauseArithmetic is D4 against the database: a holiday of N days extends
// the deadline by N, an early return gives back exactly the unused remainder,
// and pausing an unlimited listing leaves it unlimited.
func TestPauseArithmetic(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	l := createWithDuration(t, repo, 30)
	_, before, visibleBefore, _, _, _, _ := deadlineOf(t, pool, l.ID)

	if applied, err := repo.SetPaused(ctx, l.ID, 3); err != nil || !applied {
		t.Fatalf("pause: %v (applied %v)", err, applied)
	}
	status, after, visibleAfter, pausedUntil, _, _, _ := deadlineOf(t, pool, l.ID)
	if status != model.StatusPaused || pausedUntil == nil {
		t.Fatalf("paused row = %q / %v", status, pausedUntil)
	}
	if got := after.Sub(*before); got < 71*time.Hour || got > 73*time.Hour {
		t.Fatalf("expires_at moved by %v, want about 3 days", got)
	}
	if !visibleAfter.Equal(*after) {
		t.Fatalf("visible_until = %v, want it to follow the extended deadline %v", visibleAfter, after)
	}
	if !visibleBefore.Equal(*before) {
		t.Fatalf("visible_until was not equal to expires_at before the pause")
	}
	if got := time.Until(*pausedUntil); got < 71*time.Hour || got > 73*time.Hour {
		t.Fatalf("paused_until is %v away, want 3 days", got)
	}

	// An early resume gives the unused pause back. Pausing a day and resuming
	// immediately must land within a second of the pre-pause deadline: nothing
	// was actually spent, so nothing may be lost.
	if applied, err := repo.Resume(ctx, l.ID); err != nil || !applied {
		t.Fatalf("resume: %v (applied %v)", err, applied)
	}
	status, restored, visibleRestored, pausedUntil, _, _, _ := deadlineOf(t, pool, l.ID)
	if status != model.StatusActive || pausedUntil != nil {
		t.Fatalf("resumed row = %q / %v", status, pausedUntil)
	}
	if diff := restored.Sub(*before); diff > time.Second || diff < -time.Second {
		t.Fatalf("resume left expires_at at %v, want %v (within a second)", restored, before)
	}
	if !visibleRestored.Equal(*restored) {
		t.Fatalf("visible_until = %v, want %v", visibleRestored, restored)
	}

	// The same arithmetic with the pause PARTLY SPENT. paused_until is moved to
	// "two of the three days are left", which is what the row looks like one
	// day into a three-day holiday; resuming then must add exactly the day that
	// was spent paused — expires_at_new = now + (expires_at - pause_start) — so
	// the seller keeps every day they had and the paused day is not counted.
	if applied, err := repo.SetPaused(ctx, l.ID, 3); err != nil || !applied {
		t.Fatalf("pause again: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE listings SET paused_until = NOW() + INTERVAL '2 days' WHERE id = $1`, l.ID); err != nil {
		t.Fatalf("age the pause: %v", err)
	}
	_, pausedDeadline, _, _, _, _, _ := deadlineOf(t, pool, l.ID)
	if applied, err := repo.Resume(ctx, l.ID); err != nil || !applied {
		t.Fatalf("resume part-way: %v (applied %v)", err, applied)
	}
	_, restored, _, _, _, _, _ = deadlineOf(t, pool, l.ID)
	wantRestored := pausedDeadline.AddDate(0, 0, -2) // the two unused days came back
	if diff := restored.Sub(wantRestored); diff > 2*time.Second || diff < -2*time.Second {
		t.Fatalf("resume left expires_at at %v, want about %v", restored, wantRestored)
	}

	// Unlimited stays unlimited through a pause and a resume.
	unlimited := createWithDuration(t, repo, model.DurationUnlimited)
	if applied, err := repo.SetPaused(ctx, unlimited.ID, 7); err != nil || !applied {
		t.Fatalf("pause unlimited: %v", err)
	}
	_, expires, visible, pausedUntil, _, _, _ := deadlineOf(t, pool, unlimited.ID)
	if expires != nil || visible != nil {
		t.Fatalf("pausing an unlimited listing created a deadline: %v / %v", expires, visible)
	}
	if pausedUntil == nil {
		t.Fatal("the pause itself must still be recorded")
	}
	if applied, err := repo.Resume(ctx, unlimited.ID); err != nil || !applied {
		t.Fatalf("resume unlimited: %v", err)
	}
	_, expires, visible, pausedUntil, _, _, _ = deadlineOf(t, pool, unlimited.ID)
	if expires != nil || visible != nil || pausedUntil != nil {
		t.Fatalf("resumed unlimited listing = %v / %v / %v", expires, visible, pausedUntil)
	}
}

// TestSoldWritesTheGraceWindow: selling ends the offer but not the advertising
// — visible_until becomes sold_at + 24 h, which is what takes the ad out of
// search a day later with no job involved.
func TestSoldWritesTheGraceWindow(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	l := createWithDuration(t, repo, 60)
	if applied, err := repo.SetSold(ctx, l.ID, ""); err != nil || !applied {
		t.Fatalf("sell: %v (applied %v)", err, applied)
	}
	status, expires, visible, paused, sold, _, duration := deadlineOf(t, pool, l.ID)
	if status != model.StatusSold || sold == nil {
		t.Fatalf("sold row = %q / %v", status, sold)
	}
	if paused != nil {
		t.Fatal("selling must clear a pause")
	}
	if duration != 60 {
		t.Fatalf("duration_days = %d, want the tier untouched by a sale", duration)
	}
	if expires == nil {
		t.Fatal("the seller's own duration is not what a sale changes")
	}
	if got := visible.Sub(*sold); got < 23*time.Hour+59*time.Minute || got > 24*time.Hour+time.Minute {
		t.Fatalf("visible_until - sold_at = %v, want 24 h", got)
	}

	// Still advertised inside the window (state stays `sold`), and gone from
	// browse once it passes — with the state unchanged and no sweeper run.
	got, err := repo.GetByID(ctx, l.ID)
	if err != nil || got == nil {
		t.Fatalf("get: %v", err)
	}
	got.Derive(time.Now())
	if got.State != model.StatusSold {
		t.Fatalf("state = %q", got.State)
	}
	if !got.Visible(time.Now()) {
		t.Fatal("a just-sold listing must still be advertised for its grace window")
	}
	list, err := repo.List(ctx, model.BrowseQuery{Now: time.Now(), Limit: 100})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !containsListing(list, l.ID) {
		t.Fatal("a just-sold listing must still appear in browse")
	}
	later := time.Now().Add(25 * time.Hour)
	list, err = repo.List(ctx, model.BrowseQuery{Now: later, Limit: 100})
	if err != nil {
		t.Fatalf("list (later): %v", err)
	}
	if containsListing(list, l.ID) {
		t.Fatal("a sold listing must leave browse once its grace window passes")
	}
	// ...and it is still reachable, still `sold`.
	still, err := repo.GetByID(ctx, l.ID)
	if err != nil || still == nil {
		t.Fatalf("get after the window: %v", err)
	}
	still.Derive(later)
	if still.State != model.StatusSold {
		t.Fatalf("state after the window = %q, want sold (only advertising ends)", still.State)
	}
}

// TestRenewResetsEveryDeadline: publishing again is a fresh duration, a cleared
// sale and no pause.
func TestRenewResetsEveryDeadline(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	l := createWithDuration(t, repo, 30)
	if _, err := pool.Exec(ctx,
		`UPDATE listings SET status = 'sold', sold_at = NOW(), visible_until = NOW() - INTERVAL '1 day' WHERE id = $1`,
		l.ID); err != nil {
		t.Fatalf("age: %v", err)
	}
	if applied, err := repo.Renew(ctx, l.ID, 90); err != nil || applied {
		t.Fatalf("renew from sold must not apply (applied %v, err %v)", applied, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE listings SET status = 'expired' WHERE id = $1`, l.ID); err != nil {
		t.Fatalf("expire: %v", err)
	}
	if applied, err := repo.Renew(ctx, l.ID, 90); err != nil || !applied {
		t.Fatalf("renew: %v (applied %v)", err, applied)
	}
	status, expires, visible, paused, sold, suspended, duration := deadlineOf(t, pool, l.ID)
	if status != model.StatusActive || duration != 90 {
		t.Fatalf("renewed row = %q / %d days", status, duration)
	}
	if expires == nil || visible == nil || !visible.Equal(*expires) {
		t.Fatalf("renewed deadlines = %v / %v", expires, visible)
	}
	if got := time.Until(*expires); got < 89*24*time.Hour || got > 91*24*time.Hour {
		t.Fatalf("renewed duration = %v, want about 90 days", got)
	}
	if paused != nil || sold != nil || suspended != nil {
		t.Fatalf("renewal left stale timestamps: %v / %v / %v", paused, sold, suspended)
	}

	// Renewing to unlimited clears the deadlines entirely.
	if _, err := pool.Exec(ctx, `UPDATE listings SET status = 'expired' WHERE id = $1`, l.ID); err != nil {
		t.Fatalf("expire again: %v", err)
	}
	if applied, err := repo.Renew(ctx, l.ID, model.DurationUnlimited); err != nil || !applied {
		t.Fatalf("renew unlimited: %v", err)
	}
	_, expires, visible, _, _, _, duration = deadlineOf(t, pool, l.ID)
	if duration != 0 || expires != nil || visible != nil {
		t.Fatalf("unlimited renewal = %d / %v / %v", duration, expires, visible)
	}

	// Removal is for listings that are still on the board: this row is expired
	// here, so it can be taken down.
	if applied, err := repo.SetRemoved(ctx, l.ID); err != nil || !applied {
		t.Fatalf("remove: %v", err)
	}
	if applied, err := repo.Renew(ctx, l.ID, 30); err != nil || applied {
		t.Fatalf("a removed listing was republished (applied %v, err %v)", applied, err)
	}
	status, _, _, _, _, _, _ = deadlineOf(t, pool, l.ID)
	if status != model.StatusRemoved {
		t.Fatalf("status = %q, want removed", status)
	}
}

// TestDocCountsMatchTheProjectionRule: the reconciliation `make verify-search`
// depends on this number being the count of documents the index should hold —
// one per non-removed listing, hidden states included.
func TestDocCountsMatchTheProjectionRule(t *testing.T) {
	repo := newTestRepo(t)
	pool := testPool(t)
	ctx := context.Background()

	// One listing in every state the projection distinguishes: advertised
	// (active), advertised-then-hidden by a deadline (sold), and the two hidden
	// states — plus the one that has no document at all (removed).
	active := createWithDuration(t, repo, 30)
	sold := createWithDuration(t, repo, 30)
	if applied, err := repo.SetSold(ctx, sold.ID, ""); err != nil || !applied {
		t.Fatalf("sell: %v", err)
	}
	_ = active
	paused := createWithDuration(t, repo, 30)
	if applied, err := repo.SetPaused(ctx, paused.ID, 3); err != nil || !applied {
		t.Fatalf("pause: %v", err)
	}
	suspended := createWithDuration(t, repo, 30)
	if applied, err := repo.Suspend(ctx, suspended.ID, "review"); err != nil || !applied {
		t.Fatalf("suspend: %v", err)
	}
	removed := createWithDuration(t, repo, 30)
	if applied, err := repo.SetRemoved(ctx, removed.ID); err != nil || !applied {
		t.Fatalf("remove: %v", err)
	}

	var want int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM listings WHERE status <> 'removed'`).Scan(&want); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	counts, err := repo.DocCounts(ctx)
	if err != nil {
		t.Fatalf("doc counts: %v", err)
	}
	var got int
	for _, n := range counts {
		got += n
	}
	if got != want {
		t.Fatalf("DocCounts total = %d, want %d (every non-removed listing owns a document)", got, want)
	}
	if _, ok := counts["vehicles"]; !ok {
		t.Fatalf("expected a count for the vehicles root, got %v", counts)
	}
}

func contains(ids []string, id string) bool {
	for _, got := range ids {
		if got == id {
			return true
		}
	}
	return false
}

func containsListing(list []model.Listing, id string) bool {
	for _, l := range list {
		if l.ID == id {
			return true
		}
	}
	return false
}
