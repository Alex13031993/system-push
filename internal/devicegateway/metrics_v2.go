// SPDX-License-Identifier: AGPL-3.0-only

package devicegateway

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

// MetricsV2 contains process-local, non-identifying Protocol v2 power/transport counters.
type MetricsV2 struct {
	connectionsTotal     atomic.Uint64
	connectionsActive    atomic.Int64
	connectionDurationMS atomic.Uint64
	heartbeatsSent       atomic.Uint64
	heartbeatsSuppressed atomic.Uint64
	heartbeatIntervalMS  atomic.Int64
	framesSent           atomic.Uint64
	framesReceived       atomic.Uint64
	highPushSent         atomic.Uint64
	normalPushSent       atomic.Uint64
}

func (m *MetricsV2) sessionOpened() time.Time {
	m.connectionsTotal.Add(1)
	m.connectionsActive.Add(1)
	return time.Now()
}

func (m *MetricsV2) sessionClosed(started time.Time) {
	m.connectionsActive.Add(-1)
	duration := time.Since(started)
	if duration > 0 {
		m.connectionDurationMS.Add(uint64(duration.Milliseconds()))
	}
}

// ServeHTTP emits Prometheus text without device, application, or network identifiers.
func (m *MetricsV2) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = fmt.Fprintf(w, `# TYPE push_connection_total counter
push_connection_total %d
# TYPE push_connection_active gauge
push_connection_active %d
# TYPE push_connection_duration_seconds counter
push_connection_duration_seconds %.3f
# TYPE push_heartbeat_sent_total counter
push_heartbeat_sent_total %d
# TYPE push_heartbeat_suppressed_total counter
push_heartbeat_suppressed_total %d
# TYPE push_heartbeat_interval_seconds gauge
push_heartbeat_interval_seconds %.3f
# TYPE push_frames_sent_total counter
push_frames_sent_total %d
# TYPE push_frames_received_total counter
push_frames_received_total %d
# TYPE push_high_sent_total counter
push_high_sent_total %d
# TYPE push_normal_sent_total counter
push_normal_sent_total %d
`, m.connectionsTotal.Load(), m.connectionsActive.Load(),
		float64(m.connectionDurationMS.Load())/1000,
		m.heartbeatsSent.Load(), m.heartbeatsSuppressed.Load(),
		float64(m.heartbeatIntervalMS.Load())/1000,
		m.framesSent.Load(), m.framesReceived.Load(),
		m.highPushSent.Load(), m.normalPushSent.Load())
}
