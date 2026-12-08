// SPDX-License-Identifier: Apache-2.0

package backend

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"

	"encoding/json"
	"net/http"
	"net/http/httptest"
	"pushservice/internal/productenrollment"
	"testing"
	"time"
)

func TestIssuerInteroperability(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	raw := []byte("bound-core-descriptor")
	request := GrantRequest{"req_backend", productenrollment.Hash(raw)}
	g, e := (GrantIssuer{"p", "a", "native-default", key}).Issue(request, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	encoded, _ := json.Marshal(g)
	var got productenrollment.SignedGrant
	if e = json.Unmarshal(encoded, &got); e != nil {
		t.Fatal(e)
	}
	d := productenrollment.Descriptor{ProjectID: "p", ApplicationID: "a", Provider: "native-default", RequestID: request.RequestID}
	if _, e = productenrollment.VerifyGrant(got, &key.PublicKey, d, request.Digest, time.Now(), true); e != nil {
		t.Fatal("backend/server grant interoperability", e)
	}

}
func TestClientNeverFollowsCredentialRedirect(t *testing.T) {
	hits := 0
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; w.Write([]byte(`{}`)) }))
	defer target.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
	defer server.Close()
	c := Client{Endpoint: server.URL, Credential: "test-credential", HTTP: server.Client()}
	if e := c.Post(context.Background(), "/grant", map[string]string{}, nil); e == nil {
		t.Fatal("redirect accepted")
	}
	if hits != 0 {
		t.Fatal("credential redirect followed")
	}
}
