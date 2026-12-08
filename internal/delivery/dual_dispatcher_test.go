// SPDX-License-Identifier: AGPL-3.0-only

package delivery

import (
	"context"
	"errors"
	"testing"
)

func TestDualDispatcherChoosesAndPreservesDeliveryStream(t *testing.T) {
	tests := []struct {
		name         string
		route        Route
		deviceOnline bool
		wantDevice   bool
		wantTarget   string
	}{
		{name: "queued online device selects v2", route: Route{Status: "queued", BoundDeviceID: "device-1"}, deviceOnline: true, wantDevice: true, wantTarget: "device-1"},
		{name: "queued offline device falls back to v1", route: Route{Status: "queued", BoundDeviceID: "device-1"}, wantTarget: "installation-1"},
		{name: "prepared device stream stays v2 while offline", route: Route{Status: "sent", BoundDeviceID: "device-1", DeliveryDeviceID: "device-1"}, wantDevice: true, wantTarget: "device-1"},
		{name: "prepared v1 stream stays v1 when device comes online", route: Route{Status: "sent", BoundDeviceID: "device-1"}, deviceOnline: true, wantTarget: "installation-1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &fakeDualStore{route: test.route}
			v1 := &recordingSender{}
			v2 := &recordingSender{}
			dispatcher := NewDualDispatcher(store, v1, staticPresence(test.deviceOnline), v2)
			if err := dispatcher.Handle(context.Background(), []byte(`{"message_id":"message-1"}`)); err != nil {
				t.Fatal(err)
			}
			if store.devicePrepared != test.wantDevice {
				t.Fatalf("device prepared=%v want=%v", store.devicePrepared, test.wantDevice)
			}
			selected := v1
			if test.wantDevice {
				selected = v2
			}
			if selected.target != test.wantTarget {
				t.Fatalf("target=%q want=%q", selected.target, test.wantTarget)
			}
		})
	}
}

type staticPresence bool

func (p staticPresence) Connected(string) bool { return bool(p) }

type recordingSender struct {
	target string
	err    error
}

func (s *recordingSender) Deliver(_ context.Context, target string, _ Message) error {
	if s.err != nil {
		return s.err
	}
	s.target = target
	return nil
}

type fakeDualStore struct {
	route          Route
	devicePrepared bool
	attempts       []deviceAttempt
}

type deviceAttempt struct {
	messageID string
	deviceID  string
	sequence  uint64
}

func (s *fakeDualStore) Route(context.Context, string) (Route, error) { return s.route, nil }
func (s *fakeDualStore) Prepare(context.Context, string) (Prepared, error) {
	return Prepared{InstallationID: "installation-1", Message: Message{MessageID: "message-1"}}, nil
}
func (s *fakeDualStore) PrepareForDevice(_ context.Context, _ string, deviceID string) (Prepared, error) {
	s.devicePrepared = true
	return Prepared{
		InstallationID: "installation-1",
		DeviceID:       deviceID,
		Message: Message{
			MessageID:      "message-1",
			InstallationID: "installation-1",
			Sequence:       7,
		},
	}, nil
}

func (s *fakeDualStore) MarkDeviceAttempt(
	_ context.Context, messageID, deviceID string, sequence uint64,
) error {
	s.attempts = append(s.attempts, deviceAttempt{
		messageID: messageID,
		deviceID:  deviceID,
		sequence:  sequence,
	})
	return nil
}

func TestDualDispatcherRecordsAttemptOnlyAfterSuccessfulDeviceSend(t *testing.T) {
	ctx := context.Background()
	payload := []byte(`{"message_id":"message-1"}`)

	t.Run("success", func(t *testing.T) {
		store := &fakeDualStore{
			route: Route{Status: "queued", BoundDeviceID: "device-1"},
		}
		sender := &recordingSender{}
		dispatcher := NewDualDispatcher(
			store, &recordingSender{}, staticPresence(true), sender,
		)

		if err := dispatcher.Handle(ctx, payload); err != nil {
			t.Fatal(err)
		}
		if len(store.attempts) != 1 {
			t.Fatalf("attempts=%d want=1", len(store.attempts))
		}
		attempt := store.attempts[0]
		if attempt.messageID != "message-1" ||
			attempt.deviceID != "device-1" ||
			attempt.sequence != 7 {
			t.Fatalf("unexpected attempt %#v", attempt)
		}
	})

	t.Run("send failure", func(t *testing.T) {
		store := &fakeDualStore{
			route: Route{Status: "queued", BoundDeviceID: "device-1"},
		}
		sender := &recordingSender{err: errors.New("write failed")}
		dispatcher := NewDualDispatcher(
			store, &recordingSender{}, staticPresence(true), sender,
		)

		if err := dispatcher.Handle(ctx, payload); err == nil {
			t.Fatal("expected device send failure")
		}
		if len(store.attempts) != 0 {
			t.Fatalf("attempts=%d want=0", len(store.attempts))
		}
	})
}
