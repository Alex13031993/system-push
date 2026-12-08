// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"io"
	"net"
	"net/http"
	"pushservice/internal/productenrollment"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Endpoint struct{ Method, Path, ID, Capability, Request, Response string }

var Endpoints = []Endpoint{
	{"POST", "/v4/projects", "createProject", "root", "ProjectCreate", "Project"},
	{"GET", "/v4/projects", "listProjects", "root", "", "Page"},
	{"GET", "/v4/projects/{project}", "getProject", "project.read", "", "Project"},
	{"PUT", "/v4/projects/{project}", "setProject", "project.manage", "ProjectSettings", "ProjectSettings"},
	{"POST", "/v4/projects/{project}/grant-issuer", "rotateGrantIssuer", "project.manage", "IssuerRotation", "Result"},
	{"GET", "/v4/projects/{project}/applications", "listApplications", "application.read", "", "Page"},
	{"POST", "/v4/projects/{project}/applications", "createApplication", "application.manage", "ApplicationCreate", "Application"},
	{"GET", "/v4/projects/{project}/applications/{application}", "getApplication", "application.read", "", "Application"},
	{"PUT", "/v4/projects/{project}/applications/{application}", "setApplication", "application.manage", "Lifecycle", "Application"},
	{"PUT", "/v4/projects/{project}/applications/{application}/config", "setConfiguration", "application.manage", "ConfigurationUpdate", "Result"},
	{"GET", "/v4/projects/{project}/applications/{application}/config", "getConfiguration", "application.read", "", "Configuration"},
	{"GET", "/v4/projects/{project}/credentials", "listCredentials", "credential.manage", "", "Page"},
	{"POST", "/v4/projects/{project}/credentials", "createCredential", "credential.manage", "CredentialRequest", "Credential"},
	{"POST", "/v4/projects/{project}/credentials/{credential}/rotate", "rotateCredential", "credential.manage", "TokenHash", "Credential"},
	{"DELETE", "/v4/projects/{project}/credentials/{credential}", "revokeCredential", "credential.manage", "", "Result"},
	{"GET", "/v4/projects/{project}/installations", "listInstallations", "installation.read", "", "Page"},
	{"GET", "/v4/projects/{project}/installations/{installation}", "getInstallation", "installation.read", "", "Installation"},
	{"DELETE", "/v4/projects/{project}/installations/{installation}", "revokeInstallation", "installation.manage", "", "Result"},
	{"POST", "/v4/projects/{project}/messages", "sendMessage", "message.send", "SendRequest", "SendResult"},
	{"POST", "/v4/projects/{project}/messages:batch", "sendBatch", "message.send", "BatchRequest", "SendResult"},
	{"GET", "/v4/projects/{project}/messages", "listMessages", "message.read", "", "Page"},
	{"GET", "/v4/projects/{project}/messages/{message}", "getMessage", "message.read", "", "Status"},
	{"DELETE", "/v4/projects/{project}/messages/{message}", "cancelMessage", "message.send", "", "Result"},
	{"GET", "/v4/projects/{project}/operations/{operation}", "getOperation", "operation", "", "Operation"},
	{"GET", "/v4/projects/{project}/topics", "listTopics", "topic.read", "", "Page"},
	{"POST", "/v4/projects/{project}/topics", "createTopic", "topic.manage", "TopicRequest", "Topic"},
	{"DELETE", "/v4/projects/{project}/topics/{topic}", "deleteTopic", "topic.manage", "", "Result"},
	{"GET", "/v4/projects/{project}/topics/{topic}/members", "listTopicMembers", "topic.read", "", "Page"},
	{"PUT", "/v4/projects/{project}/topics/{topic}/members", "addTopicMembers", "topic.manage", "Members", "Result"},
	{"DELETE", "/v4/projects/{project}/topics/{topic}/members", "removeTopicMembers", "topic.manage", "Members", "Result"},
	{"GET", "/v4/projects/{project}/groups", "listGroups", "topic.read", "", "Page"},
	{"POST", "/v4/projects/{project}/groups", "createGroup", "topic.manage", "TopicRequest", "Topic"},
	{"DELETE", "/v4/projects/{project}/groups/{group}", "deleteGroup", "topic.manage", "", "Result"},
	{"GET", "/v4/projects/{project}/groups/{group}/members", "listGroupMembers", "topic.read", "", "Page"},
	{"PUT", "/v4/projects/{project}/groups/{group}/members", "addGroupMembers", "topic.manage", "Members", "Result"},
	{"DELETE", "/v4/projects/{project}/groups/{group}/members", "removeGroupMembers", "topic.manage", "Members", "Result"},
	{"GET", "/v4/projects/{project}/webhooks", "listWebhooks", "webhook.read", "", "Page"},
	{"POST", "/v4/projects/{project}/webhooks", "createWebhook", "webhook.manage", "WebhookRequest", "Webhook"},
	{"PUT", "/v4/projects/{project}/webhooks/{webhook}", "updateWebhook", "webhook.manage", "WebhookRequest", "Webhook"},
	{"DELETE", "/v4/projects/{project}/webhooks/{webhook}", "deleteWebhook", "webhook.manage", "", "Result"},
	{"GET", "/v4/projects/{project}/webhooks/{webhook}/deliveries", "listWebhookDeliveries", "webhook.read", "", "Page"},
	{"GET", "/v4/projects/{project}/events", "listEvents", "event.read", "", "Page"},
	{"GET", "/v4/projects/{project}/audit", "listAudit", "project.manage", "", "Page"},
}

