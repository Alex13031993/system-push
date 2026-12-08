// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.util.Objects;
import java.nio.charset.StandardCharsets;

/** Validated Protocol v2 message persisted by system_server before device ACK. */
final class InboxMessage {
    final String installationId;
    final String messageId;
    final long sequence;
    final long expiresAtMillis;
    final String collapseKey;
    final String priority;
    final String payload;

    InboxMessage(String installationId, String messageId, long sequence, long expiresAtMillis,
            String collapseKey, String priority, String payload) {
        this.installationId = requireValue(installationId, "installationId");
        this.messageId = requireValue(messageId, "messageId");
        if (sequence <= 0) throw new IllegalArgumentException("sequence must be positive");
        if (expiresAtMillis <= 0) throw new IllegalArgumentException("expiry must be positive");
        this.sequence = sequence;
        this.expiresAtMillis = expiresAtMillis;
        this.collapseKey = collapseKey == null ? "" : collapseKey;
        this.priority = priority == null ? "normal" : priority;
        this.payload = Objects.requireNonNull(payload, "payload");
        if (payload.getBytes(StandardCharsets.UTF_8).length > 16 * 1024) {
            throw new IllegalArgumentException("payload exceeds protocol frame limit");
        }
    }

    private static String requireValue(String value, String name) {
        Objects.requireNonNull(value, name);
        if (value.isBlank()) throw new IllegalArgumentException(name + " must not be blank");
        if (value.length() > 256) throw new IllegalArgumentException(name + " is too long");
        return value;
    }
}
