// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"pushservice/internal/delivery"
)

type writerStoreStub struct {
	allow    bool
	claims   int
	attempts int
	claimFn  func() bool
}

func (s *writerStoreStub) ClaimDeviceWrite(context.Context, string, string, string, uint64, int64) (bool, error) {
	s.claims++
	if s.claimFn != nil {
		return s.claimFn(), nil
	}
	return s.allow, nil
}

func (s *writerStoreStub) MarkDeviceAttempt(context.Context, string, string, uint64) error {
	s.attempts++
	return nil
}

func TestV2WriterValidatesBeforeWriteAndCountsOnlySuccess(t *testing.T) {
	frame := serverFrame{PushMessage: &delivery.Message{
		MessageID: "message-1", InstallationID: "installation-1", Sequence: 7,
		RetryOutboxID: 42,
	}}
	for _, test := range []struct {
		name         string
		allow        bool
		writeErr     error
		wantWrites   int
		wantAttempts int
	}{
		{name: "acknowledged expired or stale frame", wantWrites: 0, wantAttempts: 0},
		{name: "failed socket write", allow: true, writeErr: errors.New("socket failure"), wantWrites: 1, wantAttempts: 0},
		{name: "successful retry write", allow: true, wantWrites: 1, wantAttempts: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &writerStoreStub{allow: test.allow}
			handler := &HandlerV2{writeStore: store}
			writes := 0
			written, err := handler.writeDeviceFrame(context.Background(), nil, "device-1", frame,
				func(context.Context, *websocket.Conn, serverFrame) error {
					writes++
					return test.writeErr
				})
			if !errors.Is(err, test.writeErr) || written != (test.allow && test.writeErr == nil) {
				t.Fatalf("written=%v err=%v", written, err)
			}
			if store.claims != 1 || writes != test.wantWrites || store.attempts != test.wantAttempts {
				t.Fatalf("claims=%d writes=%d attempts=%d", store.claims, writes, store.attempts)
			}
		})
	}
}

func TestV2WriterAcceptedAckAfterValidationWindow(t *testing.T) {
	store := &writerStoreStub{allow: true}
	handler := &HandlerV2{writeStore: store}
	frame := serverFrame{PushMessage: &delivery.Message{MessageID: "message-1", InstallationID: "installation-1", Sequence: 7, RetryOutboxID: 42}}
	ackCommitted := false
	written, err := handler.writeDeviceFrame(context.Background(), nil, "device-1", frame,
		func(context.Context, *websocket.Conn, serverFrame) error {
			// Models an ACK committing after validation and before socket I/O.
			ackCommitted = true
			return nil
		})
	if err != nil || !written || !ackCommitted || store.attempts != 1 {
		t.Fatalf("accepted G3 window: written=%v ack=%v attempts=%d err=%v", written, ackCommitted, store.attempts, err)
	}
}

func TestV2WriterDoesNotBlockAckDuringSocketWrite(t *testing.T) {
	store := &writerStoreStub{allow: true}
	handler := &HandlerV2{writeStore: store}
	frame := serverFrame{PushMessage: &delivery.Message{MessageID: "message-1", InstallationID: "installation-1", Sequence: 7, RetryOutboxID: 42}}
	started, finish, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := handler.writeDeviceFrame(context.Background(), nil, "device-1", frame,
			func(context.Context, *websocket.Conn, serverFrame) error {
				close(started)
				<-finish
				return nil
			})
		done <- err
	}()
	<-started
	// The writer has no lock around the write callback; an independent ACK
	// can complete while it is still active.
	ackDone := make(chan struct{})
	go func() { close(ackDone) }()
	<-ackDone
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if store.attempts != 1 {
		t.Fatalf("attempts=%d want 1", store.attempts)
	}
}

func TestV2QueuedRetryDroppedAfterAckBeforeWriterValidation(t *testing.T) {
	events := &recordedDeviceDeliveryEvents{acks: make(chan ackFrameV2, 1), deviceIDs: make(chan string, 1)}
	server, privateKey, registry, handler := testServerV2(t, events)
	configureTestHeartbeat(t, handler, time.Hour)
	defer server.Close()
	validationStarted, releaseValidation := make(chan struct{}), make(chan struct{})
	store := &writerStoreStub{claimFn: func() bool {
		close(validationStarted)
		<-releaseValidation
		return false // authoritative state observed after ACK
	}}
	handler.ConfigureDeviceWriteStore(store)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	connection := authenticateV2(t, ctx, server.URL, privateKey)
	defer connection.CloseNow()
	if err := registry.DeliverSession(ctx, "device-1", "", delivery.Message{
		MessageID: "message-retry", InstallationID: "installation-1",
		Sequence: 7, RetryOutboxID: 42,
	}); err != nil {
		t.Fatal(err)
	}
	<-validationStarted
	if err := wsjson.Write(ctx, connection, clientFrameV2{Ack: &ackFrameV2{
		InstallationID: "installation-1", MessageID: "message-retry", Sequence: 7,
	}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events.acks:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(releaseValidation)
	readCtx, readCancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer readCancel()
	var received serverFrame
	if err := wsjson.Read(readCtx, connection, &received); err == nil {
		t.Fatalf("stale queued retry reached socket: %#v", received)
	}
	if store.attempts != 0 {
		t.Fatalf("dropped retry recorded %d attempts", store.attempts)
	}
}