type Handler struct {
	Store      *Store
	AdminToken string
	Enrollment http.Handler
	once       sync.Once
	mux        *http.ServeMux
	slots      chan struct{}
	mu         sync.Mutex
	peers      map[string]peerRate
}
type peerRate struct {
	At    time.Time
	Count int
}

func (h *Handler) init() {
	h.slots = make(chan struct{}, 32)
	h.peers = map[string]peerRate{}
	h.mux = http.NewServeMux()
	for _, ep := range Endpoints {
		ep := ep
		h.mux.HandleFunc(ep.Method+" "+ep.Path, func(w http.ResponseWriter, r *http.Request) { h.serve(w, r, ep) })
	}
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.once.Do(h.init)
	requestID := productenrollment.NewID("req")
	w.Header().Set("X-Request-ID", requestID)
	w.Header().Set("Cache-Control", "no-store")
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		h.failure(w, r, bad(429, "CONCURRENCY_LIMIT"))
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	h.mu.Lock()
	now := time.Now()
	for k, v := range h.peers {
		if now.Sub(v.At) > time.Minute {
			delete(h.peers, k)
		}
	}
	rate := h.peers[ip]
	if rate.At.IsZero() {
		rate.At = now
	}
	limited := len(h.peers) >= 1024 && rate.Count == 0
	rate.Count++
	if !limited {
		h.peers[ip] = rate
	}
	h.mu.Unlock()
	if limited || rate.Count > 1000 {
		h.failure(w, r, bad(429, "RATE_LIMITED"))
		return
	}
	if r.Method == "GET" && (r.ContentLength != 0 || len(r.TransferEncoding) != 0) {
		h.failure(w, r, bad(400, "BODY_NOT_ALLOWED"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(time.Now().Add(5 * time.Second))
	_ = control.SetWriteDeadline(time.Now().Add(10 * time.Second))
	defer control.SetReadDeadline(time.Time{})
	defer control.SetWriteDeadline(time.Time{})
	if r.URL.Path == "/v4/openapi.json" && r.Method == "GET" {
		respond(w, 200, Specification())
		return
	}
	if r.URL.Path == "/v4/enrollment/challenge" || r.URL.Path == "/v4/enrollment/complete" {
		h.enrollment(w, r)
		return
	}
	_, pattern := h.mux.Handler(r)
	if pattern == "" {
		for _, ep := range Endpoints {
			if pathMatches(ep.Path, r.URL.Path) {
				h.failure(w, r, bad(405, "METHOD_NOT_ALLOWED"))
				return
			}
		}
		h.failure(w, r, bad(404, "NOT_FOUND"))
		return
	}
	if !strings.HasPrefix(pattern, r.Method+" ") {
		h.failure(w, r, bad(405, "METHOD_NOT_ALLOWED"))
		return
	}
	h.mux.ServeHTTP(w, r)
}
func bearer(r *http.Request) string {
	if len(r.Header.Values("Authorization")) != 1 {
		return ""
	}
	v := r.Header.Get("Authorization")
	if !strings.HasPrefix(v, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(v, "Bearer ")
}
func (h *Handler) principal(r *http.Request, project string) (Principal, error) {
	token := bearer(r)
	if len(h.AdminToken) >= 32 && len(token) == len(h.AdminToken) && subtle.ConstantTimeCompare([]byte(token), []byte(h.AdminToken)) == 1 {
		return Principal{Project: project, Root: true}, nil
	}
	return h.Store.Authenticate(r.Context(), token, project)
}
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func (h *Handler) failure(w http.ResponseWriter, r *http.Request, e error) {
	r.Close = true
	w.Header().Set("Connection", "close")
	status, code := 503, "UNAVAILABLE"
	var expected *Error
	var pg *pgconn.PgError
	if errors.As(e, &expected) {
		status, code = expected.Status, expected.Code
	} else if errors.As(e, &pg) {
		switch pg.Code {
		case "23505":
			status, code = 409, "CONFLICT"
		case "23503":
			status, code = 404, "NOT_FOUND"
		case "23514", "22001":
			status, code = 400, "INVALID_ARGUMENT"
		}
	}
	if status == 429 {
		w.Header().Set("Retry-After", "1")
	}
	respond(w, status, map[string]any{"error": Problem{code, code, status == 429 || status >= 500, w.Header().Get("X-Request-ID")}})
}
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
	if e != nil {
		var large *http.MaxBytesError
		if errors.As(e, &large) {
			return nil, bad(413, "BODY_LIMIT")
		}
		return nil, bad(400, "INVALID_ARGUMENT")
	}
	if len(raw) == 0 {
		raw = []byte(`{}`)
	}
	var object map[string]json.RawMessage
	if e = allowedJSON(raw, &object); e != nil {
		return nil, e
	}
	if object == nil {
		return nil, bad(400, "INVALID_ARGUMENT")
	}
	return compact(raw), nil
}
func (h *Handler) serve(w http.ResponseWriter, r *http.Request, ep Endpoint) {
	var raw []byte
	var e error
	if r.Method != "GET" {
		raw, e = readBody(w, r)
		if e != nil {
			h.failure(w, r, e)
			return
		}
	}
	if r.Method != "GET" && ep.Request == "" {
		if e = allowedJSON(raw, &struct{}{}); e != nil {
			h.failure(w, r, e)
			return
		}
	}
	project := r.PathValue("project")
	if ep.ID == "createProject" {
		var in projectCreate
		if e = allowedJSON(raw, &in); e != nil {
			h.failure(w, r, e)
			return
		}
		project = in.ProjectID
	}
	p, e := h.principal(r, project)
	if e != nil {
		h.failure(w, r, e)
		return
	}
	if ep.Capability == "root" && !p.Root {
		h.failure(w, r, bad(403, "PERMISSION_DENIED"))
		return
	}
	if ep.Capability != "root" && ep.Capability != "operation" && !p.Allows(ep.Capability) {
		h.failure(w, r, bad(403, "PERMISSION_DENIED"))
		return
	}
	if strings.HasPrefix(ep.Capability, "project.") && p.Application != "" {
		h.failure(w, r, bad(403, "PERMISSION_DENIED"))
		return
	}
	for key, values := range r.URL.Query() {
		allowed := false
		for _, name := range queryParameters(ep.ID) {
			if name == key {
				allowed = true
			}
		}
		if len(values) != 1 || !allowed {
			h.failure(w, r, bad(400, "INVALID_FILTER"))
			return
		}
	}
	if r.Method == "GET" {
		if project != "" {
			if e = h.Store.ReadAdmission(r.Context(), p); e != nil {
				h.failure(w, r, e)
				return
			}
		}
		out, e := h.read(r, p, ep.ID)
		if e != nil {
			h.failure(w, r, e)
			return
		}
		respond(w, 200, out)
		return
	}
	// Charge admission separately so invalid/failed mutations cannot escape rate accounting.
	if ep.ID != "createProject" {
		if e = h.Store.ReadAdmission(r.Context(), p); e != nil {
			h.failure(w, r, e)
			return
		}
	}
	if len(r.Header.Values("Idempotency-Key")) != 1 {
		h.failure(w, r, bad(400, "IDEMPOTENCY_KEY_REQUIRED"))
		return
	}
	response, status, e := h.Store.Mutate(r.Context(), p, r.Header.Get("Idempotency-Key"), ep.Method+" "+r.URL.Path, ep.Capability, raw, ep.ID == "createProject", func(tx pgx.Tx, operation string) (any, int, error) {
		out, status, e := h.mutation(r, tx, p, ep.ID, raw, operation)
		return out, status, e
	})
	if e != nil {
		h.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(response)
}
func (h *Handler) mutation(r *http.Request, tx pgx.Tx, p Principal, id string, raw []byte, operation string) (any, int, error) {
	ctx := r.Context()
	s := h.Store
	status := 200
	var out any
	var e error
	switch id {
	case "createProject":
		out, e = s.CreateProject(ctx, tx, p, raw)
		status = 201
	case "setProject":
		var in ProjectSettings
		e = allowedJSON(raw, &in)
		if e == nil && (in.DailyQuota < 1 || in.DailyQuota > 10000 || in.RetainedQuota < 1 || in.RetainedQuota > 100000) {
			e = bad(400, "INVALID_QUOTA")
		}
		if e == nil {
			_, e = tx.Exec(ctx, `UPDATE nb_projects SET active=$2,daily_quota=$3,retained_quota=$4 WHERE project_id=$1`, p.Project, in.Active, in.DailyQuota, in.RetainedQuota)
			out = in
		}
	case "rotateGrantIssuer":
		var in struct {
			PublicKey string `json:"public_key"`
		}
		e = allowedJSON(raw, &in)
		if e == nil {
			if _, err := productenrollment.PublicKey(in.PublicKey); err != nil {
				e = bad(400, "INVALID_PUBLIC_KEY")
			} else {
				_, e = tx.Exec(ctx, `UPDATE product_grant_issuers SET public_key=$2,status='active' WHERE project_id=$1`, p.Project, in.PublicKey)
				out = map[string]string{"status": "complete"}
			}
		}
	case "createApplication":
		out, e = s.CreateApplication(ctx, tx, p, raw)
		status = 201
	case "setApplication":
		var in struct {
			Status string `json:"status"`
		}
		e = allowedJSON(raw, &in)
		app := r.PathValue("application")
		if e == nil && (!appAllowed(p, app) || (in.Status != "active" && in.Status != "revoked")) {
			e = bad(400, "INVALID_ARGUMENT")
		}
		if e == nil {
			var tag pgconn.CommandTag
			tag, e = tx.Exec(ctx, `UPDATE product_applications SET status=$3 WHERE project_id=$1 AND id=$2`, p.Project, app, in.Status)
			if tag.RowsAffected() == 0 && e == nil {
				e = bad(404, "NOT_FOUND")
			}
			if e == nil && in.Status == "revoked" {
				_, e = tx.Exec(ctx, `UPDATE installations SET status='revoked' WHERE project_id=$1 AND application_id=$2`, p.Project, app)
				if e == nil {
					_, e = tx.Exec(ctx, `UPDATE deliveries SET status='failed',last_error='application revoked',updated_at=now() WHERE installation_id IN(SELECT id FROM installations WHERE project_id=$1 AND application_id=$2) AND status IN('queued','sent')`, p.Project, app)
				}
				if e == nil {
					_, e = tx.Exec(ctx, `UPDATE nb_messages SET state='failed' WHERE project_id=$1 AND application_id=$2 AND state='scheduled'`, p.Project, app)
				}
			}
			if e == nil && in.Status == "revoked" {
				if _, e = tx.Exec(ctx, `UPDATE nb_credentials SET revoked=true WHERE project_id=$1 AND application_id=$2`, p.Project, app); e == nil {
					_, e = tx.Exec(ctx, `UPDATE nb_webhooks SET active=false WHERE project_id=$1 AND application_id=$2`, p.Project, app)
				}
				if e == nil {
					_, e = tx.Exec(ctx, `UPDATE nb_webhook_tasks SET state='cancelled',last_error='application revoked' WHERE webhook_id IN(SELECT id FROM nb_webhooks WHERE project_id=$1 AND application_id=$2) AND state='pending'`, p.Project, app)
				}
			}
			out = map[string]string{"application_id": app, "status": in.Status}
		}
	case "setConfiguration":
		var in struct {
			GrantEndpoint string `json:"grant_endpoint"`
		}
		e = allowedJSON(raw, &in)
		if e == nil && (p.Application != "" || !validHTTPS(in.GrantEndpoint)) {
			e = bad(403, "CONFIGURATION_CHANGE_DENIED")
		}
		if e == nil {
			var tag pgconn.CommandTag
			tag, e = tx.Exec(ctx, `UPDATE product_applications SET grant_endpoint=$3 WHERE project_id=$1 AND id=$2`, p.Project, r.PathValue("application"), in.GrantEndpoint)
			if e == nil && tag.RowsAffected() == 0 {
				e = bad(404, "NOT_FOUND")
			}
			out = map[string]string{"status": "complete"}
		}
	case "createCredential":
		var in CredentialRequest
		e = allowedJSON(raw, &in)
		if e == nil {
			out, e = s.CreateCredential(ctx, tx, p, in)
		}
		status = 201
	case "rotateCredential", "revokeCredential":
		target := r.PathValue("credential")
		if target == p.Credential {
			return nil, 0, bad(409, "SEPARATE_MANAGER_REQUIRED")
		}
		var app *string
		var caps []string
		e = tx.QueryRow(ctx, `SELECT application_id,capabilities FROM nb_credentials WHERE id=$1 AND project_id=$2 AND NOT revoked AND ($3='' OR application_id=$3) FOR UPDATE`, target, p.Project, p.Application).Scan(&app, &caps)
		if errors.Is(e, pgx.ErrNoRows) {
			e = bad(404, "NOT_FOUND")
		}
		if e == nil && id == "rotateCredential" {
			var in struct {
				TokenHash string `json:"token_sha256"`
			}
			e = allowedJSON(raw, &in)
			if e == nil {
				application := ""
				if app != nil {
					application = *app
				}
				out, e = s.CreateCredential(ctx, tx, p, CredentialRequest{ApplicationID: application, TokenHash: in.TokenHash, Capabilities: caps})
			}
		}
		if e == nil {
			_, e = tx.Exec(ctx, `UPDATE nb_credentials SET revoked=true WHERE id=$1`, target)
			if out == nil {
				out = map[string]string{"status": "revoked"}
			}
		}
	case "revokeInstallation":
		e = s.RevokeInstallation(ctx, tx, p, r.PathValue("installation"))
		out = map[string]string{"status": "revoked"}
	case "sendMessage":
		var in SendRequest
		e = allowedJSON(raw, &in)
		if e == nil {
			return s.Send(ctx, tx, p, operation, []SendRequest{in}, false)
		}
	case "sendBatch":
		var in BatchRequest
		e = allowedJSON(raw, &in)
		if e == nil {
			return s.Send(ctx, tx, p, operation, in.Messages, true)
		}
	case "cancelMessage":
		var app string
		e = tx.QueryRow(ctx, `SELECT application_id FROM nb_messages WHERE id=$1 AND project_id=$2 AND ($3='' OR application_id=$3) AND state='scheduled' FOR UPDATE`, r.PathValue("message"), p.Project, p.Application).Scan(&app)
		if errors.Is(e, pgx.ErrNoRows) {
			e = bad(409, "NOT_CANCELLABLE")
		}
		if e == nil {
			_, e = tx.Exec(ctx, `UPDATE nb_messages SET state='cancelled' WHERE id=$1`, r.PathValue("message"))
			if e == nil {
				e = s.event(ctx, tx, p.Project, app, r.PathValue("message"), "cancelled", "delivery.cancelled", 0)
			}
		}
		out = map[string]string{"status": "cancelled"}
	case "createTopic", "createGroup", "deleteTopic", "deleteGroup", "addTopicMembers", "removeTopicMembers", "addGroupMembers", "removeGroupMembers":
		kind, target := "topic", r.PathValue("topic")
		if strings.Contains(id, "Group") {
			kind, target = "group", r.PathValue("group")
		}
		action := "add"
		if strings.HasPrefix(id, "delete") {
			action = "delete"
		}
		if strings.HasPrefix(id, "remove") {
			action = "remove"
		}
		out, e = s.TopicMutation(ctx, tx, p, kind, target, action, raw)
		if strings.HasPrefix(id, "create") {
			status = 201
		}
	case "createWebhook", "updateWebhook", "deleteWebhook":
		out, e = s.WebhookMutation(ctx, tx, p, r.PathValue("webhook"), id == "deleteWebhook", raw)
		if id == "createWebhook" {
			status = 201
		}
	default:
		e = bad(405, "METHOD_NOT_ALLOWED")
	}
	return out, status, e
}
func pagination(r *http.Request) (int, string, error) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n < 1 || n > 100 {
			return 0, "", bad(400, "PAGINATION_LIMIT")
		}
		limit = n
	}
	cursor := ""
	if encoded := r.URL.Query().Get("cursor"); encoded != "" {
		if len(encoded) > 256 {
			return 0, "", bad(400, "INVALID_CURSOR")
		}
		raw, e := base64.RawURLEncoding.DecodeString(encoded)
		if e != nil || !ident.Match(raw) {
			return 0, "", bad(400, "INVALID_CURSOR")
		}
		cursor = string(raw)
	}
	return limit, cursor, nil
}
func pageNext(last string, more bool) string {
	if more {
		return base64.RawURLEncoding.EncodeToString([]byte(last))
	}
	return ""
}

func pathMatches(pattern, path string) bool {
	a, b := strings.Split(pattern, "/"), strings.Split(path, "/")
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.HasPrefix(a[i], "{") {
			if b[i] == "" {
				return false
			}
		} else if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Shared runtime/spec query contract. Unsupported filters are rejected, never silently ignored.
func queryParameters(operation string) []string {
	if !strings.HasPrefix(operation, "list") {
		return nil
	}
	names := []string{"limit", "cursor", "status"}
	if operation != "listProjects" && operation != "listAudit" {
		names = append(names, "application_id")
	}
	if operation == "listEvents" {
		names = append(names, "message_id")
	}
	return names
}
