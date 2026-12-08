// SPDX-License-Identifier: Apache-2.0

package backend

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// GrantHandler integrates with the application's existing authenticated session.
// Authorize must validate this user's enrollment entitlement, not merely presence of a bearer token.
func GrantHandler(issuer GrantIssuer, authorize func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != "POST" {
			http.Error(w, "method not allowed", 405)
			return
		}
		if authorize == nil || !authorize(r) {
			http.Error(w, "unauthorized", 401)
			return
		}
		control := http.NewResponseController(w)
		_ = control.SetReadDeadline(time.Now().Add(5 * time.Second))
		defer control.SetReadDeadline(time.Time{})
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if e != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		request, e := decodeGrantRequest(raw)
		if e != nil {
			http.Error(w, "invalid request", 400)
			return
		}

		grant, e := issuer.Issue(request, time.Now())
		if e != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(grant)
	})
}

func decodeGrantRequest(raw []byte) (GrantRequest, error) {
	var r GrantRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	start, e := d.Token()
	if e != nil || start != json.Delim('{') {
		return r, errors.New("invalid request")
	}
	seen := map[string]bool{}
	for d.More() {
		token, e := d.Token()
		if e != nil {
			return r, e
		}
		key, ok := token.(string)
		if !ok || seen[key] || (key != "request_id" && key != "request_digest") {
			return r, errors.New("invalid member")
		}
		seen[key] = true
		var value string
		if e = d.Decode(&value); e != nil {
			return r, e
		}
		if key == "request_id" {
			r.RequestID = value
		} else {
			r.Digest = value
		}
	}
	if _, e = d.Token(); e != nil {
		return r, e
	}
	if d.Decode(new(any)) != io.EOF || len(seen) != 2 {
		return r, errors.New("invalid request")
	}
	return r, nil
}
