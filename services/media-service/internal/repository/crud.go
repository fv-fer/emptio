package repository

import (
	"context"
	"errors"
	"fmt"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/media-service/internal/model"
	"github.com/jackc/pgx/v5"
)

const mediaCols = `id, listing_id, orig_key, status, created_at`

func (r *PostgresRepository) Create(ctx context.Context, m *model.Media) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO media (`+mediaCols+`) VALUES ($1,$2,$3,$4,$5)`,
		m.ID, nilListingID(m.ListingID), m.OrigKey, m.Status, m.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert media: %w", err)
	}
	return nil
}

func (r *PostgresRepository) GetByID(ctx context.Context, id string) (*model.Media, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+mediaCols+` FROM media WHERE id=$1`, id)
	return scanMedia(row)
}

func (r *PostgresRepository) SetStatus(ctx context.Context, id, status string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE media SET status=$2 WHERE id=$1`, id, status)
	if err != nil {
		return fmt.Errorf("set status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return sharederrors.ErrNotFound
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanMedia(s scanner) (*model.Media, error) {
	var (
		m         model.Media
		listingID *string
	)
	err := s.Scan(&m.ID, &listingID, &m.OrigKey, &m.Status, &m.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan media: %w", err)
	}
	if listingID != nil {
		m.ListingID = *listingID
	}
	return &m, nil
}

// nilListingID normalizes an empty listing id to NULL: pre-creation uploads
// have no listing yet, and pgx inserts empty strings as '' not NULL.
func nilListingID(s string) any {
	if s == "" {
		return nil
	}
	return s
}
