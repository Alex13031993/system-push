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

func (r *Repository) PrepareForDevice(ctx context.Context, messageID, deviceID string) (delivery.Prepared, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return delivery.Prepared{}, fmt.Errorf("begin device delivery: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var prepared delivery.Prepared
	var notification, data []byte
	var expiresAt time.Time
	var expired bool
	var status, deviceStatus string
	var sequence *int64
	var storedDeviceID *string
	err = tx.QueryRow(ctx, `
		SELECT d.installation_id, d.device_id, d.status, d.sequence,
		       m.expires_at, m.expires_at <= now(), m.collapse_key,
		       m.priority, m.notification, m.data, dv.status
		FROM deliveries d
		JOIN messages m ON m.id = d.message_id
		JOIN installations i ON i.id = d.installation_id
		JOIN devices dv ON dv.id = i.device_id
		WHERE d.message_id = $1 AND i.device_id = $2
		FOR UPDATE OF d, dv`, messageID, deviceID,
	).Scan(
		&prepared.InstallationID, &storedDeviceID, &status, &sequence,
		&expiresAt, &expired, &prepared.Message.CollapseKey,
		&prepared.Message.Priority, &notification, &data, &deviceStatus,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return delivery.Prepared{}, core.ErrNotFound
	}
	if err != nil {
		return delivery.Prepared{}, fmt.Errorf("lock device delivery: %w", err)
	}
	if deviceStatus != "active" {
		return delivery.Prepared{}, core.ErrInvalidState
	}
	if status != "queued" && status != "sent" {
		return delivery.Prepared{}, delivery.ErrTerminal
	}
	if expired {
		if _, err := tx.Exec(ctx, `
			UPDATE deliveries SET status = 'expired', updated_at = now()
			WHERE message_id = $1 AND status IN ('queued', 'sent')`, messageID,
		); err != nil {
			return delivery.Prepared{}, fmt.Errorf("expire device delivery: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return delivery.Prepared{}, fmt.Errorf("commit expired device delivery: %w", err)
		}
		return delivery.Prepared{}, delivery.ErrTerminal
	}

	switch status {
	case "queued":
		var allocated int64
		if err := tx.QueryRow(ctx, `
			UPDATE devices SET next_sequence = next_sequence + 1, updated_at = now()
			WHERE id = $1 AND status = 'active'
			RETURNING next_sequence - 1`, deviceID,
		).Scan(&allocated); err != nil {
			return delivery.Prepared{}, fmt.Errorf("allocate device sequence: %w", err)
		}
		sequence = &allocated
		if _, err := tx.Exec(ctx, `
			UPDATE deliveries
			SET device_id = $2, sequence = $3, status = 'sent',
			    sent_at = COALESCE(sent_at, now()),
			    retry_clock_at = now(), updated_at = now()
			WHERE message_id = $1`, messageID, deviceID, allocated,
		); err != nil {
			return delivery.Prepared{}, fmt.Errorf("mark device delivery sent: %w", err)
		}
	case "sent":
		if sequence == nil || storedDeviceID == nil || *storedDeviceID != deviceID {
			return delivery.Prepared{}, core.ErrConflict
		}
	default:
		return delivery.Prepared{}, delivery.ErrTerminal
	}

	prepared.DeviceID = deviceID
	prepared.Message.MessageID = messageID
	prepared.Message.Sequence = uint64(*sequence)
	prepared.Message.InstallationID = prepared.InstallationID
	prepared.Message.ExpiresAtMS = expiresAt.UnixMilli()
	if err := json.Unmarshal(notification, &prepared.Message.Notification); err != nil {
		return delivery.Prepared{}, fmt.Errorf("decode device delivery notification: %w", err)
	}
	if err := json.Unmarshal(data, &prepared.Message.Data); err != nil {
		return delivery.Prepared{}, fmt.Errorf("decode device delivery data: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return delivery.Prepared{}, fmt.Errorf("commit device delivery: %w", err)
	}
	return prepared, nil
}

func (r *Repository) MarkDeviceAttempt(
	ctx context.Context,
	messageID, deviceID string,
	sequence uint64,
) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE deliveries
		SET attempt_count = attempt_count + 1,
		    last_attempt_at = statement_timestamp(),
		    retry_clock_at = CASE WHEN status = 'sent' THEN statement_timestamp() ELSE retry_clock_at END,
		    current_retry_outbox_id = CASE WHEN status = 'sent' THEN NULL ELSE current_retry_outbox_id END,
		    updated_at = statement_timestamp()
		WHERE message_id = $1
		  AND device_id = $2
		  AND sequence = $3
		  AND status IN ('sent', 'acknowledged', 'expired')`,
		messageID, deviceID, sequence,
	)
	if err != nil {
		return fmt.Errorf("mark device delivery attempt: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return core.ErrNotFound
	}
	return nil
}

// ClaimDeviceWrite validates a queued frame at the owning writer. A retry
// identity is consumed before network I/O so duplicate broker deliveries
// cannot write the same reservation concurrently. A failed write is retried
// by the normal DB timeout scan.
func (r *Repository) ClaimDeviceWrite(
	ctx context.Context, deviceID, installationID, messageID string,
	sequence uint64, retryOutboxID int64,
) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin device write claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var status string
	var expired bool
	var currentRetryID *int64
	var attemptCount int
	err = tx.QueryRow(ctx, `
		SELECT d.status, m.expires_at <= clock_timestamp(),
		       d.current_retry_outbox_id, d.attempt_count
		FROM deliveries d JOIN messages m ON m.id = d.message_id
		WHERE d.message_id = $1 AND d.device_id = $2
		  AND d.installation_id = $3 AND d.sequence = $4
		FOR UPDATE OF d`, messageID, deviceID, installationID, sequence,
	).Scan(&status, &expired, &currentRetryID, &attemptCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock device write claim: %w", err)
	}
	if status != "sent" {
		return false, nil
	}
	if expired {
		if _, err := tx.Exec(ctx, `
			UPDATE deliveries SET status = 'expired', updated_at = now()
			WHERE message_id = $1 AND status = 'sent'`, messageID,
		); err != nil {
			return false, fmt.Errorf("expire queued device write: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit expired device write: %w", err)
		}
		return false, nil
	}
	if retryOutboxID == 0 {
		// Initial events remain valid until their first physical write.
		return attemptCount == 0 && currentRetryID == nil, nil
	}
	if currentRetryID == nil || *currentRetryID != retryOutboxID {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE deliveries SET current_retry_outbox_id = NULL
		WHERE message_id = $1 AND current_retry_outbox_id = $2`, messageID, retryOutboxID,
	); err != nil {
		return false, fmt.Errorf("consume device retry identity: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit device write claim: %w", err)
	}
	return true, nil
}

func (r *Repository) AcknowledgeForDevice(
	ctx context.Context,
	deviceID, installationID, messageID string,
	sequence uint64,
) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE deliveries
		SET status = 'acknowledged', acknowledged_at = COALESCE(acknowledged_at, now()), updated_at = now()
		WHERE device_id = $1
		  AND installation_id = $2
		  AND message_id = $3
		  AND sequence = $4
		  AND status IN ('sent', 'acknowledged')`,
		deviceID, installationID, messageID, sequence,
	)
	if err != nil {
		return fmt.Errorf("acknowledge device delivery: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return core.ErrNotFound
	}
	return nil
}
