// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"pushservice/internal/core"
	"pushservice/internal/delivery"
)

func (r *Repository) Prepare(ctx context.Context, messageID string) (delivery.Prepared, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return delivery.Prepared{}, fmt.Errorf("begin prepare delivery: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prepared delivery.Prepared
	var notification, data []byte
	var expiresAt time.Time
	var expired bool
	var status string
	var sequence *int64
	err = tx.QueryRow(ctx, `
		SELECT d.installation_id, d.status, d.sequence, m.expires_at, m.expires_at <= now(), m.collapse_key,
		       m.notification, m.data
		FROM deliveries d
		JOIN messages m ON m.id = d.message_id
		WHERE d.message_id = $1
		FOR UPDATE OF d`, messageID,
	).Scan(
		&prepared.InstallationID, &status, &sequence, &expiresAt, &expired,
		&prepared.Message.CollapseKey, &notification, &data,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return delivery.Prepared{}, core.ErrNotFound
	}
	if err != nil {
		return delivery.Prepared{}, fmt.Errorf("lock delivery: %w", err)
	}
	if status != "queued" && status != "sent" {
		return delivery.Prepared{}, delivery.ErrTerminal
	}
	if expired {
		if _, err := tx.Exec(ctx, `
			UPDATE deliveries SET status = 'expired', updated_at = now()
			WHERE message_id = $1 AND status IN ('queued', 'sent')`, messageID,
		); err != nil {
			return delivery.Prepared{}, fmt.Errorf("expire delivery: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return delivery.Prepared{}, fmt.Errorf("commit expired delivery: %w", err)
		}
		return delivery.Prepared{}, delivery.ErrTerminal
	}

	switch status {
	case "queued":
		var allocated int64
		if err := tx.QueryRow(ctx, `
			UPDATE installations
			SET next_sequence = next_sequence + 1
			WHERE id = $1
			RETURNING next_sequence - 1`, prepared.InstallationID,
		).Scan(&allocated); err != nil {
			return delivery.Prepared{}, fmt.Errorf("allocate delivery sequence: %w", err)
		}
		sequence = &allocated
		if _, err := tx.Exec(ctx, `
			UPDATE deliveries
			SET sequence = $2, status = 'sent', sent_at = COALESCE(sent_at, now()),
			    retry_clock_at = now(), updated_at = now()
			WHERE message_id = $1`, messageID, allocated,
		); err != nil {
			return delivery.Prepared{}, fmt.Errorf("mark delivery sent: %w", err)
		}
	case "sent":
		if sequence == nil {
			return delivery.Prepared{}, errors.New("sent delivery has no sequence")
		}
	default:
		return delivery.Prepared{}, delivery.ErrTerminal
	}

	prepared.Message.MessageID = messageID
	prepared.Message.Sequence = uint64(*sequence)
	prepared.Message.ExpiresAtMS = expiresAt.UnixMilli()
	if err := json.Unmarshal(notification, &prepared.Message.Notification); err != nil {
		return delivery.Prepared{}, fmt.Errorf("decode delivery notification: %w", err)
	}
	if err := json.Unmarshal(data, &prepared.Message.Data); err != nil {
		return delivery.Prepared{}, fmt.Errorf("decode delivery data: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return delivery.Prepared{}, fmt.Errorf("commit prepare delivery: %w", err)
	}
	return prepared, nil
}
