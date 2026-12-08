// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"log"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"pushservice/internal/core"
	"pushservice/internal/deviceauth"
	"pushservice/internal/memory"
	"pushservice/internal/presence"
)

func TestV2AuthenticatedSessionLogsTerminationReason(t *testing.T) {
	var output synchronizedLogBuffer
	previousOutput := log.Writer()
	previousFlags := log.Flags()
	previousPrefix := log.Prefix()
	log.SetOutput(&output)
	log.SetFlags(0)
	log.SetPrefix("")
	t.Cleanup(func() {
		log.SetOutput(previousOutput)
		log.SetFlags(previousFlags)
		log.SetPrefix(previousPrefix)
	})

	server, privateKey, _, handler := testServerV2(t, nil)
	handler.gatewayID = "gateway-test"
	configureTestHeartbeat(t, handler, time.Hour)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	connection := authenticateV2(t, ctx, server.URL, privateKey)
	connection.CloseNow()

	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(output.String(), "protocol_v2_session_closed") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	entry := output.String()
	if strings.Count(entry, "protocol_v2_session_closed") != 1 ||
		!strings.Contains(entry, `device_id="device-1"`) ||
		!strings.Contains(entry, `gateway_id="gateway-test"`) ||
		!strings.Contains(entry, "duration_ms=") ||
		!strings.Contains(entry, "error=") {
		t.Fatalf("unexpected session termination log: %q", entry)
	}
	for _, forbidden := range []string{"nonce", "signature", "public_key", "payload", "data="} {
		if strings.Contains(entry, forbidden) {
			t.Fatalf("session termination log contains forbidden field %q: %q", forbidden, entry)
		}
	}
}

