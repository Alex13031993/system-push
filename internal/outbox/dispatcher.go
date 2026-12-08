// SPDX-License-Identifier: AGPL-3.0-only

package outbox

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

type Event struct {
	ID           int64
	AggregateID  string
	EventType    string
	Payload      []byte
	AttemptCount int
}

type Store interface {
	Claim(context.Context, string, int, time.Duration) ([]Event, error)
	MarkPublished(context.Context, int64, string) error
	RetryAt(context.Context, int64, string, time.Time, string) error
}

type Transport interface {
	Publish(context.Context, Event) error
}

type Dispatcher struct {
	store       Store
	transport   Transport
	workerID    string
	batchSize   int
	lease       time.Duration
	baseBackoff time.Duration
	maxBackoff  time.Duration
	now         func() time.Time
	jitter      func(time.Duration) time.Duration
}

func NewDispatcher(store Store, transport Transport, workerID string) *Dispatcher {
	return &Dispatcher{
		store: store, transport: transport, workerID: workerID,
		batchSize: 100, lease: 30 * time.Second,
		baseBackoff: time.Second, maxBackoff: 5 * time.Minute,
		now: time.Now,
		jitter: func(max time.Duration) time.Duration {
			if max <= 0 {
				return 0
			}
			return time.Duration(rand.Int64N(int64(max) + 1))
		},
	}
}

func (d *Dispatcher) RunOnce(ctx context.Context) (int, error) {
	events, err := d.store.Claim(ctx, d.workerID, d.batchSize, d.lease)
	if err != nil {
		return 0, fmt.Errorf("claim outbox events: %w", err)
	}

	published := 0
	var runErrors []error
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			runErrors = append(runErrors, err)
			break
		}
		if err := d.transport.Publish(ctx, event); err != nil {
			retryAt := d.now().Add(d.jitter(d.backoff(event.AttemptCount)))
			if retryErr := d.store.RetryAt(ctx, event.ID, d.workerID, retryAt, err.Error()); retryErr != nil {
				runErrors = append(runErrors, fmt.Errorf("publish event %d: %v; schedule retry: %w", event.ID, err, retryErr))
			} else {
				runErrors = append(runErrors, fmt.Errorf("publish event %d: %w", event.ID, err))
			}
			continue
		}
		if err := d.store.MarkPublished(ctx, event.ID, d.workerID); err != nil {
			runErrors = append(runErrors, fmt.Errorf("mark event %d published: %w", event.ID, err))
			continue
		}
		published++
	}
	return published, errors.Join(runErrors...)
}

func (d *Dispatcher) backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := d.baseBackoff
	for i := 1; i < attempt && delay < d.maxBackoff; i++ {
		if delay > d.maxBackoff/2 {
			return d.maxBackoff
		}
		delay *= 2
	}
	if delay > d.maxBackoff {
		return d.maxBackoff
	}
	return delay
}
