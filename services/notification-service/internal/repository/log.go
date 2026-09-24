package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/fv-fer/emptio/services/notification-service/internal/model"
)

// Claim inserts the delivery-log row and reports whether this caller now owns the
// notification. A false return means the dedupe key is already in the log: Kafka
// delivered the same request twice, and the second copy must not send a second letter.
//
// The row is written BEFORE the send on purpose — a send followed by a failed insert is
// a letter nobody can account for. A crash in between leaves a row `queued`, which
// AbandonQueued turns into `failed`.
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
