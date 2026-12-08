// SPDX-License-Identifier: Apache-2.0

package backend

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGrantEndpointRequiresAppAuthorizationAndStrictRequest(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	issuer := GrantIssuer{"p", "a", "native-default", key}
	cases := []struct {
		body   string
		auth   bool
		status int
	}{{`{"request_id":"req_client","request_digest":"` + strings.Repeat("a", 64) + `"}`, false, 401}, {`{"request_id":"req_client","request_digest":"` + strings.Repeat("a", 64) + `"}`, true, 200}, {`{"request_id":"req_client","request_id":"req_other","request_digest":"` + strings.Repeat("a", 64) + `"}`, true, 400}, {`{"request_id":"req_client","token":"secret"}`, true, 400}}
	for _, c := range cases {
		h := GrantHandler(issuer, func(*http.Request) bool { return c.auth })
		r := httptest.NewRequest("POST", "/grant", strings.NewReader(c.body))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.status {
			t.Fatalf("expected %d got %d", c.status, w.Code)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("grant cacheable")
		}
	}
}
