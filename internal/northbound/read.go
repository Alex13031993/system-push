// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
)

func (h *Handler) read(r *http.Request, p Principal, id string) (any, error) {
	ctx := r.Context()
	s := h.Store
	switch id {
	case "getConfiguration":
		return s.Configuration(ctx, p, r.PathValue("application"))
	case "getProject":
		var v ProjectSettings
		e := s.Pool.QueryRow(ctx, `SELECT active,daily_quota,retained_quota FROM nb_projects WHERE project_id=$1`, p.Project).Scan(&v.Active, &v.DailyQuota, &v.RetainedQuota)
		if e != nil {
			return nil, e
		}
		return map[string]any{"project_id": p.Project, "settings": v}, nil
	case "getApplication":
		app := r.PathValue("application")
		if !appAllowed(p, app) {
			return nil, bad(404, "NOT_FOUND")
		}
		var v json.RawMessage
		e := s.Pool.QueryRow(ctx, `SELECT jsonb_build_object('application_id',id,'package_name',package_name,'signing_cert_sha256',signing_cert_sha256,'provider_id',provider_id,'status',status,'grant_endpoint',grant_endpoint) FROM product_applications WHERE project_id=$1 AND id=$2`, p.Project, app).Scan(&v)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil, bad(404, "NOT_FOUND")
		}
		return v, e
	case "getInstallation":
		var v json.RawMessage
		e := s.Pool.QueryRow(ctx, `SELECT jsonb_build_object('installation_id',id,'application_id',application_id,'status',status,'created_at',created_at) FROM installations WHERE id=$1 AND project_id=$2 AND ($3='' OR application_id=$3)`, r.PathValue("installation"), p.Project, p.Application).Scan(&v)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil, bad(404, "NOT_FOUND")
		}
		return v, e
	case "getMessage":
		return s.Message(ctx, p, r.PathValue("message"))
	case "getOperation":
		var scope, cap string
		var result json.RawMessage
		var status int
		e := s.Pool.QueryRow(ctx, `SELECT scope,capability,response,http_status FROM nb_operations WHERE id=$1 AND project_id=$2`, r.PathValue("operation"), p.Project).Scan(&scope, &cap, &result, &status)
		if e != nil {
			return nil, bad(404, "NOT_FOUND")
		}
		if (cap == "root" && !p.Root) || (cap != "root" && !p.Allows(cap)) || (p.Application != "" && !stringsHasScope(scope, p.Application)) {
			return nil, bad(404, "NOT_FOUND")
		}
		return map[string]any{"operation_id": r.PathValue("operation"), "http_status": status, "result": result}, nil
	}
	limit, cursor, e := pagination(r)
	if e != nil {
		return nil, e
	}
	app := p.Application
	if filter := r.URL.Query().Get("application_id"); filter != "" {
		if !appAllowed(p, filter) {
			return nil, bad(404, "NOT_FOUND")
		}
		app = filter
	}
	state := r.URL.Query().Get("status")
	messageFilter := r.URL.Query().Get("message_id")
	if id == "listMessages" {
		rows, e := s.Pool.Query(ctx, statusQuery+`WHERE n.project_id=$1 AND ($2='' OR n.application_id=$2) AND n.id>$3 AND ($4='' OR COALESCE(NULLIF(d.status,''),n.state)=$4) ORDER BY n.id LIMIT $5`, p.Project, app, cursor, state, limit+1)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		items := []Status{}
		for rows.Next() {
			v, e := scanStatus(rows)
			if e != nil {
				return nil, e
			}
			items = append(items, v)
		}
		if e = rows.Err(); e != nil {
			return nil, e
		}
		more := len(items) > limit
		if more {
			items = items[:limit]
		}
		last := ""
		if len(items) > 0 {
			last = items[len(items)-1].MessageID
		}
		return Page{items, pageNext(last, more)}, nil
	}
	// Every query projects an explicit safe public DTO. No native Device ID/key/sequence
	// columns are selected, even when the caller has a broad project credential.
	var query string
	args := []any{p.Project, app, cursor, state, limit + 1}
	switch id {
	case "listProjects":
		query = `SELECT p.id,jsonb_build_object('project_id',p.id,'active',COALESCE(n.active,true)),CASE WHEN COALESCE(n.active,true) THEN 'active' ELSE 'revoked' END FROM projects p LEFT JOIN nb_projects n ON n.project_id=p.id WHERE ($1='' OR p.id=$1) AND $2=''`
	case "listApplications":
		query = `SELECT id,jsonb_build_object('application_id',id,'package_name',package_name,'signing_cert_sha256',signing_cert_sha256,'provider_id',provider_id,'status',status,'grant_endpoint',grant_endpoint),status FROM product_applications WHERE project_id=$1 AND ($2='' OR id=$2)`
	case "listInstallations":
		query = `SELECT id,jsonb_build_object('installation_id',id,'application_id',application_id,'status',status,'created_at',created_at),status FROM installations WHERE project_id=$1 AND ($2='' OR application_id=$2)`
	case "listCredentials":
		query = `SELECT id,jsonb_build_object('id',id,'application_id',COALESCE(application_id,''),'capabilities',capabilities,'revoked',revoked),CASE WHEN revoked THEN 'revoked' ELSE 'active' END FROM nb_credentials WHERE project_id=$1 AND ($2='' OR application_id=$2)`
	case "listTopics", "listGroups":
		kind := "topic"
		if id == "listGroups" {
			kind = "group"
		}
		query = `SELECT id,jsonb_build_object('id',id,'application_id',application_id,'name',name,'kind',kind,'active',active),CASE WHEN active THEN 'active' ELSE 'revoked' END FROM nb_topics WHERE project_id=$1 AND ($2='' OR application_id=$2) AND kind=$6`
		args = append(args, kind)
	case "listTopicMembers", "listGroupMembers":
		target, kind := r.PathValue("topic"), "topic"
		if id == "listGroupMembers" {
			target, kind = r.PathValue("group"), "group"
		}
		var valid bool
		if e = s.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM nb_topics WHERE id=$1 AND project_id=$2 AND ($3='' OR application_id=$3) AND kind=$4)`, target, p.Project, app, kind).Scan(&valid); e != nil {
			return nil, e
		}
		if !valid {
			return nil, bad(404, "NOT_FOUND")
		}
		query = `SELECT i.id,jsonb_build_object('installation_id',i.id,'application_id',i.application_id,'status',i.status,'created_at',i.created_at),i.status FROM nb_members m JOIN installations i ON i.id=m.installation_id WHERE i.project_id=$1 AND ($2='' OR i.application_id=$2) AND m.topic_id=$6`
		args = append(args, target)
	case "listWebhooks":
		query = `SELECT id,jsonb_build_object('id',id,'application_id',application_id,'url',url,'key_version',version,'active',active),CASE WHEN active THEN 'active' ELSE 'revoked' END FROM nb_webhooks WHERE project_id=$1 AND ($2='' OR application_id=$2)`
	case "listWebhookDeliveries":
		query = `SELECT lpad(t.id::text,20,'0'),jsonb_build_object('id',t.id,'event_id',t.event_id,'state',t.state,'attempt_count',t.attempt_count,'last_error',t.last_error),t.state FROM nb_webhook_tasks t JOIN nb_webhooks w ON w.id=t.webhook_id WHERE w.project_id=$1 AND ($2='' OR w.application_id=$2) AND w.id=$6`
		args = append(args, r.PathValue("webhook"))
	case "listEvents":
		query = `SELECT id,body,body->>'type' FROM nb_events WHERE project_id=$1 AND ($2='' OR application_id=$2) AND ($6='' OR message_id=$6)`
		args = append(args, messageFilter)
	case "listAudit":
		if p.Application != "" {
			return nil, bad(403, "PERMISSION_DENIED")
		}
		query = `SELECT lpad(id::text,20,'0'),jsonb_build_object('id',id,'actor',actor,'action',action,'resource_id',resource_id,'created_at',created_at),action FROM nb_audit WHERE project_id=$1 AND $2=''`
	default:
		return nil, bad(405, "METHOD_NOT_ALLOWED")
	}
	rows, e := s.Pool.Query(ctx, `SELECT id,body FROM (`+query+`) AS public_rows(id,body,status) WHERE id>$3 AND ($4='' OR status=$4) ORDER BY id LIMIT $5`, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	items := []json.RawMessage{}
	last := ""
	for rows.Next() {
		var id string
		var body json.RawMessage
		if e = rows.Scan(&id, &body); e != nil {
			return nil, e
		}
		if len(items) < limit {
			last = id
		}
		items = append(items, body)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	return Page{items, pageNext(last, more)}, nil
}
func stringsHasScope(scope, app string) bool {
	return len(scope) > len(app) && scope[:len(app)+1] == app+":"
}
