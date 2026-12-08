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
	"encoding/base64"
	"encoding/json"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"pushservice/internal/delivery"
	"pushservice/internal/deviceauth"
	"pushservice/internal/devicegateway"
	"pushservice/internal/outbox"
	"pushservice/internal/postgres"
	"pushservice/internal/productenrollment"
	"pushservice/internal/referencebackend"
	"pushservice/sdk/backend"
	"strings"
	"testing"
	"time"
)

type localHandoff struct {
	dispatcher *delivery.DistributedDispatcher
}

func (p localHandoff) Publish(ctx context.Context, event outbox.Event) error {
	return p.dispatcher.Handle(ctx, event.Payload)
}

// This is a functional Android enrollment/inbox model on a host. It is not the installed
// firmware, a hardware Keystore test, an App ACK proof or a JetStream qualification.
func TestJointReferenceBackendSDKEnrollmentV2AndDurableACK(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg := f.pool.Config()
	uri, _ := url.Parse(cfg.ConnString())
	query := uri.Query()
	query.Set("search_path", cfg.ConnConfig.RuntimeParams["search_path"])
	query.Set("pool_max_conns", "8")
	uri.RawQuery = query.Encode()
	repo, e := postgres.Open(ctx, uri.String())
	if e != nil {
		t.Fatal(e)
	}
	defer repo.Close()
	registry := devicegateway.NewRegistry()
	gateway := devicegateway.NewV2Distributed(deviceauth.NewDeviceAuthenticator(repo, 30*time.Second), registry, repo, repo, "joint-gateway", 45*time.Second)
	gateway.ConfigureDeviceWriteStore(repo)
	mux := http.NewServeMux()
	mux.Handle("/v4/", f.handler)
	mux.Handle("/v3/", &productenrollment.Handler{Store: f.enroll, AdminToken: f.admin})
	mux.Handle("/v2/device/connect", gateway)
	front := httptest.NewTLSServer(mux)
	defer front.Close()
	management, _ := backend.NewAPI(backend.APIConfig{Endpoint: front.URL, Credential: f.admin, HTTP: front.Client()})
	token, tokenHash, _ := backend.NewServiceCredential()
	client, _ := backend.NewAPI(backend.APIConfig{Endpoint: front.URL, Credential: token, HTTP: front.Client()})
	app := "joint_app"
	session := strings.Repeat("j", 40)
	secret := bytes.Repeat([]byte{5}, 32)
	inbox, e := referencebackend.OpenInbox(filepath.Join(t.TempDir(), "private", "events.json"), 100)
	if e != nil {
		t.Fatal(e)
	}
	reference := &referencebackend.Handler{API: client, ProjectID: f.project, ApplicationID: app, SessionToken: session, Issuer: backend.GrantIssuer{ProjectID: f.project, ApplicationID: app, ProviderID: "native-default", Key: f.issuer}, WebhookSecret: secret, Inbox: inbox}
	destination, roots := localHookTLS(t, reference)
	resolver := &fixedResolver{}
	resolver.set("8.8.8.8")
	f.store.Policy = &OutboundPolicy{Resolver: resolver, roots: roots, dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "8.8.8.8:443" {
			t.Error("unqualified destination")
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", destination.Listener.Addr().String())
	}}
	if _, e = management.CreateApplication(ctx, f.project, backend.ApplicationCreate{ID: app, Package: "com.test.joint", Certificate: strings.Repeat("a", 64), Provider: "native-default", GrantEndpoint: "https://hooks.example/enrollment/grant"}, "joint_app"); e != nil {
		t.Fatal(e)
	}
	if _, e = management.CreateCredential(ctx, f.project, backend.CredentialRequest{ApplicationID: app, TokenHash: tokenHash, Capabilities: []string{"application.read", "message.send", "message.read", "installation.read", "webhook.manage", "webhook.read", "event.read"}}, "joint_credential"); e != nil {
		t.Fatal(e)
	}
	appTransport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "hooks.example"}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "hooks.example:443" {
			t.Error("model app unexpected origin")
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", destination.Listener.Addr().String())
	}}
	defer appTransport.CloseIdleConnections()
	appHTTP := &http.Client{Transport: appTransport, Timeout: 5 * time.Second}
	appCall := func(method, path string, input any, key string, status int) []byte {
		t.Helper()
		var body []byte
		if input != nil {
			body, _ = json.Marshal(input)
		}
		r, _ := http.NewRequestWithContext(ctx, method, "https://hooks.example"+path, bytes.NewReader(body))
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
			t.Fatalf("reference %s expected%d got%d %s", path, status, response.StatusCode, raw)
		}
		return raw
	}
	var config backend.PublicConfig
	json.Unmarshal(appCall("GET", "/configuration", nil, "", 200), &config)
	if config.Application.ID != app || config.Service.APIVersion != 2 {
		t.Fatal("Android config incompatible")
	}
	// The model owns the device key; the reference backend/SDK never receives that key.
	deviceKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	pub, _ := x509.MarshalPKIXPublicKey(&deviceKey.PublicKey)
	descriptor := productenrollment.Descriptor{Version: 1, RequestID: "req_joint", ProjectID: f.project, ApplicationID: app, Package: "com.test.joint", Certificate: strings.Repeat("a", 64), Provider: "native-default", PublicKey: base64.StdEncoding.EncodeToString(pub), Instance: "fresh_model_instance"}
	descriptorRaw, _ := json.Marshal(descriptor)
	var grant backend.SignedGrant
	json.Unmarshal(appCall("POST", "/enrollment/grant", backend.GrantRequest{RequestID: descriptor.RequestID, Digest: hash(descriptorRaw)}, "", 200), &grant)
	grantRaw, _ := json.Marshal(grant)
	var signed productenrollment.SignedGrant
	json.Unmarshal(grantRaw, &signed)
	enroll := productenrollment.EnrollmentRequest{Descriptor: base64.RawURLEncoding.EncodeToString(descriptorRaw), Grant: signed}
	coreCall := func(path string, input any) []byte {
		t.Helper()
		raw, _ := json.Marshal(input)
		response, e := front.Client().Post(front.URL+path, "application/json", bytes.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(response.Body, 16385))
		if response.StatusCode != 200 {
			t.Fatalf("core enrollment %d %s", response.StatusCode, body)
		}
		return body
	}
	var challenge productenrollment.Challenge
	json.Unmarshal(coreCall("/v3/enrollment/challenge", enroll), &challenge)
	nonce, _ := base64.StdEncoding.DecodeString(challenge.Nonce)
	digest := sha256.Sum256(nonce)
	signature, _ := ecdsa.SignASN1(rand.Reader, deviceKey, digest[:])
	enroll.Proof = base64.StdEncoding.EncodeToString(signature)
	var receipt productenrollment.Receipt
	json.Unmarshal(coreCall("/v3/enrollment/complete", enroll), &receipt)
	if receipt.InstallationID == "" {
		t.Fatal("enrollment incomplete")
	}
	conn, _, e := websocket.Dial(ctx, strings.Replace(front.URL, "https://", "wss://", 1)+"/v2/device/connect", &websocket.DialOptions{HTTPClient: front.Client(), Subprotocols: []string{devicegateway.SubprotocolV2}})
	if e != nil {
		t.Fatal(e)
	}
	defer conn.CloseNow()
	if e = wsjson.Write(ctx, conn, map[string]any{"hello": map[string]any{"device_id": receipt.DeviceID, "protocol_version": 2}}); e != nil {
		t.Fatal(e)
	}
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
	if e = wsjson.Write(ctx, conn, map[string]any{"authenticate": map[string]any{"device_id": receipt.DeviceID, "nonce": frame.Challenge.Nonce, "signature": base64.StdEncoding.EncodeToString(signature), "last_acked_sequence": 0}}); e != nil {
		t.Fatal(e)
	}
	frame.Challenge = nil
	if e = wsjson.Read(ctx, conn, &frame); e != nil || frame.Connected == nil {
		t.Fatal("authenticated connection", e)
	}
	hook, e := client.CreateWebhook(ctx, f.project, backend.WebhookRequest{ApplicationID: app, URL: "https://hooks.example/webhooks/delivery", Secret: base64.RawURLEncoding.EncodeToString(secret)}, "joint_webhook")
	if e != nil {
		t.Fatal(e)
	}
	var sent SendResult
	json.Unmarshal(appCall("POST", "/send", backend.SendRequest{ApplicationID: app, Target: backend.Target{InstallationID: receipt.InstallationID}, Data: map[string]string{"synthetic": "joint-reference"}, Priority: "normal", TTLSeconds: 300}, "joint_first_message", 202), &sent)
	if sent.Accepted != 1 {
		t.Fatal(sent)
	}
	dispatcher := delivery.NewDistributedDispatcher("joint-gateway", repo, repo, devicegateway.NewRegistry(), registry, nil)
	published, e := outbox.NewDispatcher(repo, localHandoff{dispatcher}, "joint-outbox").RunOnce(ctx)
	if e != nil || published != 1 {
		t.Fatal("outbox handoff", published, e)
	}
	frame.Connected = nil
	if e = wsjson.Read(ctx, conn, &frame); e != nil || frame.Push == nil {
		t.Fatal("V2 delivery", e)
	}
	if frame.Push.MessageID != sent.Results[0].MessageID || frame.Push.InstallationID != receipt.InstallationID || frame.Push.Sequence != 1 {
		t.Fatal("identity/sequence mismatch")
	}
	// fsync the modeled device inbox before the actual Device ACK frame.
	saved, _ := json.Marshal(frame.Push)
	file, e := os.OpenFile(filepath.Join(t.TempDir(), "model-device-inbox.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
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
	if e = wsjson.Write(ctx, conn, map[string]any{"ack": map[string]any{"installation_id": frame.Push.InstallationID, "message_id": frame.Push.MessageID, "sequence": frame.Push.Sequence}}); e != nil {
		t.Fatal(e)
	}
	var status backend.DeliveryStatus
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		json.Unmarshal(appCall("GET", "/status?message_id="+sent.Results[0].MessageID, nil, "", 200), &status)
		if status.DeviceAcknowledgedAt != nil && status.AttemptCount == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status.State != "acknowledged" || status.AttemptCount != 1 || status.DeviceAcknowledgedAt == nil || status.AppACK != "unsupported" {
		t.Fatal("terminal model delivery", status)
	}
	if e = f.store.Advance(ctx, 100); e != nil {
		t.Fatal(e)
	}
	if e = f.store.DrainWebhooks(ctx, 20); e != nil {
		t.Fatal(e)
	}
	tasks, e := client.WebhookDeliveries(ctx, f.project, hook.ID, backend.ListOptions{})
	if e != nil || len(tasks.Items) != 5 {
		t.Fatal("delivery events", tasks, e)
	}
	for _, task := range tasks.Items {
		if task.State != "delivered" {
			t.Fatal(task)
		}
	}
	t.Log("joint scope PASS: public config → app grant → device PoP enrollment → authenticated V2 → durable message/outbox → fsynced model inbox → Device ACK → HMAC webhooks; App ACK unsupported; no JetStream/physical claim")
}
