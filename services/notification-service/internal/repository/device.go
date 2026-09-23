package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/services/notification-service/internal/model"
)

// UpsertDevice registers (or refreshes) a push token for a user. A token that
// moves to another account is re-pointed: on a shared phone, the last person to
// sign in is the one the phone belongs to.
func (r *PostgresRepository) UpsertDevice(ctx context.Context, d model.Device) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO device_tokens (token, user_id, platform, created_at, last_seen)
		VALUES ($1, $2, $3, NOW(), NOW())
		ON CONFLICT (token) DO UPDATE
		SET user_id = EXCLUDED.user_id, platform = EXCLUDED.platform, last_seen = NOW()`,
		d.Token, d.UserID, d.Platform)
	if err != nil {
		return fmt.Errorf("upsert device: %w", err)
	}
	return nil
}

// Devices returns a user's registered push tokens.
func (r *PostgresRepository) Devices(ctx context.Context, userID string) ([]model.Device, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT token, user_id, platform, created_at, last_seen
		FROM device_tokens WHERE user_id = $1 ORDER BY last_seen DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	defer rows.Close()
	out := []model.Device{}
	for rows.Next() {
		var d model.Device
		if err := rows.Scan(&d.Token, &d.UserID, &d.Platform, &d.CreatedAt, &d.LastSeen); err != nil {
			return nil, fmt.Errorf("scan device: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDevice removes one of a user's own tokens. The user_id in the WHERE
// clause is the authorisation: a token that is not yours is not deleted.
func (r *PostgresRepository) DeleteDevice(ctx context.Context, userID, token string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM device_tokens WHERE token = $1 AND user_id = $2`, token, userID)
	if err != nil {
		return false, fmt.Errorf("delete device: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// DeleteDeadToken removes a token the push provider says no longer exists.
func (r *PostgresRepository) DeleteDeadToken(ctx context.Context, token string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM device_tokens WHERE token = $1`, token)
	if err != nil {
		return fmt.Errorf("delete dead token: %w", err)
	}
	return nil
}
