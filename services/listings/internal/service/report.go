package service

import (
	"context"
	"strings"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/internal/pkg/idgen"
	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// ReportedBy answers "has this person already reported this listing?".
//
// Its own read rather than a flag on the listing payload: the listing page is a
// SERVER component whose read carries no viewer token, so a flag there would never
// reach the browser. The component that needs the answer runs in the session.
func (s *Service) ReportedBy(ctx context.Context, userID, listingID string) (bool, error) {
	if userID == "" {
		return false, nil
	}
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return false, err
	}
	if l == nil {
		return false, sharederrors.ErrNotFound
	}
	return s.repo.ReportedBy(ctx, listingID, userID)
}

// Report records a user's report on a listing and publishes listings.reported
// (best-effort). A duplicate report from the same user surfaces as ErrConflict.
//
// Two rules the server owns: you cannot report your own listing (which used to inflate
// the one number a moderator sorts by), and the note is optional but trimmed and capped —
// it is free text from a stranger that ends up on a moderator's screen.
func (s *Service) Report(ctx context.Context, userID, listingID, reason, note string) (*model.Report, error) {
	l, err := s.repo.GetByID(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return nil, sharederrors.ErrNotFound
	}
	if l.SellerID == userID {
		return nil, sharederrors.ErrInvalidInput("ne možete prijaviti vlastiti oglas")
	}
	if !model.ValidReportReasons[reason] {
		return nil, sharederrors.ErrInvalidInput("reason must be one of fraud, counterfeit, prohibited, other")
	}
	note = strings.TrimSpace(note)
	if runes := []rune(note); len(runes) > model.ReportNoteMaxLen {
		return nil, sharederrors.ErrInvalidInput("note is too long (max 500 characters)")
	}
	rep := &model.Report{
		ID:         idgen.NewID(),
		ListingID:  listingID,
		ReporterID: userID,
		Reason:     reason,
		Note:       note,
		CreatedAt:  time.Now().UTC(),
	}
	if err := s.repo.CreateReport(ctx, rep); err != nil {
		return nil, err
	}
	count, err := s.repo.CountReports(ctx, listingID)
	if err != nil {
		return nil, err
	}
	rep.ReportCount = count

	// Publish-after-commit: a failed publish is logged, never fatal.
	if err := s.pub.PublishReported(ctx, model.ListingReportEvent{
		ListingID:   listingID,
		ReporterID:  userID,
		Reason:      reason,
		Note:        note,
		ReportCount: count,
		CreatedAt:   rep.CreatedAt,
	}); err != nil {
		s.logger.Error("publish listing reported", "listing_id", listingID, "error", err)
	}
	return rep, nil
}

// Reports is the moderator's read of a listing's reports, newest first. Only the
// route's admin gate protects it: the reports of one listing are not something a
// seller, or the reported reporter, may enumerate.
//
// The listing does not have to exist any more — a report is a record of what
// somebody saw, and deleting the ad must not delete the evidence.
func (s *Service) Reports(ctx context.Context, listingID string) ([]model.Report, error) {
	reports, err := s.repo.ListReports(ctx, listingID)
	if err != nil {
		return nil, err
	}
	if reports == nil {
		// Never nil on the wire: an admin screen mapping over null is a crash,
		// and "no reports" is not the same answer as "not loaded".
		return []model.Report{}, nil
	}
	// ReportCount means "how many reports this LISTING has" everywhere else (it is
	// what the POST response carries and what the fraud score compares), so the list
	// stamps the same total on every row rather than leaving zeroes that look like a
	// bug. One indexed count, on an admin screen.
	count, err := s.repo.CountReports(ctx, listingID)
	if err != nil {
		return nil, err
	}
	for i := range reports {
		reports[i].ReportCount = count
	}
	return reports, nil
}
