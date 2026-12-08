// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"pushservice/internal/core"
	"pushservice/internal/deviceauth"
	"pushservice/internal/memory"
)

func TestAuthenticatedHandshake(t *testing.T) {
	events := &recordedDeliveryEvents{acks: make(chan ackFrame, 1)}
	server, privateKey, registry, handler := testServer(t, events)
	handler.heartbeat = 20 * time.Millisecond
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	connection, _, err := websocket.Dial(ctx, websocketURL(server.URL), &websocket.DialOptions{Subprotocols: []string{Subprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.CloseNow()
	if err := wsjson.Write(ctx, connection, clientFrame{Hello: &helloFrame{
		InstallationID: "installation-1", ProtocolVersion: ProtocolVersion,
	}}); err != nil {
		t.Fatal(err)
	}
	var challenge serverFrame
	if err := wsjson.Read(ctx, connection, &challenge); err != nil {
		t.Fatal(err)
	}
	if challenge.Challenge == nil {
		t.Fatalf("expected challenge, got %#v", challenge)
	}
	nonce, err := base64.StdEncoding.DecodeString(challenge.Challenge.Nonce)
	if err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, connection, clientFrame{Authenticate: &authenticateFrame{
		InstallationID: "installation-1", Nonce: challenge.Challenge.Nonce,
		Signature: base64.StdEncoding.EncodeToString(signChallenge(t, privateKey, nonce)),
	}}); err != nil {
		t.Fatal(err)
	}
	var connected serverFrame
	if err := wsjson.Read(ctx, connection, &connected); err != nil {
		t.Fatal(err)
	}
	if connected.Connected == nil || !strings.HasPrefix(connected.Connected.SessionID, "ses_") {
		t.Fatalf("expected connected frame, got %#v", connected)
	}
	if err := registry.Deliver(ctx, "installation-1", PushMessage{
		MessageID: "message-1", Sequence: 1, ExpiresAtMS: time.Now().Add(time.Hour).UnixMilli(),
		Data: map[string]string{"order_id": "842"},
	}); err != nil {
		t.Fatal(err)
	}
	var delivered serverFrame
	if err := wsjson.Read(ctx, connection, &delivered); err != nil {
		t.Fatal(err)
	}
	if delivered.PushMessage == nil || delivered.PushMessage.MessageID != "message-1" {
		t.Fatalf("expected push message, got %#v", delivered)
	}
	if err := wsjson.Write(ctx, connection, clientFrame{Ack: &ackFrame{MessageID: "message-1", Sequence: 1}}); err != nil {
		t.Fatal(err)
	}
	select {
	case ack := <-events.acks:
		if ack.MessageID != "message-1" || ack.Sequence != 1 {
			t.Fatalf("unexpected ack %#v", ack)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var ping serverFrame
	if err := wsjson.Read(ctx, connection, &ping); err != nil {
		t.Fatal(err)
	}
	if ping.Ping == nil {
		t.Fatalf("expected heartbeat ping, got %#v", ping)
	}
	if err := wsjson.Write(ctx, connection, clientFrame{Pong: &pongFrame{ID: ping.Ping.ID}}); err != nil {
		t.Fatal(err)
	}
	var nextPing serverFrame
	if err := wsjson.Read(ctx, connection, &nextPing); err != nil {
		t.Fatal(err)
	}
	if nextPing.Ping == nil || nextPing.Ping.ID <= ping.Ping.ID {
		t.Fatalf("expected next heartbeat after pong, got %#v", nextPing)
	}
}

func TestHandshakeRejectsInvalidSignature(t *testing.T) {
	server, _, _, _ := testServer(t)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	connection, _, err := websocket.Dial(ctx, websocketURL(server.URL), &websocket.DialOptions{Subprotocols: []string{Subprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.CloseNow()
	if err := wsjson.Write(ctx, connection, clientFrame{Hello: &helloFrame{
		InstallationID: "installation-1", ProtocolVersion: ProtocolVersion,
	}}); err != nil {
		t.Fatal(err)
	}
	var challenge serverFrame
	if err := wsjson.Read(ctx, connection, &challenge); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, connection, clientFrame{Authenticate: &authenticateFrame{
		InstallationID: "installation-1", Nonce: challenge.Challenge.Nonce,
		Signature: base64.StdEncoding.EncodeToString([]byte("invalid-signature")),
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

type recordedDeliveryEvents struct {
	acks chan ackFrame
}

func (e *recordedDeliveryEvents) Acknowledge(_ context.Context, _ string, messageID string, sequence uint64) error {
	e.acks <- ackFrame{MessageID: messageID, Sequence: sequence}
	return nil
}

func testServer(t *testing.T, events ...DeliveryEvents) (*httptest.Server, *ecdsa.PrivateKey, *Registry, *Handler) {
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
	if err := repository.CreateInstallation(context.Background(), core.Installation{
		ID: "installation-1", ProjectID: "project-1", ApplicationID: "com.example",
		PublicKey: base64.StdEncoding.EncodeToString(publicKey), Status: "active",
	}); err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry()
	var deliveryEvents DeliveryEvents
	if len(events) > 0 {
		deliveryEvents = events[0]
	}
	handler := New(deviceauth.New(repository, time.Minute), registry, deliveryEvents)
	return httptest.NewServer(handler), privateKey, registry, handler
}

func signChallenge(t *testing.T, privateKey *ecdsa.PrivateKey, challenge []byte) []byte {
	t.Helper()
	digest := sha256.Sum256(challenge)
	signature, err := ecdsa.SignASN1(rand.Reader, privateKey, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signature
}

func websocketURL(serverURL string) string {
	return "ws" + strings.TrimPrefix(serverURL, "http")
}
