package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestRepublishPublishesEveryListingAsUpdated(t *testing.T) {
	repo := &mockRepo{listings: []model.Listing{
		{ID: "lst-1", Title: "Bike", Status: model.StatusActive},
		{ID: "lst-2", Title: "Lamp", Status: model.StatusSold},
	}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	// batch 0 → the service falls back to its default page size.
	n, err := svc.Republish(context.Background(), 0)
	if err != nil {
		t.Fatalf("republish: %v", err)
	}
	if n != 2 {
		t.Fatalf("republished %d listings, want 2", n)
	}
	if len(pub.updatedEvents) != 2 {
		t.Fatalf("published %d updated events, want 2", len(pub.updatedEvents))
	}
	if pub.updatedEvents[0].Type != "updated" || pub.updatedEvents[0].ID != "lst-1" {
		t.Fatalf("unexpected first event: %+v", pub.updatedEvents[0])
	}
	if pub.updatedEvents[1].ID != "lst-2" {
		t.Fatalf("unexpected second event: %+v", pub.updatedEvents[1])
	}
	if len(pub.createdEvents) != 0 || len(pub.statusEvents) != 0 {
		t.Fatalf("republish must only emit updated events (created=%d status=%d)",
			len(pub.createdEvents), len(pub.statusEvents))
	}
	if repo.reindexCalls < 2 {
		t.Fatalf("expected the loop to ask for another page, got %d call(s)", repo.reindexCalls)
	}
}

func TestRepublishReturnsPublishError(t *testing.T) {
	repo := &mockRepo{listings: []model.Listing{{ID: "lst-1", Title: "Bike"}}}
	pub := &mockPub{err: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	n, err := svc.Republish(context.Background(), 1)
	if err == nil {
		t.Fatal("a one-shot tool must not report success after a failed publish")
	}
	if n != 0 {
		t.Fatalf("republished %d listings before failing, want 0", n)
	}
}

func TestRepublishEmptyDatabaseIsANoOp(t *testing.T) {
	repo := &mockRepo{}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	n, err := svc.Republish(context.Background(), 10)
	if err != nil || n != 0 {
		t.Fatalf("republish on an empty database: n=%d err=%v", n, err)
	}
	if len(pub.updatedEvents) != 0 {
		t.Fatalf("unexpected events: %+v", pub.updatedEvents)
	}
}

func TestDurationsAreTheServersTiers(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	got := svc.Durations()
	want := []int{30, 60, 90, 0}
	if len(got) != len(want) {
		t.Fatalf("durations = %+v", got)
	}
	for i := range want {
		if got[i].Days != want[i] || got[i].PriceCents != 0 {
			t.Fatalf("durations[%d] = %+v, want days %d free", i, got[i], want[i])
		}
	}
}

func TestSetStatusTransitions(t *testing.T) {
	deadline := time.Now().Add(24 * time.Hour)
	past := time.Now().Add(-time.Hour)
	cases := []struct {
		name    string
		current string
		expires *time.Time
		target  string
		days    *int
		want    string // "sold", "paused", "resume", "removed" or an error code
	}{
		{name: "active to sold", current: model.StatusActive, expires: &deadline, target: model.StatusSold, want: "sold"},
		{name: "paused to sold", current: model.StatusPaused, expires: &deadline, target: model.StatusSold, want: "sold"},
		{name: "expired to sold conflict", current: model.StatusExpired, expires: &past, target: model.StatusSold, want: string(sharederrors.ErrCodeConflict)},
		{name: "sold to sold conflict", current: model.StatusSold, expires: &deadline, target: model.StatusSold, want: string(sharederrors.ErrCodeConflict)},
		{name: "active to paused", current: model.StatusActive, expires: &deadline, target: model.StatusPaused, days: ptr(3), want: "paused"},
		{name: "paused to paused conflict", current: model.StatusPaused, expires: &deadline, target: model.StatusPaused, days: ptr(3), want: string(sharederrors.ErrCodeConflict)},
		{name: "pause without days", current: model.StatusActive, expires: &deadline, target: model.StatusPaused, want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "pause with an odd length", current: model.StatusActive, expires: &deadline, target: model.StatusPaused, days: ptr(2), want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "paused to active resumes", current: model.StatusPaused, expires: &deadline, target: model.StatusActive, want: "resume"},
		{name: "active to active conflict", current: model.StatusActive, expires: &deadline, target: model.StatusActive, want: string(sharederrors.ErrCodeConflict)},
		{name: "active to removed", current: model.StatusActive, expires: &deadline, target: model.StatusRemoved, want: "removed"},
		// A sold listing is NOT the seller's to erase: it leaves the board by
		// itself (the retention pass), and the record of the sale stays.
		{name: "sold cannot be removed", current: model.StatusSold, expires: &deadline, target: model.StatusRemoved, want: string(sharederrors.ErrCodeConflict)},
		{name: "expired to removed", current: model.StatusExpired, expires: &past, target: model.StatusRemoved, want: "removed"},
		{name: "paused to removed", current: model.StatusPaused, expires: &deadline, target: model.StatusRemoved, want: "removed"},
		{name: "removed is terminal", current: model.StatusRemoved, target: model.StatusRemoved, want: string(sharederrors.ErrCodeConflict)},
		{name: "clients cannot expire", current: model.StatusActive, expires: &deadline, target: model.StatusExpired, want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "clients cannot suspend", current: model.StatusActive, expires: &deadline, target: model.StatusSuspended, want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "unknown status", current: model.StatusActive, expires: &deadline, target: "pending", want: string(sharederrors.ErrCodeInvalidInput)},
		{name: "suspended refuses everything", current: model.StatusSuspended, expires: &deadline, target: model.StatusSold, want: string(sharederrors.ErrCodeConflict)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{listing: &model.Listing{
				ID: "lst-1", SellerID: "user-1", Status: tc.current, ExpiresAt: tc.expires,
			}}
			pub := &mockPub{}
			svc := newSvc(repo, pub)

			got, err := svc.SetStatus(context.Background(), "user-1", "lst-1", tc.target, tc.days)
			if tc.want == "sold" || tc.want == "paused" || tc.want == "resume" || tc.want == "removed" {
				if err != nil {
					t.Fatalf("set status: %v", err)
				}
				if len(repo.transitions) != 1 || repo.transitions[0] != tc.want {
					t.Fatalf("transitions = %v, want [%s]", repo.transitions, tc.want)
				}
				if len(pub.statusEvents) != 1 {
					t.Fatalf("expected one status event, got %d", len(pub.statusEvents))
				}
				if pub.statusEvents[0].Type != "status_changed" || pub.statusEvents[0].ID != "lst-1" {
					t.Fatalf("unexpected event: %+v", pub.statusEvents[0])
				}
				if got == nil {
					t.Fatal("expected the updated listing")
				}
				return
			}
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || string(appErr.Code) != tc.want {
				t.Fatalf("expected %s, got %v", tc.want, err)
			}
			if len(repo.transitions) != 0 {
				t.Fatalf("a refused transition reached the database: %v", repo.transitions)
			}
			if len(pub.statusEvents) != 0 {
				t.Fatal("published a refused transition")
			}
		})
	}
}

func TestSetStatusPausePassesTheChosenLength(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	svc := newSvc(repo, &mockPub{})
	if _, err := svc.SetStatus(context.Background(), "user-1", "lst-1", model.StatusPaused, ptr(7)); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if repo.gotDays != 7 {
		t.Fatalf("days passed to the repository = %d, want 7", repo.gotDays)
	}
}

// TestSetStatusLosingTheRaceIsAConflict: the guarded statement reports
// "applied=false" when the row moved between the read and the write; that must
// surface as a conflict rather than as a silent success.
func TestSetStatusLosingTheRaceIsAConflict(t *testing.T) {
	repo := &mockRepo{
		listing:           &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive},
		transitionRefused: true,
	}
	svc := newSvc(repo, &mockPub{})
	_, err := svc.SetStatus(context.Background(), "user-1", "lst-1", model.StatusSold, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
		t.Fatalf("expected a conflict, got %v", err)
	}
}

