// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"pushservice/internal/core"
	"time"
)

// Advance performs bounded scheduler activation and DB-backed observation. It does not
// change successful-write accounting, sequence allocation, owner fencing or retry policy.
func (s *Store) Advance(ctx context.Context, limit int) error {
	if limit < 1 || limit > 100 {
		return fmt.Errorf("scheduler batch bound")
	}
	for range limit {
		var selectedID, selectedProject string
		e := s.Pool.QueryRow(ctx, `SELECT id,project_id FROM nb_messages WHERE state='scheduled' AND not_before<=now() ORDER BY not_before,id LIMIT 1`).Scan(&selectedID, &selectedProject)
		if errors.Is(e, pgx.ErrNoRows) {
			break
		}
		if e != nil {
			return e
		}
		tx, e := s.Pool.Begin(ctx)
		if e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,451))`, selectedProject); e != nil {
			tx.Rollback(ctx)
			return e
		}
		var id, project, app, installation string
		var raw []byte
		var expires time.Time
		e = tx.QueryRow(ctx, `SELECT id,project_id,application_id,installation_id,input,expires_at FROM nb_messages WHERE id=$1 AND state='scheduled' AND not_before<=now() FOR UPDATE`, selectedID).Scan(&id, &project, &app, &installation, &raw, &expires)
		if errors.Is(e, pgx.ErrNoRows) {
			tx.Rollback(ctx)
			break
		}
		if e != nil {
			tx.Rollback(ctx)
			return e
		}
		var valid bool
		e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM installations i JOIN devices d ON d.id=i.device_id JOIN product_applications a ON a.id=i.application_id AND a.project_id=i.project_id JOIN nb_projects p ON p.project_id=i.project_id WHERE i.id=$1 AND i.project_id=$2 AND i.application_id=$3 AND i.status='active' AND d.status='active' AND a.status='active' AND p.active)`, installation, project, app).Scan(&valid)
		if e == nil && !expires.After(time.Now()) {
			_, e = tx.Exec(ctx, `UPDATE nb_messages SET state='expired' WHERE id=$1`, id)
			if e == nil {
				e = s.event(ctx, tx, project, app, id, "expired", "delivery.expired", 0)
			}
		} else if e == nil && !valid {
			_, e = tx.Exec(ctx, `UPDATE nb_messages SET state='failed' WHERE id=$1`, id)
			if e == nil {
				e = s.event(ctx, tx, project, app, id, "failed", "delivery.failed", 0)
			}
		} else if e == nil {
			var native core.Message
			e = json.Unmarshal(raw, &native)
			if e == nil && (native.ID != id || native.ProjectID != project || native.InstallationID != installation || !native.ExpiresAt.Equal(expires)) {
				e = errors.New("scheduled message identity mismatch")
			}
			if e != nil {
				_, e = tx.Exec(ctx, `UPDATE nb_messages SET state='failed' WHERE id=$1`, id)
				if e == nil {
					e = s.event(ctx, tx, project, app, id, "failed", "delivery.failed", 0)
				}
			} else {
				e = s.prepare(ctx, tx, id, native)
			}
		}
		if e == nil {
			e = tx.Commit(ctx)
		}
		tx.Rollback(ctx)
		if e != nil {
			return e
		}
	}
	// Expiry is terminal only for nonterminal native rows; ACK and other terminal rows win.
	if _, e := s.Pool.Exec(ctx, `WITH due AS(SELECT d.message_id FROM deliveries d JOIN nb_messages n ON n.id=d.message_id WHERE n.expires_at<=now() AND d.status IN('queued','sent') ORDER BY n.expires_at LIMIT 100 FOR UPDATE OF d SKIP LOCKED) UPDATE deliveries d SET status='expired',updated_at=now() FROM due WHERE d.message_id=due.message_id AND d.status IN('queued','sent')`); e != nil {
		return e
	}
	rows, e := s.Pool.Query(ctx, `SELECT n.id FROM nb_messages n JOIN deliveries d ON d.message_id=n.id WHERE n.state='enqueued' AND n.observed<>concat(d.status,':',d.attempt_count,':',COALESCE(d.acknowledged_at::text,''),':',(d.sequence IS NOT NULL)) ORDER BY d.updated_at,n.id LIMIT $1`, limit)
	if e != nil {
		return e
	}
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return e
		}
		ids = append(ids, id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, id := range ids {
		if e = s.observe(ctx, id); e != nil {
			return e
		}
	}
	return nil
}
func (s *Store) observe(ctx context.Context, id string) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var project, app, state, fingerprint string
	var attempts, retryEvents int
	var ack *time.Time
	var prepared bool
	e = tx.QueryRow(ctx, `SELECT n.project_id,n.application_id,d.status,d.attempt_count,d.acknowledged_at,concat(d.status,':',d.attempt_count,':',COALESCE(d.acknowledged_at::text,''),':',(d.sequence IS NOT NULL)),n.retry_events,(d.sequence IS NOT NULL) FROM nb_messages n JOIN deliveries d ON d.message_id=n.id WHERE n.id=$1 FOR UPDATE OF n`, id).Scan(&project, &app, &state, &attempts, &ack, &fingerprint, &retryEvents, &prepared)
	if e != nil {
		return e
	}
	if prepared {
		if _, e = tx.Exec(ctx, `UPDATE nb_messages SET preparation_observed_at=COALESCE(preparation_observed_at,now()) WHERE id=$1`, id); e != nil {
			return e
		}
		if e = s.event(ctx, tx, project, app, id, "prepared", "delivery.prepared", attempts); e != nil {
			return e
		}
	}
	if attempts > 0 {
		if e = s.event(ctx, tx, project, app, id, "write", "transport.write_observed", attempts); e != nil {
			return e
		}
	}
	if attempts > 1 && retryEvents < 4 {
		if e = s.event(ctx, tx, project, app, id, fmt.Sprintf("retry:%d", attempts), "delivery.retry_observed", attempts); e != nil {
			return e
		}
		retryEvents++
	}
	if ack != nil {
		if e = s.event(ctx, tx, project, app, id, "ack", "device.acknowledged", attempts); e != nil {
			return e
		}
	}
	if state == "failed" || state == "expired" {
		if e = s.event(ctx, tx, project, app, id, state, "delivery."+state, attempts); e != nil {
			return e
		}
	}
	_, e = tx.Exec(ctx, `UPDATE nb_messages SET observed=$2,retry_events=$3 WHERE id=$1`, id, fingerprint, retryEvents)
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (s *Store) Run(ctx context.Context, onError func(error)) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for ctx.Err() == nil {
			batch, cancel := context.WithTimeout(ctx, 35*time.Second)
			e := s.DrainWebhooks(batch, 20)
			cancel()
			if e != nil && onError != nil {
				onError(e)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	defer func() { <-done }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		batch, cancel := context.WithTimeout(ctx, 15*time.Second)
		e := s.Advance(batch, 100)
		cancel()
		if e != nil && onError != nil {
			onError(e)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
