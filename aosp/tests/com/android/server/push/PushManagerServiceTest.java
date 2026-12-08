// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.app.push.IPushManager;
import android.content.Context;
import android.content.pm.PackageManager;
import android.os.Binder;

import java.util.HashMap;
import java.util.Map;
import java.util.Objects;

public final class PushManagerServiceTest {
    public static void main(String[] args) {
        PackageManager packageManager = new PackageManager();
        packageManager.addPackageForTest("dev.example.a", 10_101, new byte[] {1, 2, 3});
        packageManager.addPackageForTest("dev.example.b", 10_102, new byte[] {4, 5, 6});
        Context context = new Context(packageManager);
        FakeTransport transport = new FakeTransport();
        FakeInbox inbox = new FakeInbox();
        PushTransportLifecycle disabled = SystemPushTransportFactory.create(
                context, new PushManagerCore(), inbox, new PushApplicationDispatcher());
        if (!(disabled instanceof DisabledTransport)) {
            throw new AssertionError("P0/P1 factory must return DisabledTransport");
        }
        disabled.start();
        disabled.start();
        disabled.stop();
        disabled.stop();
        PushManagerService service = new PushManagerService(context, transport, inbox);
        service.onStart();
        assertEquals(1, transport.startCount, "system transport started at boot");

        assertEquals(PushManagerService.SERVICE_NAME, service.publishedNameForTest(), "service name");
        Object published = service.publishedServiceForTest();
        if (!(published instanceof IPushManager)) {
            throw new AssertionError("published service does not implement IPushManager");
        }

        Binder.setCallingUidForTest(10_101);
        int version = ((IPushManager) published).getApiVersion();
        if (version != PushManagerCore.API_VERSION) {
            throw new AssertionError("unexpected API version " + version);
        }
        IPushManager manager = (IPushManager) published;
        manager.registerInstallation("dev.example.a", "installation-a");
        assertEquals("installation-a", manager.getInstallationId("dev.example.a"), "app A binding");
        inbox.storeUnchecked(new InboxMessage("installation-a", "message-a", 1,
                1_900_000_000_000L, "", "normal", "{\"message_id\":\"message-a\"}"));
        assertEquals("{\"message_id\":\"message-a\"}",
                manager.getPendingMessage("dev.example.a"), "app A pending message");
        int[] callbacks = {0};
        manager.setMessageListener("dev.example.a", messageId -> {
            assertEquals("message-a", messageId, "listener message");
            callbacks[0]++;
        });
        manager.setMessageListener("dev.example.a", messageId -> callbacks[0]++);
        assertEquals(1, callbacks[0], "pending listener reconciliation is idempotent");

        Binder.setCallingUidForTest(10_102);
        expectThrows(SecurityException.class,
                () -> manager.getInstallationId("dev.example.a"));
        expectThrows(SecurityException.class,
                () -> manager.registerInstallation("dev.example.b", "installation-a"));
        expectThrows(SecurityException.class,
                () -> manager.acknowledgeApplicationMessage("dev.example.b", "message-a"));
        expectThrows(SecurityException.class,
                () -> manager.setMessageListener("dev.example.a", messageId -> {}));
        if (manager.ownsInstallation("dev.example.b", "installation-a")) {
            throw new AssertionError("app B claimed app A installation");
        }

        context.setPermissionGrantedForTest(false);
        expectThrows(SecurityException.class, manager::getApiVersion);

        context.setPermissionGrantedForTest(true);
        Binder.setCallingUidForTest(10_101);
        manager.acknowledgeApplicationMessage("dev.example.a", "message-a");
        assertEquals(null, manager.getPendingMessage("dev.example.a"), "application ACK state");
    }

    private static void assertEquals(Object expected, Object actual, String message) {
        if (!Objects.equals(expected, actual)) {
            throw new AssertionError(message + ": expected=" + expected + " actual=" + actual);
        }
    }

    private static void expectThrows(Class<? extends Throwable> type, Runnable action) {
        try {
            action.run();
        } catch (Throwable error) {
            if (type.isInstance(error)) {
                return;
            }
            throw new AssertionError("unexpected exception", error);
        }
        throw new AssertionError("expected " + type.getSimpleName());
    }

    private static final class FakeTransport implements PushTransportLifecycle {
        int startCount;
        public void start() { startCount++; }
        public void stop() {}
    }

    private static final class FakeInbox implements SystemInbox {
        final Map<String, InboxMessage> messages = new HashMap<>();
        final Map<String, Boolean> delivered = new HashMap<>();
        final Map<String, Boolean> dispatched = new HashMap<>();
        void storeUnchecked(InboxMessage message) {
            messages.put(message.messageId, message);
            delivered.put(message.messageId, false);
            dispatched.put(message.messageId, false);
        }
        public void store(InboxMessage message) { storeUnchecked(message); }
        public boolean isApplicationDeliveryPending(String id) { return !delivered.get(id); }
        public boolean isApplicationDispatchPending(String id) { return !dispatched.get(id); }
        public void markApplicationDispatched(String id) { dispatched.put(id, true); }
        public InboxMessage pendingForInstallation(String installationId) {
            return messages.values().stream().filter(message ->
                    message.installationId.equals(installationId)
                            && !delivered.get(message.messageId)).findFirst().orElse(null);
        }
        public boolean messageBelongsToInstallation(String messageId, String installationId) {
            InboxMessage message = messages.get(messageId);
            return message != null && message.installationId.equals(installationId);
        }
        public void markApplicationDelivered(String messageId) { delivered.put(messageId, true); }
        public long lastCommittedSequence() { return 1; }
    }
}
