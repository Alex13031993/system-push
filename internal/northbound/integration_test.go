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
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"pushservice/internal/productenrollment"
	"pushservice/sdk/backend"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type fixture struct {
	t                                        *testing.T
	pool                                     *pgxpool.Pool
	store                                    *Store
	enroll                                   *productenrollment.Store
	handler                                  *Handler
	server                                   *httptest.Server
	admin, token, project, app, installation string
	deviceKey, issuer                        *ecdsa.PrivateKey
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dsn := os.Getenv("NORTHBOUND_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("NORTHBOUND_TEST_DATABASE_URL: disposable PostgreSQL17 required")
	}
	ctx := context.Background()
	cfg, e := pgxpool.ParseConfig(dsn)
	if e != nil {
		t.Fatal(e)
	}
	if !strings.HasPrefix(cfg.ConnConfig.Host, "/tmp/system-push-northbound/") || cfg.ConnConfig.Password != "" || cfg.ConnConfig.TLSConfig != nil {
		t.Fatal("refusing non-disposable database")
	}
	admin, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	var listen, version string
	if e = admin.QueryRow(ctx, `SELECT current_setting('listen_addresses'),current_setting('server_version')`).Scan(&listen, &version); e != nil || listen != "" || !strings.HasPrefix(version, "17.") {
		t.Fatal("isolation/version", e)
	}
	name := fmt.Sprintf("nb_%d", time.Now().UnixNano())
	if _, e = admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{name}.Sanitize()); e != nil {
		t.Fatal(e)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = name
	cfg.MaxConns = 16
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		pool.Close()
		admin.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{name}.Sanitize()+" CASCADE")
		admin.Close()
	})
	files, _ := filepath.Glob("../../migrations/*.sql")
	sort.Strings(files)
	for _, p := range files {
		b, _ := os.ReadFile(p)
		if _, e = pool.Exec(ctx, string(b)); e != nil {
			t.Fatal(p, e)
		}
	}
	f := &fixture{t: t, pool: pool, admin: strings.Repeat("a", 40), token: strings.Repeat("b", 40), project: "project", app: "app"}
	f.store = &Store{Pool: pool, MasterKey: bytes.Repeat([]byte{1}, 32), Policy: &OutboundPolicy{}}
	f.enroll = &productenrollment.Store{Pool: pool, CheckProject: f.store.ProjectAllowed, InstallationLimit: 1000, RegistrationLimit: 10000}
	f.handler = &Handler{Store: f.store, AdminToken: f.admin, Enrollment: &productenrollment.Handler{Store: f.enroll, AdminToken: f.admin}}
	f.server = httptest.NewTLSServer(captureContract(t, f.handler))
	t.Cleanup(f.server.Close)
	f.issuer, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub, _ := x509.MarshalPKIXPublicKey(&f.issuer.PublicKey)
	f.call("POST", "/v4/projects", f.admin, "create_project", map[string]any{"project_id": f.project, "grant_public_key": base64.StdEncoding.EncodeToString(pub)}, 201)
	f.call("POST", f.path("applications"), f.admin, "create_app", applicationCreate{f.app, "com.test.app", strings.Repeat("a", 64), "native-default", "https://backend.example/grant"}, 201)
	f.call("POST", f.path("credentials"), f.admin, "create_credential", CredentialRequest{ApplicationID: f.app, TokenHash: hash([]byte(f.token)), Capabilities: []string{"message.send", "message.read", "installation.read", "installation.manage", "application.read", "topic.read", "topic.manage", "webhook.read", "webhook.manage", "event.read"}}, 201)
	f.deviceKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	f.installation = f.enrollment("req_initial", "instance_one")
	return f
}
func (f *fixture) path(s string) string { return "/v4/projects/" + f.project + "/" + s }
func (f *fixture) request(method, path, token, key string, body any) (int, []byte) {
	f.t.Helper()
	raw, _ := json.Marshal(body)
	if body == nil {
		raw = nil
	}
	r, _ := http.NewRequest(method, f.server.URL+path, bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	response, e := f.server.Client().Do(r)
	if e != nil {
		f.t.Fatal(e)
	}
	defer response.Body.Close()
	var out bytes.Buffer
	out.ReadFrom(response.Body)
	return response.StatusCode, out.Bytes()
}
func (f *fixture) call(method, path, token, key string, body any, status int) []byte {
	f.t.Helper()
	got, raw := f.request(method, path, token, key, body)
	if got != status {
		f.t.Fatalf("%s %s expected=%d got=%d result=%s", method, path, status, got, raw)
	}
	return raw
}
func (f *fixture) enrollment(request, instance string) string {
	f.t.Helper()
	pub, _ := x509.MarshalPKIXPublicKey(&f.deviceKey.PublicKey)
	d := productenrollment.Descriptor{Version: 1, RequestID: request, ProjectID: f.project, ApplicationID: f.app, Package: "com.test.app", Certificate: strings.Repeat("a", 64), Provider: "native-default", PublicKey: base64.StdEncoding.EncodeToString(pub), Instance: instance}
	raw, _ := json.Marshal(d)
	grant, _ := productenrollment.SignGrant(productenrollment.Grant{Version: 1, ProjectID: f.project, ApplicationID: f.app, Audience: d.Provider, RequestID: d.RequestID, Digest: hash(raw), ID: "grant_" + request, NotBefore: time.Now().Unix() - 1, ExpiresAt: time.Now().Unix() + 120}, f.issuer)
	req := productenrollment.EnrollmentRequest{Descriptor: base64.RawURLEncoding.EncodeToString(raw), Grant: grant}
	body := f.call("POST", "/v4/enrollment/challenge", "", "", req, 200)
	var challenge productenrollment.Challenge
	json.Unmarshal(body, &challenge)
	nonce, _ := base64.StdEncoding.DecodeString(challenge.Nonce)
	h := sha256.Sum256(nonce)
	sig, _ := ecdsa.SignASN1(rand.Reader, f.deviceKey, h[:])
	req.Proof = base64.StdEncoding.EncodeToString(sig)
	body = f.call("POST", "/v4/enrollment/complete", "", "", req, 200)
	var receipt productenrollment.Receipt
	json.Unmarshal(body, &receipt)
	if receipt.InstallationID == "" {
		f.t.Fatal("missing installation")
	}
	return receipt.InstallationID
}
func (f *fixture) message() SendRequest {
	return SendRequest{ApplicationID: f.app, Target: Target{InstallationID: f.installation}, Data: map[string]string{"synthetic": "northbound"}, TTLSeconds: 300, Priority: "normal"}
}
func TestAtomicIdempotencyAndConcurrency(t *testing.T) {
	f := setup(t)
	req := f.message()
	raw := f.call("POST", f.path("messages"), f.token, "send", req, 202)
	var result SendResult
	json.Unmarshal(raw, &result)
	if result.Accepted != 1 {
		t.Fatal(result)
	}
	replay := f.call("POST", f.path("messages"), f.token, "send", req, 202)
	if !bytes.Equal(raw, replay) {
		t.Fatal("unstable receipt")
	}
	changed := req
	changed.TTLSeconds++
	f.call("POST", f.path("messages"), f.token, "send", changed, 409)
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, b := f.request("POST", f.path("messages"), f.token, "concurrent", req)
			if got != 202 {
				t.Errorf("concurrent=%d %s", got, b)
			}
		}()
	}
	wg.Wait()
	var n int
	f.pool.QueryRow(context.Background(), `SELECT count(*) FROM messages`).Scan(&n)
	if n != 2 {
		t.Fatal("duplicate native messages", n)
	}
	f.pool.QueryRow(context.Background(), `SELECT count(*) FROM outbox`).Scan(&n)
	if n != 2 {
		t.Fatal("outbox mismatch", n)
	}
	body := f.call("GET", f.path("messages/"+result.Results[0].MessageID), f.token, "", nil, 200)
	for _, secret := range []string{"device_id", "public_key", "sequence"} {
		if bytes.Contains(body, []byte(secret)) {
			t.Fatal("private transport field exposed", secret)
		}
	}
	if !bytes.Contains(body, []byte(`"app_ack":"unsupported"`)) {
		t.Fatal("false App ACK")
	}
}

