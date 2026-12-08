// SPDX-License-Identifier: AGPL-3.0-only

package outbox

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	events     []Event
	claimedBy  string
	marked     []int64
	retried    []int64
	retryAt    time.Time
	retryError string
}

func (s *fakeStore) Claim(_ context.Context, workerID string, _ int, _ time.Duration) ([]Event, error) {
	s.claimedBy = workerID
	return s.events, nil
}

func (s *fakeStore) MarkPublished(_ context.Context, id int64, _ string) error {
	s.marked = append(s.marked, id)
	return nil
}

func (s *fakeStore) RetryAt(_ context.Context, id int64, _ string, retryAt time.Time, lastError string) error {
	s.retried = append(s.retried, id)
	s.retryAt = retryAt
	s.retryError = lastError
	return nil
}

type fakeTransport struct {
	published []int64
	failID    int64
}

func (t *fakeTransport) Publish(_ context.Context, event Event) error {
	if event.ID == t.failID {
		return errors.New("transport unavailable")
	}
	t.published = append(t.published, event.ID)
	return nil
}

func TestRunOncePublishesAndMarksBatch(t *testing.T) {
	store := &fakeStore{events: []Event{
		{ID: 1, AggregateID: "message-1", EventType: "message.queued"},
		{ID: 2, AggregateID: "message-2", EventType: "message.queued"},
	}}
	transport := &fakeTransport{}
	dispatcher := NewDispatcher(store, transport, "worker-1")

	count, err := dispatcher.RunOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 || len(store.marked) != 2 || len(transport.published) != 2 {
		t.Fatalf("count=%d marked=%v published=%v", count, store.marked, transport.published)
	}
	if store.claimedBy != "worker-1" {
		t.Fatalf("unexpected lease owner %q", store.claimedBy)
	}
}

func TestRunOnceSchedulesFailedPublishWithBackoff(t *testing.T) {
	store := &fakeStore{events: []Event{{
		ID: 1, AggregateID: "message-1", EventType: "message.queued", AttemptCount: 3,
	}}}
	transport := &fakeTransport{failID: 1}
	dispatcher := NewDispatcher(store, transport, "worker-1")
	now := time.Date(2026, 8, 28, 3, 0, 0, 0, time.UTC)
	dispatcher.now = func() time.Time { return now }
	dispatcher.jitter = func(max time.Duration) time.Duration { return max }

	count, err := dispatcher.RunOnce(context.Background())
	if err == nil || count != 0 {
		t.Fatalf("expected failed publish, count=%d err=%v", count, err)
	}
	if len(store.marked) != 0 || len(store.retried) != 1 || store.retried[0] != 1 {
		t.Fatalf("marked=%v retried=%v", store.marked, store.retried)
	}
	if want := now.Add(4 * time.Second); !store.retryAt.Equal(want) {
		t.Fatalf("retry at %s, want %s", store.retryAt, want)
	}
	if store.retryError != "transport unavailable" {
		t.Fatalf("unexpected retry error %q", store.retryError)
	}
}

func TestBackoffIsCapped(t *testing.T) {
	dispatcher := NewDispatcher(&fakeStore{}, &fakeTransport{}, "worker-1")
	if got := dispatcher.backoff(100); got != 5*time.Minute {
		t.Fatalf("backoff=%s, want 5m", got)
	}
}

func TestRunOnceStopsOnCancellation(t *testing.T) {
	store := &fakeStore{events: []Event{{
		ID: 1, AggregateID: "message-1", EventType: "message.queued",
	}}}
	transport := &fakeTransport{}
	dispatcher := NewDispatcher(store, transport, "worker-1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	count, err := dispatcher.RunOnce(ctx)
	if !errors.Is(err, context.Canceled) || count != 0 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if len(store.marked) != 0 || len(store.retried) != 0 || len(transport.published) != 0 {
		t.Fatalf("canceled run changed state: marked=%v retried=%v published=%v", store.marked, store.retried, transport.published)
	}
}
