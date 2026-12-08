// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"pushservice/internal/core"
	"pushservice/internal/presence"
)

func (r *Repository) Acquire(
	ctx context.Context,
	deviceID, gatewayID, sessionID string,
	now time.Time,
	ttl time.Duration,
) (presence.Record, error) {
	return scanPresence(r.pool.QueryRow(ctx, `
		INSERT INTO device_presence (
			device_id, gateway_id, session_id, lease_expires_at, updated_at
		) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (device_id) DO UPDATE
		SET gateway_id = EXCLUDED.gateway_id,
		    session_id = EXCLUDED.session_id,
		    lease_expires_at = EXCLUDED.lease_expires_at,
		    updated_at = EXCLUDED.updated_at
		RETURNING device_id, gateway_id, session_id, lease_expires_at`,
		deviceID, gatewayID, sessionID, now.Add(ttl), now,
	))
}

func (r *Repository) Renew(
	ctx context.Context,
	deviceID, gatewayID, sessionID string,
	now time.Time,
	ttl time.Duration,
) (presence.Record, error) {
	record, err := scanPresence(r.pool.QueryRow(ctx, `
		UPDATE device_presence
		SET lease_expires_at = $5, updated_at = $4
		WHERE device_id = $1
		  AND gateway_id = $2
		  AND session_id = $3
		  AND lease_expires_at > $4
		RETURNING device_id, gateway_id, session_id, lease_expires_at`,
		deviceID, gatewayID, sessionID, now, now.Add(ttl),
	))
	if errors.Is(err, core.ErrNotFound) {
		return presence.Record{}, presence.ErrLeaseLost
	}
	return record, err
}

func (r *Repository) Release(ctx context.Context, deviceID, gatewayID, sessionID string) error {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM device_presence
		WHERE device_id = $1 AND gateway_id = $2 AND session_id = $3`,
		deviceID, gatewayID, sessionID,
	)
	if err != nil {
		return fmt.Errorf("release device presence: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return presence.ErrLeaseLost
	}
	return nil
}

func (r *Repository) Active(ctx context.Context, deviceID string, now time.Time) (presence.Record, error) {
	return scanPresence(r.pool.QueryRow(ctx, `
		SELECT device_id, gateway_id, session_id, lease_expires_at
		FROM device_presence
		WHERE device_id = $1 AND lease_expires_at > $2`,
		deviceID, now,
	))
}

func scanPresence(row rowScanner) (presence.Record, error) {
	var record presence.Record
	if err := row.Scan(
		&record.DeviceID, &record.GatewayID, &record.SessionID, &record.LeaseExpiresAt,
	); errors.Is(err, pgx.ErrNoRows) {
		return presence.Record{}, core.ErrNotFound
	} else if err != nil {
		return presence.Record{}, fmt.Errorf("read device presence: %w", err)
	}
	return record, nil
}
