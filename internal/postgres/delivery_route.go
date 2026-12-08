// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"pushservice/internal/core"
	"pushservice/internal/delivery"
)

func (r *Repository) Route(ctx context.Context, messageID string) (delivery.Route, error) {
	var route delivery.Route
	err := r.pool.QueryRow(ctx, `
		SELECT d.status,
		       COALESCE(CASE WHEN dv.status = 'active' THEN i.device_id END, ''),
		       COALESCE(d.device_id, '')
		FROM deliveries d
		JOIN installations i ON i.id = d.installation_id
		LEFT JOIN devices dv ON dv.id = i.device_id
		WHERE d.message_id = $1`, messageID,
	).Scan(&route.Status, &route.BoundDeviceID, &route.DeliveryDeviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return delivery.Route{}, core.ErrNotFound
	}
	if err != nil {
		return delivery.Route{}, fmt.Errorf("read delivery route: %w", err)
	}
	return route, nil
}
