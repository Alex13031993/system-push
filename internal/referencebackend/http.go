package referencebackend

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"pushservice/sdk/backend"
	"strings"
	"sync"
	"time"
)

type Handler struct {
	API                                    *backend.API
	ProjectID, ApplicationID, SessionToken string
	Issuer                                 backend.GrantIssuer
	WebhookSecret                          []byte
	Inbox                                  *EventInbox
	once                                   sync.Once
	slots                                  chan struct{}
	mu                                     sync.Mutex
	window                                 time.Time
	count                                  int
}

func (h *Handler) authorized(r *http.Request) bool {
	v := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") && len(h.SessionToken) >= 32 && len(v) == len(h.SessionToken) && subtle.ConstantTimeCompare([]byte(v), []byte(h.SessionToken)) == 1
}
func send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}
func fail(w http.ResponseWriter, e error) {
	var api *backend.APIError
	if errors.As(e, &api) {
		send(w, api.HTTPStatus, map[string]any{"error": api})
		return
	}
	send(w, 503, map[string]any{"error": map[string]any{"code": "UNAVAILABLE", "retryable": true}})
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.once.Do(func() { h.slots = make(chan struct{}, 16) })
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		send(w, 429, map[string]string{"error": "CONCURRENCY_LIMIT"})
		return
	}
	h.mu.Lock()
	now := time.Now()
	if now.Sub(h.window) >= time.Minute {
		h.window = now
		h.count = 0
	}
	h.count++
	limited := h.count > 120
	h.mu.Unlock()
	if limited {
		send(w, 429, map[string]string{"error": "RATE_LIMIT"})
		return
	}
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(time.Now().Add(5 * time.Second))
	_ = control.SetWriteDeadline(time.Now().Add(15 * time.Second))
	defer control.SetReadDeadline(time.Time{})
	defer control.SetWriteDeadline(time.Time{})
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	if r.URL.Path == "/healthz" && r.Method == "GET" {
		send(w, 200, map[string]string{"status": "ok"})
		return
	}
	if r.URL.Path == "/webhooks/delivery" && r.Method == "POST" {
		if h.Inbox == nil || len(h.WebhookSecret) != 32 {
			send(w, 503, map[string]string{"error": "WEBHOOK_NOT_CONFIGURED"})
			return
		}
		raw, e := boundedRead(r.Body, 65536)
		if e != nil {
			send(w, 413, map[string]string{"error": "BODY_LIMIT"})
			return
		}
		event, e := backend.VerifyWebhook(h.WebhookSecret, r.Header, raw, time.Now())
		if e != nil || event.ProjectID != h.ProjectID || event.ApplicationID != h.ApplicationID {
			send(w, 401, map[string]string{"error": "EVENT_REJECTED"})
			return
		}
		_, e = h.Inbox.Record(event.ID, raw)
		if e != nil {
			fail(w, e)
			return
		}
		send(w, 204, nil)
		return
	}
	if !h.authorized(r) {
		send(w, 401, map[string]string{"error": "UNAUTHENTICATED"})
		return
	}
	if r.URL.Path == "/enrollment/grant" {
		backend.GrantHandler(h.Issuer, h.authorized).ServeHTTP(w, r)
		return
	}
	switch {
	case r.URL.Path == "/configuration" && r.Method == "GET":
		out, e := h.API.Configuration(ctx, h.ProjectID, h.ApplicationID)
		if e != nil {
			fail(w, e)
			return
		}
		send(w, 200, out)
	case r.URL.Path == "/send" && r.Method == "POST":
		raw, e := boundedRead(r.Body, 65536)
		if e != nil {
			send(w, 413, map[string]string{"error": "BODY_LIMIT"})
			return
		}
		var in backend.SendRequest
		if json.Unmarshal(raw, &in) != nil || in.ApplicationID != h.ApplicationID {
			send(w, 400, map[string]string{"error": "INVALID_ARGUMENT"})
			return
		}
		key := r.Header.Get("Idempotency-Key")
		if key == "" {
			send(w, 400, map[string]string{"error": "IDEMPOTENCY_KEY_REQUIRED"})
			return
		}
		out, e := h.API.SendMessage(ctx, h.ProjectID, in, key)
		if e != nil {
			fail(w, e)
			return
		}
		send(w, 202, out)
	case r.URL.Path == "/status" && r.Method == "GET":
		out, e := h.API.MessageStatus(ctx, h.ProjectID, r.URL.Query().Get("message_id"))
		if e != nil {
			fail(w, e)
			return
		}
		send(w, 200, out)
	default:
		send(w, 404, map[string]string{"error": "NOT_FOUND"})
	}
}
