// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"pushservice/internal/productenrollment"
	"reflect"
	"regexp"
	"strings"
	"time"
)

var ident = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var fingerprint = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Store struct {
	Pool      *pgxpool.Pool
	MasterKey []byte
	Policy    *OutboundPolicy
}

func hash(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func appAllowed(p Principal, app string) bool {
	return ident.MatchString(app) && (p.Application == "" || p.Application == app)
}
func (s *Store) Authenticate(ctx context.Context, token, project string) (Principal, error) {
	p := Principal{Project: project}
	if len(token) < 32 || len(token) > 8192 {
		return p, bad(401, "UNAUTHENTICATED")
	}
	var app *string
	e := s.Pool.QueryRow(ctx, `SELECT id,application_id,capabilities FROM nb_credentials WHERE token_sha256=$1 AND project_id=$2 AND NOT revoked AND (application_id IS NULL OR EXISTS(SELECT 1 FROM product_applications a WHERE a.project_id=nb_credentials.project_id AND a.id=nb_credentials.application_id AND a.status='active'))`, hash([]byte(token)), project).Scan(&p.Credential, &app, &p.Capabilities)
	if e != nil {
		return p, bad(401, "UNAUTHENTICATED")
	}
	if app != nil {
		p.Application = *app
	}
	return p, nil
}
func (s *Store) lock(ctx context.Context, tx pgx.Tx, p Principal, allowCreate, charge bool) error {
	if !ident.MatchString(p.Project) {
		return bad(400, "INVALID_ARGUMENT")
	}
	if _, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,451))`, p.Project); e != nil {
		return e
	}
	var exists bool
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE id=$1)`, p.Project).Scan(&exists); e != nil {
		return e
	}
	if !exists {
		if allowCreate && p.Root {
			return nil
		}
		return bad(404, "NOT_FOUND")
	}
	var adopted bool
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM nb_projects WHERE project_id=$1)`, p.Project).Scan(&adopted); e != nil {
		return e
	}
	if !adopted {
		// Legacy catalogue adoption obeys the same global bound as project creation.
		if _, e := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(735194012)`); e != nil {
			return e
		}
		var n int
		if e := tx.QueryRow(ctx, `SELECT count(*) FROM nb_projects`).Scan(&n); e != nil {
			return e
		}
		if n >= 100 {
			return bad(429, "PROJECT_QUOTA")
		}
		if _, e := tx.Exec(ctx, `INSERT INTO nb_projects(project_id) VALUES($1) ON CONFLICT DO NOTHING`, p.Project); e != nil {
			return e
		}
	}
	var active bool
	var window time.Time
	var count int
	if e := tx.QueryRow(ctx, `SELECT active,rate_window,rate_count FROM nb_projects WHERE project_id=$1 FOR UPDATE`, p.Project).Scan(&active, &window, &count); e != nil {
		return e
	}
	if !active && !p.Root {
		return bad(403, "PROJECT_DISABLED")
	}
	now := time.Now().UTC()
	if charge {
		if now.Sub(window) >= time.Minute {
			window = now
			count = 0
		}
		if count >= 600 {
			return bad(429, "RATE_LIMITED")
		}
		if _, e := tx.Exec(ctx, `UPDATE nb_projects SET rate_window=$2,rate_count=$3 WHERE project_id=$1`, p.Project, window, count+1); e != nil {
			return e
		}

	}
	if !p.Root {
		var revoked bool
		if e := tx.QueryRow(ctx, `SELECT revoked,rate_window,rate_count FROM nb_credentials WHERE id=$1 AND project_id=$2 FOR UPDATE`, p.Credential, p.Project).Scan(&revoked, &window, &count); e != nil || revoked {
			return bad(401, "UNAUTHENTICATED")
		}

		if charge {
			if now.Sub(window) >= time.Minute {
				window = now
				count = 0
			}
			if count >= 120 {
				return bad(429, "RATE_LIMITED")
			}
			_, e := tx.Exec(ctx, `UPDATE nb_credentials SET rate_window=$2,rate_count=$3 WHERE id=$1`, p.Credential, window, count+1)
			if e != nil {
				return e
			}
		}
	}
	return nil
}
func (s *Store) ReadAdmission(ctx context.Context, p Principal) error {
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if e = s.lock(ctx, tx, p, false, true); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

type mutation func(pgx.Tx, string) (any, int, error)

func (s *Store) Mutate(ctx context.Context, p Principal, key, route, capability string, raw []byte, create bool, fn mutation) ([]byte, int, error) {
	if !ident.MatchString(key) {
		return nil, 0, bad(400, "IDEMPOTENCY_KEY_REQUIRED")
	}
	tx, e := s.Pool.Begin(ctx)
	if e != nil {
		return nil, 0, e
	}
	defer tx.Rollback(ctx)
	if e = s.lock(ctx, tx, p, create, create); e != nil {
		return nil, 0, e
	}
	scope := p.Application + ":" + route
	digest := hash(raw)
	var oldHash string
	var response []byte
	var status int
	e = tx.QueryRow(ctx, `SELECT request_hash,response,http_status FROM nb_operations WHERE project_id=$1 AND scope=$2 AND idempotency_key=$3`, p.Project, scope, key).Scan(&oldHash, &response, &status)
	if e == nil {
		if oldHash != digest {
			return nil, 0, bad(409, "IDEMPOTENCY_CONFLICT")
		}
		return compact(response), status, tx.Commit(ctx)
	}
	if !errors.Is(e, pgx.ErrNoRows) {
		return nil, 0, e
	}
	var n int
	if e = tx.QueryRow(ctx, `SELECT count(*) FROM nb_operations WHERE project_id=$1`, p.Project).Scan(&n); e != nil {
		return nil, 0, e
	}
	if n >= 200000 {
		return nil, 0, bad(429, "OPERATION_QUOTA")
	}
	id := productenrollment.NewID("op")
	out, status, e := fn(tx, id)
	if e != nil {
		return nil, 0, e
	}
	response, e = json.Marshal(out)
	if e != nil {
		return nil, 0, e
	}
	response = compact(response)
	if _, e = tx.Exec(ctx, `INSERT INTO nb_operations(id,project_id,scope,idempotency_key,request_hash,capability,response,http_status) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, p.Project, scope, key, digest, capability, response, status); e != nil {
		return nil, 0, e
	}
	actor := p.Credential
	if p.Root {
		actor = "administrator"
	}
	if _, e = tx.Exec(ctx, `INSERT INTO nb_audit(project_id,actor,action,resource_id) VALUES($1,$2,$3,$4)`, p.Project, actor, route, id); e != nil {
		return nil, 0, e
	}
	return compact(response), status, tx.Commit(ctx)
}
func (s *Store) ProjectAllowed(ctx context.Context, tx pgx.Tx, project string) error {
	var disabled bool
	e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM nb_projects WHERE project_id=$1 AND NOT active)`, project).Scan(&disabled)
	if e != nil {
		return e
	}
	if disabled {
		return productenrollment.ErrDenied
	}
	return nil
}
func validateCaps(caps []string) bool {
	if len(caps) == 0 || len(caps) > len(Capabilities) {
		return false
	}
	seen := map[string]bool{}
	for _, v := range caps {
		if seen[v] {
			return false
		}
		seen[v] = true
		found := false
		for _, x := range Capabilities {
			if x == v {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func allowedJSON(raw []byte, out any) error {
	if len(raw) == 0 {
		raw = []byte(`{}`)
	}
	if productenrollment.StrictJSON(raw, out) != nil || !requiredMembers(raw, reflect.TypeOf(out).Elem()) {
		return bad(400, "INVALID_ARGUMENT")
	}
	return nil
}
func resourceID(path string) string {
	v := strings.Trim(path, "/")
	if !ident.MatchString(v) {
		return ""
	}
	return v
}

func requiredMembers(raw []byte, t reflect.Type) bool {
	if t == reflect.TypeOf(json.RawMessage{}) {
		return true
	}
	if string(raw) == "null" {
		return t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeOf(time.Time{}) {
		return true
	}
	switch t.Kind() {
	case reflect.Struct:
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || fields == nil {
			return false
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name := strings.Split(tag, ",")[0]
			if name == "" {
				name = f.Name
			}
			value, exists := fields[name]
			if !exists {
				if !strings.Contains(tag, "omitempty") {
					return false
				}
				continue
			}
			if !requiredMembers(value, f.Type) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		var values []json.RawMessage
		if json.Unmarshal(raw, &values) != nil {
			return false
		}
		for _, v := range values {
			if !requiredMembers(v, t.Elem()) {
				return false
			}
		}
	case reflect.Map:
		var values map[string]json.RawMessage
		if json.Unmarshal(raw, &values) != nil {
			return false
		}
		for _, v := range values {
			if !requiredMembers(v, t.Elem()) {
				return false
			}
		}
	}
	return true
}
