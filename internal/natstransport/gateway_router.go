// SPDX-License-Identifier: AGPL-3.0-only

package natstransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"

	"pushservice/internal/delivery"
)

const gatewayRequestTimeout = 2 * time.Second

type RoutedDeliveryHandler interface {
	DeliverRouted(context.Context, delivery.GatewayDelivery) error
}

type GatewayRouter struct {
	subscription *nats.Subscription
}

type gatewayResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func (t *Transport) Forward(
	ctx context.Context, gatewayID string, request delivery.GatewayDelivery,
) error {
	payload, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode routed delivery: %w", err)
	}
	requestCtx, cancel := context.WithTimeout(ctx, gatewayRequestTimeout)
	defer cancel()
	responseMessage, err := t.connection.RequestWithContext(
		requestCtx, gatewaySubject(gatewayID), payload,
	)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, nats.ErrTimeout) {
			return delivery.ErrNoActiveGateway
		}
		return fmt.Errorf("request gateway delivery: %w", err)
	}
	var response gatewayResponse
	if err := json.Unmarshal(responseMessage.Data, &response); err != nil {
		return fmt.Errorf("decode gateway response: %w", err)
	}
	if !response.OK {
		return fmt.Errorf("gateway rejected delivery: %s", response.Error)
	}
	return nil
}

func (t *Transport) StartGatewayRouter(
	ctx context.Context, gatewayID string, handler RoutedDeliveryHandler,
) (*GatewayRouter, error) {
	subscription, err := t.connection.Subscribe(gatewaySubject(gatewayID), func(message *nats.Msg) {
		var request delivery.GatewayDelivery
		if err := json.Unmarshal(message.Data, &request); err != nil {
			_ = message.Respond(mustGatewayResponse(gatewayResponse{Error: "invalid_request"}))
			return
		}
		if request.MessageID == "" || request.DeviceID == "" || request.SessionID == "" {
			_ = message.Respond(mustGatewayResponse(gatewayResponse{Error: "invalid_request"}))
			return
		}
		if err := handler.DeliverRouted(ctx, request); err != nil {
			_ = message.Respond(mustGatewayResponse(gatewayResponse{Error: "delivery_rejected"}))
			return
		}
		_ = message.Respond(mustGatewayResponse(gatewayResponse{OK: true}))
	})
	if err != nil {
		return nil, fmt.Errorf("subscribe gateway router: %w", err)
	}
	if err := t.connection.Flush(); err != nil {
		_ = subscription.Unsubscribe()
		return nil, fmt.Errorf("flush gateway router subscription: %w", err)
	}
	return &GatewayRouter{subscription: subscription}, nil
}

func (r *GatewayRouter) Stop() error {
	if err := r.subscription.Drain(); err != nil {
		return fmt.Errorf("drain gateway router: %w", err)
	}
	return nil
}

func gatewaySubject(gatewayID string) string {
	digest := sha256.Sum256([]byte(gatewayID))
	return "push.gateway." + hex.EncodeToString(digest[:]) + ".deliver"
}

func mustGatewayResponse(response gatewayResponse) []byte {
	payload, err := json.Marshal(response)
	if err != nil {
		panic(err)
	}
	return payload
}
