// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"pushservice/internal/core"
)

// ClaimInstallationWrite is the v1 counterpart of ClaimDeviceWrite. The
// explicit NULL device predicate keeps installation and device streams apart.
func (r *Repository) ClaimInstallationWrite(
	ctx context.Context, installationID, messageID string, sequence uint64, retryOutboxID int64,
) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin installation write claim: %w", err)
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
		WHERE d.message_id = $1 AND d.installation_id = $2
		  AND d.sequence = $3 AND d.device_id IS NULL
		FOR UPDATE OF d`, messageID, installationID, sequence,
	).Scan(&status, &expired, &currentRetryID, &attemptCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock installation write claim: %w", err)
	}
	if status != "sent" {
		return false, nil
	}
	if expired {
		if _, err := tx.Exec(ctx, `
			UPDATE deliveries SET status = 'expired', updated_at = now()
			WHERE message_id = $1 AND status = 'sent'`, messageID,
		); err != nil {
			return false, fmt.Errorf("expire installation write: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit expired installation write: %w", err)
		}
		return false, nil
	}
	if retryOutboxID == 0 {
		return attemptCount == 0 && currentRetryID == nil, nil
	}
	if currentRetryID == nil || *currentRetryID != retryOutboxID {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE deliveries SET current_retry_outbox_id = NULL
		WHERE message_id = $1 AND current_retry_outbox_id = $2`, messageID, retryOutboxID,
	); err != nil {
		return false, fmt.Errorf("consume installation retry identity: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit installation write claim: %w", err)
	}
	return true, nil
}

// MarkInstallationAttempt records one successful v1 socket write. Terminal
// status is deliberately eligible for accounting but is never changed.
func (r *Repository) MarkInstallationAttempt(
	ctx context.Context, installationID, messageID string, sequence uint64,
) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE deliveries
		SET attempt_count = attempt_count + 1,
		    last_attempt_at = statement_timestamp(),
		    retry_clock_at = CASE WHEN status = 'sent' THEN statement_timestamp() ELSE retry_clock_at END,
		    current_retry_outbox_id = CASE WHEN status = 'sent' THEN NULL ELSE current_retry_outbox_id END,
		    updated_at = statement_timestamp()
		WHERE message_id = $1 AND installation_id = $2
		  AND sequence = $3 AND device_id IS NULL
		  AND status IN ('sent', 'acknowledged', 'expired')`,
		messageID, installationID, sequence,
	)
	if err != nil {
		return fmt.Errorf("mark installation attempt: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return core.ErrNotFound
	}
	return nil
}
