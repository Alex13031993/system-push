// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"pushservice/internal/deviceauth"
	"pushservice/internal/presence"
)

const (
	ProtocolVersionV2 = 2
	SubprotocolV2     = "push.v2.json"
)

type DeviceDeliveryEvents interface {
	AcknowledgeForDevice(context.Context, string, string, string, uint64) error
}

type DeviceWriteStore interface {
	ClaimDeviceWrite(context.Context, string, string, string, uint64, int64) (bool, error)
	MarkDeviceAttempt(context.Context, string, string, uint64) error
}

type noopDeviceDeliveryEvents struct{}

func (noopDeviceDeliveryEvents) AcknowledgeForDevice(context.Context, string, string, string, uint64) error {
	return nil
}

type HandlerV2 struct {
	authenticator  *deviceauth.DeviceAuthenticator
	registry       *Registry
	deliveryEvents DeviceDeliveryEvents
	writeStore     DeviceWriteStore
	presenceStore  presence.Store
	gatewayID      string
	leaseTTL       time.Duration
	now            func() time.Time
	authTimeout    time.Duration
	heartbeat      time.Duration
	heartbeatMin   time.Duration
	heartbeatMax   time.Duration
	policyVersion  int
	metrics        *MetricsV2
}

type clientFrameV2 struct {
	Hello        *helloFrameV2        `json:"hello,omitempty"`
	Authenticate *authenticateFrameV2 `json:"authenticate,omitempty"`
	Ack          *ackFrameV2          `json:"ack,omitempty"`
	Pong         *pongFrame           `json:"pong,omitempty"`
}

type helloFrameV2 struct {
	DeviceID        string `json:"device_id"`
	ProtocolVersion int    `json:"protocol_version"`
}

type authenticateFrameV2 struct {
	DeviceID          string `json:"device_id"`
	Nonce             string `json:"nonce"`
	Signature         string `json:"signature"`
	LastAckedSequence uint64 `json:"last_acked_sequence"`
}

type ackFrameV2 struct {
	InstallationID string `json:"installation_id"`
	MessageID      string `json:"message_id"`
	Sequence       uint64 `json:"sequence"`
}

func NewV2(authenticator *deviceauth.DeviceAuthenticator, registry *Registry, deliveryEvents DeviceDeliveryEvents) *HandlerV2 {
	if registry == nil {
		registry = NewRegistry()
	}
	if deliveryEvents == nil {
		deliveryEvents = noopDeviceDeliveryEvents{}
	}
	metrics := &MetricsV2{}
	metrics.heartbeatIntervalMS.Store((5 * time.Minute).Milliseconds())
	return &HandlerV2{
		authenticator: authenticator, registry: registry, deliveryEvents: deliveryEvents,
		now: time.Now, authTimeout: 10 * time.Second,
		heartbeat: 5 * time.Minute, heartbeatMin: 30 * time.Second,
		heartbeatMax: 30 * time.Minute, policyVersion: 1, metrics: metrics,
	}
}

func (h *HandlerV2) MetricsHandler() http.Handler { return h.metrics }

func (h *HandlerV2) ConfigureDeviceWriteStore(store DeviceWriteStore) {
	h.writeStore = store
}

// ConfigureHeartbeat applies fleet-tunable bounds without changing the wire protocol.
func (h *HandlerV2) ConfigureHeartbeat(minimum, recommended, maximum time.Duration,
	policyVersion int) error {
	if minimum <= 0 || recommended < minimum || maximum < recommended {
		return errors.New("heartbeat requires 0 < minimum <= recommended <= maximum")
	}
	if policyVersion <= 0 {
		return errors.New("heartbeat policy version must be positive")
	}
	h.heartbeatMin = minimum
	h.heartbeat = recommended
	h.heartbeatMax = maximum
	h.policyVersion = policyVersion
	h.metrics.heartbeatIntervalMS.Store(recommended.Milliseconds())
	return nil
}

func NewV2Distributed(
	authenticator *deviceauth.DeviceAuthenticator,
	registry *Registry,
	deliveryEvents DeviceDeliveryEvents,
	presenceStore presence.Store,
	gatewayID string,
	leaseTTL time.Duration,
) *HandlerV2 {
	handler := NewV2(authenticator, registry, deliveryEvents)
	handler.presenceStore = presenceStore
	handler.gatewayID = gatewayID
	handler.leaseTTL = leaseTTL
	return handler
}

