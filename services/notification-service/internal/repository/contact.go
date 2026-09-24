package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/jackc/pgx/v5"
)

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
