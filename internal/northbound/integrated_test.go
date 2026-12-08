// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"pushservice/internal/delivery"
	"pushservice/internal/deviceauth"
	"pushservice/internal/devicegateway"
	"pushservice/internal/natstransport"
	"pushservice/internal/outbox"
	"pushservice/internal/postgres"
	"pushservice/internal/productenrollment"
	"pushservice/sdk/backend"
)

// This suite intentionally uses a real broker for the complete delivery path. The
// V2 client/inbox is a host model, not the Android firmware or Keystore. TLS egress
// fixture seams are private test-only fields; production policy remains unchanged.
func TestIntegratedProductJetStreamCLI(t *testing.T) {
	broker := os.Getenv("INTEGRATED_TEST_NATS_URL")
	if broker == "" {
		t.Skip("dedicated loopback broker and compiled CLI/reference binaries required")
	}
	u, e := url.Parse(broker)
	if e != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		t.Fatal("refuse nonloopback integrated broker")
	}
	binaries := os.Getenv("INTEGRATED_TEST_BIN_DIR")
	if !filepath.IsAbs(binaries) {
		t.Fatal("absolute compiled artifact directory required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	f := setup(t)
	evidence := map[string]any{"scope": "CLI+real HTTPS reference process+PG17+outbox+real JetStream+Gateway+host V2/inbox model; not physical Android/App ACK proof", "steps": []any{}}
	mark := func(stage string, data any) {
		steps := evidence["steps"].([]any)
		evidence["steps"] = append(steps, map[string]any{"stage": stage, "utc": time.Now().UTC(), "data": data})
	}
	defer func() {
		if dir := os.Getenv("INTEGRATED_TEST_EVIDENCE_DIR"); dir != "" {
			raw, _ := json.MarshalIndent(evidence, "", "  ")
			if e := os.WriteFile(filepath.Join(dir, "integrated-flow.json"), raw, 0600); e != nil {
				t.Error(e)
			}
		}
	}()
	private := filepath.Join(t.TempDir(), "private")
	command := exec.CommandContext(ctx, filepath.Join(binaries, "pushctl"), "reference-init", "--out", private)
	if out, e := command.CombinedOutput(); e != nil {
		t.Fatalf("CLI bootstrap inputs: %v (%d output bytes)", e, len(out))
	}
	mark("cli_reference_init", map[string]any{"exit_code": 0, "secrets": "private files only; not exported"})
	read := func(name string) []byte {
		b, e := os.ReadFile(filepath.Join(private, name))
		if e != nil {
			t.Fatal(e)
		}
		return bytes.TrimSpace(b)
	}
	f.admin = string(read("admin-token"))
	f.handler.AdminToken = f.admin
	cfg := f.pool.Config()
	uri, _ := url.Parse(cfg.ConnString())
	q := uri.Query()
	q.Set("search_path", cfg.ConnConfig.RuntimeParams["search_path"])
	q.Set("pool_max_conns", "8")
	uri.RawQuery = q.Encode()
	repo, e := postgres.Open(ctx, uri.String())
	if e != nil {
		t.Fatal(e)
	}
	defer repo.Close()
	registry := devicegateway.NewRegistry()
	gateway := devicegateway.NewV2Distributed(deviceauth.NewDeviceAuthenticator(repo, 30*time.Second), registry, repo, repo, "integrated-gateway", 45*time.Second)
	gateway.ConfigureDeviceWriteStore(repo)
	mux := http.NewServeMux()
	mux.Handle("/v4/", f.handler)
	mux.Handle("/v3/", f.handler.Enrollment)
	mux.Handle("/v2/device/connect", gateway)
	certPath, keyPath, roots := integratedCertificate(t, private, "hooks.example")
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	address := listener.Addr().String()
	listener.Close()
	resolver := &fixedResolver{}
	resolver.set("8.8.8.8")
	f.store.Policy = &OutboundPolicy{Resolver: resolver, roots: roots, dial: func(c context.Context, network, addressToDial string) (net.Conn, error) {
		if addressToDial != "8.8.8.8:443" {
			return nil, fmt.Errorf("unexpected fixture destination")
		}
		return (&net.Dialer{}).DialContext(c, "tcp", address)
	}}
	front := httptest.NewTLSServer(mux)
	defer front.Close()
	caPath := filepath.Join(private, "front-ca.pem")
	os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: front.Certificate().Raw}), 0600)
	configPath := filepath.Join(private, "system-push.json")
	inboxPath := filepath.Join(private, "events", "events.json")
	env := map[string]string{
		"SSL_CERT_FILE": caPath, "SSL_CERT_DIR": filepath.Join(private, "no-extra-ca"),
		"REF_SYSTEM_PUSH_ORIGIN": front.URL, "REF_PROJECT_ID": "integrated_project", "REF_APPLICATION_ID": "integrated_app",
		"REF_PACKAGE_NAME": "com.pushservice.p5e2e", "REF_SIGNING_CERT_SHA256": strings.Repeat("a", 64), "REF_PUBLIC_GRANT_URL": "https://hooks.example/enrollment/grant",
		"REF_ISSUER_KEY_FILE": filepath.Join(private, "issuer.pem"), "REF_APP_SESSION_TOKEN_FILE": filepath.Join(private, "app-session-token"), "REF_SERVICE_TOKEN_FILE": filepath.Join(private, "service-token"), "REF_ADMIN_TOKEN_FILE": filepath.Join(private, "admin-token"), "REF_WEBHOOK_SECRET_FILE": filepath.Join(private, "webhook-secret"),
		"REF_EVENT_INBOX": inboxPath, "REF_HTTP_ADDR": address, "REF_TLS_CERT": certPath, "REF_TLS_KEY": keyPath, "REF_PUBLIC_CONFIG_OUT": configPath, "REF_WEBHOOK_URL": "https://hooks.example/webhooks/delivery",
	}
	session := string(read("app-session-token"))
	appTransport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "hooks.example"}, DialContext: func(c context.Context, network, addr string) (net.Conn, error) {
		if addr != "hooks.example:443" {
			return nil, fmt.Errorf("unexpected app origin")
		}
		return (&net.Dialer{}).DialContext(c, "tcp", address)
	}}
	defer appTransport.CloseIdleConnections()
	appHTTP := &http.Client{Transport: appTransport, Timeout: 5 * time.Second}
	startReference := func(bootstrap bool) (func(), <-chan struct{}) {
		args := []string{}
		if bootstrap {
			args = append(args, "--bootstrap")
		}
		cmd := exec.Command(filepath.Join(binaries, "reference-backend"), args...)
		cmd.Env = os.Environ()
		for k, v := range env {
			if !bootstrap && (k == "REF_PUBLIC_CONFIG_OUT" || k == "REF_ADMIN_TOKEN_FILE") {
				v = ""
			}
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		// Logs contain only fixed error classifications; private inputs are never printed.
		logPath := filepath.Join(private, fmt.Sprintf("reference-%t.log", bootstrap))
		logFile, e := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		cmd.Stdout = logFile
		cmd.Stderr = logFile
		if e = cmd.Start(); e != nil {
			t.Fatal(e)
		}
		done := make(chan struct{})
		var processError error
		go func() { processError = cmd.Wait(); logFile.Close(); close(done) }()
		stopped := false
		stop := func() {
			if stopped {
				return
			}
			stopped = true
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-done:
				if processError != nil {
					t.Errorf("reference orderly exit: %v", processError)
				}
				mark("reference_stop", map[string]any{"exit_code": cmd.ProcessState.ExitCode()})
			case <-time.After(5 * time.Second):
				cmd.Process.Kill()
				<-done
				mark("reference_stop", map[string]any{"exit_code": cmd.ProcessState.ExitCode(), "forced_kill": true})
				t.Error("reference forced kill")
			}
		}
		t.Cleanup(stop)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			response, e := appHTTP.Get("https://hooks.example/healthz")
			if e == nil {
				response.Body.Close()
				if response.StatusCode == 200 {
					return stop, done
				}
			}
			select {
			case <-done:
				t.Fatalf("reference process failed: %v", processError)
			default:
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("reference readiness deadline")
		return stop, done
	}
	stopReference, _ := startReference(true)
	mark("reference_bootstrap", map[string]any{"project": "integrated_project", "application": "integrated_app", "tls_hostname_verified": true})
	appCall := func(method, path string, input any, key string, status int) []byte {
		t.Helper()
		var b []byte
		if input != nil {
			b, _ = json.Marshal(input)
		}
		r, _ := http.NewRequestWithContext(ctx, method, "https://hooks.example"+path, bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer "+session)
		r.Header.Set("Content-Type", "application/json")
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		response, e := appHTTP.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer response.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 65537))
		if response.StatusCode != status {
			t.Fatalf("reference %s expected%d actual%d", path, status, response.StatusCode)
		}
		return raw
	}
	var config, exported backend.PublicConfig
	json.Unmarshal(appCall("GET", "/configuration", nil, "", 200), &config)
	raw, e := os.ReadFile(configPath)
	if e != nil {
		t.Fatal(e)
	}
	json.Unmarshal(raw, &exported)
	if !reflect.DeepEqual(config, exported) || config.Service.APIVersion != 2 {
		t.Fatal("config mismatch")
	}
	var canonical productenrollment.Config
	if e = productenrollment.StrictJSON(raw, &canonical); e != nil || canonical.Validate() != nil {
		t.Fatal("canonical config", e)
	}
	mark("system_push_json", config)
	if dir := os.Getenv("INTEGRATED_TEST_EVIDENCE_DIR"); dir != "" {
		if e := os.WriteFile(filepath.Join(dir, "system-push.json"), raw, 0644); e != nil {
			t.Fatal(e)
		}
	}

	deviceKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub, _ := x509.MarshalPKIXPublicKey(&deviceKey.PublicKey)
	descriptor := productenrollment.Descriptor{Version: 1, RequestID: "req_integrated", ProjectID: config.Project.ID, ApplicationID: config.Application.ID, Package: config.Application.Package, Certificate: config.Application.Certificate, Provider: config.Service.Provider, PublicKey: base64.StdEncoding.EncodeToString(pub), Instance: "isolated_host_instance"}
	raw, _ = json.Marshal(descriptor)
	var signed productenrollment.SignedGrant
	json.Unmarshal(appCall("POST", "/enrollment/grant", backend.GrantRequest{RequestID: descriptor.RequestID, Digest: hash(raw)}, "", 200), &signed)
	enrollment := productenrollment.EnrollmentRequest{Descriptor: base64.RawURLEncoding.EncodeToString(raw), Grant: signed}
	coreCall := func(path string, input any) []byte {
		t.Helper()
		body, _ := json.Marshal(input)
		response, e := front.Client().Post(front.URL+path, "application/json", bytes.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		defer response.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(response.Body, 16385))
		if response.StatusCode != 200 {
			t.Fatalf("Core enrollment status%d", response.StatusCode)
		}
		return b
	}
	var challenge productenrollment.Challenge
	json.Unmarshal(coreCall("/v3/enrollment/challenge", enrollment), &challenge)
	nonce, _ := base64.StdEncoding.DecodeString(challenge.Nonce)
	digest := sha256.Sum256(nonce)
	signature, _ := ecdsa.SignASN1(rand.Reader, deviceKey, digest[:])
	enrollment.Proof = base64.StdEncoding.EncodeToString(signature)
	// Simulate completion-response loss: commit is real, recovery reuses exact proof/request.
	completed := coreCall("/v3/enrollment/complete", enrollment)
	replayed := coreCall("/v3/enrollment/complete", enrollment)
	if !bytes.Equal(completed, replayed) {
		t.Fatal("unstable receipt recovery")
	}
	var receipt productenrollment.Receipt
	json.Unmarshal(replayed, &receipt)
	if receipt.DeviceID == "" || receipt.InstallationID == "" {
		t.Fatal("missing binding")
	}
	mark("enrollment_receipt_and_response_loss_replay", map[string]any{"device_id": receipt.DeviceID, "installation_id": receipt.InstallationID, "request_id": receipt.RequestID, "same_receipt": true})
	conn, _, e := websocket.Dial(ctx, strings.Replace(front.URL, "https://", "wss://", 1)+"/v2/device/connect", &websocket.DialOptions{HTTPClient: front.Client(), Subprotocols: []string{devicegateway.SubprotocolV2}})
	if e != nil {
		t.Fatal(e)
	}
	defer conn.CloseNow()
	wsjson.Write(ctx, conn, map[string]any{"hello": map[string]any{"device_id": receipt.DeviceID, "protocol_version": 2}})
	var frame struct {
		Challenge *struct {
			Nonce string `json:"nonce"`
		} `json:"challenge"`
		Connected *struct {
			Session string `json:"session_id"`
		} `json:"connected"`
		Push *delivery.Message `json:"push_message"`
	}
	if e = wsjson.Read(ctx, conn, &frame); e != nil || frame.Challenge == nil {
		t.Fatal("V2 challenge", e)
	}
	nonce, _ = base64.StdEncoding.DecodeString(frame.Challenge.Nonce)
	digest = sha256.Sum256(nonce)
	signature, _ = ecdsa.SignASN1(rand.Reader, deviceKey, digest[:])
	wsjson.Write(ctx, conn, map[string]any{"authenticate": map[string]any{"device_id": receipt.DeviceID, "nonce": frame.Challenge.Nonce, "signature": base64.StdEncoding.EncodeToString(signature), "last_acked_sequence": 0}})
	frame.Challenge = nil
	if e = wsjson.Read(ctx, conn, &frame); e != nil || frame.Connected == nil {
		t.Fatal("V2 authentication", e)
	}
	mark("authenticated_v2", map[string]any{"session_id": frame.Connected.Session, "device_id": receipt.DeviceID})
	// No direct handoff adapter: PostgreSQL outbox publisher sends through real JetStream.
	transport, e := natstransport.Open(broker)
	if e != nil {
		t.Fatal(e)
	}
	defer transport.Close()
	nc, e := nats.Connect(broker)
	if e != nil {
		t.Fatal(e)
	}
	defer nc.Close()
	js, e := jetstream.New(nc)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = js.Stream(ctx, "PUSH_EVENTS"); e == nil {
		t.Fatal("dedicated integrated stream must be absent")
	}
	if e = transport.EnsureStream(ctx); e != nil {
		t.Fatal(e)
	}
	defer js.DeleteStream(context.Background(), "PUSH_EVENTS")
	var sent SendResult
	input := backend.SendRequest{ApplicationID: config.Application.ID, Target: backend.Target{InstallationID: receipt.InstallationID}, Notification: backend.Notification{Title: "Integrated synthetic"}, Data: map[string]string{"case": "real-jetstream"}, Priority: "normal", TTLSeconds: 300}
	first := appCall("POST", "/send", input, "integrated_send", 202)
	json.Unmarshal(first, &sent)
	if sent.Accepted != 1 {
		t.Fatal("acceptance")
	}
	if replay := appCall("POST", "/send", input, "integrated_send", 202); !bytes.Equal(first, replay) {
		t.Fatal("uncertain send changed result")
	}
	messageID := sent.Results[0].MessageID
	mark("backend_sdk_accepted", map[string]any{"message_id": messageID, "operation_id": sent.OperationID, "installation_id": receipt.InstallationID, "http_status": 202, "replay_stable": true})
	publisher := outbox.NewDispatcher(repo, transport, "integrated-outbox")
	if count, e := publisher.RunOnce(ctx); e != nil || count != 1 {
		t.Fatal("outbox publish", count, e)
	}
	stream, e := js.Stream(ctx, "PUSH_EVENTS")
	if e != nil {
		t.Fatal(e)
	}
	info, e := stream.Info(ctx)
	if e != nil || info.State.Msgs != 1 {
		t.Fatal("JetStream durable state", e)
	}
	event, e := stream.GetMsg(ctx, info.State.FirstSeq)
	if e != nil {
		t.Fatal(e)
	}
	var payload struct {
		MessageID string `json:"message_id"`
	}
	json.Unmarshal(event.Data, &payload)
	if payload.MessageID != messageID {
		t.Fatal("broker message identity")
	}
	var outboxID int64
	var publishedAt time.Time
	if e = f.pool.QueryRow(ctx, `SELECT id,published_at FROM outbox WHERE aggregate_id=$1`, messageID).Scan(&outboxID, &publishedAt); e != nil {
		t.Fatal(e)
	}
	if event.Header.Get("Nats-Msg-Id") != fmt.Sprintf("outbox-%d", outboxID) {
		t.Fatal("outbox broker correlation")
	}
	mark("jetstream_persisted", map[string]any{"stream": info.Config.Name, "storage": "FileStorage", "broker_sequence": event.Sequence, "outbox_id": outboxID, "published_at": publishedAt, "message_id": payload.MessageID})
	dispatcher := delivery.NewDistributedDispatcher("integrated-gateway", repo, repo, devicegateway.NewRegistry(), registry, transport)
	consumer, e := transport.StartDeliveryConsumer(ctx, dispatcher)
	if e != nil {
		t.Fatal(e)
	}
	defer consumer.Stop()
	frame.Connected = nil
	if e = wsjson.Read(ctx, conn, &frame); e != nil || frame.Push == nil {
		t.Fatal("broker to V2", e)
	}
	if frame.Push.MessageID != messageID || frame.Push.InstallationID != receipt.InstallationID || frame.Push.Sequence != 1 {
		t.Fatal("delivery correlation")
	}
	inboxFile := filepath.Join(private, "host-device-inbox.json")
	saved, _ := json.Marshal(frame.Push)
	file, e := os.OpenFile(inboxFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = file.Write(saved); e != nil {
		t.Fatal(e)
	}
	if e = file.Sync(); e != nil {
		t.Fatal(e)
	}
	file.Close()
	directory, e := os.Open(private)
	if e != nil {
		t.Fatal(e)
	}
	if e = directory.Sync(); e != nil {
		t.Fatal(e)
	}
	directory.Close()
	mark("host_inbox_fsynced_before_device_ack", map[string]any{"message_id": messageID, "installation_id": receipt.InstallationID, "device_id": receipt.DeviceID, "sequence": frame.Push.Sequence, "sha256": hash(saved)})
	if e = wsjson.Write(ctx, conn, map[string]any{"ack": map[string]any{"installation_id": receipt.InstallationID, "message_id": messageID, "sequence": frame.Push.Sequence}}); e != nil {
		t.Fatal(e)
	}
	var status backend.DeliveryStatus
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		json.Unmarshal(appCall("GET", "/status?message_id="+messageID, nil, "", 200), &status)
		if status.State == "acknowledged" && status.AttemptCount == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status.State != "acknowledged" || status.AttemptCount != 1 || status.DeviceAcknowledgedAt == nil || status.AppACK != "unsupported" {
		t.Fatal("terminal status", status)
	}
	mark("terminal_device_ack", status)
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	if e = f.store.DrainWebhooks(ctx, 20); e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(inboxPath)
	if e != nil {
		t.Fatal(e)
	}
	var events map[string]string
	if e = json.Unmarshal(data, &events); e != nil || len(events) != 5 {
		t.Fatal("reference durable webhook inbox", len(events), e)
	}
	var delivered int
	if e = f.pool.QueryRow(ctx, `SELECT count(*) FROM nb_webhook_tasks t JOIN nb_events e ON e.id=t.event_id WHERE e.message_id=$1 AND t.state='delivered'`, messageID).Scan(&delivered); e != nil || delivered != 5 {
		t.Fatal(delivered, e)
	}
	mark("reference_hmac_webhooks_persisted", map[string]any{"delivered": delivered, "event_ids": events, "payload": "not exported"})
	stopReference()
	stopReference, _ = startReference(false)
	mark("reference_restart_and_catalog_resume", map[string]any{"config": config.Application.ID, "event_inbox_preserved": true})
	json.Unmarshal(appCall("GET", "/status?message_id="+messageID, nil, "", 200), &status)
	if status.State != "acknowledged" {
		t.Fatal("restart lost status")
	}
	deadline = time.Now().Add(3 * time.Second)
	var pending uint64
	for time.Now().Before(deadline) {
		info, e = stream.Info(ctx)
		if e != nil {
			t.Fatal(e)
		}
		pending = info.State.Msgs
		if pending == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pending != 0 {
		t.Fatal("broker ACK missing")
	}
	mark("jetstream_handoff_acked", map[string]any{"remaining_stream_messages": pending, "device_ack_separate": true})

	// Exercise actual DB ACK-timeout authority at the configured M2 default30s.
	// No counter/time backdating or retry-policy production change is used.
	var retried SendResult
	json.Unmarshal(appCall("POST", "/send", input, "integrated_retry", 202), &retried)
	retryID := retried.Results[0].MessageID
	if count, e := publisher.RunOnce(ctx); e != nil || count != 1 {
		t.Fatal("first retry-case publish", count, e)
	}
	frame.Push = nil
	if e = wsjson.Read(ctx, conn, &frame); e != nil || frame.Push == nil {
		t.Fatal(e)
	}
	firstRetry := *frame.Push
	firstReceived := time.Now()
	if firstRetry.MessageID != retryID || firstRetry.Sequence != 2 {
		t.Fatal("retry first identity")
	}
	retryInbox := filepath.Join(private, "retry-inbox.json")
	body, _ := json.Marshal(firstRetry)
	durable, e := os.OpenFile(retryInbox, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	durable.Write(body)
	if e = durable.Sync(); e != nil {
		t.Fatal(e)
	}
	durable.Close()
	directory, e = os.Open(private)
	if e != nil {
		t.Fatal(e)
	}
	if e = directory.Sync(); e != nil {
		t.Fatal(e)
	}
	directory.Close()
	mark("retry_first_write_durable_host_inbox_ack_withheld", map[string]any{"message_id": retryID, "sequence": firstRetry.Sequence, "device_ack": "intentionally withheld", "ack_timeout_seconds": 30})
	if reserved, e := repo.RequeueAckTimedOut(ctx, 30*time.Second, 100); e != nil || reserved.Requeued != 0 {
		t.Fatal("early ACK timeout", reserved, e)
	}
	deadline = time.Now().Add(35 * time.Second)
	reservedCount := 0
	for time.Now().Before(deadline) {
		r, e := repo.RequeueAckTimedOut(ctx, 30*time.Second, 100)
		if e != nil {
			t.Fatal(e)
		}
		reservedCount += r.Requeued
		if reservedCount > 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if reservedCount != 1 {
		t.Fatal("ACK timeout never scheduled", reservedCount)
	}
	var scheduledRetryID int64
	if e = f.pool.QueryRow(ctx, `SELECT current_retry_outbox_id FROM deliveries WHERE message_id=$1`, retryID).Scan(&scheduledRetryID); e != nil {
		t.Fatal(e)
	}
	mark("db_ack_timeout_reserved", map[string]any{"message_id": retryID, "retry_outbox_id": scheduledRetryID, "elapsed_seconds": time.Since(firstReceived).Seconds()})
	if count, e := publisher.RunOnce(ctx); e != nil || count != 1 {
		t.Fatal("retry publish", count, e)
	}
	frame.Push = nil
	if e = wsjson.Read(ctx, conn, &frame); e != nil || frame.Push == nil {
		t.Fatal("retry delivery", e)
	}
	if frame.Push.MessageID != firstRetry.MessageID || frame.Push.InstallationID != firstRetry.InstallationID || frame.Push.Sequence != firstRetry.Sequence {
		t.Fatal("retry identity/sequence changed")
	}
	retained, e := os.ReadFile(retryInbox)
	if e != nil || !bytes.Equal(retained, body) {
		t.Fatal("host dedup record lost", e)
	}
	mark("repeat_delivery_host_dedup", map[string]any{"message_id": retryID, "sequence": frame.Push.Sequence, "unique_inbox_records": 1, "callback_deliveries": 2, "android_inbox": "not qualified"})
	wsjson.Write(ctx, conn, map[string]any{"ack": map[string]any{"installation_id": receipt.InstallationID, "message_id": retryID, "sequence": frame.Push.Sequence}})
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		json.Unmarshal(appCall("GET", "/status?message_id="+retryID, nil, "", 200), &status)
		if status.State == "acknowledged" && status.AttemptCount == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if status.State != "acknowledged" || status.AttemptCount != 2 {
		t.Fatal("retry terminal accounting", status)
	}
	mark("retry_terminal_ack", status)
	// TTL expiry before scheduling creates no native message/outbox and never a write.
	expiring := input
	due := time.Now().Add(time.Second)
	expiring.ScheduledAt = &due
	expiring.TTLSeconds = 1
	var expired SendResult
	json.Unmarshal(appCall("POST", "/send", expiring, "integrated_expire", 202), &expired)
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-time.After(2200 * time.Millisecond):
	}
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	json.Unmarshal(appCall("GET", "/status?message_id="+expired.Results[0].MessageID, nil, "", 200), &status)
	if status.State != "expired" || status.AttemptCount != 0 || status.Enqueued {
		t.Fatal("scheduled TTL", status)
	}
	mark("scheduled_ttl_expired_without_transport", status)
	// After >one whole30s ACK interval, the terminal rows must not schedule new retries.
	// Include this real window in the test bounds; it is not a universal concurrency proof.
	observationStart := time.Now()
	observationEnd := observationStart.Add(30 * time.Second)
	passes := 0
	for {
		after, e := repo.RequeueAckTimedOut(ctx, 30*time.Second, 100)
		passes++
		if e != nil || after.Requeued != 0 {
			t.Fatal("postACK scheduling", after, e)
		}
		remaining := time.Until(observationEnd)
		if remaining <= 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(min(5*time.Second, remaining)):
		}
	}
	mark("post_ack_bounded_observation", map[string]any{"seconds": time.Since(observationStart).Seconds(), "new_retry_reservations": 0, "ack_interval_seconds": 30, "actual_reaper_passes": passes, "reaper_interval_seconds": 5})
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	if e = f.store.DrainWebhooks(ctx, 20); e != nil {
		t.Fatal(e)
	}

	var snapshot json.RawMessage
	if e = f.pool.QueryRow(ctx, `SELECT jsonb_build_object(
 'device',(SELECT jsonb_build_object('id',id,'status',status,'next_sequence',next_sequence) FROM devices WHERE id=$1),
 'installation',(SELECT jsonb_build_object('id',id,'project_id',project_id,'application_id',application_id,'device_id',device_id,'status',status,'v1_next_sequence',next_sequence) FROM installations WHERE id=$2),
 'deliveries',(SELECT jsonb_agg(jsonb_build_object('message_id',d.message_id,'installation_id',d.installation_id,'device_id',d.device_id,'sequence',d.sequence,'status',d.status,'attempt_count',d.attempt_count,'sent_at',d.sent_at,'last_attempt_at',d.last_attempt_at,'acknowledged_at',d.acknowledged_at,'current_retry_outbox_id',d.current_retry_outbox_id,'retry_clock_at',d.retry_clock_at) ORDER BY d.message_id) FROM deliveries d JOIN nb_messages n ON n.id=d.message_id WHERE n.project_id=$3),
 'outbox',(SELECT jsonb_agg(jsonb_build_object('id',o.id,'message_id',o.aggregate_id,'event_type',o.event_type,'attempt_count',o.attempt_count,'created_at',o.created_at,'published_at',o.published_at) ORDER BY o.id) FROM outbox o JOIN nb_messages n ON n.id=o.aggregate_id WHERE n.project_id=$3),
 'scheduled_expired',(SELECT jsonb_build_object('message_id',id,'state',state,'expires_at',expires_at,'native_rows',(SELECT count(*)FROM messages m WHERE m.id=n.id)) FROM nb_messages n WHERE n.id=$4)
 )`, receipt.DeviceID, receipt.InstallationID, config.Project.ID, expired.Results[0].MessageID).Scan(&snapshot); e != nil {
		t.Fatal(e)
	}
	mark("authoritative_post_ack_db_snapshot", snapshot)
	consumerState, e := stream.Consumer(ctx, "GATEWAY_DELIVERY_MVP")
	if e != nil {
		t.Fatal(e)
	}
	ci, e := consumerState.Info(ctx)
	if e != nil || ci.NumAckPending != 0 {
		t.Fatal("consumer pending", e)
	}
	mark("final_jetstream_consumer_state", map[string]any{"delivered_stream_sequence": ci.Delivered.Stream, "ack_floor_stream_sequence": ci.AckFloor.Stream, "num_ack_pending": ci.NumAckPending, "num_redelivered": ci.NumRedelivered})
	stopReference()
	evidence["verdict"] = "PASS"
	t.Log("integrated PASS: CLI bootstrap → config → real reference HTTPS grant/process → enrollment/replay → PostgreSQL/outbox → JetStream FileStorage → Gateway → V2 host client → fsynced host inbox → Device ACK → terminal status → HMAC webhook → reference restart; App ACK unsupported")
}

func integratedCertificate(t *testing.T, dir, host string) (string, string, *x509.CertPool) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	der, e := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	cert, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	certPath, keyPath := filepath.Join(dir, "reference-cert.pem"), filepath.Join(dir, "reference-key.pem")
	private, _ := x509.MarshalPKCS8PrivateKey(key)
	if e = os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0600); e != nil {
		t.Fatal(e)
	}
	return certPath, keyPath, roots
}