func TestSetStatusNotOwner(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "other-user", Status: model.StatusActive}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	_, err := svc.SetStatus(context.Background(), "user-1", "lst-1", model.StatusSold, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
	if len(repo.transitions) != 0 || len(pub.statusEvents) != 0 {
		t.Fatal("another seller's listing was modified")
	}
}

func TestSetStatusNotFound(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, err := svc.SetStatus(context.Background(), "user-1", "nope", model.StatusSold, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestRenewUsesTheStoredDurationByDefault(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	repo := &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "user-1", Status: model.StatusExpired,
		DurationDays: 60, ExpiresAt: &past, VisibleUntil: &past,
	}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	l, err := svc.Renew(context.Background(), "user-1", "lst-1", nil)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if repo.gotDays != 60 {
		t.Fatalf("duration = %d, want the listing's own 60 days", repo.gotDays)
	}
	if l.State != model.StatusActive || l.Status != model.StatusActive {
		t.Fatalf("renewed listing = %+v, want active", l)
	}
	if l.SoldAt != nil || l.PausedUntil != nil {
		t.Fatalf("renewal must clear the sale and the pause: %+v", l)
	}
	if len(pub.updatedEvents) != 1 {
		t.Fatalf("expected one updated event (the document is rewritten), got %d", len(pub.updatedEvents))
	}
}

func TestRenewAcceptsANewDuration(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	repo := &mockRepo{listing: &model.Listing{
		ID: "lst-1", SellerID: "user-1", Status: model.StatusExpired, DurationDays: 30,
		ExpiresAt: &past, VisibleUntil: &past,
	}}
	svc := newSvc(repo, &mockPub{})
	l, err := svc.Renew(context.Background(), "user-1", "lst-1", ptr(0))
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if repo.gotDays != model.DurationUnlimited {
		t.Fatalf("duration = %d, want unlimited", repo.gotDays)
	}
	if l.ExpiresAt != nil || l.VisibleUntil != nil {
		t.Fatalf("an unlimited listing has no deadline: %+v", l)
	}
	if l.DaysLeft != nil {
		t.Fatalf("days_left = %v, want null for an unlimited listing", *l.DaysLeft)
	}
}

func TestRenewRejectsUnknownDuration(t *testing.T) {
	past := time.Now().Add(-time.Hour)
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusExpired, ExpiresAt: &past}}
	svc := newSvc(repo, &mockPub{})
	_, err := svc.Renew(context.Background(), "user-1", "lst-1", ptr(45))
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if len(repo.transitions) != 0 {
		t.Fatal("renewed with an unknown tier")
	}
}

