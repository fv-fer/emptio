package repository

import (
	"context"
	"errors"
	"fmt"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5/pgconn"
)

// CreateReport inserts a report row. A duplicate (listing_id, reporter_id)
// surfaces as sharederrors.ErrConflict.
func (r *PostgresRepository) CreateReport(ctx context.Context, rep *model.Report) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO reports (id, listing_id, reporter_id, reason, note, created_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		rep.ID, rep.ListingID, rep.ReporterID, rep.Reason, noteParam(rep.Note), rep.CreatedAt,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return sharederrors.ErrConflict
		}
		return fmt.Errorf("create report: %w", err)
	}
	return nil
}

// CountReports returns the number of reports on a listing.
func (r *PostgresRepository) CountReports(ctx context.Context, listingID string) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM reports WHERE listing_id = $1`, listingID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count reports: %w", err)
	}
	return n, nil
}

// ReportedBy answers "has this person already reported this listing?", which lets
// the page render the button as already-used instead of collecting a 409. Served by
// the UNIQUE (listing_id, reporter_id) index, and only called when there IS a viewer.
func (r *PostgresRepository) ReportedBy(ctx context.Context, listingID, reporterID string) (bool, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM reports WHERE listing_id = $1 AND reporter_id = $2)`,
		listingID, reporterID).Scan(&exists); err != nil {
		return false, fmt.Errorf("reported by: %w", err)
	}
	return exists, nil
}

// ListReports returns a listing's reports, newest first — the moderator's read.
// It is the only way a report ever reaches a human: the event carries a count
// for the fraud score, not the reasons people gave.
func (r *PostgresRepository) ListReports(ctx context.Context, listingID string) ([]model.Report, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, listing_id, reporter_id, reason, COALESCE(note, ''), created_at
		   FROM reports WHERE listing_id = $1 ORDER BY created_at DESC`, listingID)
	if err != nil {
		return nil, fmt.Errorf("list reports: %w", err)
	}
	defer rows.Close()

	var out []model.Report
	for rows.Next() {
		var rep model.Report
		if err := rows.Scan(&rep.ID, &rep.ListingID, &rep.ReporterID, &rep.Reason, &rep.Note, &rep.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan report: %w", err)
		}
		out = append(out, rep)
	}
	return out, rows.Err()
}
