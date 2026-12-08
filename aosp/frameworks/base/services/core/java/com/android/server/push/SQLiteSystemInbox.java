// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.database.sqlite.SQLiteDatabase;
import android.database.sqlite.SQLiteOpenHelper;

/** Durable system_server inbox. ACK is emitted only after {@link #store} commits. */
final class SQLiteSystemInbox extends SQLiteOpenHelper implements SystemInbox, ApplicationBindingStore {
    private static final String DATABASE_NAME = "pushservice-inbox.db";
    private static final int DATABASE_VERSION = 1;

    SQLiteSystemInbox(Context context) {
        super(context.createDeviceProtectedStorageContext(), DATABASE_NAME, null, DATABASE_VERSION);
    }

    @Override
    public void onCreate(SQLiteDatabase database) {
        database.execSQL("CREATE TABLE inbox_messages ("
                + "message_id TEXT PRIMARY KEY NOT NULL,"
                + "installation_id TEXT NOT NULL,"
                + "sequence INTEGER NOT NULL UNIQUE,"
                + "expires_at_ms INTEGER NOT NULL,"
                + "collapse_key TEXT NOT NULL,"
                + "priority TEXT NOT NULL,"
                + "payload TEXT NOT NULL,"
                + "dispatch_state TEXT NOT NULL DEFAULT 'pending',"
                + "application_state TEXT NOT NULL DEFAULT 'pending',"
                + "received_at_ms INTEGER NOT NULL)");
        database.execSQL("CREATE INDEX inbox_pending_installation ON inbox_messages"
                + "(installation_id, application_state, sequence)");
        database.execSQL("CREATE TABLE application_bindings ("
                + "package_name TEXT PRIMARY KEY NOT NULL,"
                + "uid INTEGER NOT NULL,"
                + "certificate_sha256 TEXT NOT NULL,"
                + "installation_id TEXT NOT NULL UNIQUE)");
    }

    @Override
    public void onUpgrade(SQLiteDatabase database, int oldVersion, int newVersion) {
        throw new IllegalStateException("unsupported inbox schema upgrade " + oldVersion
                + " -> " + newVersion);
    }

    @Override
    public void store(InboxMessage message) {
        SQLiteDatabase database = getWritableDatabase();
        database.beginTransaction();
        try {
            InboxMessage existing = findByMessageId(database, message.messageId);
            if (existing != null) {
                enforceIdentical(existing, message);
            } else {
                ContentValues values = values(message);
                database.insertOrThrow("inbox_messages", null, values);
            }
            database.setTransactionSuccessful();
        } finally {
            database.endTransaction();
        }
    }

    @Override
    public boolean isApplicationDeliveryPending(String messageId) {
        try (Cursor cursor = getReadableDatabase().query("inbox_messages",
                new String[] {"application_state"}, "message_id=?",
                new String[] {messageId}, null, null, null)) {
            return cursor.moveToFirst() && "pending".equals(cursor.getString(0));
        }
    }

    @Override
    public boolean isApplicationDispatchPending(String messageId) {
        try (Cursor cursor = getReadableDatabase().query("inbox_messages",
                new String[] {"dispatch_state"}, "message_id=?",
                new String[] {messageId}, null, null, null)) {
            return cursor.moveToFirst() && "pending".equals(cursor.getString(0));
        }
    }

    @Override
    public void markApplicationDispatched(String messageId) {
        ContentValues values = new ContentValues();
        values.put("dispatch_state", "notified");
        getWritableDatabase().update("inbox_messages", values,
                "message_id=? AND dispatch_state='pending'", new String[] {messageId});
    }

    @Override
    public InboxMessage pendingForInstallation(String installationId) {
        try (Cursor cursor = getReadableDatabase().query("inbox_messages", columns(),
                "installation_id=? AND application_state='pending' AND expires_at_ms>?",
                new String[] {installationId, Long.toString(System.currentTimeMillis())},
                null, null, "sequence ASC", "1")) {
            return cursor.moveToFirst() ? read(cursor) : null;
        }
    }

    @Override
    public boolean messageBelongsToInstallation(String messageId, String installationId) {
        try (Cursor cursor = getReadableDatabase().query("inbox_messages",
                new String[] {"message_id"}, "message_id=? AND installation_id=?",
                new String[] {messageId, installationId}, null, null, null)) {
            return cursor.moveToFirst();
        }
    }

    @Override
    public void markApplicationDelivered(String messageId) {
        ContentValues values = new ContentValues();
        values.put("application_state", "delivered");
        if (getWritableDatabase().update("inbox_messages", values,
                "message_id=? AND application_state='pending'", new String[] {messageId}) == 0
                && isApplicationDeliveryPending(messageId)) {
            throw new IllegalStateException("cannot mark application delivery");
        }
    }

