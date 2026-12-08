// SPDX-License-Identifier: AGPL-3.0-only

package delivery

import (
	"context"
	"errors"
	"testing"
)

type fakeStore struct {
	prepared  Prepared
	err       error
	messageID string
}

func (s *fakeStore) Prepare(_ context.Context, messageID string) (Prepared, error) {
	s.messageID = messageID
	return s.prepared, s.err
}

type fakeSender struct {
	installationID string
	message        Message
	err            error
}

func (s *fakeSender) Deliver(_ context.Context, installationID string, message Message) error {
	s.installationID = installationID
	s.message = message
	return s.err
}

func TestDispatcherPreparesAndSendsMessage(t *testing.T) {
	store := &fakeStore{prepared: Prepared{
		InstallationID: "installation-1",
		Message:        Message{MessageID: "message-1", Sequence: 42},
	}}
	sender := &fakeSender{}
	dispatcher := NewDispatcher(store, sender)
	if err := dispatcher.Handle(context.Background(), []byte(`{"message_id":"message-1"}`)); err != nil {
		t.Fatal(err)
	}
	if store.messageID != "message-1" || sender.installationID != "installation-1" || sender.message.Sequence != 42 {
		t.Fatalf("store message=%q sender installation=%q message=%#v", store.messageID, sender.installationID, sender.message)
	}
}

func TestDispatcherDoesNotSendWhenPrepareFails(t *testing.T) {
	store := &fakeStore{err: ErrTerminal}
	sender := &fakeSender{}
	err := NewDispatcher(store, sender).Handle(context.Background(), []byte(`{"message_id":"message-1"}`))
	if !errors.Is(err, ErrTerminal) {
		t.Fatalf("expected terminal error, got %v", err)
	}
	if sender.installationID != "" {
		t.Fatal("sender called after prepare failure")
	}
}

func TestDispatcherRejectsMalformedEvent(t *testing.T) {
	err := NewDispatcher(&fakeStore{}, &fakeSender{}).Handle(context.Background(), []byte(`{}`))
	if err == nil {
		t.Fatal("expected malformed event error")
	}
}
