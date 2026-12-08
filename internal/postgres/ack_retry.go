// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

type AckRetryResult struct {
	Requeued int
	Expired  int
}

// RequeueAckTimedOut atomically reserves overdue sent deliveries for retry
// and creates fresh message.queued outbox events.
//
// retry_clock_at is advanced at reservation time so concurrent workers
// cannot repeatedly enqueue the same delivery before the retry is dispatched.
// attempt_count is intentionally not changed here: it counts successful
// transport writes and is updated only by MarkDeviceAttempt.
func (r *Repository) RequeueAckTimedOut(
	ctx context.Context,
	ackTimeout time.Duration,
	limit int,
) (AckRetryResult, error) {
	if ackTimeout <= 0 {
		return AckRetryResult{}, fmt.Errorf("ack timeout must be positive")
	}
	if limit <= 0 {
		return AckRetryResult{}, fmt.Errorf("retry limit must be positive")
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return AckRetryResult{}, fmt.Errorf("begin ACK retry transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT d.message_id, d.installation_id, m.expires_at, now()
		FROM deliveries d
		JOIN messages m ON m.id = d.message_id
		WHERE d.status = 'sent'
		  AND d.retry_clock_at IS NOT NULL
		  AND d.retry_clock_at <= now() - $1::interval
		ORDER BY d.retry_clock_at, d.message_id
		FOR UPDATE OF d SKIP LOCKED
		LIMIT $2`,
		ackTimeout.String(), limit,
	)
	if err != nil {
		return AckRetryResult{}, fmt.Errorf("claim ACK timed out deliveries: %w", err)
	}

	type candidate struct {
		messageID      string
		installationID string
		expiresAt      time.Time
		databaseNow    time.Time
	}
	var candidates []candidate

	for rows.Next() {
		var item candidate
		if err := rows.Scan(
			&item.messageID,
			&item.installationID,
			&item.expiresAt,
			&item.databaseNow,
		); err != nil {
			rows.Close()
			return AckRetryResult{}, fmt.Errorf("scan ACK retry candidate: %w", err)
		}
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return AckRetryResult{}, fmt.Errorf("iterate ACK retry candidates: %w", err)
	}
	rows.Close()

	var result AckRetryResult

	for _, item := range candidates {
		if !item.expiresAt.After(item.databaseNow) {
			tag, err := tx.Exec(ctx, `
				UPDATE deliveries
				SET status = 'expired',
				    updated_at = now()
				WHERE message_id = $1
				  AND status = 'sent'`,
				item.messageID,
			)
			if err != nil {
				return AckRetryResult{}, fmt.Errorf(
					"expire ACK timed out delivery %s: %w",
					item.messageID, err,
				)
			}
			result.Expired += int(tag.RowsAffected())
			continue
		}

		// Reserve the next retry window before publishing the event.
		// This update and the outbox insert commit atomically.
		tag, err := tx.Exec(ctx, `
			UPDATE deliveries
				SET retry_clock_at = now(),
			    updated_at = now()
			WHERE message_id = $1
			  AND status = 'sent'`,
			item.messageID,
		)
		if err != nil {
			return AckRetryResult{}, fmt.Errorf(
				"reserve ACK retry %s: %w",
				item.messageID, err,
			)
		}
		if tag.RowsAffected() != 1 {
			continue
		}

		var retryID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO outbox (
				aggregate_type,
				aggregate_id,
				event_type,
				payload
			)
			VALUES ('message', $1, 'message.queued', '{}'::jsonb)
			RETURNING id`, item.messageID,
		).Scan(&retryID); err != nil {
			return AckRetryResult{}, fmt.Errorf(
				"enqueue ACK retry %s: %w",
				item.messageID, err,
			)
		}
		payload, err := json.Marshal(map[string]any{
			"message_id": item.messageID, "installation_id": item.installationID,
			"retry_outbox_id": retryID,
		})
		if err != nil {
			return AckRetryResult{}, fmt.Errorf("encode ACK retry event %s: %w", item.messageID, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE outbox SET payload = $2 WHERE id = $1`, retryID, payload); err != nil {
			return AckRetryResult{}, fmt.Errorf("set ACK retry payload %s: %w", item.messageID, err)
		}
		if _, err := tx.Exec(ctx, `UPDATE deliveries SET current_retry_outbox_id = $2 WHERE message_id = $1`, item.messageID, retryID); err != nil {
			return AckRetryResult{}, fmt.Errorf("set ACK retry identity %s: %w", item.messageID, err)
		}

		result.Requeued++
	}

	if err := tx.Commit(ctx); err != nil {
		return AckRetryResult{}, fmt.Errorf("commit ACK retry transaction: %w", err)
	}

	return result, nil
}
