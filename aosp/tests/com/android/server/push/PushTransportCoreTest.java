// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.ArrayList;
import java.util.List;

public final class PushTransportCoreTest {
    public static void main(String[] args) {
        authenticatesProtocolV2AndAnswersPing();
        ignoresStaleGenerationAndReconnectsOnce();
        waitsOfflineAndFencesNetworkTransitions();
        rejectsUnsafeHeartbeatRecommendation();
        stopCancelsTransportOwnership();
    }

    private static void authenticatesProtocolV2AndAnswersPing() {
        FakeHost host = new FakeHost();
        PushTransportCore core = new PushTransportCore(host, new FakeIdentity(), bound -> bound - 1);
        core.start(41);
        assertEquals(1L, host.connectedGeneration, "initial generation");

        core.onSocketOpened(1);
        PushTransportCore.ClientFrame hello = host.lastFrame();
        assertEquals(PushTransportCore.ClientFrame.Type.HELLO, hello.type, "hello type");
        assertEquals("device-1", hello.deviceId, "hello device");
        assertEquals(2, hello.protocolVersion, "protocol version");

        core.onChallenge(1, "AQID");
        PushTransportCore.ClientFrame auth = host.lastFrame();
        assertEquals(PushTransportCore.ClientFrame.Type.AUTHENTICATE, auth.type, "auth type");
        assertEquals("AwIB", auth.signatureBase64, "signature");
        assertEquals(41L, auth.lastAckedSequence, "resume sequence");

        core.onConnected(1);
        core.onPing(1, 73);
        assertEquals(73L, host.lastFrame().pingId, "pong id");
        assertEquals(PushTransportCore.State.CONNECTED, core.stateForTest(), "connected state");
    }

    private static void ignoresStaleGenerationAndReconnectsOnce() {
        FakeHost host = new FakeHost();
        PushTransportCore core = new PushTransportCore(host, new FakeIdentity(), bound -> 7);
        core.start(0);
        core.onClosed(1);
        assertEquals(7L, host.reconnectDelay, "full-jitter delay");
        core.onClosed(1);
        assertEquals(1, host.scheduleCount, "single reconnect timer");
        core.onReconnectTimer(1);
        assertEquals(2L, core.generationForTest(), "next generation");
        core.onSocketOpened(1);
        assertEquals(0, host.frames.size(), "stale callback ignored");
    }

    private static void stopCancelsTransportOwnership() {
        FakeHost host = new FakeHost();
        PushTransportCore core = new PushTransportCore(host, new FakeIdentity(), bound -> 0);
        core.start(0);
        core.stop();
        core.onClosed(1);
        assertEquals(PushTransportCore.State.STOPPED, core.stateForTest(), "stopped state");
        assertEquals(1, host.cancelCount, "timer cancellation");
        assertEquals(1, host.closeCount, "socket close");
    }

    private static void waitsOfflineAndFencesNetworkTransitions() {
        FakeHost host = new FakeHost();
        PushTransportCore core = new PushTransportCore(host, new FakeIdentity(), bound -> 13);
        core.start(5, false);
        assertEquals(PushTransportCore.State.WAITING_FOR_NETWORK, core.stateForTest(),
                "offline state");
        assertEquals(0, host.connectCount, "offline start does not connect");
        assertEquals(0, host.scheduleCount, "offline start has no reconnect loop");

        core.onNetworkAvailable(false);
        assertEquals(PushTransportCore.State.BACKOFF, core.stateForTest(),
                "validated network recovery is jittered");
        assertEquals(13L, host.reconnectDelay, "network recovery full jitter");
        core.onReconnectTimer(0);
        assertEquals(1, host.connectCount, "network callback permits connection");

        core.onSocketOpened(1);
        core.onNetworkLost();
        assertEquals(PushTransportCore.State.WAITING_FOR_NETWORK, core.stateForTest(),
                "network loss waits without retries");
        assertEquals(1, host.closeCount, "network loss closes old generation");
        core.onClosed(1);
        assertEquals(1, host.scheduleCount, "stale close does not schedule reconnect");

        core.onNetworkAvailable(false);
        core.onReconnectTimer(2);
        assertEquals(3L, core.generationForTest(), "new network uses a fresh generation");
    }

    private static void rejectsUnsafeHeartbeatRecommendation() {
        FakeHost host = new FakeHost();
        PushTransportCore core = new PushTransportCore(host, new FakeIdentity(), bound -> 0);
        core.start(0);
        core.onSocketOpened(1);
        core.onConnected(1, 5_000);
        assertEquals(PushTransportCore.State.BACKOFF, core.stateForTest(),
                "unsafe heartbeat rejected");
        assertEquals(1, host.closeCount, "unsafe heartbeat closes connection");
        assertEquals(1, host.scheduleCount, "unsafe heartbeat uses bounded reconnect");
    }

    private static final class FakeIdentity implements PushTransportCore.DeviceIdentity {
        public String deviceId() { return "device-1"; }
        public byte[] sign(byte[] challenge) {
            return new byte[] {challenge[challenge.length - 1], challenge[1], challenge[0]};
        }
    }

    private static final class FakeHost implements PushTransportCore.Host {
        final List<PushTransportCore.ClientFrame> frames = new ArrayList<>();
        long connectedGeneration;
        long reconnectDelay;
        int scheduleCount;
        int cancelCount;
        int closeCount;
        int connectCount;

        public void connect(long generation) {
            connectCount++;
            connectedGeneration = generation;
        }
        public void send(long generation, PushTransportCore.ClientFrame frame) { frames.add(frame); }
        public void close(long generation, int code, String reason) { closeCount++; }
        public void scheduleReconnect(long generation, long delayMillis) {
            scheduleCount++;
            reconnectDelay = delayMillis;
        }
        public void cancelReconnect() { cancelCount++; }
        PushTransportCore.ClientFrame lastFrame() { return frames.get(frames.size() - 1); }
    }

    private static void assertEquals(Object expected, Object actual, String message) {
        if (!expected.equals(actual)) {
            throw new AssertionError(message + ": expected=" + expected + " actual=" + actual);
        }
    }
}