// TestRenewOnlyFromExpired: `removed` is final, and everything else is already
// live — republishing is not a status flip (D7).
func TestRenewOnlyFromExpired(t *testing.T) {
	for _, current := range []string{model.StatusActive, model.StatusSold, model.StatusPaused, model.StatusSuspended, model.StatusRemoved} {
		t.Run(current, func(t *testing.T) {
			deadline := time.Now().Add(24 * time.Hour)
			repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: current, ExpiresAt: &deadline}}
			svc := newSvc(repo, &mockPub{})
			_, err := svc.Renew(context.Background(), "user-1", "lst-1", nil)
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
				t.Fatalf("renew from %s: got %v, want a conflict", current, err)
			}
			if len(repo.transitions) != 0 {
				t.Fatalf("renew from %s reached the database", current)
			}
		})
	}
}

// TestRenewActiveButPastItsDeadline: between the deadline and the next sweeper
// tick the row is still stored as `active` while its seller already sees
// "istekao". The button they are looking at must work.
func TestRenewActiveButPastItsDeadline(t *testing.T) {
	past := time.Now().Add(-time.Minute)
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, ExpiresAt: &past}}
	svc := newSvc(repo, &mockPub{})
	if _, err := svc.Renew(context.Background(), "user-1", "lst-1", nil); err != nil {
		t.Fatalf("renew: %v", err)
	}
	if len(repo.transitions) != 1 || repo.transitions[0] != "renew" {
		t.Fatalf("transitions = %v", repo.transitions)
	}
}

