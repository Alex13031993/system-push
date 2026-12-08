// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"pushservice/internal/productenrollment"
	"pushservice/sdk/backend"
	"strings"
	"sync"
	"testing"
	"time"
)

// Optional response-only contract evidence. Never capture request bodies, authorization,
// grants, challenges, public keys or webhook secrets. All fixture identities are synthetic.
func captureContract(t *testing.T, next http.Handler) http.Handler {
	dir := os.Getenv("NORTHBOUND_CONTRACT_OUTPUT")
	if dir == "" {
		return next
	}
	var mu sync.Mutex
	samples := []map[string]any{}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		raw, e := json.MarshalIndent(samples, "", "  ")
		if e != nil {
			t.Error(e)
			return
		}
		if e = os.WriteFile(filepath.Join(dir, t.Name()+".json"), raw, 0600); e != nil {
			t.Error(e)
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
		if strings.HasPrefix(r.URL.Path, "/v4/enrollment/") {
			return
		}
		for _, ep := range Endpoints {
			if ep.Method == r.Method && pathMatches(ep.Path, r.URL.Path) {
				var body any
				if e := json.Unmarshal(rec.Body.Bytes(), &body); e != nil {
					t.Error(e)
					return
				}
				mu.Lock()
				samples = append(samples, map[string]any{"method": r.Method, "path": ep.Path, "operation": ep.ID, "status": rec.Code, "body": body})
				mu.Unlock()
				return
			}
		}
	})
}

func TestAllNorthboundRoutesAndScheduledRecovery(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	// Check each concrete route with successful execution. Additional failure/isolation
	// cases are covered by the lifecycle/resource tests, not inferred from this catalogue.
	for _, s := range []string{"", "applications", "credentials", "installations", "messages", "topics", "groups", "webhooks", "events", "audit"} {
		path := strings.TrimSuffix(f.path(s), "/")
		f.call("GET", path, f.admin, "", nil, 200)
	}
	f.call("GET", "/v4/projects", f.admin, "", nil, 200)
	f.call("GET", f.path("applications/"+f.app), f.admin, "", nil, 200)
	f.call("GET", f.path("applications/"+f.app+"/config"), f.admin, "", nil, 200)
	f.call("GET", f.path("installations/"+f.installation), f.admin, "", nil, 200)
	f.call("PUT", strings.TrimSuffix(f.path(""), "/"), f.admin, "settings_contract", ProjectSettings{Active: true, DailyQuota: 1000, RetainedQuota: 10000}, 200)
	f.call("PUT", f.path("applications/"+f.app), f.admin, "app_contract", map[string]string{"status": "active"}, 200)
	f.call("PUT", f.path("applications/"+f.app+"/config"), f.admin, "config_contract", map[string]string{"grant_endpoint": "https://backend.example/new-grant"}, 200)
	// Issuer rotation: new grants work without replacing the existing device key.
	old := f.issuer
	f.issuer, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub, _ := x509.MarshalPKIXPublicKey(&f.issuer.PublicKey)
	f.call("POST", f.path("grant-issuer"), f.admin, "issuer_contract", map[string]string{"public_key": base64.StdEncoding.EncodeToString(pub)}, 200)
	_ = f.enrollment("req_new_issuer", "instance_one")
	f.issuer = old
	// Existing enrolled identity is unaffected by grant-issuer rotation.
	msg := f.message()
	future := time.Now().Add(time.Minute)
	msg.ScheduledAt = &future
	var receipt SendResult
	json.Unmarshal(f.call("POST", f.path("messages"), f.token, "scheduled_contract", msg, 202), &receipt)
	id := receipt.Results[0].MessageID
	f.call("GET", f.path("messages/"+id), f.token, "", nil, 200)
	f.call("GET", f.path("operations/"+receipt.OperationID), f.token, "", nil, 200)
	f.call("DELETE", f.path("messages/"+id), f.token, "cancel_contract", nil, 200)
	f.call("POST", f.path("messages:batch"), f.token, "batch_contract", BatchRequest{Messages: []SendRequest{f.message()}}, 200)
	for _, kind := range []string{"topics", "groups"} {
		var topic Topic
		json.Unmarshal(f.call("POST", f.path(kind), f.token, "create_"+kind, backend.TopicRequest{ApplicationID: f.app, Name: kind}, 201), &topic)
		path := f.path(kind + "/" + topic.ID)
		members := map[string]any{"installation_ids": []string{f.installation}}
		f.call("PUT", path+"/members", f.token, "add_"+kind, members, 200)
		f.call("GET", path+"/members", f.token, "", nil, 200)
		f.call("DELETE", path+"/members", f.token, "remove_"+kind, members, 200)
		f.call("DELETE", path, f.token, "delete_"+kind, nil, 200)
	}
	resolver := &fixedResolver{}
	resolver.set("8.8.8.8")
	f.store.Policy = &OutboundPolicy{Resolver: resolver}
	var hook Webhook
	hookInput := WebhookRequest{ApplicationID: f.app, URL: "https://hooks.example/delivery", Secret: base64.RawURLEncoding.EncodeToString(make([]byte, 32))}
	json.Unmarshal(f.call("POST", f.path("webhooks"), f.token, "hook_contract", hookInput, 201), &hook)
	hookInput.Secret = base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("z", 32)))
	var rotated Webhook
	json.Unmarshal(f.call("PUT", f.path("webhooks/"+hook.ID), f.token, "rotate_hook_contract", hookInput, 200), &rotated)
	if rotated.Version != 2 {
		t.Fatal(rotated)
	}
	f.call("GET", f.path("webhooks/"+hook.ID+"/deliveries"), f.token, "", nil, 200)
	f.call("DELETE", f.path("webhooks/"+hook.ID), f.token, "delete_hook_contract", nil, 200)
	var cred Credential
	json.Unmarshal(f.call("POST", f.path("credentials"), f.admin, "cred_contract", CredentialRequest{ApplicationID: f.app, TokenHash: hash([]byte(strings.Repeat("c", 40))), Capabilities: []string{"message.read"}}, 201), &cred)
	json.Unmarshal(f.call("POST", f.path("credentials/"+cred.ID+"/rotate"), f.admin, "rotate_cred_contract", map[string]string{"token_sha256": hash([]byte(strings.Repeat("d", 40)))}, 200), &cred)
	f.call("DELETE", f.path("credentials/"+cred.ID), f.admin, "delete_cred_contract", nil, 200)
	// Corrupt scheduled input is terminalized without starving the next valid due row.
	msg = f.message()
	msg.ScheduledAt = &future
	var badRow, goodRow SendResult
	json.Unmarshal(f.call("POST", f.path("messages"), f.token, "bad_scheduled", msg, 202), &badRow)
	json.Unmarshal(f.call("POST", f.path("messages"), f.token, "good_scheduled", msg, 202), &goodRow)
	_, e := f.pool.Exec(ctx, `UPDATE nb_messages SET not_before=now()-interval '1 second' WHERE id=ANY($1)`, []string{badRow.Results[0].MessageID, goodRow.Results[0].MessageID})
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.pool.Exec(ctx, `UPDATE nb_messages SET input='{}'::jsonb WHERE id=$1`, badRow.Results[0].MessageID)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	var state string
	if e = f.pool.QueryRow(ctx, `SELECT state FROM nb_messages WHERE id=$1`, badRow.Results[0].MessageID).Scan(&state); e != nil || state != "failed" {
		t.Fatal(state, e)
	}
	if e = f.pool.QueryRow(ctx, `SELECT state FROM nb_messages WHERE id=$1`, goodRow.Results[0].MessageID).Scan(&state); e != nil || state != "enqueued" {
		t.Fatal(state, e)
	}
	f.call("GET", f.path("messages/"+badRow.Results[0].MessageID), f.token, "", nil, 200)
	f.call("GET", f.path("events"), f.token, "", nil, 200)
	f.call("DELETE", f.path("installations/"+f.installation), f.token, "revoke_install_contract", nil, 200)
	// Cross-project tokens cannot read or mutate the second project.
	pub, _ = x509.MarshalPKIXPublicKey(&old.PublicKey)
	f.call("POST", "/v4/projects", f.admin, "other_project", projectCreate{"other_project", base64.StdEncoding.EncodeToString(pub)}, 201)
	f.call("GET", "/v4/projects/other_project/messages", f.token, "", nil, 401)
}

