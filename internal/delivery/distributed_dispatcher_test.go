// SPDX-License-Identifier: AGPL-3.0-only

package delivery

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/presence"
)

func TestDistributedDispatcherRoutesToCurrentOwnerAndReevaluatesAfterCrash(t *testing.T) {
	ctx := context.Background()
	presences := newFakePresenceStore()
	presences.set(presence.Record{
		DeviceID: "device-1", GatewayID: "gateway-b", SessionID: "session-b",
		LeaseExpiresAt: time.Now().Add(time.Minute),
	})
	store := &distributedFakeStore{
		route: Route{Status: "queued", BoundDeviceID: "device-1"},
	}
	senderA := &recordingSessionSender{sessionID: "session-a"}
	senderB := &recordingSessionSender{sessionID: "session-b"}
	forwarder := &inProcessForwarder{gateways: make(map[string]*DistributedDispatcher)}
	gatewayA := NewDistributedDispatcher("gateway-a", store, presences, &recordingSender{}, senderA, forwarder)
	gatewayB := NewDistributedDispatcher("gateway-b", store, presences, &recordingSender{}, senderB, forwarder)
	forwarder.gateways["gateway-a"] = gatewayA
	forwarder.gateways["gateway-b"] = gatewayB
	payload := []byte(`{"message_id":"message-1"}`)

	if err := gatewayA.Handle(ctx, payload); err != nil {
		t.Fatalf("first delivery failed: %v", err)
	}
	if len(senderB.messages) != 1 || len(senderA.messages) != 0 {
		t.Fatalf("first attempt A=%d B=%d", len(senderA.messages), len(senderB.messages))
	}
	firstSequence := senderB.messages[0].Sequence
	if len(store.attempts) != 0 {
		t.Fatalf("enqueue recorded a physical attempt: %#v", store.attempts)
	}

	presences.clear()
	if err := gatewayA.Handle(ctx, payload); !errors.Is(err, ErrNoActiveGateway) {
		t.Fatalf("expected offline retry, got %v", err)
	}
	if len(store.attempts) != 0 {
		t.Fatalf("offline pass changed attempts to %d want=0", len(store.attempts))
	}
	presences.set(presence.Record{
		DeviceID: "device-1", GatewayID: "gateway-a", SessionID: "session-a",
		LeaseExpiresAt: time.Now().Add(time.Minute),
	})
	if err := gatewayB.Handle(ctx, []byte(`{"message_id":"message-1","retry_outbox_id":42}`)); err != nil {
		t.Fatalf("retry delivery failed: %v", err)
	}
	if len(senderA.messages) != 1 {
		t.Fatalf("reconnected owner received %d messages", len(senderA.messages))
	}
	if senderA.messages[0].Sequence != firstSequence {
		t.Fatalf("retry sequence changed from %d to %d", firstSequence, senderA.messages[0].Sequence)
	}
	if senderA.messages[0].RetryOutboxID != 42 || senderA.messages[0].MessageID != "message-1" {
		t.Fatalf("forwarded retry identity/message changed: %#v", senderA.messages[0])
	}
	if len(store.attempts) != 0 {
		t.Fatalf("enqueue recorded a physical retry: %#v", store.attempts)
	}
}

func TestDistributedDispatcherDoesNotRecordAttemptWhenSessionSendFails(t *testing.T) {
	presences := newFakePresenceStore()
	presences.set(presence.Record{
		DeviceID:       "device-1",
		GatewayID:      "gateway-a",
		SessionID:      "session-a",
		LeaseExpiresAt: time.Now().Add(time.Minute),
	})
	store := &distributedFakeStore{
		route: Route{Status: "queued", BoundDeviceID: "device-1"},
	}
	dispatcher := NewDistributedDispatcher(
		"gateway-a",
		store,
		presences,
		&recordingSender{},
		&recordingSessionSender{
			sessionID: "session-a",
			err:       errors.New("websocket write failed"),
		},
		nil,
	)

	err := dispatcher.Handle(
		context.Background(),
		[]byte(`{"message_id":"message-1"}`),
	)
	if err == nil {
		t.Fatal("expected routed device send failure")
	}
	if len(store.attempts) != 0 {
		t.Fatalf("attempts=%d want=0", len(store.attempts))
	}
}

func TestDistributedDispatcherCompletesEventAfterSuccessfulDeviceSend(t *testing.T) {
	presences := newFakePresenceStore()
	presences.set(presence.Record{
		DeviceID: "device-1", GatewayID: "gateway-a", SessionID: "session-a",
		LeaseExpiresAt: time.Now().Add(time.Minute),
	})
	store := &distributedFakeStore{route: Route{Status: "queued", BoundDeviceID: "device-1"}}
	dispatcher := NewDistributedDispatcher(
		"gateway-a", store, presences, &recordingSender{},
		&recordingSessionSender{sessionID: "session-a"}, nil,
	)
	payload := []byte(`{"message_id":"message-1"}`)
	if err := dispatcher.Handle(context.Background(), payload); err != nil {
		t.Fatalf("successful device delivery must complete the transport event: %v", err)
	}
	if len(store.attempts) != 0 {
		t.Fatalf("enqueue recorded a physical attempt: %#v", store.attempts)
	}

	store.route.Status = "acknowledged"
	if err := dispatcher.Handle(context.Background(), payload); !errors.Is(err, ErrTerminal) {
		t.Fatalf("expected already acknowledged delivery to be terminal, got %v", err)
	}
	store.route.Status = "expired"
	if err := dispatcher.Handle(context.Background(), payload); !errors.Is(err, ErrTerminal) {
		t.Fatalf("expected already expired delivery to be terminal, got %v", err)
	}
	if len(store.attempts) != 0 {
		t.Fatalf("terminal duplicate changed attempts to %d", len(store.attempts))
	}
}

