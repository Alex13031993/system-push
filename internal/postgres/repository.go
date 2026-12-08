// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"pushservice/internal/core"
)

type Repository struct {
	pool *pgxpool.Pool
}

func Open(ctx context.Context, databaseURL string) (*Repository, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("configure postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to postgres: %w", err)
	}
	return &Repository{pool: pool}, nil
}

func (r *Repository) Close() {
	r.pool.Close()
}

func (r *Repository) CreateInstallation(ctx context.Context, installation core.Installation) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO installations (id, project_id, application_id, public_key, device_id, status, created_at)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7)`,
		installation.ID, installation.ProjectID, installation.ApplicationID,
		installation.PublicKey, installation.DeviceID, installation.Status, installation.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("create installation: %w", err)
	}
	return nil
}

func (r *Repository) Installation(ctx context.Context, id string) (core.Installation, error) {
	var installation core.Installation
	err := r.pool.QueryRow(ctx, `
		SELECT id, project_id, application_id, public_key, COALESCE(device_id, ''), status, created_at
		FROM installations WHERE id = $1`, id,
	).Scan(
		&installation.ID, &installation.ProjectID, &installation.ApplicationID,
		&installation.PublicKey, &installation.DeviceID, &installation.Status, &installation.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.Installation{}, core.ErrNotFound
	}
	if err != nil {
		return core.Installation{}, fmt.Errorf("read installation: %w", err)
	}
	return installation, nil
}

func (r *Repository) CreateMessageIdempotently(
	ctx context.Context,
	projectID string,
	idempotencyKey string,
	message core.Message,
) (core.Message, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return core.Message{}, false, err
	}
	defer tx.Rollback(ctx)
	out, duplicate, err := CreateMessageTx(ctx, tx, projectID, idempotencyKey, message)
	if err != nil {
		return out, duplicate, err
	}
	return out, duplicate, tx.Commit(ctx)
}

// CreateMessageTx reuses the existing durable message/delivery/outbox write within an
// enclosing product transaction. It never allocates sequence or changes retry authority.
func CreateMessageTx(ctx context.Context, tx pgx.Tx, projectID, idempotencyKey string, message core.Message) (core.Message, bool, error) {
	notification, err := json.Marshal(message.Notification)
	if err != nil {
		return core.Message{}, false, fmt.Errorf("encode notification: %w", err)
	}
	data, err := json.Marshal(message.Data)
	if err != nil {
		return core.Message{}, false, fmt.Errorf("encode data: %w", err)
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO messages (
			id, project_id, installation_id, idempotency_key, notification, data,
			ttl_seconds, priority, collapse_key, status, created_at, expires_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (project_id, idempotency_key) DO NOTHING`,
		message.ID, projectID, message.InstallationID, idempotencyKey, notification,
		data, message.TTLSeconds, message.Priority, message.CollapseKey,
		message.Status, message.CreatedAt, message.ExpiresAt,
	)
	if err != nil {
		return core.Message{}, false, fmt.Errorf("insert message: %w", err)
	}

	if tag.RowsAffected() == 0 {
		existing, err := scanMessage(tx.QueryRow(ctx, messageQuery+` WHERE project_id = $1 AND idempotency_key = $2`, projectID, idempotencyKey))
		if err != nil {
			return core.Message{}, false, fmt.Errorf("read idempotent message: %w", err)
		}
		return existing, true, nil
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO deliveries (message_id, installation_id, status)
		VALUES ($1, $2, 'queued')`, message.ID, message.InstallationID); err != nil {
		return core.Message{}, false, fmt.Errorf("insert delivery: %w", err)
	}

	outboxPayload, err := json.Marshal(map[string]string{
		"message_id": message.ID, "installation_id": message.InstallationID,
	})
	if err != nil {
		return core.Message{}, false, fmt.Errorf("encode outbox payload: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO outbox (aggregate_type, aggregate_id, event_type, payload)
		VALUES ('message', $1, 'message.queued', $2)`, message.ID, outboxPayload); err != nil {
		return core.Message{}, false, fmt.Errorf("insert outbox event: %w", err)
	}

	return message, false, nil
}

func (r *Repository) Message(ctx context.Context, id string) (core.Message, error) {
	message, err := scanMessage(r.pool.QueryRow(ctx, messageQuery+` WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return core.Message{}, core.ErrNotFound
	}
	if err != nil {
		return core.Message{}, fmt.Errorf("read message: %w", err)
	}
	return message, nil
}

const messageQuery = `
	SELECT id, project_id, installation_id, notification, data, ttl_seconds,
	       priority, collapse_key, status, created_at, expires_at
	FROM messages`

type rowScanner interface {
	Scan(...any) error
}

func scanMessage(row rowScanner) (core.Message, error) {
	var message core.Message
	var notification, data []byte
	if err := row.Scan(
		&message.ID, &message.ProjectID, &message.InstallationID, &notification,
		&data, &message.TTLSeconds, &message.Priority, &message.CollapseKey,
		&message.Status, &message.CreatedAt, &message.ExpiresAt,
	); err != nil {
		return core.Message{}, err
	}
	if err := json.Unmarshal(notification, &message.Notification); err != nil {
		return core.Message{}, fmt.Errorf("decode notification: %w", err)
	}
	if err := json.Unmarshal(data, &message.Data); err != nil {
		return core.Message{}, fmt.Errorf("decode data: %w", err)
	}
	return message, nil
}
