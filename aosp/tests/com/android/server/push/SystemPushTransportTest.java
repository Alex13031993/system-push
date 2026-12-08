// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.ArrayList;
import java.util.List;

public final class SystemPushTransportTest {
    public static void main(String[] args) {
        ownsOneSocketAndFencesReplacedCallbacks();
        networkLossClosesSocketAndWaitsForCallback();
        persistsPushBeforeProtocolV2Ack();
    }

    private static void persistsPushBeforeProtocolV2Ack() {
        FakeSocketClient sockets = new FakeSocketClient();
        FakeScheduler scheduler = new FakeScheduler();
        FakeInbox inbox = new FakeInbox();
        InboxCoordinator coordinator = new InboxCoordinator(inbox, message -> false,
                installationId -> "installation-a".equals(installationId));
        SystemPushTransport transport = new SystemPushTransport(
                sockets, scheduler, new FakeIdentity(), bound -> 0, coordinator);
        transport.start(0);
        FakeConnection connection = sockets.connections.get(0);
        connection.listener.onChallenge("AQID");
        connection.listener.onConnected(300_000);
        connection.listener.onPush(new InboxMessage("installation-a", "message-1", 11,
                1_900_000_000_000L, "", "high", "payload"));

        if (!inbox.stored) throw new AssertionError("message was not committed");
        PushTransportCore.ClientFrame ack = connection.frames.get(connection.frames.size() - 1);
        assertEquals(PushTransportCore.ClientFrame.Type.ACK, ack.type, "ACK frame type");
        assertEquals("installation-a", ack.installationId, "ACK installation");
        assertEquals("message-1", ack.messageId, "ACK message");
        assertEquals(11L, ack.sequence, "ACK sequence");

        int framesBeforeFailure = connection.frames.size();
        inbox.fail = true;
        connection.listener.onPush(new InboxMessage("installation-a", "message-2", 12,
                1_900_000_000_000L, "", "high", "payload"));
        assertEquals(framesBeforeFailure, connection.frames.size(), "failed commit has no ACK");
        assertEquals(1, connection.closeCount, "failed commit closes connection for retry");
    }

    private static void ownsOneSocketAndFencesReplacedCallbacks() {
        FakeSocketClient sockets = new FakeSocketClient();
        FakeScheduler scheduler = new FakeScheduler();
        SystemPushTransport transport = new SystemPushTransport(
                sockets, scheduler, new FakeIdentity(), bound -> 0);

        transport.start(9);
        FakeConnection first = sockets.connections.get(0);
        assertEquals(PushTransportCore.ClientFrame.Type.HELLO,
                first.frames.get(0).type, "synchronous open keeps hello");
        first.listener.onChallenge("AQID");
        first.listener.onConnected(300_000);
        first.listener.onPing(4);
        assertEquals(PushTransportCore.ClientFrame.Type.PONG,
                first.frames.get(first.frames.size() - 1).type, "pong sent on active socket");

        first.listener.onClosed();
        assertEquals(1, scheduler.scheduleCount, "one reconnect scheduled");
        scheduler.runPending();
        FakeConnection second = sockets.connections.get(1);
        assertEquals(1, first.closeCount, "old socket replaced");

        int before = second.frames.size();
        first.listener.onOpened();
        first.listener.onPing(99);
        assertEquals(before, second.frames.size(), "stale callbacks cannot write new socket");

        assertEquals(PushTransportCore.ClientFrame.Type.HELLO,
                second.frames.get(0).type, "new socket hello");
        transport.stop();
        assertEquals(1, second.closeCount, "active socket closed on stop");
        assertEquals(1, scheduler.cancelCountAfterLastSchedule, "timer cancelled on stop");
    }

    private static void networkLossClosesSocketAndWaitsForCallback() {
        FakeSocketClient sockets = new FakeSocketClient();
        FakeScheduler scheduler = new FakeScheduler();
        SystemPushTransport transport = new SystemPushTransport(
                sockets, scheduler, new FakeIdentity(), bound -> 0);

        transport.start(0, false);
        assertEquals(0, sockets.connections.size(), "no socket while network is unavailable");
        transport.onNetworkAvailable(false);
        assertEquals(1, scheduler.scheduleCount, "network callback schedules jittered recovery");
        scheduler.runPending();
        FakeConnection first = sockets.connections.get(0);
        transport.onNetworkLost();
        assertEquals(1, first.closeCount, "network loss invalidates active socket");
        if (scheduler.pending != null) {
            throw new AssertionError("no retry remains while offline");
        }

        transport.onNetworkAvailable(false);
        scheduler.runPending();
        assertEquals(2, sockets.connections.size(), "validated network restores one socket");
    }

    private static final class FakeIdentity implements PushTransportCore.DeviceIdentity {
        public String deviceId() { return "device-system"; }
        public byte[] sign(byte[] challenge) { return challenge; }
    }

    private static final class FakeSocketClient implements SystemPushTransport.SocketClient {
        final List<FakeConnection> connections = new ArrayList<>();
        public SystemPushTransport.Connection create(Listener listener) {
            FakeConnection connection = new FakeConnection(listener);
            connections.add(connection);
            return connection;
        }
    }

    private static final class FakeConnection implements SystemPushTransport.Connection {
        final SystemPushTransport.SocketClient.Listener listener;
        final List<PushTransportCore.ClientFrame> frames = new ArrayList<>();
        int closeCount;
        FakeConnection(SystemPushTransport.SocketClient.Listener listener) {
            this.listener = listener;
        }
        public void open() { listener.onOpened(); }
        public void send(PushTransportCore.ClientFrame frame) { frames.add(frame); }
        public void close(int code, String reason) { closeCount++; }
    }

    private static final class FakeScheduler implements SystemPushTransport.Scheduler {
        Runnable pending;
        int scheduleCount;
        int cancelCount;
        int cancelCountAtLastSchedule;
        int cancelCountAfterLastSchedule;
        public void schedule(Runnable action, long delayMillis) {
            pending = action;
            scheduleCount++;
            cancelCountAtLastSchedule = cancelCount;
        }
        public void cancel() {
            pending = null;
            cancelCount++;
            cancelCountAfterLastSchedule = cancelCount - cancelCountAtLastSchedule;
        }
        void runPending() {
            Runnable action = pending;
            pending = null;
            action.run();
        }
    }

    private static final class FakeInbox implements SystemInbox {
        boolean stored;
        boolean fail;
        public void store(InboxMessage message) throws Exception {
            if (fail) throw new Exception("commit failed");
            stored = true;
        }
        public boolean isApplicationDeliveryPending(String messageId) { return true; }
        public boolean isApplicationDispatchPending(String messageId) { return true; }
        public void markApplicationDispatched(String messageId) {}
        public InboxMessage pendingForInstallation(String installationId) { return null; }
        public boolean messageBelongsToInstallation(String messageId, String installationId) {
            return false;
        }
        public void markApplicationDelivered(String messageId) {}
        public long lastCommittedSequence() { return stored ? 11 : 0; }
    }

    private static void assertEquals(Object expected, Object actual, String message) {
        if (!expected.equals(actual)) {
            throw new AssertionError(message + ": expected=" + expected + " actual=" + actual);
        }
    }
}
