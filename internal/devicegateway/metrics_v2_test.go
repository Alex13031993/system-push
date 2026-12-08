// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pushservice/internal/deviceauth"
	"pushservice/internal/memory"
)

func TestV2HeartbeatConfigurationValidatesBounds(t *testing.T) {
	handler := NewV2(deviceauth.NewDeviceAuthenticator(memory.NewRepository(), time.Minute), nil, nil)
	if err := handler.ConfigureHeartbeat(time.Minute, 5*time.Minute, 10*time.Minute, 2); err != nil {
		t.Fatal(err)
	}
	if handler.heartbeatMin != time.Minute || handler.heartbeat != 5*time.Minute ||
		handler.heartbeatMax != 10*time.Minute || handler.policyVersion != 2 {
		t.Fatal("heartbeat policy was not applied atomically")
	}
	if err := handler.ConfigureHeartbeat(time.Minute, 30*time.Second, time.Hour, 2); err == nil {
		t.Fatal("recommended interval below minimum was accepted")
	}
	if err := handler.ConfigureHeartbeat(time.Minute, 5*time.Minute, time.Hour, 0); err == nil {
		t.Fatal("non-positive policy version was accepted")
	}
}

func TestV2MetricsContainNoDeviceLabels(t *testing.T) {
	metrics := &MetricsV2{}
	started := metrics.sessionOpened()
	metrics.framesReceived.Add(2)
	metrics.framesSent.Add(1)
	metrics.heartbeatsSuppressed.Add(1)
	metrics.heartbeatIntervalMS.Store(300_000)
	metrics.sessionClosed(started)

	recorder := httptest.NewRecorder()
	metrics.ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	body := recorder.Body.String()
	for _, expected := range []string{
		"push_connection_total 1", "push_connection_active 0",
		"push_frames_received_total 2", "push_heartbeat_suppressed_total 1",
		"push_heartbeat_interval_seconds 300.000",
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("metrics missing %q:\n%s", expected, body)
		}
	}
	if strings.Contains(body, "device_id") || strings.Contains(body, "installation_id") {
		t.Fatalf("metrics expose identifying labels:\n%s", body)
	}
}
