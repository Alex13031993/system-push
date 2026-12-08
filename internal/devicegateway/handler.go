// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"pushservice/internal/deviceauth"
)

const (
	ProtocolVersion = 1
	Subprotocol     = "push.v1.json"
	maxFrameBytes   = 16 * 1024
)

type Handler struct {
	authenticator  *deviceauth.Authenticator
	registry       *Registry
	deliveryEvents DeliveryEvents
	writeStore     InstallationWriteStore
	authTimeout    time.Duration
	heartbeat      time.Duration
}

type clientFrame struct {
	Hello        *helloFrame        `json:"hello,omitempty"`
	Authenticate *authenticateFrame `json:"authenticate,omitempty"`
	Ack          *ackFrame          `json:"ack,omitempty"`
	Pong         *pongFrame         `json:"pong,omitempty"`
}

type helloFrame struct {
	InstallationID  string `json:"installation_id"`
	ProtocolVersion int    `json:"protocol_version"`
}

type authenticateFrame struct {
	InstallationID    string `json:"installation_id"`
	Nonce             string `json:"nonce"`
	Signature         string `json:"signature"`
	LastAckedSequence uint64 `json:"last_acked_sequence"`
}

type ackFrame struct {
	MessageID string `json:"message_id"`
	Sequence  uint64 `json:"sequence"`
}

type pongFrame struct {
	ID uint64 `json:"id"`
}

type serverFrame struct {
	Challenge   *challengeFrame `json:"challenge,omitempty"`
	Connected   *connectedFrame `json:"connected,omitempty"`
	PushMessage *PushMessage    `json:"push_message,omitempty"`
	Ping        *pingFrame      `json:"ping,omitempty"`
	Error       *errorFrame     `json:"error,omitempty"`
}

type pingFrame struct {
	ID uint64 `json:"id"`
}

type challengeFrame struct {
	Nonce       string `json:"nonce"`
	ExpiresAtMS int64  `json:"expires_at_ms"`
}

type connectedFrame struct {
	SessionID                      string `json:"session_id"`
	HeartbeatIntervalMS            int64  `json:"heartbeat_interval_ms"`
	HeartbeatMinIntervalMS         int64  `json:"heartbeat_min_interval_ms,omitempty"`
	HeartbeatMaxIntervalMS         int64  `json:"heartbeat_max_interval_ms,omitempty"`
	HeartbeatRecommendedIntervalMS int64  `json:"heartbeat_recommended_interval_ms,omitempty"`
	HeartbeatPolicyVersion         int    `json:"heartbeat_policy_version,omitempty"`
}

type errorFrame struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type DeliveryEvents interface {
	Acknowledge(context.Context, string, string, uint64) error
}

type InstallationWriteStore interface {
	ClaimInstallationWrite(context.Context, string, string, uint64, int64) (bool, error)
	MarkInstallationAttempt(context.Context, string, string, uint64) error
}

type noopDeliveryEvents struct{}

func (noopDeliveryEvents) Acknowledge(context.Context, string, string, uint64) error { return nil }

func New(authenticator *deviceauth.Authenticator, registry *Registry, deliveryEvents DeliveryEvents) *Handler {
	if registry == nil {
		registry = NewRegistry()
	}
	if deliveryEvents == nil {
		deliveryEvents = noopDeliveryEvents{}
	}
	return &Handler{
		authenticator: authenticator, registry: registry, deliveryEvents: deliveryEvents,
		authTimeout: 10 * time.Second, heartbeat: 30 * time.Second,
	}
}

