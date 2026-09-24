package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

func TestReportSuccess(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}, reportCount: 3}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	rep, err := svc.Report(context.Background(), "user-9", "lst-1", model.ReportReasonFraud, "  prodaje se ukradeni bicikl  ")
	if err != nil {
		t.Fatalf("report: %v", err)
	}
	if rep.ListingID != "lst-1" || rep.ReporterID != "user-9" || rep.Reason != "fraud" {
		t.Fatalf("report = %+v", rep)
	}
	// The note is trimmed on the way in: it is free text from a stranger and it
	// ends up on a moderator's screen.
	if rep.Note != "prodaje se ukradeni bicikl" {
		t.Fatalf("note = %q, want the trimmed text", rep.Note)
	}
	if rep.ReportCount != 3 {
		t.Fatalf("report_count = %d, want 3", rep.ReportCount)
	}
	if rep.ID == "" {
		t.Fatal("report id must be generated")
	}
	if len(pub.reportEvents) != 1 {
		t.Fatalf("published %d events, want 1", len(pub.reportEvents))
	}
	evt := pub.reportEvents[0]
	if evt.ListingID != "lst-1" || evt.ReportCount != 3 || evt.Reason != "fraud" {
		t.Fatalf("event = %+v", evt)
	}
	// The note has to reach the event too, and the publisher names it there
	// explicitly — a field it forgets does not error, Avro fills the default and
	// trust-service sees nothing. See TestPublishReportNoteRoundTrip.
	if evt.Note != "prodaje se ukradeni bicikl" {
		t.Fatalf("event note = %q, want the reporter's words", evt.Note)
	}
}

func TestReportUnknownListing(t *testing.T) {
	repo := &mockRepo{} // no listing → GetByID nil
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Report(context.Background(), "user-9", "nope", "fraud", "")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
	if len(pub.reportEvents) != 0 {
		t.Fatal("published for unknown listing")
	}
}

func TestReportInvalidReason(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Report(context.Background(), "user-9", "lst-1", "spammy", "")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if len(pub.reportEvents) != 0 {
		t.Fatal("published with invalid reason")
	}
}

func TestReportDuplicateIsConflict(t *testing.T) {
	repo := &mockRepo{
		listing:     &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive},
		reportErr:   sharederrors.ErrConflict,
		reportCount: 1,
	}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Report(context.Background(), "user-9", "lst-1", "fraud", "")
	if !errors.Is(err, sharederrors.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if len(pub.reportEvents) != 0 {
		t.Fatal("published on duplicate report")
	}
}

func TestReportPublishFailureLoggedNotFatal(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}, reportCount: 2}
	pub := &mockPub{err: errors.New("kafka down")}
	svc := newSvc(repo, pub)

	rep, err := svc.Report(context.Background(), "user-9", "lst-1", "other", "")
	if err != nil {
		t.Fatalf("report must succeed despite publish failure, got %v", err)
	}
	if rep == nil || rep.ReportCount != 2 {
		t.Fatalf("report = %+v", rep)
	}
}

// TestReportOwnListingRefused: the seller of a listing cannot report it. The
// count is the number a moderator sorts by, and a seller inflating their own
// would be noise in exactly the signal that matters.
func TestReportOwnListingRefused(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	pub := &mockPub{}
	svc := newSvc(repo, pub)

	_, err := svc.Report(context.Background(), "user-1", "lst-1", "fraud", "")
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input, got %v", err)
	}
	if len(pub.reportEvents) != 0 {
		t.Fatal("published a self-report")
	}
}

// TestReportNoteCapped: the note is capped in RUNES. Croatian diacritics are two
// bytes each, so a byte limit would cut a word in half halfway through.
func TestReportNoteCapped(t *testing.T) {
	repo := &mockRepo{listing: &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive}}
	svc := newSvc(repo, &mockPub{})

	long := strings.Repeat("č", model.ReportNoteMaxLen+1)
	_, err := svc.Report(context.Background(), "user-9", "lst-1", "fraud", long)
	var appErr *sharederrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != sharederrors.ErrCodeInvalidInput {
		t.Fatalf("expected invalid input for a %d-rune note, got %v", len([]rune(long)), err)
	}
	// Exactly at the cap is fine: the limit is a limit, not an off-by-one.
	if _, err := svc.Report(context.Background(), "user-9", "lst-1", "fraud",
		strings.Repeat("č", model.ReportNoteMaxLen)); err != nil {
		t.Fatalf("a note of exactly %d runes must be accepted: %v", model.ReportNoteMaxLen, err)
	}
}

// TestReportedByIsItsOwnRead: the page asks "have I reported this?" through a
// dedicated route, because the listing read runs on the server without a viewer
// token — a flag on that payload could never reach the browser.
func TestReportedByIsItsOwnRead(t *testing.T) {
	repo := &mockRepo{
		listing:    &model.Listing{ID: "lst-1", SellerID: "user-1", Status: model.StatusActive},
		reportedBy: true,
	}
	svc := newSvc(repo, &mockPub{})

	reported, err := svc.ReportedBy(context.Background(), "user-9", "lst-1")
	if err != nil {
		t.Fatalf("reported by: %v", err)
	}
	if !reported {
		t.Fatal("the repository said this person reported it")
	}

	// Nobody signed in: no report to have made, and no read either.
	repo.reportedBy = false
	if reported, err := svc.ReportedBy(context.Background(), "", "lst-1"); err != nil || reported {
		t.Fatalf("anonymous = %v (%v), want false", reported, err)
	}

	// An unknown listing is a 404, not a quiet false: the caller asked about
	// something that does not exist.
	if _, err := newSvc(&mockRepo{}, &mockPub{}).ReportedBy(context.Background(), "user-9", "nope"); err == nil {
		t.Fatal("expected not found for an unknown listing")
	}
}

// TestReportsIsTheModeratorRead: the reports come back as the repository ordered
// them, and an empty answer is an empty list, never nil — a JSON null would make
// the admin screen distinguish "none" from "not loaded".
func TestReportsIsTheModeratorRead(t *testing.T) {
	repo := &mockRepo{reports: []model.Report{
		{ID: "rep-2", ListingID: "lst-1", Reason: "fraud", Note: "druga prijava"},
		{ID: "rep-1", ListingID: "lst-1", Reason: "other"},
	}}
	svc := newSvc(repo, &mockPub{})

	reports, err := svc.Reports(context.Background(), "lst-1")
	if err != nil {
		t.Fatalf("reports: %v", err)
	}
	if len(reports) != 2 || reports[0].ID != "rep-2" {
		t.Fatalf("reports = %+v, want the repository's order", reports)
	}

	// A listing nobody reported: the repository returns nil and the service
	// turns it into an empty list, because a JSON null would make the admin
	// screen unable to tell "no reports" from "not loaded".
	empty, err := newSvc(&mockRepo{}, &mockPub{}).Reports(context.Background(), "lst-none")
	if err != nil {
		t.Fatalf("reports: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("reports = %#v, want an empty list", empty)
	}
}
