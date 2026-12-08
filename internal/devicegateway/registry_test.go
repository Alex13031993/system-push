// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"testing"
)

type synchronizedLogBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *synchronizedLogBuffer) Write(value []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(value)
}

func (b *synchronizedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func TestRegistryReplacesPreviousSession(t *testing.T) {
	registry := NewRegistry()
	firstCtx, firstCancel := context.WithCancel(context.Background())
	first := &session{id: "first", ctx: firstCtx, cancel: firstCancel, send: make(chan serverFrame, 1)}
	registry.register("installation-1", first)

	secondCtx, secondCancel := context.WithCancel(context.Background())
	defer secondCancel()
	second := &session{id: "second", ctx: secondCtx, cancel: secondCancel, send: make(chan serverFrame, 1)}
	unregister := registry.register("installation-1", second)
	defer unregister()

	select {
	case <-firstCtx.Done():
	default:
		t.Fatal("previous session was not canceled")
	}
	if !registry.Connected("installation-1") {
		t.Fatal("replacement session is not registered")
	}
}

func TestRegistryLogsV2DeviceSessionReplacement(t *testing.T) {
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

	registry := NewRegistry()
	firstCtx, firstCancel := context.WithCancel(context.Background())
	first := &session{id: "first", ctx: firstCtx, cancel: firstCancel, send: make(chan serverFrame, 1)}
	registry.registerDevice("device-1", first)

	secondCtx, secondCancel := context.WithCancel(context.Background())
	defer secondCancel()
	second := &session{id: "second", ctx: secondCtx, cancel: secondCancel, send: make(chan serverFrame, 1)}
	unregister := registry.registerDevice("device-1", second)
	defer unregister()

	entry := output.String()
	if strings.Count(entry, "protocol_v2_session_replaced") != 1 ||
		!strings.Contains(entry, `protocol_v2_session_replaced device_id="device-1"`) ||
		!strings.Contains(entry, `previous_session_id="first" replacement_session_id="second"`) {
		t.Fatalf("unexpected replacement log: %q", entry)
	}
}

func TestRegistryReportsOfflineAndBackpressure(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Deliver(context.Background(), "missing", PushMessage{}); !errors.Is(err, ErrDeviceOffline) {
		t.Fatalf("expected offline, got %v", err)
	}
	sessionCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &session{id: "session", ctx: sessionCtx, cancel: cancel, send: make(chan serverFrame, 1)}
	unregister := registry.register("installation-1", current)
	defer unregister()
	if err := registry.Deliver(context.Background(), "installation-1", PushMessage{MessageID: "message-1"}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Deliver(context.Background(), "installation-1", PushMessage{MessageID: "message-2"}); !errors.Is(err, ErrBackpressure) {
		t.Fatalf("expected backpressure, got %v", err)
	}
}

func TestRegistryRejectsStaleSessionDelivery(t *testing.T) {
	registry := NewRegistry()
	sessionCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &session{id: "current-session", ctx: sessionCtx, cancel: cancel, send: make(chan serverFrame, 1)}
	unregister := registry.register("device-1", current)
	defer unregister()
	if err := registry.DeliverSession(
		context.Background(), "device-1", "stale-session", PushMessage{MessageID: "message-1"},
	); !errors.Is(err, ErrStaleSession) {
		t.Fatalf("expected stale session rejection, got %v", err)
	}
	if err := registry.DeliverSession(
		context.Background(), "device-1", "current-session", PushMessage{MessageID: "message-1"},
	); err != nil {
		t.Fatal(err)
	}
}
