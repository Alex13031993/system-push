// SPDX-License-Identifier: AGPL-3.0-only

package natstransport

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"pushservice/internal/delivery"
)

const deliveryConsumer = "GATEWAY_DELIVERY_MVP"

type DeliveryHandler interface {
	Handle(context.Context, []byte) error
}

type Consumer struct {
	consumeContext jetstream.ConsumeContext
}

func (t *Transport) StartDeliveryConsumer(ctx context.Context, handler DeliveryHandler) (*Consumer, error) {
	consumer, err := t.jetStream.CreateOrUpdateConsumer(ctx, t.streamName, jetstream.ConsumerConfig{
		Durable: t.consumerName, AckPolicy: jetstream.AckExplicitPolicy,
		FilterSubject: t.subjectPrefix + "message.queued",
		AckWait:       30 * time.Second, MaxAckPending: 256,
	})
	if err != nil {
		return nil, fmt.Errorf("ensure delivery consumer: %w", err)
	}
	consumeContext, err := consumer.Consume(func(message jetstream.Msg) {
		err := handler.Handle(ctx, message.Data())
		switch {
		case err == nil:
			_ = message.Ack()
		case errors.Is(err, delivery.ErrTerminal), errors.Is(err, delivery.ErrInvalidEvent):
			_ = message.Term()
		default:
			_ = message.NakWithDelay(5 * time.Second)
		}
	}, jetstream.PullMaxMessages(1))
	if err != nil {
		return nil, fmt.Errorf("start delivery consumer: %w", err)
	}
	return &Consumer{consumeContext: consumeContext}, nil
}

func (c *Consumer) Stop() {
	c.consumeContext.Stop()
}
