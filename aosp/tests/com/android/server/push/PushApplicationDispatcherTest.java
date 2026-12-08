// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

public final class PushApplicationDispatcherTest {
    public static void main(String[] args) {
        routesOnlyToOwningInstallation();
    }

    private static void routesOnlyToOwningInstallation() {
        PushApplicationDispatcher dispatcher = new PushApplicationDispatcher();
        int[] appA = {0};
        int[] appB = {0};
        dispatcher.setListener("installation-a", messageId -> { appA[0]++; return true; });
        dispatcher.setListener("installation-b", messageId -> { appB[0]++; return true; });

        InboxMessage message = new InboxMessage("installation-a", "message-1", 1,
                1_900_000_000_000L, "", "normal", "{}");
        if (!dispatcher.dispatch(message)) throw new AssertionError("app A was not notified");
        assertEquals(1, appA[0], "app A callback");
        assertEquals(0, appB[0], "app B isolation");

        dispatcher.setListener("installation-a", null);
        if (dispatcher.dispatch(message)) throw new AssertionError("cleared listener dispatched");
    }

    private static void assertEquals(int expected, int actual, String message) {
        if (expected != actual) {
            throw new AssertionError(message + ": expected=" + expected + " actual=" + actual);
        }
    }
}
