package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sharederrors "github.com/fv-fer/emptio/internal/pkg/errors"
	"github.com/fv-fer/emptio/services/search-service/internal/model"
	"github.com/jackc/pgx/v5"
)

// CreateSavedSearch stores one reminder, idempotent on (user_id, fingerprint): a
// second press refreshes the first row's name rather than creating a twin.
// last_checked_at = NOW is the promise that setting a reminder never mails the
// backlog — that timestamp IS the promise.
func (r *PostgresRepository) CreateSavedSearch(ctx context.Context, s model.SavedSearch) (*model.SavedSearch, error) {
	filters, err := json.Marshal(s.Filters)
	if err != nil {
		return nil, fmt.Errorf("marshal filters: %w", err)
	}
	row := r.pool.QueryRow(ctx, `
		INSERT INTO saved_searches (id, user_id, name, q, filters, fingerprint)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, fingerprint) DO UPDATE
		SET name = EXCLUDED.name
		RETURNING id, user_id, name, q, filters, fingerprint, alerts_paused,
		          last_checked_at, last_alerted_at, alerts_today, alerts_day, created_at`,
		s.ID, s.UserID, s.Name, s.Q, filters, s.Fingerprint)
	return scanSavedSearch(row)
}

// ListSavedSearches returns a user's reminders, newest first.
func (r *PostgresRepository) ListSavedSearches(ctx context.Context, userID string) ([]model.SavedSearch, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, name, q, filters, fingerprint, alerts_paused,
		       last_checked_at, last_alerted_at, alerts_today, alerts_day, created_at
		FROM saved_searches WHERE user_id = $1
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list saved searches: %w", err)
	}
	defer rows.Close()
	out := []model.SavedSearch{}
	for rows.Next() {
		s, err := scanSavedSearch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// GetSavedSearch returns one of the user's reminders, or ErrNotFound.
func (r *PostgresRepository) GetSavedSearch(ctx context.Context, id, userID string) (*model.SavedSearch, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT id, user_id, name, q, filters, fingerprint, alerts_paused,
		       last_checked_at, last_alerted_at, alerts_today, alerts_day, created_at
		FROM saved_searches WHERE id = $1 AND user_id = $2`, id, userID)
	s, err := scanSavedSearch(row)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, sharederrors.ErrNotFound
	}
	return s, nil
}

// UpdateSavedSearch renames and/or pauses one reminder. A nil field is left
// alone, so PATCH is really a patch.
func (r *PostgresRepository) UpdateSavedSearch(ctx context.Context, id, userID string, name *string, paused *bool) (*model.SavedSearch, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE saved_searches SET
			name = COALESCE($3, name),
			alerts_paused = COALESCE($4, alerts_paused)
		WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, name, q, filters, fingerprint, alerts_paused,
		          last_checked_at, last_alerted_at, alerts_today, alerts_day, created_at`,
		id, userID, name, paused)
	s, err := scanSavedSearch(row)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, sharederrors.ErrNotFound
	}
	return s, nil
}