func TestDistributedDispatcherRejectsStaleRoutedSession(t *testing.T) {
	presences := newFakePresenceStore()
	presences.set(presence.Record{
		DeviceID: "device-1", GatewayID: "gateway-b", SessionID: "new-session",
		LeaseExpiresAt: time.Now().Add(time.Minute),
	})
	dispatcher := NewDistributedDispatcher(
		"gateway-b", &distributedFakeStore{route: Route{Status: "queued", BoundDeviceID: "device-1"}},
		presences, &recordingSender{}, &recordingSessionSender{sessionID: "new-session"}, nil,
	)
	err := dispatcher.DeliverRouted(context.Background(), GatewayDelivery{
		MessageID: "message-1", DeviceID: "device-1", SessionID: "old-session",
	})
	if !errors.Is(err, presence.ErrLeaseLost) {
		t.Fatalf("expected stale lease rejection, got %v", err)
	}
}

func TestDistributedDispatcherV1HandoffCompletesBrokerEventAndPreservesRetryIdentity(t *testing.T) {
	store := &distributedFakeStore{route: Route{Status: "queued"}}
	sender := &v1MessageSender{}
	dispatcher := NewDistributedDispatcher("gateway-a", store, newFakePresenceStore(), sender, nil, nil)
	if err := dispatcher.Handle(context.Background(), []byte(`{"message_id":"message-1"}`)); err != nil {
		t.Fatalf("initial v1 handoff should ACK broker event: %v", err)
	}
	if err := dispatcher.Handle(context.Background(), []byte(`{"message_id":"message-1","retry_outbox_id":42}`)); err != nil {
		t.Fatalf("v1 retry handoff should ACK broker event: %v", err)
	}
	if len(sender.messages) != 2 || sender.messages[0].RetryOutboxID != 0 ||
		sender.messages[1].RetryOutboxID != 42 || sender.messages[1].InstallationID != "installation-1" {
		t.Fatalf("v1 retry identity lost: %#v", sender.messages)
	}
}

type v1MessageSender struct{ messages []Message }

func (s *v1MessageSender) Deliver(_ context.Context, _ string, message Message) error {
	s.messages = append(s.messages, message)
	return nil
}

type distributedFakeStore struct {
	route    Route
	sequence uint64
	attempts []deviceAttempt
}

func (s *distributedFakeStore) Route(context.Context, string) (Route, error) { return s.route, nil }
func (s *distributedFakeStore) Prepare(context.Context, string) (Prepared, error) {
	return Prepared{InstallationID: "installation-1"}, nil
}
func (s *distributedFakeStore) PrepareForDevice(_ context.Context, messageID, deviceID string) (Prepared, error) {
	if s.sequence == 0 {
		s.sequence = 1
		s.route.Status = "sent"
		s.route.DeliveryDeviceID = deviceID
	}
	return Prepared{
		InstallationID: "installation-1", DeviceID: deviceID,
		Message: Message{MessageID: messageID, InstallationID: "installation-1", Sequence: s.sequence},
	}, nil
}

func (s *distributedFakeStore) MarkDeviceAttempt(
	_ context.Context, messageID, deviceID string, sequence uint64,
) error {
	s.attempts = append(s.attempts, deviceAttempt{
		messageID: messageID,
		deviceID:  deviceID,
		sequence:  sequence,
	})
	return nil
}

type recordingSessionSender struct {
	sessionID string
	messages  []Message
	err       error
}

func (s *recordingSessionSender) DeliverSession(
	_ context.Context, _ string, sessionID string, message Message,
) error {
	if sessionID != s.sessionID {
		return errors.New("stale local session")
	}
	if s.err != nil {
		return s.err
	}
	s.messages = append(s.messages, message)
	return nil
}

type inProcessForwarder struct {
	gateways map[string]*DistributedDispatcher
}

func (f *inProcessForwarder) Forward(ctx context.Context, gatewayID string, request GatewayDelivery) error {
	gateway := f.gateways[gatewayID]
	if gateway == nil {
		return ErrNoActiveGateway
	}
	return gateway.DeliverRouted(ctx, request)
}

type fakePresenceStore struct {
	mu     sync.RWMutex
	record presence.Record
}

func newFakePresenceStore() *fakePresenceStore { return &fakePresenceStore{} }
func (s *fakePresenceStore) set(record presence.Record) {
	s.mu.Lock()
	s.record = record
	s.mu.Unlock()
}
func (s *fakePresenceStore) clear() { s.set(presence.Record{}) }
func (s *fakePresenceStore) Active(_ context.Context, deviceID string, now time.Time) (presence.Record, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.record.DeviceID != deviceID || !s.record.LeaseExpiresAt.After(now) {
		return presence.Record{}, core.ErrNotFound
	}
	return s.record, nil
}
func (s *fakePresenceStore) Acquire(
	context.Context, string, string, string, time.Time, time.Duration,
) (presence.Record, error) {
	return presence.Record{}, errors.New("not implemented")
}
func (s *fakePresenceStore) Renew(
	context.Context, string, string, string, time.Time, time.Duration,
) (presence.Record, error) {
	return presence.Record{}, errors.New("not implemented")
}
func (s *fakePresenceStore) Release(context.Context, string, string, string) error {
	return errors.New("not implemented")
}
