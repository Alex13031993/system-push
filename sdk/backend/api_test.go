// SPDX-License-Identifier: Apache-2.0

package backend

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAPIStableRetryAndStructuredErrors(t *testing.T) {
	var calls atomic.Int32
	var body, key string
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if calls.Add(1) == 1 {
			body, key = string(raw), r.Header.Get("Idempotency-Key")
		} else if body != string(raw) || key != r.Header.Get("Idempotency-Key") {
			t.Error("unsafe retry changed body/key")
		}
		w.Header().Set("Content-Type", "application/json")
		if calls.Load() < 3 {
			w.WriteHeader(503)
			w.Write([]byte(`{"error":{"code":"UNAVAILABLE","retryable":true,"request_id":"req_test"}}`))
			return
		}
		w.WriteHeader(202)
		w.Write([]byte(`{"operation_id":"op_test","accepted_count":1,"failed_count":0,"results":[]}`))
	}))
	defer s.Close()
	api, e := NewAPI(APIConfig{Endpoint: s.URL, Credential: strings.Repeat("a", 40), HTTP: s.Client(), MaxRetries: 2})
	if e != nil {
		t.Fatal(e)
	}
	out, e := api.SendMessage(context.Background(), "p", SendRequest{ApplicationID: "a", TTLSeconds: 60, Priority: "normal", Target: Target{InstallationID: "ins"}}, "stable")
	if e != nil || out.Accepted != 1 || calls.Load() != 3 {
		t.Fatal(out, calls.Load(), e)
	}
	if _, e = api.SendMessage(context.Background(), "p", SendRequest{}, ""); e == nil {
		t.Fatal("mutation without durable retry key")
	}
}
func TestAPIContextAndRedirects(t *testing.T) {
	var targetCalls atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetCalls.Add(1) }))
	defer target.Close()
	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
	defer redirect.Close()
	api, e := NewAPI(APIConfig{Endpoint: redirect.URL, Credential: strings.Repeat("b", 40), HTTP: redirect.Client(), MaxRetries: 3})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = api.GetProject(context.Background(), "p"); e == nil || targetCalls.Load() != 0 {
		t.Fatal("credential redirect followed")
	}
	slow := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	api, _ = NewAPI(APIConfig{Endpoint: slow.URL, Credential: strings.Repeat("b", 40), HTTP: slow.Client(), MaxRetries: 2})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, e = api.GetProject(ctx, "p")
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal("context not preserved", e)
	}
}
func TestCredentialAndIssuerDiagnosticsDoNotSerializeSecrets(t *testing.T) {
	secret := strings.Repeat("s", 40)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	values := []any{APIConfig{Endpoint: "https://example.com", Credential: secret}, Client{Endpoint: "https://example.com", Credential: secret}, GrantIssuer{Key: key}}
	for _, v := range values {
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), `"D":`) {
			t.Fatal("private material serialized")
		}
		if strings.Contains(fmt.Sprintf("%+v %#v", v, v), secret) {
			t.Fatal("credential printed")
		}
	}
	for range 10 {
		token, hash, e := NewServiceCredential()
		if e != nil || len(token) != 43 || len(hash) != 64 {
			t.Fatal("credential generation")
		}
	}
}
func TestWebhookVerificationTamperFreshnessAndUnsupportedACK(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	event := Event{ID: "evt_test", Type: "device.acknowledged", MessageID: "msg_test", ProjectID: "p", ApplicationID: "a", AppACK: "unsupported", Observation: "durable_database_snapshot", ObservedAt: time.Now()}
	raw, _ := json.Marshal(event)
	stamp := fmt.Sprint(time.Now().Unix())
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(stamp + "."))
	mac.Write(raw)
	headers := http.Header{}
	headers.Set("X-System-Push-Timestamp", stamp)
	headers.Set("X-System-Push-Signature", hex.EncodeToString(mac.Sum(nil)))
	if _, e := VerifyWebhook(key, headers, raw, time.Now()); e != nil {
		t.Fatal(e)
	}
	changed := append([]byte{}, raw...)
	changed[len(changed)-2] ^= 1
	if _, e := VerifyWebhook(key, headers, changed, time.Now()); e == nil {
		t.Fatal("tampered event accepted")
	}
	if _, e := VerifyWebhook(key, headers, raw, time.Now().Add(time.Hour)); e == nil {
		t.Fatal("stale signature accepted")
	}
	event.AppACK = "acknowledged"
	raw, _ = json.Marshal(event)
	mac = hmac.New(sha256.New, key)
	mac.Write([]byte(stamp + "."))
	mac.Write(raw)
	headers.Set("X-System-Push-Signature", hex.EncodeToString(mac.Sum(nil)))
	if _, e := VerifyWebhook(key, headers, raw, time.Now()); e == nil {
		t.Fatal("server App ACK invented")
	}
}
