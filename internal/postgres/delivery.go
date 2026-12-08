// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"fmt"

	"pushservice/internal/core"
)

func (r *Repository) Acknowledge(ctx context.Context, installationID, messageID string, sequence uint64) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE deliveries
		SET status = 'acknowledged', acknowledged_at = COALESCE(acknowledged_at, now()), updated_at = now()
		WHERE installation_id = $1
		  AND message_id = $2
		  AND sequence = $3
		  AND device_id IS NULL
		  AND status IN ('sent', 'acknowledged')`,
		installationID, messageID, sequence,
	)
	if err != nil {
		return fmt.Errorf("acknowledge delivery: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return core.ErrNotFound
	}
	return nil
}
