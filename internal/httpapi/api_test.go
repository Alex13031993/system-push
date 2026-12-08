// SPDX-License-Identifier: AGPL-3.0-only

package httpapi_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"pushservice/internal/core"
	"pushservice/internal/httpapi"
	"pushservice/internal/memory"
)

func TestHealth(t *testing.T) {
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	newHandler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", response.Code)
	}
}

func TestRegisterSendAndReadMessage(t *testing.T) {
	handler := newHandler()
	installationResponse := requestJSON(t, handler, http.MethodPost, "/v1/installations", map[string]any{
		"project_id": "project-1", "application_id": "com.example",
		"public_key": testPublicKey(t),
	}, "")
	if installationResponse.Code != http.StatusCreated {
		t.Fatalf("register: expected 201, got %d: %s", installationResponse.Code, installationResponse.Body.String())
	}
	var installation struct {
		ID string `json:"installation_id"`
	}
	decode(t, installationResponse, &installation)

	sendResponse := requestJSON(t, handler, http.MethodPost, "/v1/messages:send", map[string]any{
		"project_id":   "project-1",
		"target":       map[string]string{"installation_id": installation.ID},
		"notification": map[string]string{"title": "Ready", "body": "Order 842", "channel_id": "orders"},
		"data":         map[string]string{"order_id": "842"},
		"ttl_seconds":  3600,
		"priority":     "high",
	}, "request-1")
	if sendResponse.Code != http.StatusAccepted {
		t.Fatalf("send: expected 202, got %d: %s", sendResponse.Code, sendResponse.Body.String())
	}
	var accepted struct {
		ID string `json:"message_id"`
	}
	decode(t, sendResponse, &accepted)

	getResponse := httptest.NewRecorder()
	handler.ServeHTTP(getResponse, httptest.NewRequest(http.MethodGet, "/v1/messages/"+accepted.ID, nil))
	if getResponse.Code != http.StatusOK {
		t.Fatalf("get: expected 200, got %d: %s", getResponse.Code, getResponse.Body.String())
	}
	var message core.Message
	decode(t, getResponse, &message)
	if message.ID != accepted.ID || message.Status != "accepted" {
		t.Fatalf("unexpected message: %#v", message)
	}
}

func testPublicKey(t *testing.T) string {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(der)
}

func TestSendRequiresIdempotencyKey(t *testing.T) {
	response := requestJSON(t, newHandler(), http.MethodPost, "/v1/messages:send", map[string]any{}, "")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", response.Code)
	}
}

func newHandler() http.Handler {
	return httpapi.New(core.NewService(memory.NewRepository()))
}

func requestJSON(t *testing.T, handler http.Handler, method, path string, body any, idempotencyKey string) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func decode(t *testing.T, response *httptest.ResponseRecorder, target any) {
	t.Helper()
	if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
		t.Fatal(err)
	}
}