func (h *HandlerV2) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	connection, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{SubprotocolV2}})
	if err != nil {
		return
	}
	defer connection.CloseNow()
	connection.SetReadLimit(maxFrameBytes)
	if connection.Subprotocol() != SubprotocolV2 {
		_ = connection.Close(websocket.StatusPolicyViolation, "push.v2.json subprotocol required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.authTimeout)
	defer cancel()
	var hello clientFrameV2
	if err := readJSON(ctx, connection, &hello); err != nil || hello.Hello == nil {
		h.closeProtocol(ctx, connection, "hello_required", "first frame must be hello")
		return
	}
	if hello.Hello.ProtocolVersion != ProtocolVersionV2 || hello.Hello.DeviceID == "" {
		h.closeProtocol(ctx, connection, "unsupported_protocol", "protocol version 2 is required")
		return
	}
	challenge, err := h.authenticator.Issue(ctx, hello.Hello.DeviceID)
	if err != nil {
		h.closeProtocol(ctx, connection, "authentication_failed", "device authentication failed")
		return
	}
	if err := writeJSON(ctx, connection, serverFrame{Challenge: &challengeFrame{
		Nonce: base64.StdEncoding.EncodeToString(challenge.Nonce), ExpiresAtMS: challenge.ExpiresAt.UnixMilli(),
	}}); err != nil {
		return
	}

	var authentication clientFrameV2
	if err := readJSON(ctx, connection, &authentication); err != nil {
		log.Printf("protocol_v2_second_frame_read_failed error=%q", err)
		h.closeProtocol(ctx, connection, "authenticate_required", "second frame must be authenticate")
		return
	}
	if authentication.Authenticate == nil {
		log.Printf("protocol_v2_unexpected_second_frame hello=%t ack=%t pong=%t", authentication.Hello != nil, authentication.Ack != nil, authentication.Pong != nil)
		h.closeProtocol(ctx, connection, "authenticate_required", "second frame must be authenticate")
		return
	}
	request := authentication.Authenticate
	if request.DeviceID != hello.Hello.DeviceID {
		h.closeProtocol(ctx, connection, "authentication_failed", "device authentication failed")
		return
	}
	nonce, nonceErr := base64.StdEncoding.DecodeString(request.Nonce)
	signature, signatureErr := base64.StdEncoding.DecodeString(request.Signature)
	if nonceErr != nil || signatureErr != nil || h.authenticator.Verify(ctx, request.DeviceID, nonce, signature) != nil {
		h.closeProtocol(ctx, connection, "authentication_failed", "device authentication failed")
		return
	}

	sessionCtx, sessionCancel := context.WithCancel(r.Context())
	current := &session{id: newSessionID(), ctx: sessionCtx, cancel: sessionCancel, send: make(chan serverFrame, 64)}
	if h.presenceStore != nil {
		if h.gatewayID == "" || h.leaseTTL <= 0 {
			h.closeProtocol(ctx, connection, "internal_error", "gateway presence is not configured")
			return
		}
		if _, err := h.presenceStore.Acquire(
			ctx, request.DeviceID, h.gatewayID, current.id, h.now(), h.leaseTTL,
		); err != nil {
			h.closeProtocol(ctx, connection, "internal_error", "gateway presence unavailable")
			return
		}
		defer func() {
			_ = h.presenceStore.Release(context.Background(), request.DeviceID, h.gatewayID, current.id)
		}()
	}
	unregister := h.registry.registerDevice(request.DeviceID, current)
	defer func() {
		sessionCancel()
		unregister()
	}()
	if err := writeJSON(ctx, connection, serverFrame{Connected: &connectedFrame{
		SessionID: current.id, HeartbeatIntervalMS: h.heartbeat.Milliseconds(),
		HeartbeatMinIntervalMS:         h.heartbeatMin.Milliseconds(),
		HeartbeatMaxIntervalMS:         h.heartbeatMax.Milliseconds(),
		HeartbeatRecommendedIntervalMS: h.heartbeat.Milliseconds(),
		HeartbeatPolicyVersion:         h.policyVersion,
	}}); err != nil {
		return
	}
	cancel()
	started := h.metrics.sessionOpened()
	defer h.metrics.sessionClosed(started)
	sessionErr := h.sessionLoop(sessionCtx, connection, current, request.DeviceID)
	duration := time.Since(started)
	if h.gatewayID != "" {
		log.Printf("protocol_v2_session_closed device_id=%q gateway_id=%q duration_ms=%d error=%q",
			request.DeviceID, h.gatewayID, duration.Milliseconds(), sessionErr)
	} else {
		log.Printf("protocol_v2_session_closed device_id=%q duration_ms=%d error=%q",
			request.DeviceID, duration.Milliseconds(), sessionErr)
	}
}

func (h *HandlerV2) sessionLoop(ctx context.Context, connection *websocket.Conn, current *session, deviceID string) error {
	readError := make(chan error, 1)
	pongs := make(chan uint64, 1)
	activity := make(chan struct{}, 1)
	go func() {
		for {
			var frame clientFrameV2
			if err := readJSON(ctx, connection, &frame); err != nil {
				readError <- err
				return
			}
			h.metrics.framesReceived.Add(1)
			if frame.Pong != nil {
				select {
				case pongs <- frame.Pong.ID:
				default:
				}
			}
			if frame.Ack != nil {
				ack := frame.Ack
				if ack.InstallationID == "" || ack.MessageID == "" || ack.Sequence == 0 {
					readError <- errors.New("invalid device acknowledgement")
					return
				}
				if err := h.deliveryEvents.AcknowledgeForDevice(
					ctx, deviceID, ack.InstallationID, ack.MessageID, ack.Sequence,
				); err != nil {
					readError <- fmt.Errorf("acknowledge device delivery: %w", err)
					return
				}
			}
			select {
			case activity <- struct{}{}:
			default:
			}
		}
	}()

	heartbeat := time.NewTimer(h.heartbeat)
	defer heartbeat.Stop()
	var leaseRenewal <-chan time.Time
	var leaseTicker *time.Ticker
	if h.presenceStore != nil {
		leaseTicker = time.NewTicker(h.leaseTTL / 2)
		leaseRenewal = leaseTicker.C
		defer leaseTicker.Stop()
	}
	var pingID uint64
	missedHeartbeats := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readError:
			return err
		case frame := <-current.send:
			written, err := h.writeDeviceFrame(ctx, connection, deviceID, frame, writeJSON)
			if err != nil {
				return err
			}
			if !written {
				continue
			}
			h.metrics.framesSent.Add(1)
			if frame.PushMessage != nil && frame.PushMessage.Priority == "high" {
				h.metrics.highPushSent.Add(1)
			} else if frame.PushMessage != nil {
				h.metrics.normalPushSent.Add(1)
			}
			resetTimer(heartbeat, h.heartbeat)
			h.metrics.heartbeatsSuppressed.Add(1)
			missedHeartbeats = 0
		case pongID := <-pongs:
			if pongID == pingID {
				missedHeartbeats = 0
			}
		case <-activity:
			missedHeartbeats = 0
			resetTimer(heartbeat, h.heartbeat)
			h.metrics.heartbeatsSuppressed.Add(1)
		case <-heartbeat.C:
			if missedHeartbeats >= 2 {
				return errors.New("heartbeat timeout")
			}
			pingID++
			missedHeartbeats++
			if err := writeJSON(ctx, connection, serverFrame{Ping: &pingFrame{ID: pingID}}); err != nil {
				return err
			}
			h.metrics.framesSent.Add(1)
			h.metrics.heartbeatsSent.Add(1)
			heartbeat.Reset(h.heartbeat)
		case <-leaseRenewal:
			if _, err := h.presenceStore.Renew(
				ctx, deviceID, h.gatewayID, current.id, h.now(), h.leaseTTL,
			); err != nil {
				return fmt.Errorf("renew device presence: %w", err)
			}
		}
	}
}

