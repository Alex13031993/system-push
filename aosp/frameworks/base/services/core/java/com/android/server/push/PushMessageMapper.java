// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import org.json.JSONException;
import org.json.JSONObject;

import java.util.Objects;

/** Maps a validated Protocol v2 delivery envelope to the durable inbox contract. */
final class PushMessageMapper {
    private PushMessageMapper() {}

    static InboxMessage toInboxMessage(PushProtocolV2.PushMessage message)
            throws JSONException {
        Objects.requireNonNull(message, "message");

        JSONObject payload = new JSONObject();

        if (message.notificationJson != null) {
            payload.put("notification", new JSONObject(message.notificationJson));
        }

        if (message.dataJson != null) {
            payload.put("data", new JSONObject(message.dataJson));
        }

        return new InboxMessage(
                message.installationId,
                message.messageId,
                message.sequence,
                message.expiresAtMillis,
                message.collapseKey,
                message.priority,
                payload.toString());
    }
}
