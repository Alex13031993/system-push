// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"pushservice/internal/core"
)

func (r *Repository) CreateDevice(ctx context.Context, device core.Device) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO devices (id, public_key, status, created_at, updated_at, last_seen_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		device.ID, device.PublicKey, device.Status, device.CreatedAt, device.UpdatedAt, device.LastSeenAt,
	)
	if err != nil {
		return fmt.Errorf("create device: %w", err)
	}
	return nil
}

func (r *Repository) Device(ctx context.Context, id string) (core.Device, error) {
	return scanDevice(r.pool.QueryRow(ctx, `
		SELECT id, public_key, status, created_at, updated_at, last_seen_at
		FROM devices WHERE id = $1`, id))
}

func (r *Repository) ActivateDevice(ctx context.Context, id string, updatedAt time.Time) error {
	return r.transitionDevice(ctx, id, "active", updatedAt, []string{"pending", "active"})
}

func (r *Repository) RevokeDevice(ctx context.Context, id string, updatedAt time.Time) error {
	return r.transitionDevice(ctx, id, "revoked", updatedAt, []string{"pending", "active", "revoked"})
}

func (r *Repository) transitionDevice(ctx context.Context, id, target string, updatedAt time.Time, allowed []string) error {
	var status string
	err := r.pool.QueryRow(ctx, `
		UPDATE devices SET status = $2, updated_at = $3
		WHERE id = $1 AND status = ANY($4)
		RETURNING status`, id, target, updatedAt, allowed,
	).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, lookupErr := r.Device(ctx, id); errors.Is(lookupErr, core.ErrNotFound) {
			return core.ErrNotFound
		}
		return core.ErrInvalidState
	}
	if err != nil {
		return fmt.Errorf("transition device to %s: %w", target, err)
	}
	return nil
}

func (r *Repository) BindInstallationToDevice(ctx context.Context, installationID, deviceID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin device binding: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var deviceStatus string
	if err := tx.QueryRow(ctx, `SELECT status FROM devices WHERE id = $1 FOR SHARE`, deviceID).Scan(&deviceStatus); errors.Is(err, pgx.ErrNoRows) {
		return core.ErrNotFound
	} else if err != nil {
		return fmt.Errorf("read binding device: %w", err)
	}
	if deviceStatus == "revoked" {
		return core.ErrInvalidState
	}

	var currentDeviceID string
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(device_id, '') FROM installations WHERE id = $1 FOR UPDATE`, installationID,
	).Scan(&currentDeviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return core.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read installation binding: %w", err)
	}
	if currentDeviceID != "" && currentDeviceID != deviceID {
		return core.ErrConflict
	}
	if currentDeviceID == "" {
		if _, err := tx.Exec(ctx, `UPDATE installations SET device_id = $2 WHERE id = $1`, installationID, deviceID); err != nil {
			return fmt.Errorf("bind installation to device: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit device binding: %w", err)
	}
	return nil
}

func (r *Repository) DeviceForInstallation(ctx context.Context, installationID string) (core.Device, error) {
	return scanDevice(r.pool.QueryRow(ctx, `
		SELECT d.id, d.public_key, d.status, d.created_at, d.updated_at, d.last_seen_at
		FROM installations i JOIN devices d ON d.id = i.device_id
		WHERE i.id = $1`, installationID))
}

func (r *Repository) ListDeviceInstallations(ctx context.Context, deviceID string) ([]core.Installation, error) {
	if _, err := r.Device(ctx, deviceID); err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, project_id, application_id, public_key, COALESCE(device_id, ''), status, created_at
		FROM installations WHERE device_id = $1 ORDER BY created_at, id`, deviceID)
	if err != nil {
		return nil, fmt.Errorf("list device installations: %w", err)
	}
	defer rows.Close()

	var installations []core.Installation
	for rows.Next() {
		var installation core.Installation
		if err := rows.Scan(
			&installation.ID, &installation.ProjectID, &installation.ApplicationID,
			&installation.PublicKey, &installation.DeviceID, &installation.Status,
			&installation.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan device installation: %w", err)
		}
		installations = append(installations, installation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate device installations: %w", err)
	}
	return installations, nil
}

func scanDevice(row rowScanner) (core.Device, error) {
	var device core.Device
	if err := row.Scan(
		&device.ID, &device.PublicKey, &device.Status, &device.CreatedAt,
		&device.UpdatedAt, &device.LastSeenAt,
	); errors.Is(err, pgx.ErrNoRows) {
		return core.Device{}, core.ErrNotFound
	} else if err != nil {
		return core.Device{}, fmt.Errorf("read device: %w", err)
	}
	return device, nil
}