func (h *HandlerV2) writeDeviceFrame(
	ctx context.Context, connection *websocket.Conn, deviceID string, frame serverFrame,
	write func(context.Context, *websocket.Conn, serverFrame) error,
) (bool, error) {
	if frame.PushMessage != nil && h.writeStore != nil {
		message := frame.PushMessage
		allowed, err := h.writeStore.ClaimDeviceWrite(ctx, deviceID,
			message.InstallationID, message.MessageID, message.Sequence, message.RetryOutboxID)
		if err != nil {
			return false, fmt.Errorf("validate device write: %w", err)
		}
		if !allowed {
			return false, nil
		}
	}
	if err := write(ctx, connection, frame); err != nil {
		return false, err
	}
	if frame.PushMessage != nil && h.writeStore != nil {
		message := frame.PushMessage
		if err := h.writeStore.MarkDeviceAttempt(ctx, message.MessageID, deviceID, message.Sequence); err != nil {
			return true, fmt.Errorf("record device write: %w", err)
		}
	}
	return true, nil
}

func resetTimer(timer *time.Timer, delay time.Duration) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(delay)
}

func (h *HandlerV2) closeProtocol(ctx context.Context, connection *websocket.Conn, code, message string) {
	log.Printf("protocol_v2_preconnect_close code=%q message=%q", code, message)
	_ = writeJSON(ctx, connection, serverFrame{Error: &errorFrame{Code: code, Message: message}})
	_ = connection.Close(websocket.StatusPolicyViolation, code)
}
