// SPDX-License-Identifier: AGPL-3.0-only

package natstransport

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"pushservice/internal/core"
	"pushservice/internal/delivery"
	"pushservice/internal/presence"
)

func TestTwoGatewayRoutingAndFailoverOverNATS(t *testing.T) {
	natsURL := os.Getenv("TEST_NATS_URL")
	if natsURL == "" {
		t.Skip("TEST_NATS_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	transportA, err := Open(natsURL)
	if err != nil {
		t.Fatal(err)
	}
	defer transportA.Close()
	transportB, err := Open(natsURL)
	if err != nil {
		t.Fatal(err)
	}
	defer transportB.Close()

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	gatewayAID := "gateway-a-" + suffix
	gatewayBID := "gateway-b-" + suffix
	sessionA := "session-a-" + suffix
	sessionB := "session-b-" + suffix
	presences := &routingPresenceStore{}
	presences.set(presence.Record{
		DeviceID: "device-1", GatewayID: gatewayBID, SessionID: sessionB,
		LeaseExpiresAt: time.Now().Add(time.Minute),
	})
	store := &routingDeliveryStore{route: delivery.Route{Status: "queued", BoundDeviceID: "device-1"}}
	senderA := &routingSessionSender{sessionID: sessionA}
	senderB := &routingSessionSender{sessionID: sessionB}
	gatewayA := delivery.NewDistributedDispatcher(
		gatewayAID, store, presences, &routingV1Sender{}, senderA, transportA,
	)
	gatewayB := delivery.NewDistributedDispatcher(
		gatewayBID, store, presences, &routingV1Sender{}, senderB, transportB,
	)
	routerA, err := transportA.StartGatewayRouter(ctx, gatewayAID, gatewayA)
	if err != nil {
		t.Fatal(err)
	}
	defer routerA.Stop()
	routerB, err := transportB.StartGatewayRouter(ctx, gatewayBID, gatewayB)
	if err != nil {
		t.Fatal(err)
	}
	routerBStopped := false
	defer func() {
		if !routerBStopped {
			_ = routerB.Stop()
		}
	}()
	payload := []byte(`{"message_id":"message-1"}`)

	if err := gatewayA.Handle(ctx, payload); err != nil {
		t.Fatalf("A to B delivery failed: %v", err)
	}
	if senderB.count() != 1 || senderA.count() != 0 {
		t.Fatalf("first routing A=%d B=%d", senderA.count(), senderB.count())
	}
	firstSequence := senderB.last().Sequence
	if store.attemptCount() != 0 {
		t.Fatalf("enqueue recorded a physical attempt: %d", store.attemptCount())
	}

	if err := routerB.Stop(); err != nil {
		t.Fatal(err)
	}
	routerBStopped = true
	presences.clear()
	if err := gatewayA.Handle(ctx, payload); !errors.Is(err, delivery.ErrNoActiveGateway) {
		t.Fatalf("expected retry without owner, got %v", err)
	}
	if store.attemptCount() != 0 {
		t.Fatalf("offline retry changed attempts to %d want 0", store.attemptCount())
	}

	presences.set(presence.Record{
		DeviceID: "device-1", GatewayID: gatewayAID, SessionID: sessionA,
		LeaseExpiresAt: time.Now().Add(time.Minute),
	})
	if err := gatewayB.Handle(ctx, []byte(`{"message_id":"message-1","retry_outbox_id":42}`)); err != nil {
		t.Fatalf("B to A failover delivery failed: %v", err)
	}
	if senderA.count() != 1 {
		t.Fatalf("new owner received %d messages", senderA.count())
	}
	if senderA.last().Sequence != firstSequence {
		t.Fatalf("sequence changed from %d to %d", firstSequence, senderA.last().Sequence)
	}
	if senderA.last().RetryOutboxID != 42 {
		t.Fatalf("forwarded retry identity=%d want 42", senderA.last().RetryOutboxID)
	}
	if store.attemptCount() != 0 {
		t.Fatalf("enqueue recorded a physical retry: %d", store.attemptCount())
	}
}

type routingDeliveryStore struct {
	mu       sync.Mutex
	route    delivery.Route
	sequence uint64
	attempts int
}

func (s *routingDeliveryStore) Route(context.Context, string) (delivery.Route, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.route, nil
}
func (s *routingDeliveryStore) Prepare(context.Context, string) (delivery.Prepared, error) {
	return delivery.Prepared{InstallationID: "installation-1"}, nil
}
func (s *routingDeliveryStore) PrepareForDevice(
	_ context.Context, messageID, deviceID string,
) (delivery.Prepared, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sequence == 0 {
		s.sequence = 1
		s.route.Status = "sent"
		s.route.DeliveryDeviceID = deviceID
	}
	return delivery.Prepared{
		InstallationID: "installation-1", DeviceID: deviceID,
		Message: delivery.Message{
			MessageID: messageID, InstallationID: "installation-1", Sequence: s.sequence,
		},
	}, nil
}

func (s *routingDeliveryStore) MarkDeviceAttempt(
	_ context.Context, messageID, deviceID string, sequence uint64,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if messageID != "message-1" {
		return errors.New("unexpected message id")
	}
	if s.route.DeliveryDeviceID != deviceID {
		return errors.New("unexpected delivery device")
	}
	if s.sequence == 0 || sequence != s.sequence {
		return errors.New("unexpected delivery sequence")
	}

	s.attempts++
	return nil
}

func (s *routingDeliveryStore) attemptCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attempts
}

type routingPresenceStore struct {
	mu     sync.RWMutex
	record presence.Record
}

func (s *routingPresenceStore) set(record presence.Record) {
	s.mu.Lock()
	s.record = record
	s.mu.Unlock()
}
func (s *routingPresenceStore) clear() { s.set(presence.Record{}) }
func (s *routingPresenceStore) Active(
	_ context.Context, deviceID string, now time.Time,
) (presence.Record, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.record.DeviceID != deviceID || !s.record.LeaseExpiresAt.After(now) {
		return presence.Record{}, core.ErrNotFound
	}
	return s.record, nil
}
func (s *routingPresenceStore) Acquire(
	context.Context, string, string, string, time.Time, time.Duration,
) (presence.Record, error) {
	return presence.Record{}, errors.New("not implemented")
}
func (s *routingPresenceStore) Renew(
	context.Context, string, string, string, time.Time, time.Duration,
) (presence.Record, error) {
	return presence.Record{}, errors.New("not implemented")
}
func (s *routingPresenceStore) Release(context.Context, string, string, string) error {
	return errors.New("not implemented")
}

type routingSessionSender struct {
	mu        sync.Mutex
	sessionID string
	messages  []delivery.Message
}

func (s *routingSessionSender) DeliverSession(
	_ context.Context, _ string, sessionID string, message delivery.Message,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sessionID != s.sessionID {
		return errors.New("stale local session")
	}
	s.messages = append(s.messages, message)
	return nil
}
func (s *routingSessionSender) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.messages)
}
func (s *routingSessionSender) last() delivery.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.messages[len(s.messages)-1]
}

type routingV1Sender struct{}

func (*routingV1Sender) Deliver(context.Context, string, delivery.Message) error { return nil }
