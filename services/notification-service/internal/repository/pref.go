package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/jackc/pgx/v5"
)

// Prefs returns the stored switches for a user. An absent (kind, channel) is
// enabled, so the caller must treat a missing row as true rather than as false.
func (r *PostgresRepository) Prefs(ctx context.Context, userID string) ([]model.Pref, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT kind, channel, enabled FROM notification_prefs WHERE user_id = $1
		ORDER BY kind, channel`, userID)
	if err != nil {
		return nil, fmt.Errorf("list prefs: %w", err)
	}
	defer rows.Close()
	out := []model.Pref{}
	for rows.Next() {
		var p model.Pref
		if err := rows.Scan(&p.Kind, &p.Channel, &p.Enabled); err != nil {
			return nil, fmt.Errorf("scan pref: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetPref stores one switch.
func (r *PostgresRepository) SetPref(ctx context.Context, userID, kind, channel string, enabled bool) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO notification_prefs (user_id, kind, channel, enabled, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (user_id, kind, channel) DO UPDATE
		SET enabled = EXCLUDED.enabled, updated_at = NOW()`,
		userID, kind, channel, enabled)
	if err != nil {
		return fmt.Errorf("set pref: %w", err)
	}
	return nil
}

// Enabled reports whether a user still wants this kind on this channel. A missing
// row is enabled; a database error is reported rather than guessed at, because
// guessing "enabled" sends mail somebody switched off and "disabled" drops letters.
func (r *PostgresRepository) Enabled(ctx context.Context, userID, kind, channel string) (bool, error) {
	var enabled bool
	err := r.pool.QueryRow(ctx, `
		SELECT enabled FROM notification_prefs
		WHERE user_id = $1 AND kind = $2 AND channel = $3`,
		userID, kind, channel).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return true, fmt.Errorf("get pref: %w", err)
	}
	return enabled, nil
}

// CreateUnsubscribe stores a hashed one-click unsubscribe token.
func (r *PostgresRepository) CreateUnsubscribe(ctx context.Context, hash, userID, kind string) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO unsubscribe_tokens (token, user_id, kind) VALUES ($1, $2, $3)
		ON CONFLICT (token) DO NOTHING`, hash, userID, kind)
	if err != nil {
		return fmt.Errorf("create unsubscribe token: %w", err)
	}
	return nil
}

// UnsubscribeFor resolves a hashed unsubscribe token to (user, kind).
func (r *PostgresRepository) UnsubscribeFor(ctx context.Context, hash string) (string, string, error) {
	var userID, kind string
	err := r.pool.QueryRow(ctx, `
		SELECT user_id, kind FROM unsubscribe_tokens WHERE token = $1`, hash).Scan(&userID, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("get unsubscribe token: %w", err)
	}
	return userID, kind, nil
}