func TestV2DeviceSessionRoutesMultipleInstallationsAndStrictAck(t *testing.T) {
	events := &recordedDeviceDeliveryEvents{acks: make(chan ackFrameV2, 1), deviceIDs: make(chan string, 1)}
	server, privateKey, registry, handler := testServerV2(t, events)
	configureTestHeartbeat(t, handler, time.Hour)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	connection := authenticateV2(t, ctx, server.URL, privateKey)
	defer connection.CloseNow()
	for index, installationID := range []string{"installation-a", "installation-b"} {
		messageID := "message-" + installationID
		if err := registry.Deliver(ctx, "device-1", PushMessage{
			MessageID: messageID, Sequence: uint64(index + 1), InstallationID: installationID,
			ExpiresAtMS: time.Now().Add(time.Hour).UnixMilli(), Priority: "high",
		}); err != nil {
			t.Fatal(err)
		}
		var delivered serverFrame
		if err := wsjson.Read(ctx, connection, &delivered); err != nil {
			t.Fatal(err)
		}
		if delivered.PushMessage == nil || delivered.PushMessage.MessageID != messageID ||
			delivered.PushMessage.InstallationID != installationID || delivered.PushMessage.Priority != "high" {
			t.Fatalf("unexpected v2 delivery %#v", delivered)
		}
	}

	if err := wsjson.Write(ctx, connection, clientFrameV2{Ack: &ackFrameV2{
		InstallationID: "installation-b", MessageID: "message-installation-b", Sequence: 2,
	}}); err != nil {
		t.Fatal(err)
	}
	select {
	case ack := <-events.acks:
		if ack.InstallationID != "installation-b" || ack.MessageID != "message-installation-b" || ack.Sequence != 2 {
			t.Fatalf("unexpected strict ack %#v", ack)
		}
		if deviceID := <-events.deviceIDs; deviceID != "device-1" {
			t.Fatalf("unexpected ack device %q", deviceID)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestV2AuthenticatedTrafficSuppressesNextHeartbeat(t *testing.T) {
	server, privateKey, registry, handler := testServerV2(t, nil)
	configureTestHeartbeat(t, handler, 300*time.Millisecond)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	connection := authenticateV2(t, ctx, server.URL, privateKey)
	defer connection.CloseNow()
	time.Sleep(200 * time.Millisecond)
	if err := registry.Deliver(ctx, "device-1", PushMessage{
		MessageID: "heartbeat-suppressor", Sequence: 1, InstallationID: "installation-a",
		ExpiresAtMS: time.Now().Add(time.Hour).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	var delivered serverFrame
	if err := wsjson.Read(ctx, connection, &delivered); err != nil {
		t.Fatal(err)
	}
	if delivered.PushMessage == nil {
		t.Fatalf("expected push traffic, got %#v", delivered)
	}

	// Without suppression the original heartbeat would arrive inside this window.
	readCtx, readCancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	defer readCancel()
	var early serverFrame
	if err := wsjson.Read(readCtx, connection, &early); err == nil {
		t.Fatalf("authenticated push traffic did not suppress heartbeat: %#v", early)
	}
}

func TestV2SecondConnectionReplacesDeviceSession(t *testing.T) {
	server, privateKey, registry, handler := testServerV2(t, nil)
	configureTestHeartbeat(t, handler, time.Hour)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	first := authenticateV2(t, ctx, server.URL, privateKey)
	defer first.CloseNow()
	second := authenticateV2(t, ctx, server.URL, privateKey)
	defer second.CloseNow()

	if err := registry.Deliver(ctx, "device-1", PushMessage{
		MessageID: "replacement-message", Sequence: 3, InstallationID: "installation-a",
		ExpiresAtMS: time.Now().Add(time.Hour).UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	var delivered serverFrame
	if err := wsjson.Read(ctx, second, &delivered); err != nil {
		t.Fatal(err)
	}
	if delivered.PushMessage == nil || delivered.PushMessage.MessageID != "replacement-message" {
		t.Fatalf("replacement session did not receive delivery: %#v", delivered)
	}
}

func TestV2DistributedPresenceLifecycle(t *testing.T) {
	store := &recordingPresenceStore{
		acquired: make(chan presence.Record, 1), renewed: make(chan presence.Record, 1),
		released: make(chan presence.Record, 1),
	}
	server, privateKey, _, handler := testServerV2(t, nil)
	handler.presenceStore = store
	handler.gatewayID = "gateway-a"
	handler.leaseTTL = 40 * time.Millisecond
	configureTestHeartbeat(t, handler, time.Hour)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	connection := authenticateV2(t, ctx, server.URL, privateKey)
	acquired := <-store.acquired
	if acquired.DeviceID != "device-1" || acquired.GatewayID != "gateway-a" || acquired.SessionID == "" {
		t.Fatalf("unexpected acquired presence %#v", acquired)
	}
	select {
	case renewed := <-store.renewed:
		if renewed.SessionID != acquired.SessionID {
			t.Fatalf("renewed wrong session %#v", renewed)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	connection.CloseNow()
	select {
	case released := <-store.released:
		if released.SessionID != acquired.SessionID {
			t.Fatalf("released wrong session %#v", released)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestV2HandshakeRejectsInvalidSignature(t *testing.T) {
	server, _, _, _ := testServerV2(t, nil)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	connection, _, err := websocket.Dial(ctx, websocketURL(server.URL), &websocket.DialOptions{Subprotocols: []string{SubprotocolV2}})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.CloseNow()
	if err := wsjson.Write(ctx, connection, clientFrameV2{Hello: &helloFrameV2{
		DeviceID: "device-1", ProtocolVersion: ProtocolVersionV2,
	}}); err != nil {
		t.Fatal(err)
	}
	var challenge serverFrame
	if err := wsjson.Read(ctx, connection, &challenge); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, connection, clientFrameV2{Authenticate: &authenticateFrameV2{
		DeviceID: "device-1", Nonce: challenge.Challenge.Nonce,
		Signature: base64.StdEncoding.EncodeToString([]byte("invalid")),
	}}); err != nil {
		t.Fatal(err)
	}
	var rejected serverFrame
	if err := wsjson.Read(ctx, connection, &rejected); err != nil {
		t.Fatal(err)
	}
	if rejected.Error == nil || rejected.Error.Code != "authentication_failed" {
		t.Fatalf("expected authentication failure, got %#v", rejected)
	}
}

type recordedDeviceDeliveryEvents struct {
	acks      chan ackFrameV2
	deviceIDs chan string
}

type recordingPresenceStore struct {
	acquired chan presence.Record
	renewed  chan presence.Record
	released chan presence.Record
}

func (s *recordingPresenceStore) Acquire(
	_ context.Context, deviceID, gatewayID, sessionID string, now time.Time, ttl time.Duration,
) (presence.Record, error) {
	record := presence.Record{
		DeviceID: deviceID, GatewayID: gatewayID, SessionID: sessionID, LeaseExpiresAt: now.Add(ttl),
	}
	s.acquired <- record
	return record, nil
}

func (s *recordingPresenceStore) Renew(
	_ context.Context, deviceID, gatewayID, sessionID string, now time.Time, ttl time.Duration,
) (presence.Record, error) {
	record := presence.Record{
		DeviceID: deviceID, GatewayID: gatewayID, SessionID: sessionID, LeaseExpiresAt: now.Add(ttl),
	}
	s.renewed <- record
	return record, nil
}

func (s *recordingPresenceStore) Release(_ context.Context, deviceID, gatewayID, sessionID string) error {
	s.released <- presence.Record{DeviceID: deviceID, GatewayID: gatewayID, SessionID: sessionID}
	return nil
}

func (s *recordingPresenceStore) Active(context.Context, string, time.Time) (presence.Record, error) {
	return presence.Record{}, core.ErrNotFound
}

func (e *recordedDeviceDeliveryEvents) AcknowledgeForDevice(
	_ context.Context, deviceID, installationID, messageID string, sequence uint64,
) error {
	e.deviceIDs <- deviceID
	e.acks <- ackFrameV2{InstallationID: installationID, MessageID: messageID, Sequence: sequence}
	return nil
}

func testServerV2(t *testing.T, events DeviceDeliveryEvents) (*httptest.Server, *ecdsa.PrivateKey, *Registry, *HandlerV2) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	repository := memory.NewRepository()
	now := time.Now().UTC()
	if err := repository.CreateDevice(context.Background(), core.Device{
		ID: "device-1", PublicKey: base64.StdEncoding.EncodeToString(publicKey),
		Status: "active", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry()
	handler := NewV2(deviceauth.NewDeviceAuthenticator(repository, time.Minute), registry, events)
	return httptest.NewServer(handler), privateKey, registry, handler
}

func authenticateV2(t *testing.T, ctx context.Context, serverURL string, privateKey *ecdsa.PrivateKey) *websocket.Conn {
	t.Helper()
	connection, _, err := websocket.Dial(ctx, websocketURL(serverURL), &websocket.DialOptions{Subprotocols: []string{SubprotocolV2}})
	if err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, connection, clientFrameV2{Hello: &helloFrameV2{
		DeviceID: "device-1", ProtocolVersion: ProtocolVersionV2,
	}}); err != nil {
		t.Fatal(err)
	}
	var challenge serverFrame
	if err := wsjson.Read(ctx, connection, &challenge); err != nil {
		t.Fatal(err)
	}
	nonce, err := base64.StdEncoding.DecodeString(challenge.Challenge.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, connection, clientFrameV2{Authenticate: &authenticateFrameV2{
		DeviceID: "device-1", Nonce: challenge.Challenge.Nonce,
		Signature: base64.StdEncoding.EncodeToString(signChallenge(t, privateKey, nonce)),
	}}); err != nil {
		t.Fatal(err)
	}
	var connected serverFrame
	if err := wsjson.Read(ctx, connection, &connected); err != nil {
		t.Fatal(err)
	}
	if connected.Connected == nil {
		t.Fatalf("expected connected frame, got %#v", connected)
	}
	policy := connected.Connected
	if policy.HeartbeatPolicyVersion <= 0 || policy.HeartbeatMinIntervalMS <= 0 ||
		policy.HeartbeatRecommendedIntervalMS < policy.HeartbeatMinIntervalMS ||
		policy.HeartbeatMaxIntervalMS < policy.HeartbeatRecommendedIntervalMS ||
		policy.HeartbeatIntervalMS != policy.HeartbeatRecommendedIntervalMS {
		t.Fatalf("invalid negotiated heartbeat policy %#v", policy)
	}
	return connection
}

func configureTestHeartbeat(t *testing.T, handler *HandlerV2, interval time.Duration) {
	t.Helper()
	if err := handler.ConfigureHeartbeat(interval, interval, interval, 1); err != nil {
		t.Fatal(err)
	}
}