func (h *Handler) ConfigureInstallationWriteStore(store InstallationWriteStore) {
	h.writeStore = store
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	connection, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{Subprotocol}})
	if err != nil {
		return
	}
	defer connection.CloseNow()
	connection.SetReadLimit(maxFrameBytes)
	if connection.Subprotocol() != Subprotocol {
		_ = connection.Close(websocket.StatusPolicyViolation, "push.v1.json subprotocol required")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), h.authTimeout)
	defer cancel()
	var hello clientFrame
	if err := readJSON(ctx, connection, &hello); err != nil || hello.Hello == nil {
		h.closeProtocol(ctx, connection, "hello_required", "first frame must be hello")
		return
	}
	if hello.Hello.ProtocolVersion != ProtocolVersion || hello.Hello.InstallationID == "" {
		h.closeProtocol(ctx, connection, "unsupported_protocol", "protocol version 1 is required")
		return
	}
	challenge, err := h.authenticator.Issue(ctx, hello.Hello.InstallationID)
	if err != nil {
		h.closeProtocol(ctx, connection, "authentication_failed", "installation authentication failed")
		return
	}
	if err := writeJSON(ctx, connection, serverFrame{Challenge: &challengeFrame{
		Nonce:       base64.StdEncoding.EncodeToString(challenge.Nonce),
		ExpiresAtMS: challenge.ExpiresAt.UnixMilli(),
	}}); err != nil {
		return
	}

	var authentication clientFrame
	if err := readJSON(ctx, connection, &authentication); err != nil || authentication.Authenticate == nil {
		h.closeProtocol(ctx, connection, "authenticate_required", "second frame must be authenticate")
		return
	}
	request := authentication.Authenticate
	if request.InstallationID != hello.Hello.InstallationID {
		h.closeProtocol(ctx, connection, "authentication_failed", "installation authentication failed")
		return
	}
	nonce, nonceErr := base64.StdEncoding.DecodeString(request.Nonce)
	signature, signatureErr := base64.StdEncoding.DecodeString(request.Signature)
	if nonceErr != nil || signatureErr != nil || h.authenticator.Verify(ctx, request.InstallationID, nonce, signature) != nil {
		h.closeProtocol(ctx, connection, "authentication_failed", "installation authentication failed")
		return
	}
	sessionCtx, sessionCancel := context.WithCancel(r.Context())
	current := &session{
		id: newSessionID(), ctx: sessionCtx, cancel: sessionCancel,
		send: make(chan serverFrame, 64),
	}
	unregister := h.registry.register(request.InstallationID, current)
	defer func() {
		sessionCancel()
		unregister()
	}()
	if err := writeJSON(ctx, connection, serverFrame{Connected: &connectedFrame{
		SessionID: current.id, HeartbeatIntervalMS: h.heartbeat.Milliseconds(),
	}}); err != nil {
		return
	}
	cancel()
	if err := h.sessionLoop(sessionCtx, connection, current, request.InstallationID); err != nil {
		return
	}
}

func (h *Handler) sessionLoop(ctx context.Context, connection *websocket.Conn, current *session, installationID string) error {
	readError := make(chan error, 1)
	pongs := make(chan uint64, 1)
	go func() {
		for {
			var frame clientFrame
			if err := readJSON(ctx, connection, &frame); err != nil {
				readError <- err
				return
			}
			if frame.Pong != nil {
				select {
				case pongs <- frame.Pong.ID:
				default:
				}
			}
			if frame.Ack != nil {
				if err := h.deliveryEvents.Acknowledge(ctx, installationID, frame.Ack.MessageID, frame.Ack.Sequence); err != nil {
					readError <- fmt.Errorf("acknowledge delivery: %w", err)
					return
				}
			}
		}
	}()
	heartbeat := time.NewTicker(h.heartbeat)
	defer heartbeat.Stop()
	var pingID uint64
	missedHeartbeats := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readError:
			return err
		case frame := <-current.send:
			if _, err := h.writeInstallationFrame(ctx, connection, installationID, frame, writeJSON); err != nil {
				return err
			}
		case pongID := <-pongs:
			if pongID == pingID {
				missedHeartbeats = 0
			}
		case <-heartbeat.C:
			if missedHeartbeats >= 2 {
				return errors.New("heartbeat timeout")
			}
			pingID++
			missedHeartbeats++
			if err := writeJSON(ctx, connection, serverFrame{Ping: &pingFrame{ID: pingID}}); err != nil {
				return err
			}
		}
	}
}

func (h *Handler) writeInstallationFrame(
	ctx context.Context, connection *websocket.Conn, installationID string, frame serverFrame,
	write func(context.Context, *websocket.Conn, serverFrame) error,
) (bool, error) {
	if frame.PushMessage != nil && h.writeStore != nil {
		message := frame.PushMessage
		allowed, err := h.writeStore.ClaimInstallationWrite(ctx, installationID,
			message.MessageID, message.Sequence, message.RetryOutboxID)
		if err != nil {
			return false, fmt.Errorf("validate installation write: %w", err)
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
		if err := h.writeStore.MarkInstallationAttempt(ctx, installationID,
			message.MessageID, message.Sequence); err != nil {
			return true, fmt.Errorf("record installation write: %w", err)
		}
	}
	return true, nil
}

func (h *Handler) closeProtocol(ctx context.Context, connection *websocket.Conn, code, message string) {
	_ = writeJSON(ctx, connection, serverFrame{Error: &errorFrame{Code: code, Message: message}})
	_ = connection.Close(websocket.StatusPolicyViolation, code)
}

func readJSON(ctx context.Context, connection *websocket.Conn, target any) error {
	messageType, payload, err := connection.Read(ctx)
	if err != nil {
		return err
	}
	if messageType != websocket.MessageText {
		return errors.New("text frame required")
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode frame: %w", err)
	}
	return nil
}

func writeJSON(ctx context.Context, connection *websocket.Conn, frame serverFrame) error {
	payload, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	return connection.Write(ctx, websocket.MessageText, payload)
}

func newSessionID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return "ses_" + hex.EncodeToString(value[:])
}
