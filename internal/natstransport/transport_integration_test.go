// SPDX-License-Identifier: AGPL-3.0-only

package natstransport

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"pushservice/internal/delivery"
	"pushservice/internal/outbox"
)

type countingV1Sender struct{ writes atomic.Int32 }

func (s *countingV1Sender) Deliver(context.Context, string, delivery.Message) error {
	s.writes.Add(1)
	return nil
}

func TestV1SuccessfulHandoffDoesNotBrokerRetry(t *testing.T) {
	natsURL := os.Getenv("TEST_NATS_URL")
	if natsURL == "" {
		t.Skip("TEST_NATS_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	transport, err := Open(natsURL)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	defer isolateTransport(t, transport)()
	if err := transport.EnsureStream(ctx); err != nil {
		t.Fatal(err)
	}
	sender := &countingV1Sender{}
	dispatcher := delivery.NewDistributedDispatcher("gateway-v1", &routingDeliveryStore{
		route: delivery.Route{Status: "queued"},
	}, &routingPresenceStore{}, sender, nil, nil)
	consumer, err := transport.StartDeliveryConsumer(ctx, dispatcher)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Stop()
	if err := transport.Publish(ctx, outbox.Event{ID: time.Now().UnixNano(), AggregateID: "v1-broker-test", EventType: "message.queued", Payload: []byte(`{"message_id":"v1-broker-test"}`)}); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for sender.writes.Load() == 0 {
		select {
		case <-time.After(10 * time.Millisecond):
		case <-deadline.C:
			t.Fatal("v1 handoff did not occur")
		}
	}
	time.Sleep(5500 * time.Millisecond)
	if got := sender.writes.Load(); got != 1 {
		t.Fatalf("v1 handoff was broker retried: %d", got)
	}
}

func TestJetStreamPublish(t *testing.T) {
	natsURL := os.Getenv("TEST_NATS_URL")
	if natsURL == "" {
		t.Skip("TEST_NATS_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	transport, err := Open(natsURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := transport.Close(); err != nil {
			t.Error(err)
		}
	}()
	defer isolateTransport(t, transport)()
	if err := transport.EnsureStream(ctx); err != nil {
		t.Fatal(err)
	}
	if err := transport.Publish(ctx, outbox.Event{
		ID: time.Now().UnixNano(), AggregateID: "integration-message",
		EventType: "message.queued", Payload: []byte(`{"message_id":"integration-message"}`),
	}); err != nil {
		t.Fatal(err)
	}
}

type recordingDeliveryHandler struct {
	payloads chan []byte
}

func (h *recordingDeliveryHandler) Handle(_ context.Context, payload []byte) error {
	h.payloads <- append([]byte(nil), payload...)
	return nil
}

func TestDeliveryConsumer(t *testing.T) {
	natsURL := os.Getenv("TEST_NATS_URL")
	if natsURL == "" {
		t.Skip("TEST_NATS_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	transport, err := Open(natsURL)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	defer isolateTransport(t, transport)()
	if err := transport.EnsureStream(ctx); err != nil {
		t.Fatal(err)
	}
	handler := &recordingDeliveryHandler{payloads: make(chan []byte, 100)}
	consumer, err := transport.StartDeliveryConsumer(ctx, handler)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Stop()

	messageID := "consumer-test-" + time.Now().UTC().Format("20060102150405.000000000")
	payload, err := json.Marshal(map[string]string{"message_id": messageID})
	if err != nil {
		t.Fatal(err)
	}
	if err := transport.Publish(ctx, outbox.Event{
		ID: time.Now().UnixNano(), AggregateID: messageID,
		EventType: "message.queued", Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case received := <-handler.payloads:
			var event map[string]string
			if err := json.Unmarshal(received, &event); err != nil {
				t.Fatal(err)
			}
			if event["message_id"] == messageID {
				return
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestSuccessfulDeliveryDoesNotRedeliverJetStreamEvent(t *testing.T) {
	natsURL := os.Getenv("TEST_NATS_URL")
	if natsURL == "" {
		t.Skip("TEST_NATS_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	transport, err := Open(natsURL)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	defer isolateTransport(t, transport)()

	if err := transport.EnsureStream(ctx); err != nil {
		t.Fatal(err)
	}

	handler := &recordingDeliveryHandler{
		payloads: make(chan []byte, 10),
	}
	consumer, err := transport.StartDeliveryConsumer(ctx, handler)
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Stop()

	messageID := "no-redelivery-" + time.Now().UTC().Format("20060102150405.000000000")
	payload, err := json.Marshal(map[string]string{
		"message_id": messageID,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := transport.Publish(ctx, outbox.Event{
		ID:          time.Now().UnixNano(),
		AggregateID: messageID,
		EventType:   "message.queued",
		Payload:     payload,
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case received := <-handler.payloads:
		var event map[string]string
		if err := json.Unmarshal(received, &event); err != nil {
			t.Fatal(err)
		}
		if event["message_id"] != messageID {
			t.Fatalf("received message_id=%q want=%q", event["message_id"], messageID)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	// A non-nil handler result is NAKed with a five-second delay.
	// A successful device delivery must instead ACK the JetStream event,
	// so it must not appear again after that old retry boundary.
	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()

	for {
		select {
		case received := <-handler.payloads:
			var event map[string]string
			if err := json.Unmarshal(received, &event); err != nil {
				t.Fatal(err)
			}
			if event["message_id"] == messageID {
				t.Fatalf("successful delivery was redelivered by JetStream")
			}
		case <-timer.C:
			return
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestGatewayRequestRouting(t *testing.T) {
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

	handler := &recordingRoutedHandler{requests: make(chan delivery.GatewayDelivery, 1)}
	router, err := transportB.StartGatewayRouter(ctx, "gateway-b", handler)
	if err != nil {
		t.Fatal(err)
	}
	defer router.Stop()
	request := delivery.GatewayDelivery{
		MessageID: "message-1", DeviceID: "device-1", SessionID: "session-b", RetryOutboxID: 42,
	}
	if err := transportA.Forward(ctx, "gateway-b", request); err != nil {
		t.Fatal(err)
	}
	select {
	case received := <-handler.requests:
		if received != request {
			t.Fatalf("received %#v want %#v", received, request)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

type recordingRoutedHandler struct {
	requests chan delivery.GatewayDelivery
}

func (h *recordingRoutedHandler) DeliverRouted(_ context.Context, request delivery.GatewayDelivery) error {
	h.requests <- request
	return nil
}

func isolateTransport(t *testing.T, transport *Transport) func() {
	t.Helper()
	namespace := strconv.FormatInt(time.Now().UnixNano(), 10)
	transport.streamName = "PUSH_EVENTS_TEST_" + namespace
	transport.subjectPrefix = "push.test." + namespace + "."
	transport.consumerName = "DELIVERY_TEST_" + namespace
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := transport.jetStream.DeleteStream(ctx, transport.streamName); err != nil {
			t.Logf("delete test stream: %v", err)
		}
	}
}
