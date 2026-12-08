// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"pushservice/internal/core"
	"pushservice/internal/postgres"
	"pushservice/internal/productenrollment"
	"sort"
	"time"
)

func validateMessage(r SendRequest) error {
	if !ident.MatchString(r.ApplicationID) || r.TTLSeconds < 1 || r.TTLSeconds > core.MaxTTLSeconds || (r.Priority != "normal" && r.Priority != "high") || len(r.CollapseKey) > 128 {
		return bad(400, "INVALID_MESSAGE")
	}
	b, e := json.Marshal(struct {
		Notification core.Notification `json:"notification"`
		Data         map[string]string `json:"data"`
	}{core.Notification(r.Notification), r.Data})
	if e != nil || len(b) > 12288 {
		return bad(413, "PAYLOAD_TOO_LARGE")
	}
	n := 0
	for _, id := range []string{r.Target.InstallationID, r.Target.TopicID, r.Target.GroupID} {
		if id != "" {
			if !ident.MatchString(id) {
				return bad(400, "INVALID_TARGET")
			}
			n++
		}
	}
	if n != 1 {
		return bad(400, "INVALID_TARGET")
	}
	if r.ScheduledAt != nil && (r.ScheduledAt.Before(time.Now().Add(-time.Minute)) || r.ScheduledAt.After(time.Now().Add(30*24*time.Hour))) {
		return bad(400, "INVALID_SCHEDULE")
	}
	return nil
}
func (s *Store) recipients(ctx context.Context, tx pgx.Tx, p Principal, r SendRequest) ([]string, error) {
	if !appAllowed(p, r.ApplicationID) {
		return nil, bad(404, "NOT_FOUND")
	}
	var active bool
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_applications WHERE project_id=$1 AND id=$2 AND status='active')`, p.Project, r.ApplicationID).Scan(&active); e != nil {
		return nil, e
	}
	if !active {
		return nil, bad(404, "NOT_FOUND")
	}
	if r.Target.InstallationID != "" {
		if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM installations i JOIN devices d ON d.id=i.device_id WHERE i.id=$1 AND i.project_id=$2 AND i.application_id=$3 AND i.status='active' AND d.status='active')`, r.Target.InstallationID, p.Project, r.ApplicationID).Scan(&active); e != nil {
			return nil, e
		}
		if !active {
			return nil, bad(404, "NOT_FOUND")
		}
		return []string{r.Target.InstallationID}, nil
	}
	id, kind := r.Target.TopicID, "topic"
	if id == "" {
		id = r.Target.GroupID
		kind = "group"
	}
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM nb_topics WHERE id=$1 AND project_id=$2 AND application_id=$3 AND kind=$4 AND active)`, id, p.Project, r.ApplicationID, kind).Scan(&active); e != nil {
		return nil, e
	}
	if !active {
		return nil, bad(404, "NOT_FOUND")
	}
	rows, e := tx.Query(ctx, `SELECT i.id FROM nb_members m JOIN installations i ON i.id=m.installation_id JOIN devices d ON d.id=i.device_id WHERE m.topic_id=$1 AND i.project_id=$2 AND i.application_id=$3 AND i.status='active' AND d.status='active' ORDER BY i.id LIMIT 101`, id, p.Project, r.ApplicationID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			return nil, e
		}
		out = append(out, id)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if len(out) > 100 {
		return nil, bad(413, "FANOUT_LIMIT")
	}
	if len(out) == 0 {
		return nil, bad(422, "EMPTY_TARGET")
	}
	return out, nil
}
func (s *Store) Send(ctx context.Context, tx pgx.Tx, p Principal, operation string, requests []SendRequest, batch bool) (any, int, error) {
	if len(requests) < 1 || len(requests) > MaxBatch {
		return nil, 0, bad(413, "BATCH_LIMIT")
	}
	result := SendResult{OperationID: operation, Results: []Item{}}
	type accepted struct {
		index int
		id    string
		r     SendRequest
	}
	var targets []accepted
	for i, r := range requests {
		err := validateMessage(r)
		var ids []string
		if err == nil {
			ids, err = s.recipients(ctx, tx, p, r)
		}
		if err != nil {
			var failure *Error
			if !errors.As(err, &failure) {
				return nil, 0, err
			}
			if !batch {
				return nil, 0, err
			}
			result.Failed++
			result.Results = append(result.Results, Item{Index: i, Error: failure.Code})
			continue
		}
		for _, id := range ids {
			targets = append(targets, accepted{i, id, r})
		}
	}
	if len(targets) > MaxBatch {
		return nil, 0, bad(413, "FANOUT_LIMIT")
	}
	var quota, retained, used, count int
	var day time.Time
	if e := tx.QueryRow(ctx, `SELECT daily_quota,retained_quota,used_today,quota_day FROM nb_projects WHERE project_id=$1`, p.Project).Scan(&quota, &retained, &used, &day); e != nil {
		return nil, 0, e
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if day.Format("2006-01-02") != now.Format("2006-01-02") {
		used = 0
	}
	if e := tx.QueryRow(ctx, `SELECT count(*) FROM nb_messages WHERE project_id=$1`, p.Project).Scan(&count); e != nil {
		return nil, 0, e
	}
	if used+len(targets) > quota || count+len(targets) > retained {
		return nil, 0, bad(429, "MESSAGE_QUOTA")
	}
	for _, target := range targets {
		id := productenrollment.NewID("msg")
		due := now
		if target.r.ScheduledAt != nil && target.r.ScheduledAt.After(now) {
			due = target.r.ScheduledAt.UTC().Truncate(time.Microsecond)
		}
		expires := due.Add(time.Duration(target.r.TTLSeconds) * time.Second)
		native := core.Message{ID: id, ProjectID: p.Project, InstallationID: target.id, Notification: core.Notification(target.r.Notification), Data: target.r.Data, TTLSeconds: target.r.TTLSeconds, Priority: target.r.Priority, CollapseKey: target.r.CollapseKey, Status: "accepted", CreatedAt: now, ExpiresAt: expires}
		body, _ := json.Marshal(native)
		if target.r.CollapseKey != "" {
			rows, e := tx.Query(ctx, `UPDATE nb_messages SET state='cancelled' WHERE project_id=$1 AND application_id=$2 AND installation_id=$3 AND collapse_key=$4 AND state='scheduled' RETURNING id`, p.Project, target.r.ApplicationID, target.id, target.r.CollapseKey)
			if e != nil {
				return nil, 0, e
			}
			var ids []string
			for rows.Next() {
				var old string
				if e = rows.Scan(&old); e != nil {
					rows.Close()
					return nil, 0, e
				}
				ids = append(ids, old)
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return nil, 0, e
			}
			for _, old := range ids {
				if e = s.event(ctx, tx, p.Project, target.r.ApplicationID, old, "cancelled", "delivery.collapsed", 0); e != nil {
					return nil, 0, e
				}
			}
		}
		_, e := tx.Exec(ctx, `INSERT INTO nb_messages(id,project_id,application_id,installation_id,input,accepted_at,not_before,expires_at,state,collapse_key) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'scheduled',$9)`, id, p.Project, target.r.ApplicationID, target.id, body, now, due, expires, target.r.CollapseKey)
		if e != nil {
			return nil, 0, e
		}
		if e = s.event(ctx, tx, p.Project, target.r.ApplicationID, id, "accepted", "server.accepted", 0); e != nil {
			return nil, 0, e
		}
		state := "scheduled"
		if !due.After(now) {
			if e = s.prepare(ctx, tx, id, native); e != nil {
				return nil, 0, e
			}
			state = "enqueued"
		}
		result.Accepted++
		result.Results = append(result.Results, Item{Index: target.index, InstallationID: target.id, MessageID: id, Status: state})
	}
	sort.SliceStable(result.Results, func(i, j int) bool { return result.Results[i].Index < result.Results[j].Index })
	_, e := tx.Exec(ctx, `UPDATE nb_projects SET used_today=$2,quota_day=$3 WHERE project_id=$1`, p.Project, used+len(targets), now.Format("2006-01-02"))
	if e != nil {
		return nil, 0, e
	}
	status := 202
	if batch {
		status = 200
	}
	return result, status, nil
}
func (s *Store) prepare(ctx context.Context, tx pgx.Tx, id string, message core.Message) error {
	if _, _, e := postgres.CreateMessageTx(ctx, tx, message.ProjectID, "nb:"+id, message); e != nil {
		return e
	}
	if _, e := tx.Exec(ctx, `UPDATE nb_messages SET state='enqueued',enqueued_at=now() WHERE id=$1`, id); e != nil {
		return e
	}
	var app string
	if e := tx.QueryRow(ctx, `SELECT application_id FROM nb_messages WHERE id=$1`, id).Scan(&app); e != nil {
		return e
	}
	return s.event(ctx, tx, message.ProjectID, app, id, "enqueued", "outbox.enqueued", 0)
}

const statusQuery = `SELECT n.id,n.application_id,n.installation_id,n.state,n.accepted_at,n.not_before,n.expires_at,n.enqueued_at,n.preparation_observed_at,(d.sequence IS NOT NULL),COALESCE(d.status,''),COALESCE(d.attempt_count,0),d.last_attempt_at,d.acknowledged_at,COALESCE(d.last_error,'') FROM nb_messages n LEFT JOIN deliveries d ON d.message_id=n.id `

func scanStatus(row interface{ Scan(...any) error }) (Status, error) {
	var v Status
	var native string
	e := row.Scan(&v.MessageID, &v.ApplicationID, &v.InstallationID, &v.State, &v.AcceptedAt, &v.ScheduledAt, &v.ExpiresAt, &v.EnqueuedAt, &v.PreparationObservedAt, &v.Prepared, &native, &v.AttemptCount, &v.LastWriteAt, &v.DeviceAcknowledgedAt, &v.Failure)
	if v.Failure != "" {
		v.Failure = "attempt_failed"
	}
	if native == "failed" {
		v.Failure = "delivery_failed"
	}
	v.Enqueued = native != ""
	if native != "" {
		v.State = native
	}
	v.SuccessfulWriteObserved = v.AttemptCount > 0
	v.AppACK = "unsupported"
	v.Retry = "not_observed"
	if v.AttemptCount > 1 {
		v.Retry = "observed_attempt_count"
	}
	return v, e
}
func (s *Store) Message(ctx context.Context, p Principal, id string) (Status, error) {
	v, e := scanStatus(s.Pool.QueryRow(ctx, statusQuery+`WHERE n.id=$1 AND n.project_id=$2 AND ($3='' OR n.application_id=$3)`, id, p.Project, p.Application))
	if errors.Is(e, pgx.ErrNoRows) {
		return v, bad(404, "NOT_FOUND")
	}
	return v, e
}
