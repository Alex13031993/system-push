// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"pushservice/internal/delivery"
)

type v1ClaimSpy struct{ claims chan int64 }

func (s *v1ClaimSpy) ClaimInstallationWrite(_ context.Context, _, _ string, _ uint64, retryID int64) (bool, error) {
	s.claims <- retryID
	return false, nil
}
func (s *v1ClaimSpy) MarkInstallationAttempt(context.Context, string, string, uint64) error {
	return errors.New("unexpected accounting")
}

func TestV1SessionWriterReceivesInternalRetryIdentity(t *testing.T) {
	server, privateKey, registry, handler := testServer(t)
	defer server.Close()
	spy := &v1ClaimSpy{claims: make(chan int64, 1)}
	handler.ConfigureInstallationWriteStore(spy)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	connection, _, err := websocket.Dial(ctx, websocketURL(server.URL), &websocket.DialOptions{Subprotocols: []string{Subprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.CloseNow()
	if err := wsjson.Write(ctx, connection, clientFrame{Hello: &helloFrame{InstallationID: "installation-1", ProtocolVersion: ProtocolVersion}}); err != nil {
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
	if connected.Connected == nil {
		t.Fatal("v1 connection not established")
	}
	if err := registry.Deliver(ctx, "installation-1", delivery.Message{MessageID: "retry", Sequence: 7, RetryOutboxID: 42}); err != nil {
		t.Fatal(err)
	}
	select {
	case retryID := <-spy.claims:
		if retryID != 42 {
			t.Fatalf("writer received retry identity %d", retryID)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	readCtx, stopRead := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stopRead()
	var frame serverFrame
	if err := wsjson.Read(readCtx, connection, &frame); err == nil {
		t.Fatalf("rejected retry was written: %#v", frame)
	}
}

type installationWriterStub struct {
	allow            bool
	claims, attempts int
	retryID          int64
}

func (s *installationWriterStub) ClaimInstallationWrite(_ context.Context, _, _ string, _ uint64, retryID int64) (bool, error) {
	s.claims++
	s.retryID = retryID
	return s.allow, nil
}
func (s *installationWriterStub) MarkInstallationAttempt(context.Context, string, string, uint64) error {
	s.attempts++
	return nil
}

func TestV1WriterFenceAndPhysicalAccounting(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		retryID                  int64
		allow                    bool
		writeErr                 error
		wantWrites, wantAttempts int
	}{
		{"initial success", 0, true, nil, 1, 1},
		{"initial failure", 0, true, errors.New("write failed"), 1, 0},
		{"retry success", 42, true, nil, 1, 1},
		{"retry failure", 42, true, errors.New("write failed"), 1, 0},
		{"rejected retry", 42, false, nil, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &installationWriterStub{allow: tc.allow}
			h := &Handler{writeStore: store}
			frame := serverFrame{PushMessage: &delivery.Message{
				MessageID: "m", Sequence: 7, RetryOutboxID: tc.retryID,
			}}
			writes := 0
			written, err := h.writeInstallationFrame(context.Background(), nil, "installation", frame,
				func(context.Context, *websocket.Conn, serverFrame) error {
					writes++
					return tc.writeErr
				})
			if !errors.Is(err, tc.writeErr) || written != (tc.allow && tc.writeErr == nil) ||
				store.claims != 1 || store.retryID != tc.retryID ||
				writes != tc.wantWrites || store.attempts != tc.wantAttempts {
				t.Fatalf("written=%v err=%v claims=%d retry=%d writes=%d attempts=%d",
					written, err, store.claims, store.retryID, writes, store.attempts)
			}
		})
	}
}