func TestOpenAPISnapshot(t *testing.T) {
	raw, e := os.ReadFile("../../docs/openapi/northbound-v4.json")
	if e != nil {
		t.Fatal(e)
	}
	var published any
	if e = json.Unmarshal(raw, &published); e != nil {
		t.Fatal(e)
	}
	current, _ := json.Marshal(Specification())
	var actual any
	json.Unmarshal(current, &actual)
	expected, _ := json.Marshal(published)
	got, _ := json.Marshal(actual)
	if string(expected) != string(got) {
		t.Fatal("published OpenAPI drift: regenerate with pushctl openapi")
	}
}

func TestEnrollmentJournalRetainedQuota(t *testing.T) {
	f := setup(t)
	f.enroll.RegistrationLimit = 1
	pub, _ := x509.MarshalPKIXPublicKey(&f.deviceKey.PublicKey)
	d := productenrollment.Descriptor{Version: 1, RequestID: "req_quota_new", ProjectID: f.project, ApplicationID: f.app, Package: "com.test.app", Certificate: strings.Repeat("a", 64), Provider: "native-default", PublicKey: base64.StdEncoding.EncodeToString(pub), Instance: "instance_one"}
	raw, _ := json.Marshal(d)
	grant, _ := productenrollment.SignGrant(productenrollment.Grant{Version: 1, ProjectID: f.project, ApplicationID: f.app, Audience: d.Provider, RequestID: d.RequestID, Digest: hash(raw), ID: "grant_quota_new", NotBefore: time.Now().Unix() - 1, ExpiresAt: time.Now().Unix() + 120}, f.issuer)
	f.call("POST", "/v4/enrollment/challenge", "", "", productenrollment.EnrollmentRequest{Descriptor: base64.RawURLEncoding.EncodeToString(raw), Grant: grant}, 429)
	var count int
	if e := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM product_registration_requests`).Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	// Reuse the exact original proof/receipt rather than inventing a new registration.
	var descriptor, nonce string
	if e := f.pool.QueryRow(context.Background(), `SELECT descriptor,nonce FROM product_registration_requests WHERE id='req_initial'`).Scan(&descriptor, &nonce); e != nil {
		t.Fatal(e)
	}
	// A completed receipt is bound to its original proof digest. Existing integration tests
	// cover its replay; this quota must not change the completed row or installation.
	var status string
	if e := f.pool.QueryRow(context.Background(), `SELECT status FROM product_registration_requests WHERE id='req_initial'`).Scan(&status); e != nil || status != "complete" {
		t.Fatal(status, e)
	}
	if len(descriptor) == 0 || len(nonce) == 0 {
		t.Fatal("receipt state removed")
	}

}

func TestSDKRequestContractExamples(t *testing.T) {
	due := time.Now().UTC().Add(time.Minute)
	request := backend.SendRequest{ApplicationID: "app", Target: backend.Target{InstallationID: "ins_example"}, Data: map[string]string{"case": "sdk-contract"}, TTLSeconds: 300, Priority: "normal", ScheduledAt: &due}
	if e := validateMessage(request); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(request)
	var decoded SendRequest
	if e := allowedJSON(raw, &decoded); e != nil {
		t.Fatal(e)
	}
	nullRequest := bytes.Replace(raw, []byte(`"scheduled_at":"`+due.Format(time.RFC3339Nano)+`"`), []byte(`"scheduled_at":null`), 1)
	if bytes.Equal(raw, nullRequest) {
		t.Fatal("null test did not mutate JSON")
	}
	if e := allowedJSON(nullRequest, &decoded); e != nil || decoded.ScheduledAt != nil {
		t.Fatal("nullable schedule contract", e)
	}
	if dir := os.Getenv("INTEGRATED_TEST_EVIDENCE_DIR"); dir != "" {
		sample := map[string]any{"send": request, "batch": backend.BatchRequest{Messages: []backend.SendRequest{request}}}
		b, _ := json.MarshalIndent(sample, "", "  ")
		if e := os.WriteFile(filepath.Join(dir, "sdk-request-contract.json"), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
}

// Issuer rotation deliberately invalidates old signed grants, even when a completion
// response was lost. Preserve the committed binding; never guess a new device stream.
func TestIssuerRotationFencesOldEnrollmentReceipt(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pub, _ := x509.MarshalPKIXPublicKey(&f.deviceKey.PublicKey)
	d := productenrollment.Descriptor{Version: 1, RequestID: "req_rotation_receipt", ProjectID: f.project, ApplicationID: f.app, Package: "com.test.app", Certificate: strings.Repeat("a", 64), Provider: "native-default", PublicKey: base64.StdEncoding.EncodeToString(pub), Instance: "instance_one"}
	body, _ := json.Marshal(d)
	grant, _ := productenrollment.SignGrant(productenrollment.Grant{Version: 1, ProjectID: f.project, ApplicationID: f.app, Audience: d.Provider, RequestID: d.RequestID, Digest: hash(body), ID: "grant_before_rotation", NotBefore: time.Now().Unix() - 1, ExpiresAt: time.Now().Unix() + 120}, f.issuer)
	request := productenrollment.EnrollmentRequest{Descriptor: base64.RawURLEncoding.EncodeToString(body), Grant: grant}
	var challenge productenrollment.Challenge
	json.Unmarshal(f.call("POST", "/v4/enrollment/challenge", "", "", request, 200), &challenge)
	nonce, _ := base64.StdEncoding.DecodeString(challenge.Nonce)
	digest := sha256.Sum256(nonce)
	signature, _ := ecdsa.SignASN1(rand.Reader, f.deviceKey, digest[:])
	request.Proof = base64.StdEncoding.EncodeToString(signature)
	first := f.call("POST", "/v4/enrollment/complete", "", "", request, 200)
	if !bytes.Equal(first, f.call("POST", "/v4/enrollment/complete", "", "", request, 200)) {
		t.Fatal("ordinary lost response replay")
	}
	fresh, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	freshPub, _ := x509.MarshalPKIXPublicKey(&fresh.PublicKey)
	f.call("POST", f.path("grant-issuer"), f.admin, "issuer_rotation_fence", map[string]string{"public_key": base64.StdEncoding.EncodeToString(freshPub)}, 200)
	f.call("POST", "/v4/enrollment/complete", "", "", request, 403)
	var status string
	var count int
	if e := f.pool.QueryRow(ctx, `SELECT status FROM installations WHERE id=$1`, f.installation).Scan(&status); e != nil || status != "active" {
		t.Fatal(status, e)
	}
	if e := f.pool.QueryRow(ctx, `SELECT count(*) FROM devices`).Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	t.Log("old issuer grant replay rejected403; existing committed binding retained; rotate only after pending receipts drained or accept explicit recovery limitation")
}