func TestModerateSuspendApproveReject(t *testing.T) {
	deadline := time.Now().Add(5 * 24 * time.Hour)

	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, ExpiresAt: &deadline}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	got, err := svc.Moderate(context.Background(), "lst-1", "suspend", "sumnja na prevaru")
	if err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if got.Status != model.StatusSuspended || got.State != model.StatusSuspended {
		t.Fatalf("suspended listing = %+v", got)
	}
	if got.SuspensionReason != "sumnja na prevaru" {
		t.Fatalf("reason = %q, want it stored and shown to the seller", got.SuspensionReason)
	}
	if got.SuspendedAt == nil {
		t.Fatal("suspended_at must record when the review started")
	}
	if !got.ExpiresAt.Equal(deadline) {
		t.Fatalf("suspension must not move the deadline: %v, want %v", got.ExpiresAt, deadline)
	}
	if repo.gotReason != "sumnja na prevaru" {
		t.Fatalf("reason not passed through: %q", repo.gotReason)
	}

	// Approve restores exactly the days the listing had.
	got, err = svc.Moderate(context.Background(), "lst-1", "approve", "")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if got.Status != model.StatusActive || got.SuspendedAt != nil || got.SuspensionReason != "" {
		t.Fatalf("approved listing = %+v", got)
	}
	remaining := time.Until(*got.ExpiresAt)
	if remaining < 4*24*time.Hour || remaining > 6*24*time.Hour {
		t.Fatalf("remaining duration = %v, want about 5 days back", remaining)
	}

	// Reject removes it for good, keeping the reason for the seller.
	repo2 := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusSuspended, ExpiresAt: &deadline}}
	svc2 := newSvc(repo2, &mockPub{})
	got, err = svc2.Moderate(context.Background(), "lst-1", "reject", "zabranjeni predmet")
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if got.Status != model.StatusRemoved || got.SuspendedAt != nil {
		t.Fatalf("rejected listing = %+v", got)
	}
	if got.SuspensionReason != "zabranjeni predmet" {
		t.Fatalf("rejection reason = %q, want it kept", got.SuspensionReason)
	}
}

func TestModerateRejectsWrongStatesAndActions(t *testing.T) {
	deadline := time.Now().Add(time.Hour)
	cases := []struct {
		name    string
		current string
		action  string
		want    sharederrors.Code
	}{
		{"suspend a sold listing", model.StatusSold, "suspend", sharederrors.ErrCodeConflict},
		{"suspend an expired listing", model.StatusExpired, "suspend", sharederrors.ErrCodeConflict},
		{"approve an active listing", model.StatusActive, "approve", sharederrors.ErrCodeConflict},
		{"approve a removed listing", model.StatusRemoved, "approve", sharederrors.ErrCodeConflict},
		{"reject an active listing", model.StatusActive, "reject", sharederrors.ErrCodeConflict},
		{"unknown action", model.StatusActive, "delete", sharederrors.ErrCodeInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: tc.current, ExpiresAt: &deadline}}
			svc := newSvc(repo, &mockPub{})
			_, err := svc.Moderate(context.Background(), "lst-1", tc.action, "")
			var appErr *sharederrors.AppError
			if !errors.As(err, &appErr) || appErr.Code != tc.want {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
			if len(repo.transitions) != 0 {
				t.Fatalf("a refused moderation reached the database: %v", repo.transitions)
			}
		})
	}
}

