// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertNotNull;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertThrows;
import static org.junit.Assert.assertTrue;

import android.content.Context;
import android.database.sqlite.SQLiteConstraintException;

import org.junit.After;
import org.junit.Before;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.RuntimeEnvironment;
import org.robolectric.annotation.Config;

@RunWith(RobolectricTestRunner.class)
@Config(sdk = 35)
public final class SQLiteSystemInboxTest {
    private Context mContext;
    private SQLiteSystemInbox mInbox;

    @Before
    public void setUp() {
        mContext = RuntimeEnvironment.getApplication();
        mContext.deleteDatabase("pushservice-inbox.db");
        mInbox = new SQLiteSystemInbox(mContext);
    }

    @After
    public void tearDown() {
        mInbox.close();
        mContext.deleteDatabase("pushservice-inbox.db");
    }

    @Test
    public void survivesReopenAndTracksApplicationDelivery() {
        InboxMessage message = message("message-1", 8, "payload-1");
        mInbox.store(message);
        assertEquals(8, mInbox.lastCommittedSequence());
        mInbox.close();

        mInbox = new SQLiteSystemInbox(mContext);
        InboxMessage restored = mInbox.pendingForInstallation("installation-a");
        assertNotNull(restored);
        assertEquals("message-1", restored.messageId);
        assertTrue(mInbox.messageBelongsToInstallation("message-1", "installation-a"));
        assertFalse(mInbox.messageBelongsToInstallation("message-1", "installation-b"));
        assertTrue(mInbox.isApplicationDispatchPending("message-1"));
        mInbox.markApplicationDispatched("message-1");
        assertFalse(mInbox.isApplicationDispatchPending("message-1"));
        assertTrue(mInbox.isApplicationDeliveryPending("message-1"));

        mInbox.store(message); // identical delivery retry is idempotent
        mInbox.markApplicationDelivered("message-1");
        assertNull(mInbox.pendingForInstallation("installation-a"));
    }

    @Test
    public void rejectsConflictingMessageAndSequenceDuplicates() {
        mInbox.store(message("message-1", 8, "payload-1"));
        assertThrows(SecurityException.class,
                () -> mInbox.store(message("message-1", 8, "changed")));
        assertThrows(SQLiteConstraintException.class,
                () -> mInbox.store(message("message-2", 8, "payload-2")));
    }

    @Test
    public void restoresApplicationBindingAcrossReopen() {
        CallerIdentity caller = new CallerIdentity(10_101, "dev.example.a", "cert-a");
        mInbox.storeBinding(caller, "installation-a");
        mInbox.close();

        mInbox = new SQLiteSystemInbox(mContext);
        assertEquals(1, mInbox.loadBindings().size());
        ApplicationBindingStore.StoredBinding restored = mInbox.loadBindings().get(0);
        assertEquals("dev.example.a", restored.caller.packageName);
        assertEquals("installation-a", restored.installationId);
        mInbox.storeBinding(caller, "installation-a");
        assertThrows(SecurityException.class, () -> mInbox.storeBinding(
                new CallerIdentity(10_101, "dev.example.a", "changed-cert"),
                "installation-a"));
    }

    @Test
    public void authorizedReplacementIsCompareAndSwapAndPreservesInbox() {
        CallerIdentity old=new CallerIdentity(10101,"dev.example.a","cert-a");
        CallerIdentity next=new CallerIdentity(10102,"dev.example.a","cert-b");
        mInbox.storeBinding(old,"installation-a");mInbox.store(message("retained",91,"retained payload"));
        assertThrows(SecurityException.class,()->mInbox.replaceAuthorizedBinding(next,"installation-b","wrong"));
        mInbox.replaceAuthorizedBinding(next,"installation-b","installation-a");
        assertEquals("installation-b",mInbox.loadBindings().get(0).installationId);
        assertEquals(91,mInbox.lastCommittedSequence());assertNotNull(mInbox.pendingForInstallation("installation-a"));
        mInbox.close();mInbox=new SQLiteSystemInbox(mContext);
        assertEquals("installation-b",mInbox.loadBindings().get(0).installationId);assertEquals(91,mInbox.lastCommittedSequence());
    }

    private static InboxMessage message(String id, long sequence, String payload) {
        return new InboxMessage("installation-a", id, sequence,
                System.currentTimeMillis() + 60_000, "orders", "high", payload);
    }
}
