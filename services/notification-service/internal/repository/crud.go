package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/jackc/pgx/v5"
)

// Claim inserts the delivery-log row and reports whether this caller now owns
// the notification. A false return means the dedupe key is already in the log —
// Kafka delivered the same request twice, and the second copy must not send a
// second letter.
//
// The row is written BEFORE the send on purpose: the alternative is a send
// followed by a failed insert, which is a letter nobody can account for. The
// price is that a crash between the two leaves a row marked queued with no
// letter sent; AbandonQueued at startup is what stops that row from claiming
// forever that something is on its way.
func (r *PostgresRepository) Claim(ctx context.Context, e model.LogEntry) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO notification_log
			(id, request_id, user_id, channel, kind, template, to_addr, dedupe_key, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (dedupe_key) DO NOTHING`,
		e.ID, e.RequestID, e.UserID, e.Channel, e.Kind, e.Template, e.To,
		e.DedupeKey, e.Status, e.CreatedAt)
	if err != nil {
		return false, fmt.Errorf("claim notification: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Finish records the outcome of a delivery attempt.
func (r *PostgresRepository) Finish(ctx context.Context, id, status string, attempts int, errMsg, providerID string, sentAt *time.Time) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE notification_log
		SET status = $2, attempts = $3, error = $4, provider_id = $5, sent_at = $6
		WHERE id = $1`,
		id, status, attempts, errMsg, providerID, sentAt)
	if err != nil {
		return fmt.Errorf("finish notification: %w", err)
	}
	return nil
}

// CountSince counts this user's notifications of one kind on one channel since
// an instant, ignoring skipped ones: a letter nobody received is not one of the
// twenty a person may get today. It is the daily cap's query.
func (r *PostgresRepository) CountSince(ctx context.Context, userID, kind, channel string, since time.Time) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM notification_log
		WHERE user_id = $1 AND kind = $2 AND channel = $3 AND created_at >= $4 AND status <> 'skipped'`,
		userID, kind, channel, since).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count notifications: %w", err)
	}
	return n, nil
}

// AbandonQueued marks rows that were claimed but never delivered — the service
// restarted in between. The log is a record of what happened, and "queued"
// forever is not true; the letter is gone and the person can ask for another.
func (r *PostgresRepository) AbandonQueued(ctx context.Context) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE notification_log
		SET status = 'failed', error = 'interrupted: the service stopped before delivery'
		WHERE status = 'queued'`)
	if err != nil {
		return 0, fmt.Errorf("abandon queued: %w", err)
	}
	return tag.RowsAffected(), nil
}

// Prune deletes log rows older than the retention window and reports how many
// went.
func (r *PostgresRepository) Prune(ctx context.Context, before time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM notification_log WHERE created_at < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("prune log: %w", err)
	}
	return tag.RowsAffected(), nil
}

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

// Enabled reports whether a user still wants this kind on this channel. A
// missing row is enabled; a database error is reported rather than guessed at,
// because guessing "enabled" sends mail somebody switched off and guessing
// "disabled" silently drops letters.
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

// UpsertContact stores the minimal address book entry for a user.
func (r *PostgresRepository) UpsertContact(ctx context.Context, c model.Contact) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO user_contacts (user_id, email, name, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (user_id) DO UPDATE
		SET email = EXCLUDED.email, name = EXCLUDED.name, updated_at = NOW()`,
		c.UserID, c.Email, c.Name)
	if err != nil {
		return fmt.Errorf("upsert contact: %w", err)
	}
	return nil
}

// Contact returns the stored address for a user, or nil when unknown (a
// pre-existing account that has not published a users.updated since this
// service started).
func (r *PostgresRepository) Contact(ctx context.Context, userID string) (*model.Contact, error) {
	var c model.Contact
	err := r.pool.QueryRow(ctx,
		`SELECT user_id, email, name FROM user_contacts WHERE user_id = $1`, userID).
		Scan(&c.UserID, &c.Email, &c.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get contact: %w", err)
	}
	return &c, nil
}