    @Override
    public long lastCommittedSequence() {
        try (Cursor cursor = getReadableDatabase().rawQuery(
                "SELECT COALESCE(MAX(sequence), 0) FROM inbox_messages", null)) {
            return cursor.moveToFirst() ? cursor.getLong(0) : 0;
        }
    }

    @Override
    public void storeBinding(CallerIdentity caller, String installationId) {
        SQLiteDatabase database = getWritableDatabase();
        database.beginTransaction();
        try (Cursor packageCursor = database.query("application_bindings",
                new String[] {"uid", "certificate_sha256", "installation_id"},
                "package_name=?", new String[] {caller.packageName}, null, null, null)) {
            if (packageCursor.moveToFirst()) {
                if (packageCursor.getInt(0) != caller.uid
                        || !packageCursor.getString(1).equals(caller.signingCertificateSha256)
                        || !packageCursor.getString(2).equals(installationId)) {
                    throw new SecurityException("conflicting durable application binding");
                }
            } else {
                ContentValues values = new ContentValues();
                values.put("package_name", caller.packageName);
                values.put("uid", caller.uid);
                values.put("certificate_sha256", caller.signingCertificateSha256);
                values.put("installation_id", installationId);
                database.insertOrThrow("application_bindings", null, values);
            }
            database.setTransactionSuccessful();
        } finally {
            database.endTransaction();
        }
    }

    @Override
    public java.util.List<ApplicationBindingStore.StoredBinding> loadBindings() {
        java.util.ArrayList<ApplicationBindingStore.StoredBinding> bindings =
                new java.util.ArrayList<>();
        try (Cursor cursor = getReadableDatabase().query("application_bindings",
                new String[] {"uid", "package_name", "certificate_sha256", "installation_id"},
                null, null, null, null, "package_name ASC")) {
            while (cursor.moveToNext()) {
                bindings.add(new ApplicationBindingStore.StoredBinding(
                        new CallerIdentity(cursor.getInt(0), cursor.getString(1),
                                cursor.getString(2)), cursor.getString(3)));
            }
        }
        return bindings;
    }

    @Override
    public void replaceAuthorizedBinding(CallerIdentity caller, String installationId,
            String expectedPreviousInstallation) {
        SQLiteDatabase db=getWritableDatabase();db.beginTransaction();
        try {
            ContentValues values=new ContentValues();values.put("uid",caller.uid);
            values.put("certificate_sha256",caller.signingCertificateSha256);
            values.put("installation_id",installationId);
            int count=db.update("application_bindings",values,
                    "package_name=? AND installation_id=?",
                    new String[]{caller.packageName,expectedPreviousInstallation});
            if(count!=1)throw new SecurityException("binding changed during enrollment");
            db.setTransactionSuccessful();
        } finally {db.endTransaction();}
    }

    @Override
    public boolean deleteBinding(String packageName) {
        return getWritableDatabase().delete("application_bindings", "package_name=?",
                new String[] {packageName}) == 1;
    }

    private static ContentValues values(InboxMessage message) {
        ContentValues values = new ContentValues();
        values.put("message_id", message.messageId);
        values.put("installation_id", message.installationId);
        values.put("sequence", message.sequence);
        values.put("expires_at_ms", message.expiresAtMillis);
        values.put("collapse_key", message.collapseKey);
        values.put("priority", message.priority);
        values.put("payload", message.payload);
        values.put("received_at_ms", System.currentTimeMillis());
        return values;
    }

    private static String[] columns() {
        return new String[] {"installation_id", "message_id", "sequence", "expires_at_ms",
                "collapse_key", "priority", "payload"};
    }

    private static InboxMessage findByMessageId(SQLiteDatabase database, String messageId) {
        try (Cursor cursor = database.query("inbox_messages", columns(), "message_id=?",
                new String[] {messageId}, null, null, null)) {
            return cursor.moveToFirst() ? read(cursor) : null;
        }
    }

    private static InboxMessage read(Cursor cursor) {
        return new InboxMessage(cursor.getString(0), cursor.getString(1), cursor.getLong(2),
                cursor.getLong(3), cursor.getString(4), cursor.getString(5), cursor.getString(6));
    }

    private static void enforceIdentical(InboxMessage existing, InboxMessage candidate) {
        if (!existing.installationId.equals(candidate.installationId)
                || existing.sequence != candidate.sequence
                || existing.expiresAtMillis != candidate.expiresAtMillis
                || !existing.collapseKey.equals(candidate.collapseKey)
                || !existing.priority.equals(candidate.priority)
                || !existing.payload.equals(candidate.payload)) {
            throw new SecurityException("conflicting duplicate push message");
        }
    }
}