// DeleteSavedSearch removes one of the user's reminders. The user_id in the
// WHERE clause is the authorisation.
func (r *PostgresRepository) DeleteSavedSearch(ctx context.Context, id, userID string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM saved_searches WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return false, fmt.Errorf("delete saved search: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// CountSavedSearches counts a user's reminders (the cap is MaxSavedSearches).
func (r *PostgresRepository) CountSavedSearches(ctx context.Context, userID string) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM saved_searches WHERE user_id = $1`, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count saved searches: %w", err)
	}
	return n, nil
}

// DueSavedSearches returns the reminders one sweep should look at: not paused, not
// checked within the tick's grace, and not alerted within the rate limit. The day
// counter resets here, in the statement that reads it, so a midnight sweep cannot
// count yesterday's alerts against today's cap.
func (r *PostgresRepository) DueSavedSearches(ctx context.Context, checkedBefore, alertedBefore time.Time, limit int) ([]model.SavedSearch, error) {
	rows, err := r.pool.Query(ctx, `
		UPDATE saved_searches SET alerts_today = 0, alerts_day = CURRENT_DATE
		WHERE alerts_day <> CURRENT_DATE
		RETURNING 1`)
	if err != nil {
		return nil, fmt.Errorf("reset alert counters: %w", err)
	}
	rows.Close()

	rows, err = r.pool.Query(ctx, `
		SELECT id, user_id, name, q, filters, fingerprint, alerts_paused,
		       last_checked_at, last_alerted_at, alerts_today, alerts_day, created_at
		FROM saved_searches
		WHERE alerts_paused = FALSE
		  AND last_checked_at < $1
		  AND (last_alerted_at IS NULL OR last_alerted_at < $2)
		ORDER BY last_checked_at ASC
		LIMIT $3`, checkedBefore, alertedBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("due saved searches: %w", err)
	}
	defer rows.Close()
	out := []model.SavedSearch{}
	for rows.Next() {
		s, err := scanSavedSearch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// AdvanceSavedSearch moves a reminder's watermark, and — when a letter actually
// went out — records the send against both the rate limit and today's cap.
func (r *PostgresRepository) AdvanceSavedSearch(ctx context.Context, id string, checkedAt time.Time, alertSent bool) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE saved_searches SET
			last_checked_at = $2,
			last_alerted_at = CASE WHEN $3 THEN $2 ELSE last_alerted_at END,
			alerts_today = CASE WHEN alerts_day = CURRENT_DATE THEN alerts_today ELSE 0 END
			               + CASE WHEN $3 THEN 1 ELSE 0 END,
			alerts_day = CURRENT_DATE
		WHERE id = $1`, id, checkedAt, alertSent)
	if err != nil {
		return fmt.Errorf("advance saved search: %w", err)
	}
	return nil
}

// AlertedListings returns which of the given listings this search has already
// reported.
func (r *PostgresRepository) AlertedListings(ctx context.Context, searchID string, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.pool.Query(ctx,
		`SELECT listing_id FROM search_alert_sent WHERE saved_search_id = $1 AND listing_id = ANY($2)`,
		searchID, ids)
	if err != nil {
		return nil, fmt.Errorf("alerted listings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan alerted listing: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

// MarkAlerted records the listings one alert reported.
func (r *PostgresRepository) MarkAlerted(ctx context.Context, searchID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO search_alert_sent (saved_search_id, listing_id)
		SELECT $1, unnest($2::text[])
		ON CONFLICT DO NOTHING`, searchID, ids); err != nil {
		return fmt.Errorf("mark alerted: %w", err)
	}
	return nil
}

// PruneAlerted drops alert bookkeeping older than the retention window. It is
// safe because the sweep only ever asks about listings published after a
// search's watermark, which is always far more recent than this.
func (r *PostgresRepository) PruneAlerted(ctx context.Context, before time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM search_alert_sent WHERE sent_at < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("prune alerted: %w", err)
	}
	return tag.RowsAffected(), nil
}

// scanSavedSearch reads one row (nil, nil when there is none), so the callers
// above can tell "not found" from "database said no".
func scanSavedSearch(row pgx.Row) (*model.SavedSearch, error) {
	var (
		s             model.SavedSearch
		filters       []byte
		lastAlertedAt *time.Time
	)
	err := row.Scan(&s.ID, &s.UserID, &s.Name, &s.Q, &filters, &s.Fingerprint,
		&s.AlertsPaused, &s.LastCheckedAt, &lastAlertedAt, &s.AlertsToday, &s.AlertsDay, &s.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan saved search: %w", err)
	}
	if err := json.Unmarshal(filters, &s.Filters); err != nil {
		return nil, fmt.Errorf("unmarshal filters: %w", err)
	}
	if lastAlertedAt != nil {
		s.LastAlertedAt = *lastAlertedAt
	}
	return &s, nil
}
