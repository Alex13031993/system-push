// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"bytes"
	"context"
	"encoding/json"
	"pushservice/sdk/backend"
	"strconv"
	"strings"
	"testing"
)

func TestBodyPaginationQuotasConcurrencyAndStrictErrors(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	client, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.token, HTTP: f.server.Client()})
	root, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.admin, HTTP: f.server.Client()})
	f.call("POST", f.path("messages"), "", "unauth", f.message(), 401)
	f.call("POST", f.path("messages"), f.token, "", f.message(), 400)
	f.call("POST", f.path("messages"), f.token, "large", map[string]string{"extra": strings.Repeat("x", 70000)}, 413)
	for _, raw := range []string{`{"application_id":"app","application_id":"other"}`, `{"application_id":null}`, `{"unknown":"field"}`, `null`, `[]`} {
		f.call("POST", f.path("messages"), f.token, "invalid", json.RawMessage(raw), 400)
	}
	f.call("PUT", "/v4/projects/"+f.project, f.admin, "missing_bool", map[string]int{"daily_quota": 100, "retained_quota": 100}, 400)
	f.call("PUT", "/v4/projects/"+f.project, f.admin, "null_bool", map[string]any{"active": nil, "daily_quota": 100, "retained_quota": 100}, 400)
	for _, path := range []string{"messages?limit=101", "messages?limit=0", "messages?cursor=not_valid%3D", "messages?unexpected=value"} {
		f.call("GET", f.path(path), f.token, "", nil, 400)
	}
	f.call("PATCH", f.path("messages"), f.token, "unsupported", map[string]any{}, 405)
	f.call("GET", f.path("messages"), f.token, "", map[string]string{"body": "unexpected"}, 400)
	f.call("GET", f.path("messages?message_id=ignored"), f.token, "", nil, 400)
	if _, e := root.SetProject(ctx, f.project, backend.ProjectSettings{Active: true, DailyQuota: 1000, RetainedQuota: 1}, "quota_one"); e != nil {
		t.Fatal(e)
	}
	batch := BatchRequest{Messages: []SendRequest{f.message(), f.message()}}
	_, e := client.SendBatch(ctx, f.project, batch, "overquota")
	assertAPIError(t, e, 429)
	var n int
	f.pool.QueryRow(ctx, `SELECT count(*) FROM messages`).Scan(&n)
	if n != 0 {
		t.Fatal("quota failure partially committed")
	}
	if _, e = client.SendMessage(ctx, f.project, f.message(), "allowed"); e != nil {
		t.Fatal(e)
	}
	_, e = client.SendMessage(ctx, f.project, f.message(), "retained_full")
	assertAPIError(t, e, 429)
	for range cap(f.handler.slots) {
		f.handler.slots <- struct{}{}
	}
	f.call("GET", f.path("messages"), f.token, "", nil, 429)
	for range cap(f.handler.slots) {
		<-f.handler.slots
	}
	f.pool.Exec(ctx, `UPDATE nb_credentials SET rate_count=119,rate_window=now() WHERE token_sha256=$1`, hash([]byte(f.token)))
	f.call("GET", f.path("messages"), f.token, "", nil, 200)
	code, body := f.request("GET", f.path("messages"), f.token, "", nil)
	if code != 429 || !bytes.Contains(body, []byte(`"retryable":true`)) {
		t.Fatal("rate bound", code, string(body))
	}
}
func TestFanoutAndMembershipHardBounds(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	client, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.token, HTTP: f.server.Client()})
	topic, e := client.CreateTopic(ctx, f.project, backend.TopicRequest{ApplicationID: f.app, Name: "bounded"}, false, "topic")
	if e != nil {
		t.Fatal(e)
	}
	// Synthetic SQL seed only: the application client never receives or sets Device IDs.
	_, e = f.pool.Exec(ctx, `INSERT INTO installations(id,project_id,application_id,public_key,status,created_at,device_id) SELECT 'ins_bulk_'||g,$1,$2,i.public_key,'active',now(),i.device_id FROM generate_series(1,101) g CROSS JOIN installations i WHERE i.id=$3`, f.project, f.app, f.installation)
	if e != nil {
		t.Fatal(e)
	}
	var ids []string
	for i := 1; i <= 100; i++ {
		ids = append(ids, "ins_bulk_"+strconv.Itoa(i))
	}
	if e = client.ChangeMembers(ctx, f.project, topic.ID, ids, false, false, "members"); e != nil {
		t.Fatal(e)
	}
	if e = client.ChangeMembers(ctx, f.project, topic.ID, []string{"ins_bulk_101"}, false, false, "overflow"); e == nil {
		t.Fatal("unbounded members")
	}
	one := f.message()
	one.Target = Target{TopicID: topic.ID}
	two := f.message()
	_, e = client.SendBatch(ctx, f.project, BatchRequest{Messages: []SendRequest{one, two}}, "fanout_overflow")
	assertAPIError(t, e, 413)
	var n int
	f.pool.QueryRow(ctx, `SELECT count(*) FROM messages`).Scan(&n)
	if n != 0 {
		t.Fatal("fanout limit partially committed")
	}
	if e = client.RevokeInstallation(ctx, f.project, "ins_bulk_1", "revoke"); e != nil {
		t.Fatal(e)
	}
	if e = client.ChangeMembers(ctx, f.project, topic.ID, []string{"ins_bulk_1"}, false, true, "remove_revoked"); e != nil {
		t.Fatal("cannot remove inactive member", e)
	}
}
func TestCredentialDelegationProjectDisableAndApplicationRevocation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	root, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.admin, HTTP: f.server.Client()})
	token, digest, _ := backend.NewServiceCredential()
	manager, e := root.CreateCredential(ctx, f.project, backend.CredentialRequest{ApplicationID: f.app, TokenHash: digest, Capabilities: []string{"credential.manage", "message.read"}}, "delegate")
	if e != nil {
		t.Fatal(e)
	}
	appManager, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: token, HTTP: f.server.Client()})
	_, hash, _ := backend.NewServiceCredential()
	_, e = appManager.CreateCredential(ctx, f.project, backend.CredentialRequest{ApplicationID: f.app, TokenHash: hash, Capabilities: []string{"message.send"}}, "escalation")
	assertAPIError(t, e, 403)
	_, e = appManager.CreateCredential(ctx, f.project, backend.CredentialRequest{TokenHash: hash, Capabilities: []string{"message.read"}}, "scope_escalation")
	assertAPIError(t, e, 400)
	if e = appManager.RevokeCredential(ctx, f.project, manager.ID, "self_revoke"); e == nil {
		t.Fatal("self-rotation ambiguity allowed")
	}
	if _, e = root.SetProject(ctx, f.project, backend.ProjectSettings{Active: false, DailyQuota: 1000, RetainedQuota: 10000}, "disable"); e != nil {
		t.Fatal(e)
	}
	f.call("GET", f.path("messages"), f.token, "", nil, 403)

	if _, e = root.SetProject(ctx, f.project, backend.ProjectSettings{Active: true, DailyQuota: 1000, RetainedQuota: 10000}, "enable"); e != nil {
		t.Fatal(e)
	}
	if e = root.SetConfiguration(ctx, f.project, f.app, "https://new-backend.example/grant", "configure"); e != nil {
		t.Fatal(e)
	}
	config, e := root.Configuration(ctx, f.project, f.app)
	if e != nil || config.Enrollment.Endpoint != "https://new-backend.example/grant" {
		t.Fatal(config, e)
	}
	if _, e = root.SetApplicationStatus(ctx, f.project, f.app, "revoked", "archive_app"); e != nil {
		t.Fatal(e)
	}
	f.call("GET", f.path("messages"), f.token, "", nil, 401)
	if _, e = root.SetApplicationStatus(ctx, f.project, f.app, "active", "reactivate_app"); e != nil {
		t.Fatal(e)
	}
	f.call("GET", f.path("messages"), f.token, "", nil, 401)
}
func TestWebhookRetryLimitAndLeaseFencing(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	resolver := &fixedResolver{}
	resolver.set("8.8.8.8")
	f.store.Policy = &OutboundPolicy{Resolver: resolver}
	client, _ := backend.NewAPI(backend.APIConfig{Endpoint: f.server.URL, Credential: f.token, HTTP: f.server.Client()})
	secret, _ := backend.NewWebhookSecret()
	hook, e := client.CreateWebhook(ctx, f.project, backend.WebhookRequest{ApplicationID: f.app, URL: "https://hooks.example/callback", Secret: secret}, "hook")
	if e != nil {
		t.Fatal(e)
	}
	_, e = client.SendMessage(ctx, f.project, f.message(), "message")
	if e != nil {
		t.Fatal(e)
	}
	first, ok, e := f.store.claimHook(ctx)
	if e != nil || !ok {
		t.Fatal(ok, e)
	}
	f.pool.Exec(ctx, `UPDATE nb_webhook_tasks SET lease_until=now()-interval '1 second' WHERE id=$1`, first.ID)
	second, ok, e := f.store.claimHook(ctx)
	if e != nil || !ok || first.ID != second.ID || first.Lease == second.Lease {
		t.Fatal("lease takeover", e)
	}
	if e = f.store.finishHook(ctx, first, "delivered", 0, ""); e != nil {
		t.Fatal(e)
	}
	var state string
	f.pool.QueryRow(ctx, `SELECT state FROM nb_webhook_tasks WHERE id=$1`, second.ID).Scan(&state)
	if state != "pending" {
		t.Fatal("stale completion changed generation")
	}
	f.store.finishHook(ctx, second, "delivered", 0, "")
	resolver.set("127.0.0.1")
	for range 7 {
		f.pool.Exec(ctx, `UPDATE nb_webhook_tasks SET available_at=now()-interval '1 second' WHERE state='pending'`)
		if e = f.store.DrainWebhooks(ctx, 20); e != nil {
			t.Fatal(e)
		}
	}
	rows, e := client.WebhookDeliveries(ctx, f.project, hook.ID, backend.ListOptions{})
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range rows.Items {
		if v.State == "pending" || v.AttemptCount > 5 {
			t.Fatal("retry not bounded", v)
		}
	}
	if e = f.store.DrainWebhooks(ctx, 21); e == nil {
		t.Fatal("unbounded webhook concurrency")
	}
	if e = f.store.Advance(ctx, 101); e == nil {
		t.Fatal("unbounded scheduler batch")
	}
}
