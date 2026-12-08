// SPDX-License-Identifier: AGPL-3.0-only

package productenrollment

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"pushservice/internal/core"
)

type Handler struct {
	Store      *Store
	Messages   *core.Service
	AdminToken string
	mu         sync.Mutex
	rates      map[string]bucket
}
type bucket struct {
	At    time.Time
	Count int
}

func (h *Handler) admin(r *http.Request) bool {
	v := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return len(h.AdminToken) >= 32 && len(v) == len(h.AdminToken) && subtle.ConstantTimeCompare([]byte(v), []byte(h.AdminToken)) == 1
}
func (h *Handler) ProtectLegacy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.admin(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer controller.SetReadDeadline(time.Time{})
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	b, e := io.ReadAll(r.Body)
	if e != nil || StrictJSON(b, v) != nil {
		write(w, 400, map[string]string{"error": "INVALID_ARGUMENT"})
		return false
	}
	return true
}
func (h *Handler) limited(r *http.Request) bool {
	ip, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		ip = r.RemoteAddr
	}
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rates == nil {
		h.rates = map[string]bucket{}
	}
	for k, b := range h.rates {
		if now.Sub(b.At) > time.Minute {
			delete(h.rates, k)
		}
	}
	b, ok := h.rates[ip]
	if !ok {
		if len(h.rates) >= 1024 {
			return true
		}
		b = bucket{At: now}
	}
	b.Count++
	h.rates[ip] = b
	return b.Count > 30
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		write(w, 405, map[string]string{"error": "METHOD_NOT_ALLOWED"})
		return
	}
	if h.limited(r) {
		write(w, 429, map[string]string{"error": "RESOURCE_EXHAUSTED"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	switch r.URL.Path {
	case "/v3/enrollment/challenge", "/v3/enrollment/complete":
		var req EnrollmentRequest
		if !decode(w, r, &req) {
			return
		}
		if r.URL.Path == "/v3/enrollment/challenge" {
			out, e := h.Store.Challenge(ctx, req)
			h.result(w, out, e)
		} else {
			out, e := h.Store.Complete(ctx, req)
			h.result(w, out, e)
		}
	case "/v3/admin/projects":
		if !h.admin(r) {
			write(w, 401, map[string]string{"error": "UNAUTHORIZED"})
			return
		}
		var req struct {
			ProjectID string `json:"project_id"`
			PublicKey string `json:"grant_public_key"`
		}
		if !decode(w, r, &req) {
			return
		}
		e := h.Store.CreateProject(ctx, req.ProjectID, req.PublicKey)
		h.result(w, map[string]string{"project_id": req.ProjectID}, e)
	case "/v3/admin/applications":
		if !h.admin(r) {
			write(w, 401, map[string]string{"error": "UNAUTHORIZED"})
			return
		}
		var req struct {
			ProjectID     string `json:"project_id"`
			ApplicationID string `json:"application_id"`
			Package       string `json:"package_name"`
			Certificate   string `json:"signing_cert_sha256"`
			Provider      string `json:"provider_id"`
		}
		if !decode(w, r, &req) {
			return
		}
		e := h.Store.CreateApplication(ctx, req.ProjectID, req.ApplicationID, req.Package, req.Certificate, req.Provider)
		h.result(w, map[string]string{"application_id": req.ApplicationID}, e)
	case "/v3/admin/authority":
		if !h.admin(r) {
			write(w, 401, map[string]string{"error": "UNAUTHORIZED"})
			return
		}
		var req struct {
			Project   string `json:"project_id"`
			Kind      string `json:"kind"`
			ID        string `json:"id"`
			PublicKey string `json:"public_key"`
		}
		if !decode(w, r, &req) {
			return
		}
		e := h.Store.ChangeAuthority(ctx, req.Project, req.Kind, req.ID, req.PublicKey)
		h.result(w, map[string]string{"status": "complete"}, e)
	case "/v3/admin/credentials":
		if !h.admin(r) {
			write(w, 401, map[string]string{"error": "UNAUTHORIZED"})
			return
		}
		var req struct {
			ProjectID  string `json:"project_id"`
			TokenHash  string `json:"token_sha256"`
			Capability string `json:"capability"`
			Revoke     bool   `json:"revoke"`
		}
		if !decode(w, r, &req) {
			return
		}
		if !fingerprint.MatchString(req.TokenHash) || !identifier.MatchString(req.ProjectID) || (req.Capability != "message.send" && req.Capability != "message.read") {
			h.result(w, nil, ErrDenied)
			return
		}
		tx, e := h.Store.begin(ctx)
		if e != nil {
			h.result(w, nil, e)
			return
		}
		defer tx.Rollback(ctx)
		if req.Revoke {
			_, e = tx.Exec(ctx, `UPDATE product_service_credentials SET revoked=true WHERE token_sha256=$1 AND project_id=$2`, req.TokenHash, req.ProjectID)
		} else {
			_, e = tx.Exec(ctx, `INSERT INTO product_service_credentials(token_sha256,project_id,capability) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, req.TokenHash, req.ProjectID, req.Capability)
		}
		if e == nil && !req.Revoke {
			var project, capability string
			var revoked bool
			e = tx.QueryRow(ctx, `SELECT project_id,capability,revoked FROM product_service_credentials WHERE token_sha256=$1`, req.TokenHash).Scan(&project, &capability, &revoked)
			if e == nil && (project != req.ProjectID || capability != req.Capability || revoked) {
				e = ErrConflict
			}
		}
		if e == nil {
			e = audit(ctx, tx, req.ProjectID, "credential.change", req.Capability)
		}
		if e == nil {
			e = tx.Commit(ctx)
		}
		h.result(w, map[string]string{"status": "complete"}, e)
	case "/v3/messages/status":
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(token) < 32 {
			write(w, 401, map[string]string{"error": "UNAUTHORIZED"})
			return
		}
		var project string
		e := h.Store.Pool.QueryRow(ctx, `SELECT project_id FROM product_service_credentials WHERE token_sha256=$1 AND NOT revoked AND capability='message.read'`, Hash([]byte(token))).Scan(&project)
		if e != nil {
			write(w, 401, map[string]string{"error": "UNAUTHORIZED"})
			return
		}
		var req struct {
			Message string `json:"message_id"`
		}
		if !decode(w, r, &req) {
			return
		}
		var out struct {
			Message      string `json:"message_id"`
			Installation string `json:"installation_id"`
			Status       string `json:"status"`
			Attempts     int    `json:"attempt_count"`
			Sequence     *int64 `json:"sequence"`
		}
		e = h.Store.Pool.QueryRow(ctx, `SELECT m.id,d.installation_id,d.status,d.attempt_count,d.sequence FROM messages m JOIN deliveries d ON d.message_id=m.id WHERE m.id=$1 AND m.project_id=$2`, req.Message, project).Scan(&out.Message, &out.Installation, &out.Status, &out.Attempts, &out.Sequence)
		if e != nil {
			write(w, 404, map[string]string{"error": "NOT_FOUND"})
			return
		}
		write(w, 200, out)
	case "/v3/messages":
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(token) < 32 {
			write(w, 401, map[string]string{"error": "UNAUTHORIZED"})
			return
		}
		var project string
		e := h.Store.Pool.QueryRow(ctx, `SELECT project_id FROM product_service_credentials WHERE token_sha256=$1 AND NOT revoked AND capability='message.send'`, Hash([]byte(token))).Scan(&project)
		if e != nil {
			write(w, 401, map[string]string{"error": "UNAUTHORIZED"})
			return
		}
		var req core.SendMessage
		if !decode(w, r, &req) {
			return
		}
		if req.ProjectID != project {
			h.result(w, nil, ErrDenied)
			return
		}
		out, _, e := h.Messages.Send(ctx, req, r.Header.Get("Idempotency-Key"))
		if e != nil {
			h.result(w, nil, e)
		} else {
			write(w, http.StatusAccepted, out)
		}
	default:
		write(w, 404, map[string]string{"error": "NOT_FOUND"})
	}
}
func (h *Handler) result(w http.ResponseWriter, v any, e error) {
	if e == nil {
		write(w, 200, v)
		return
	}
	code := "UNAVAILABLE"
	status := 503
	switch {
	case errors.Is(e, ErrResourceExhausted):
		code = "RESOURCE_EXHAUSTED"
		status = 429
	case errors.Is(e, ErrRecoveryRequired):
		code = "RECOVERY_REQUIRED"
		status = 409
	case errors.Is(e, ErrGrantExpired):
		code = "GRANT_REQUIRED"
		status = 409
	case errors.Is(e, ErrConflict):
		code = "CONFLICT"
		status = 409
	case errors.Is(e, ErrDenied):
		code = "PERMISSION_DENIED"
		status = 403
	case errors.Is(e, core.ErrInvalidArgument):
		code = "INVALID_ARGUMENT"
		status = 400
	case errors.Is(e, core.ErrNotFound):
		code = "NOT_FOUND"
		status = 404
	}
	write(w, status, map[string]string{"error": code})
}