func TestTypedSDKLifecycleAndIsolation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	root, e := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.admin, HTTP: f.server.Client()})
	if e != nil {
		t.Fatal(e)
	}
	client, e := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.token, HTTP: f.server.Client()})
	if e != nil {
		t.Fatal(e)
	}
	config, e := client.Configuration(ctx, f.project, f.app)
	if e != nil || config.Version != 1 || config.Enrollment.Endpoint != "https://backend.example/grant" {
		t.Fatal(config, e)
	}
	for _, method := range []func() error{func() error { _, e := client.GetApplication(ctx, f.project, f.app); return e }, func() error { _, e := client.GetInstallation(ctx, f.project, f.installation); return e }, func() error { _, e := client.ListApplications(ctx, f.project, backend.ListOptions{Limit: 1}); return e }, func() error { _, e := client.ListInstallations(ctx, f.project, backend.ListOptions{}); return e }, func() error { _, e := root.GetProject(ctx, f.project); return e }, func() error { _, e := root.ListProjects(ctx, backend.ListOptions{}); return e }, func() error { _, e := root.ListCredentials(ctx, f.project, backend.ListOptions{}); return e }} {
		if e := method(); e != nil {
			t.Fatal(e)
		}
	}
	_, e = client.GetProject(ctx, f.project)
	assertAPIError(t, e, 403)
	req := f.message()
	result, e := client.SendMessage(ctx, f.project, req, "sdk_send")
	if e != nil {
		t.Fatal(e)
	}
	status, e := client.MessageStatus(ctx, f.project, result.Results[0].MessageID)
	if e != nil || status.State != "queued" || status.EnqueuedAt == nil || status.Prepared {
		t.Fatal(status, e)
	}
	op, e := client.Operation(ctx, f.project, result.OperationID)
	if e != nil || op.HTTPStatus != 202 {
		t.Fatal(op, e)
	}
	_, e = root.CreateApplication(ctx, f.project, backend.ApplicationCreate{ID: "other", Package: "com.other.app", Certificate: strings.Repeat("a", 64), Provider: "native-default", GrantEndpoint: "https://other.example/grant"}, "other_app")
	if e != nil {
		t.Fatal(e)
	}
	otherToken, otherHash, _ := backend.NewServiceCredential()
	otherCred, e := root.CreateCredential(ctx, f.project, backend.CredentialRequest{ApplicationID: "other", TokenHash: otherHash, Capabilities: []string{"message.read", "message.send", "application.read", "installation.read"}}, "other_credential")
	if e != nil {
		t.Fatal(e)
	}
	_ = otherCred
	other, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: otherToken, HTTP: f.server.Client()})
	_, e = other.MessageStatus(ctx, f.project, status.MessageID)
	assertAPIError(t, e, 404)
	_, e = other.SendMessage(ctx, f.project, req, "cross_app")
	assertAPIError(t, e, 404)
	_, e = other.GetInstallation(ctx, f.project, f.installation)
	assertAPIError(t, e, 404)
	scopedToken, scopedHash, _ := backend.NewServiceCredential()
	credential, e := root.CreateCredential(ctx, f.project, backend.CredentialRequest{ApplicationID: f.app, TokenHash: scopedHash, Capabilities: []string{"message.read"}}, "rotate_create")
	if e != nil {
		t.Fatal(e)
	}
	fresh, freshHash, _ := backend.NewServiceCredential()
	rotated, e := root.RotateCredential(ctx, f.project, credential.ID, freshHash, "rotate")
	if e != nil {
		t.Fatal(e)
	}
	old, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: scopedToken, HTTP: f.server.Client()})
	_, e = old.MessageStatus(ctx, f.project, status.MessageID)
	assertAPIError(t, e, 401)
	newClient, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: fresh, HTTP: f.server.Client()})
	if _, e = newClient.MessageStatus(ctx, f.project, status.MessageID); e != nil {
		t.Fatal(e)
	}
	if e = root.RevokeCredential(ctx, f.project, rotated.ID, "revoke"); e != nil {
		t.Fatal(e)
	}
	_, e = newClient.MessageStatus(ctx, f.project, status.MessageID)
	assertAPIError(t, e, 401)
	if e = client.RevokeInstallation(ctx, f.project, f.installation, "revoke_installation"); e != nil {
		t.Fatal(e)
	}
	status, e = client.MessageStatus(ctx, f.project, status.MessageID)
	if e != nil || status.State != "failed" {
		t.Fatal(status, e)
	}
	_, e = client.SendMessage(ctx, f.project, req, "revoked_send")
	assertAPIError(t, e, 404)
}
func assertAPIError(t *testing.T, e error, status int) {
	t.Helper()
	var api *backend.APIError
	if !errors.As(e, &api) || api.HTTPStatus != status || api.RequestID == "" {
		t.Fatalf("expected APIError HTTP%d, got %v", status, e)
	}
}
func TestBatchTopicsGroupsAndSnapshotReplay(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	client, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.token, HTTP: f.server.Client()})
	topic, e := client.CreateTopic(ctx, f.project, backend.TopicRequest{ApplicationID: f.app, Name: "orders"}, false, "topic")
	if e != nil {
		t.Fatal(e)
	}
	group, e := client.CreateTopic(ctx, f.project, backend.TopicRequest{ApplicationID: f.app, Name: "operators"}, true, "group")
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range []struct {
		id    string
		group bool
	}{{topic.ID, false}, {group.ID, true}} {
		if e = client.ChangeMembers(ctx, f.project, v.id, []string{f.installation}, v.group, false, "member_"+v.id); e != nil {
			t.Fatal(e)
		}
		page, e := client.ListMembers(ctx, f.project, v.id, v.group, backend.ListOptions{Limit: 1})
		if e != nil || len(page.Items) != 1 {
			t.Fatal(page, e)
		}
	}
	first := f.message()
	first.Target = Target{TopicID: topic.ID}
	second := f.message()
	second.Target = Target{GroupID: group.ID}
	invalid := f.message()
	invalid.Target.InstallationID = "ins_missing"
	batch := BatchRequest{Messages: []SendRequest{first, invalid, second}}
	result, e := client.SendBatch(ctx, f.project, batch, "snapshot")
	if e != nil || result.Accepted != 2 || result.Failed != 1 || result.Results[1].Error != "NOT_FOUND" {
		t.Fatal(result, e)
	}
	if e = client.ChangeMembers(ctx, f.project, topic.ID, []string{f.installation}, false, true, "remove"); e != nil {
		t.Fatal(e)
	}
	replay, e := client.SendBatch(ctx, f.project, batch, "snapshot")
	if e != nil || !reflect.DeepEqual(result, replay) {
		t.Fatal("snapshot replay changed", e)
	}
	page, e := client.ListMessages(ctx, f.project, backend.ListOptions{Limit: 1})
	if e != nil || len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatal(page, e)
	}
	next, e := client.ListMessages(ctx, f.project, backend.ListOptions{Limit: 1, Cursor: page.NextCursor})
	if e != nil || len(next.Items) != 1 || next.Items[0].MessageID == page.Items[0].MessageID {
		t.Fatal(next, e)
	}
	filtered, e := client.ListMessages(ctx, f.project, backend.ListOptions{Status: "queued"})
	if e != nil || len(filtered.Items) != 2 {
		t.Fatal(filtered, e)
	}
	if e = client.DeleteTopic(ctx, f.project, group.ID, true, "delete_group"); e != nil {
		t.Fatal(e)
	}
	huge := BatchRequest{Messages: make([]SendRequest, 101)}
	_, e = client.SendBatch(ctx, f.project, huge, "too_many")
	assertAPIError(t, e, 413)
	for _, group := range []bool{false, true} {
		if _, e = client.ListTopics(ctx, f.project, group, backend.ListOptions{}); e != nil {
			t.Fatal(e)
		}
	}
}
func TestSchedulingCollapseQuotaAndTerminalAccounting(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	client, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.token, HTTP: f.server.Client()})
	r := f.message()
	due := time.Now().UTC().Add(time.Hour)
	r.ScheduledAt = &due
	r.CollapseKey = "orders"
	one, e := client.SendMessage(ctx, f.project, r, "schedule_one")
	if e != nil {
		t.Fatal(e)
	}
	two, e := client.SendMessage(ctx, f.project, r, "schedule_two")
	if e != nil {
		t.Fatal(e)
	}
	first, _ := client.MessageStatus(ctx, f.project, one.Results[0].MessageID)
	if first.State != "cancelled" || first.Enqueued {
		t.Fatal(first)
	}
	var n int
	f.pool.QueryRow(ctx, `SELECT count(*) FROM messages`).Scan(&n)
	if n != 0 {
		t.Fatal("scheduled message entered transport early")
	}
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	f.pool.QueryRow(ctx, `SELECT count(*) FROM messages`).Scan(&n)
	if n != 0 {
		t.Fatal("worker sent before due")
	}
	id := two.Results[0].MessageID
	f.pool.Exec(ctx, `UPDATE nb_messages SET not_before=now()-interval '1 second' WHERE id=$1`, id)
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	second, e := client.MessageStatus(ctx, f.project, id)
	if e != nil || !second.Enqueued || second.State != "queued" {
		t.Fatal(second, e)
	}
	if e = client.CancelMessage(ctx, f.project, id, "cancel_prepared"); e == nil {
		t.Fatal("claimed unsend")
	}
	f.pool.Exec(ctx, `UPDATE deliveries SET status='sent',sequence=1,device_id=(SELECT device_id FROM installations WHERE id=deliveries.installation_id),attempt_count=2,sent_at=now(),last_attempt_at=now(),updated_at=now() WHERE message_id=$1`, id)
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	f.pool.Exec(ctx, `UPDATE deliveries SET status='acknowledged',acknowledged_at=now(),updated_at=now() WHERE message_id=$1`, id)
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	status, e := client.MessageStatus(ctx, f.project, id)
	if e != nil || status.AttemptCount != 2 || status.DeviceAcknowledgedAt == nil || status.AppACK != "unsupported" {
		t.Fatal(status, e)
	}
	events, e := client.Events(ctx, f.project, backend.ListOptions{MessageID: id})
	if e != nil {
		t.Fatal(e)
	}
	seen := map[string]bool{}
	for _, event := range events.Items {
		seen[event.Type] = true
	}
	for _, kind := range []string{"server.accepted", "delivery.prepared", "transport.write_observed", "delivery.retry_observed", "device.acknowledged"} {
		if !seen[kind] {
			t.Fatal("missing observed lifecycle", kind)
		}
	}
	f.pool.Exec(ctx, `UPDATE nb_projects SET daily_quota=1 WHERE project_id=$1`, f.project)
	_, e = client.SendMessage(ctx, f.project, f.message(), "quota")
	assertAPIError(t, e, 429)
}
