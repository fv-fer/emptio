package service_test

import (
	"context"
	"errors"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestRemovalQuotaReportsAndRefuses(t *testing.T) {
	repo := activeListing()
	svc := newSvc(repo, &mockPub{})

	q, err := svc.RemovalQuota(context.Background(), "seller-1")
	if err != nil {
		t.Fatalf("quota: %v", err)
	}
	if q.Limit != 5 || q.Used != 0 || q.Remaining != 5 || q.WindowDays != 30 {
		t.Fatalf("quota = %+v, want 0 of 5 used in a 30-day window", q)
	}

	// Five removals in the window: the sixth is refused with a sentence that
	// names the alternative, because that is the point of the rule.
	used := 5
	repo.removalCount = &used
	_, err = svc.SetStatus(context.Background(), "seller-1", "lst-1", model.StatusRemoved, nil)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeConflict {
		t.Fatalf("got %v, want a conflict", err)
	}
	if appErr.Message == "" || !contains(appErr.Message, "prodano") {
		t.Fatalf("the refusal must point at 'prodano', got %q", appErr.Message)
	}
	if len(repo.transitions) != 0 {
		t.Fatalf("a quota-refused removal reached the database: %v", repo.transitions)
	}

	// Four used: allowed, and the ledger records it.
	used = 4
	repo2 := activeListing()
	repo2.removalCount = &used
	svc2 := newSvc(repo2, &mockPub{})
	if _, err := svc2.SetStatus(context.Background(), "seller-1", "lst-1", model.StatusRemoved, nil); err != nil {
		t.Fatalf("removal under the quota: %v", err)
	}
	if len(repo2.removals) != 1 || repo2.removals[0] != "lst-1" {
		t.Fatalf("the removal was not recorded: %v", repo2.removals)
	}
}
