// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/url"
	"pushservice/internal/productenrollment"
	"sort"
	"strings"
)

type projectCreate struct {
	ProjectID      string `json:"project_id"`
	GrantPublicKey string `json:"grant_public_key"`
}
type applicationCreate struct {
	ID            string `json:"application_id"`
	Package       string `json:"package_name"`
	Certificate   string `json:"signing_cert_sha256"`
	Provider      string `json:"provider_id"`
	GrantEndpoint string `json:"grant_endpoint"`
}

func validHTTPS(s string) bool {
	u, e := url.Parse(s)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && len(s) <= 2048
}
func checkApplication(ctx context.Context, tx pgx.Tx, p Principal, app string) error {
	if !appAllowed(p, app) {
		return bad(404, "NOT_FOUND")
	}
	var exists bool
	e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_applications WHERE project_id=$1 AND id=$2 AND status='active')`, p.Project, app).Scan(&exists)
	if e != nil {
		return e
	}
	if !exists {
		return bad(404, "NOT_FOUND")
	}
	return nil
}
func (s *Store) CreateProject(ctx context.Context, tx pgx.Tx, p Principal, raw []byte) (any, error) {
	var r projectCreate
	if e := allowedJSON(raw, &r); e != nil {
		return nil, e
	}
	if !p.Root || r.ProjectID != p.Project {
		return nil, bad(403, "PERMISSION_DENIED")
	}
	if _, e := productenrollment.PublicKey(r.GrantPublicKey); e != nil {
		return nil, bad(400, "INVALID_PUBLIC_KEY")
	}
	if _, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(735194012)`); e != nil {
		return nil, e
	}
	var n int
	if e := tx.QueryRow(ctx, `SELECT count(*) FROM nb_projects WHERE project_id<>$1`, p.Project).Scan(&n); e != nil {
		return nil, e
	}
	if n >= 100 {
		return nil, bad(429, "PROJECT_QUOTA")
	}
	if _, e := tx.Exec(ctx, `INSERT INTO projects(id) VALUES($1) ON CONFLICT DO NOTHING`, p.Project); e != nil {
		return nil, e
	}
	if _, e := tx.Exec(ctx, `INSERT INTO product_grant_issuers(project_id,public_key,status) VALUES($1,$2,'active') ON CONFLICT DO NOTHING`, p.Project, r.GrantPublicKey); e != nil {
		return nil, e
	}
	var actual, status string
	if e := tx.QueryRow(ctx, `SELECT public_key,status FROM product_grant_issuers WHERE project_id=$1`, p.Project).Scan(&actual, &status); e != nil {
		return nil, e
	}
	if actual != r.GrantPublicKey || status != "active" {
		return nil, bad(409, "CONFLICT")
	}
	_, e := tx.Exec(ctx, `INSERT INTO nb_projects(project_id) VALUES($1) ON CONFLICT DO NOTHING`, p.Project)
	return map[string]string{"project_id": p.Project}, e
}
func (s *Store) CreateApplication(ctx context.Context, tx pgx.Tx, p Principal, raw []byte) (any, error) {
	var r applicationCreate
	if e := allowedJSON(raw, &r); e != nil {
		return nil, e
	}
	if p.Application != "" || !ident.MatchString(r.ID) || len(r.Package) > 255 || !fingerprint.MatchString(r.Certificate) || r.Provider != "native-default" || !validHTTPS(r.GrantEndpoint) {
		return nil, bad(400, "INVALID_ARGUMENT")
	}
	// Reuse the canonical public configuration validator for package/identity syntax.
	var config productenrollment.Config
	config.Version = 1
	config.Project.ID = p.Project
	config.Application.ID = r.ID
	config.Application.Package = r.Package
	config.Application.Certificate = r.Certificate
	config.Service.Provider = r.Provider
	config.Service.APIVersion = 2
	config.Enrollment.Endpoint = r.GrantEndpoint
	config.Policy.Allowed = []string{"native"}
	config.Policy.Preferred = "native"
	if config.Validate() != nil {
		return nil, bad(400, "INVALID_ARGUMENT")
	}
	var n int
	if e := tx.QueryRow(ctx, `SELECT count(*) FROM product_applications WHERE project_id=$1`, p.Project).Scan(&n); e != nil {
		return nil, e
	}
	if n >= 100 {
		return nil, bad(429, "APPLICATION_QUOTA")
	}
	_, e := tx.Exec(ctx, `INSERT INTO product_applications(project_id,id,package_name,signing_cert_sha256,provider_id,status,grant_endpoint) VALUES($1,$2,$3,$4,$5,'active',$6) ON CONFLICT DO NOTHING`, p.Project, r.ID, r.Package, r.Certificate, r.Provider, r.GrantEndpoint)
	if e != nil {
		return nil, e
	}
	var pkg, cert, provider, endpoint, status string
	if e = tx.QueryRow(ctx, `SELECT package_name,signing_cert_sha256,provider_id,grant_endpoint,status FROM product_applications WHERE project_id=$1 AND id=$2`, p.Project, r.ID).Scan(&pkg, &cert, &provider, &endpoint, &status); e != nil {
		return nil, e
	}
	if pkg != r.Package || cert != r.Certificate || provider != r.Provider || endpoint != r.GrantEndpoint || status != "active" {
		return nil, bad(409, "CONFLICT")
	}
	return map[string]string{"application_id": r.ID, "status": "active"}, nil
}
func (s *Store) CreateCredential(ctx context.Context, tx pgx.Tx, p Principal, r CredentialRequest) (Credential, error) {
	var out Credential
	if !fingerprint.MatchString(r.TokenHash) || !validateCaps(r.Capabilities) || (r.ApplicationID != "" && !appAllowed(p, r.ApplicationID)) || (p.Application != "" && r.ApplicationID != p.Application) {
		return out, bad(400, "INVALID_ARGUMENT")
	}
	for _, cap := range r.Capabilities {
		if !p.Allows(cap) {
			return out, bad(403, "DELEGATION_DENIED")
		}
		if r.ApplicationID != "" && strings.HasPrefix(cap, "project.") {
			return out, bad(403, "DELEGATION_DENIED")
		}
	}
	if r.ApplicationID != "" {
		if e := checkApplication(ctx, tx, p, r.ApplicationID); e != nil {
			return out, e
		}
	}
	var n int
	if e := tx.QueryRow(ctx, `SELECT count(*) FROM nb_credentials WHERE project_id=$1`, p.Project).Scan(&n); e != nil {
		return out, e
	}
	if n >= 100 {
		return out, bad(429, "CREDENTIAL_QUOTA")
	}
	var reused bool
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_service_credentials WHERE token_sha256=$1)`, r.TokenHash).Scan(&reused); e != nil {
		return out, e
	}
	if reused {
		return out, bad(409, "LEGACY_CREDENTIAL_REUSE_DENIED")
	}
	sort.Strings(r.Capabilities)
	out = Credential{ID: productenrollment.NewID("cred"), ApplicationID: r.ApplicationID, Capabilities: r.Capabilities}
	_, e := tx.Exec(ctx, `INSERT INTO nb_credentials(id,project_id,application_id,token_sha256,capabilities) VALUES($1,$2,NULLIF($3,''),$4,$5)`, out.ID, p.Project, r.ApplicationID, r.TokenHash, r.Capabilities)
	if e != nil {
		return out, bad(409, "CREDENTIAL_CONFLICT")
	}
	return out, nil
}
func (s *Store) RevokeInstallation(ctx context.Context, tx pgx.Tx, p Principal, id string) error {
	tag, e := tx.Exec(ctx, `UPDATE installations SET status='revoked' WHERE id=$1 AND project_id=$2 AND ($3='' OR application_id=$3)`, id, p.Project, p.Application)
	if e != nil {
		return e
	}
	if tag.RowsAffected() == 0 {
		return bad(404, "NOT_FOUND")
	}
	if _, e = tx.Exec(ctx, `UPDATE deliveries SET status='failed',last_error='installation revoked',updated_at=now() WHERE installation_id=$1 AND status IN('queued','sent')`, id); e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `UPDATE nb_messages SET state='failed' WHERE installation_id=$1 AND project_id=$2 AND state='scheduled'`, id, p.Project)
	return e
}
func (s *Store) TopicMutation(ctx context.Context, tx pgx.Tx, p Principal, kind, id, action string, raw []byte) (any, error) {
	if id == "" {
		var r struct {
			ApplicationID string `json:"application_id"`
			Name          string `json:"name"`
		}
		if e := allowedJSON(raw, &r); e != nil {
			return nil, e
		}
		if len(r.Name) < 1 || len(r.Name) > 128 {
			return nil, bad(400, "INVALID_ARGUMENT")
		}
		if e := checkApplication(ctx, tx, p, r.ApplicationID); e != nil {
			return nil, e
		}
		var n int
		if e := tx.QueryRow(ctx, `SELECT count(*) FROM nb_topics WHERE project_id=$1`, p.Project).Scan(&n); e != nil {
			return nil, e
		}
		if n >= 100 {
			return nil, bad(429, "TOPIC_QUOTA")
		}
		out := Topic{ID: productenrollment.NewID(kind), ApplicationID: r.ApplicationID, Name: r.Name, Kind: kind, Active: true}
		_, e := tx.Exec(ctx, `INSERT INTO nb_topics(id,project_id,application_id,name,kind) VALUES($1,$2,$3,$4,$5)`, out.ID, p.Project, r.ApplicationID, r.Name, kind)
		if e != nil {
			return nil, bad(409, "TOPIC_CONFLICT")
		}
		return out, nil
	}
	var app string
	e := tx.QueryRow(ctx, `SELECT application_id FROM nb_topics WHERE id=$1 AND project_id=$2 AND kind=$3 AND active AND ($4='' OR application_id=$4) FOR UPDATE`, id, p.Project, kind, p.Application).Scan(&app)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, bad(404, "NOT_FOUND")
	}
	if e != nil {
		return nil, e
	}
	if action == "delete" {
		_, e = tx.Exec(ctx, `UPDATE nb_topics SET active=false WHERE id=$1`, id)
		return map[string]string{"status": "revoked"}, e
	}
	var r struct {
		Installations []string `json:"installation_ids"`
	}
	if e = allowedJSON(raw, &r); e != nil {
		return nil, e
	}
	if len(r.Installations) < 1 || len(r.Installations) > 100 {
		return nil, bad(413, "MEMBER_LIMIT")
	}
	seen := map[string]bool{}
	for _, v := range r.Installations {
		if !ident.MatchString(v) || seen[v] {
			return nil, bad(400, "INVALID_ARGUMENT")
		}
		seen[v] = true
	}
	if action == "remove" {
		_, e = tx.Exec(ctx, `DELETE FROM nb_members WHERE topic_id=$1 AND installation_id=ANY($2)`, id, r.Installations)
		return map[string]any{"id": id, "status": "complete"}, e
	}
	var n int
	if e = tx.QueryRow(ctx, `SELECT count(*) FROM installations WHERE id=ANY($1) AND project_id=$2 AND application_id=$3 AND status='active'`, r.Installations, p.Project, app).Scan(&n); e != nil {
		return nil, e
	}
	if n != len(r.Installations) {
		return nil, bad(404, "NOT_FOUND")
	}
	if action == "remove" {
		_, e = tx.Exec(ctx, `DELETE FROM nb_members WHERE topic_id=$1 AND installation_id=ANY($2)`, id, r.Installations)
	} else {
		_, e = tx.Exec(ctx, `INSERT INTO nb_members(topic_id,installation_id) SELECT $1,unnest($2::text[]) ON CONFLICT DO NOTHING`, id, r.Installations)
		if e == nil {
			e = tx.QueryRow(ctx, `SELECT count(*) FROM nb_members WHERE topic_id=$1`, id).Scan(&n)
			if n > 100 {
				return nil, bad(413, "MEMBER_LIMIT")
			}
		}
	}
	return map[string]any{"id": id, "status": "complete"}, e
}
func (s *Store) WebhookMutation(ctx context.Context, tx pgx.Tx, p Principal, id string, remove bool, raw []byte) (any, error) {
	if remove {
		tag, e := tx.Exec(ctx, `UPDATE nb_webhooks SET active=false WHERE id=$1 AND project_id=$2 AND ($3='' OR application_id=$3)`, id, p.Project, p.Application)
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() == 0 {
			return nil, bad(404, "NOT_FOUND")
		}
		_, e = tx.Exec(ctx, `UPDATE nb_webhook_tasks SET state='cancelled',last_error='subscription revoked' WHERE webhook_id=$1 AND state='pending'`, id)
		return map[string]string{"status": "revoked"}, e
	}
	var r WebhookRequest
	if e := allowedJSON(raw, &r); e != nil {
		return nil, e
	}
	if e := checkApplication(ctx, tx, p, r.ApplicationID); e != nil {
		return nil, e
	}
	key, e := base64.RawURLEncoding.DecodeString(r.Secret)
	if e != nil || len(key) != 32 {
		return nil, bad(400, "INVALID_WEBHOOK_SECRET")
	}
	if s.Policy == nil {
		return nil, bad(503, "WEBHOOK_POLICY_UNAVAILABLE")
	}
	if _, e = s.Policy.Resolve(ctx, r.URL); e != nil {
		return nil, bad(400, "WEBHOOK_DESTINATION_DENIED")
	}
	version := 1
	if id == "" {
		var n int
		if e = tx.QueryRow(ctx, `SELECT count(*) FROM nb_webhooks WHERE project_id=$1`, p.Project).Scan(&n); e != nil {
			return nil, e
		}
		if n >= 5 {
			return nil, bad(429, "WEBHOOK_QUOTA")
		}
		id = productenrollment.NewID("wh")
	} else {
		var app string
		if e = tx.QueryRow(ctx, `SELECT application_id,version FROM nb_webhooks WHERE id=$1 AND project_id=$2 AND active AND ($3='' OR application_id=$3) FOR UPDATE`, id, p.Project, p.Application).Scan(&app, &version); e != nil {
			return nil, bad(404, "NOT_FOUND")
		}
		if app != r.ApplicationID {
			return nil, bad(409, "APPLICATION_IMMUTABLE")
		}
		version++
	}
	cipher, e := seal(s.MasterKey, p.Project+":"+id, key)
	if e != nil {
		return nil, e
	}
	_, e = tx.Exec(ctx, `INSERT INTO nb_webhooks(id,project_id,application_id,url,secret_cipher,version) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(id) DO UPDATE SET url=EXCLUDED.url,secret_cipher=EXCLUDED.secret_cipher,version=EXCLUDED.version`, id, p.Project, r.ApplicationID, r.URL, cipher, version)
	return Webhook{ID: id, ApplicationID: r.ApplicationID, URL: r.URL, Version: version, Active: true}, e
}
func (s *Store) Configuration(ctx context.Context, p Principal, app string) (any, error) {
	if !appAllowed(p, app) {
		return nil, bad(404, "NOT_FOUND")
	}
	var c productenrollment.Config
	c.Version = 1
	c.Project.ID = p.Project
	c.Application.ID = app
	c.Service.APIVersion = 2
	c.Policy.Allowed = []string{"native"}
	c.Policy.Preferred = "native"
	e := s.Pool.QueryRow(ctx, `SELECT package_name,signing_cert_sha256,provider_id,grant_endpoint FROM product_applications WHERE project_id=$1 AND id=$2 AND status='active'`, p.Project, app).Scan(&c.Application.Package, &c.Application.Certificate, &c.Service.Provider, &c.Enrollment.Endpoint)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, bad(404, "NOT_FOUND")
	}
	if e != nil {
		return nil, e
	}
	if c.Validate() != nil {
		return nil, bad(409, "CONFIG_INCOMPLETE")
	}
	return c, nil
}
func compact(raw []byte) []byte {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	b, _ := json.Marshal(v)
	return b
}