func TestModerateNotFound(t *testing.T) {
	svc := newSvc(&mockRepo{}, &mockPub{})
	_, err := svc.Moderate(context.Background(), "nope", "suspend", "")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

// TestModerateSuspensionIsRecordedInTheEvent: the index learns about a review
// from the event's STATUS (that is what makes it hidden with no auto-return);
// the suspension's start time stays a column on the listing, which is where the
// API reads it for "na pregledu od …".
func TestModerateSuspensionIsRecordedInTheEvent(t *testing.T) {
	deadline := time.Now().Add(time.Hour)
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive, ExpiresAt: &deadline}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)
	if _, err := svc.Moderate(context.Background(), "lst-1", "suspend", "review"); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if len(pub.statusEvents) != 1 {
		t.Fatalf("expected one status_changed event, got %d", len(pub.statusEvents))
	}
	evt := pub.statusEvents[0]
	if evt.Status != model.StatusSuspended {
		t.Fatalf("event status = %q", evt.Status)
	}
	if evt.ExpiresAt != deadline.Unix() {
		t.Fatalf("event expires_at = %d, want the frozen %d", evt.ExpiresAt, deadline.Unix())
	}
	// The suspension's own start time is a listing column, not an event field:
	// the index derives "hidden, no auto-return" from the status alone.
	if repo.listing.SuspendedAt == nil {
		t.Fatal("suspended_at must be recorded on the listing")
	}
}

func TestSweepDueFlipsBothWaysAndPublishes(t *testing.T) {
	repo := &mockRepo{
		expireIDs: []string{"a"},
		resumeIDs: []string{"b"},
		listings: []model.Listing{
			{ID: "a", Status: model.StatusExpired},
			{ID: "b", Status: model.StatusActive},
		},
	}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	expired, resumed, err := svc.SweepDue(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if expired != 1 || resumed != 1 {
		t.Fatalf("sweep counts = %d/%d, want 1/1", expired, resumed)
	}
	// Three flips, in this order: expire, resume, and the retention pass that
	// retires sold listings whose window has passed.
	if len(repo.sweeps) != 3 || repo.sweeps[0] != "expire" || repo.sweeps[1] != "resume" || repo.sweeps[2] != "retire" {
		t.Fatalf("sweeps = %v, want expire, resume, retire", repo.sweeps)
	}
	if repo.sweepNow == nil {
		t.Fatal("a pinned clock must be passed through to the statements")
	}
	if !repo.lockReleased {
		t.Fatal("the advisory lock must be released after the pass")
	}
	if len(pub.statusEvents) != 2 {
		t.Fatalf("expected one event per flipped row, got %d", len(pub.statusEvents))
	}
}

// TestSweepDueUsesTheDatabaseClockInProduction: the zero instant means "let
// Postgres decide", so production never introduces a second clock (D3).
func TestSweepDueUsesTheDatabaseClockInProduction(t *testing.T) {
	repo := &mockRepo{}
	svc := newSvc(repo, &mockPub{})
	if _, _, err := svc.SweepDue(context.Background(), time.Time{}); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if repo.sweepNow != nil {
		t.Fatalf("expected no pinned clock, got %v", *repo.sweepNow)
	}
}

func TestSweepDueSkipsWhenAnotherReplicaHoldsTheLock(t *testing.T) {
	repo := &mockRepo{lockBusy: true}
	svc := newSvc(repo, &mockPub{})
	expired, resumed, err := svc.SweepDue(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if expired != 0 || resumed != 0 {
		t.Fatalf("a skipped tick must do nothing, got %d/%d", expired, resumed)
	}
	if len(repo.sweeps) != 0 {
		t.Fatalf("another replica's pass was raced: %v", repo.sweeps)
	}
}

func TestSweepDuePropagatesRepositoryErrors(t *testing.T) {
	repo := &mockRepo{sweepErr: errors.New("db down")}
	svc := newSvc(repo, &mockPub{})
	if _, _, err := svc.SweepDue(context.Background(), time.Now()); err == nil {
		t.Fatal("expected the failure to surface")
	}
}
