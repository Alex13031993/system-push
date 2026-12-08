// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"fmt"
	"time"

	"pushservice/internal/outbox"
)

func (r *Repository) Claim(ctx context.Context, workerID string, limit int, lease time.Duration) ([]outbox.Event, error) {
	rows, err := r.pool.Query(ctx, `
		WITH candidates AS (
			SELECT id
			FROM outbox
			WHERE published_at IS NULL
			  AND available_at <= now()
			  AND (locked_until IS NULL OR locked_until < now())
			ORDER BY id
			FOR UPDATE SKIP LOCKED
			LIMIT $1
		)
		UPDATE outbox AS o
		SET locked_by = $2,
		    locked_until = now() + ($3 * interval '1 millisecond'),
		    attempt_count = attempt_count + 1
		FROM candidates
		WHERE o.id = candidates.id
		RETURNING o.id, o.aggregate_id, o.event_type, o.payload, o.attempt_count`,
		limit, workerID, lease.Milliseconds(),
	)
	if err != nil {
		return nil, fmt.Errorf("claim outbox rows: %w", err)
	}
	defer rows.Close()

	events := make([]outbox.Event, 0, limit)
	for rows.Next() {
		var event outbox.Event
		if err := rows.Scan(&event.ID, &event.AggregateID, &event.EventType, &event.Payload, &event.AttemptCount); err != nil {
			return nil, fmt.Errorf("scan outbox row: %w", err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate outbox rows: %w", err)
	}
	return events, nil
}

func (r *Repository) MarkPublished(ctx context.Context, id int64, workerID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE outbox
		SET published_at = now(), locked_by = NULL, locked_until = NULL, last_error = NULL
		WHERE id = $1 AND locked_by = $2 AND published_at IS NULL`, id, workerID,
	)
	if err != nil {
		return fmt.Errorf("mark outbox row published: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("mark outbox row published: lease not owned")
	}
	return nil
}

func (r *Repository) RetryAt(ctx context.Context, id int64, workerID string, availableAt time.Time, lastError string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE outbox
		SET available_at = $3, locked_by = NULL, locked_until = NULL, last_error = $4
		WHERE id = $1 AND locked_by = $2 AND published_at IS NULL`,
		id, workerID, availableAt, lastError,
	)
	if err != nil {
		return fmt.Errorf("schedule outbox retry: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("schedule outbox retry: lease not owned")
	}
	return nil
}
