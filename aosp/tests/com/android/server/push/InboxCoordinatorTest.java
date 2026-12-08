// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.HashMap;
import java.util.Map;

public final class InboxCoordinatorTest {
    public static void main(String[] args) throws Exception {
        commitsBeforeAckAndDispatch();
        failedCommitDoesNotAck();
        duplicateIsAckedWithoutSecondApplicationDelivery();
        lostAckRetriesCommittedMessageThenDispatches();
        rejectsUnknownInstallationBeforeCommit();
    }

    private static void rejectsUnknownInstallationBeforeCommit() {
        FakeInbox inbox = new FakeInbox();
        Events events = new Events(inbox);
        InboxCoordinator coordinator = coordinator(inbox, events);
        InboxMessage foreign = new InboxMessage("installation-b", "message-2", 8,
                1_900_000_000_000L, "", "normal", "{}");
        expectThrows(SecurityException.class, () -> coordinator.receive(foreign, events));
        assertEquals("", events.order.toString(), "unknown installation side effects");
    }

    private static void commitsBeforeAckAndDispatch() throws Exception {
        FakeInbox inbox = new FakeInbox();
        Events events = new Events(inbox);
        coordinator(inbox, events).receive(message(), events);
        assertEquals("store,ack,dispatch,delivered", events.order.toString(), "pipeline order");
    }

    private static void failedCommitDoesNotAck() {
        FakeInbox inbox = new FakeInbox();
        inbox.failStore = true;
        Events events = new Events(inbox);
        expectThrows(Exception.class, () -> coordinator(inbox, events).receive(message(), events));
        assertEquals("", events.order.toString(), "no side effect before commit");
    }

    private static void duplicateIsAckedWithoutSecondApplicationDelivery() throws Exception {
        FakeInbox inbox = new FakeInbox();
        Events events = new Events(inbox);
        InboxCoordinator coordinator = coordinator(inbox, events);
        coordinator.receive(message(), events);
        events.order.setLength(0);
        coordinator.receive(message(), events);
        assertEquals("store,ack", events.order.toString(), "duplicate behavior");
    }

    private static void lostAckRetriesCommittedMessageThenDispatches() throws Exception {
        FakeInbox inbox = new FakeInbox();
        Events events = new Events(inbox);
        events.failAck = true;
        InboxCoordinator coordinator = coordinator(inbox, events);
        expectThrows(Exception.class, () -> coordinator.receive(message(), events));
        assertEquals("store,ack", events.order.toString(), "failed ACK order");
        events.failAck = false;
        events.order.setLength(0);
        coordinator.receive(message(), events);
        assertEquals("store,ack,dispatch,delivered", events.order.toString(), "retry order");
    }

    private static InboxCoordinator coordinator(FakeInbox inbox, Events events) {
        return new InboxCoordinator(inbox, events, installationId ->
                "installation-a".equals(installationId));
    }

    private static InboxMessage message() {
        return new InboxMessage("installation-a", "message-1", 7, 1_900_000_000_000L,
                "orders", "high", "{\"title\":\"ready\"}");
    }

    private static final class FakeInbox implements SystemInbox {
        final Map<String, InboxMessage> messages = new HashMap<>();
        final Map<String, Boolean> delivered = new HashMap<>();
        Events events;
        boolean failStore;
        public void store(InboxMessage message) throws Exception {
            if (failStore) throw new Exception("disk unavailable");
            InboxMessage existing = messages.get(message.messageId);
            if (existing != null && (existing.sequence != message.sequence
                    || !existing.installationId.equals(message.installationId))) {
                throw new SecurityException("conflicting duplicate");
            }
            messages.putIfAbsent(message.messageId, message);
            delivered.putIfAbsent(message.messageId, false);
            if (events != null) events.append("store");
        }
        public boolean isApplicationDeliveryPending(String id) { return !delivered.get(id); }
        public boolean isApplicationDispatchPending(String id) { return !delivered.get(id); }
        public void markApplicationDispatched(String id) {
            delivered.put(id, true);
            events.append("delivered");
        }
        public InboxMessage pendingForInstallation(String id) {
            return messages.values().stream().filter(value -> value.installationId.equals(id)
                    && !delivered.get(value.messageId)).findFirst().orElse(null);
        }
        public boolean messageBelongsToInstallation(String messageId, String installationId) {
            InboxMessage message = messages.get(messageId);
            return message != null && message.installationId.equals(installationId);
        }
        public void markApplicationDelivered(String id) { delivered.put(id, true); }
        public long lastCommittedSequence() {
            return messages.values().stream().mapToLong(value -> value.sequence).max().orElse(0);
        }
    }

    private static final class Events implements InboxCoordinator.DeviceAcknowledger,
            InboxCoordinator.ApplicationDispatcher {
        final StringBuilder order = new StringBuilder();
        boolean failAck;
        Events(FakeInbox inbox) { inbox.events = this; }
        void append(String value) {
            if (order.length() > 0) order.append(',');
            order.append(value);
        }
        public void acknowledge(String installationId, String messageId, long sequence)
                throws Exception {
            append("ack");
            if (failAck) throw new Exception("socket closed");
        }
        public boolean dispatch(InboxMessage message) {
            append("dispatch");
            return true;
        }
    }

    private interface ThrowingAction { void run() throws Exception; }
    private static void expectThrows(Class<? extends Throwable> type, ThrowingAction action) {
        try { action.run(); } catch (Throwable error) {
            if (type.isInstance(error)) return;
            throw new AssertionError("unexpected exception", error);
        }
        throw new AssertionError("expected " + type.getSimpleName());
    }
    private static void assertEquals(Object expected, Object actual, String message) {
        if (!expected.equals(actual)) {
            throw new AssertionError(message + ": expected=" + expected + " actual=" + actual);
        }
    }
}
