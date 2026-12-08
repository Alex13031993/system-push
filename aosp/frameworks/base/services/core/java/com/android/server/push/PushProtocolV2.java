// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import org.json.JSONException;
import org.json.JSONObject;

import java.util.Base64;
import java.util.Iterator;
import java.util.Objects;

/**
 * Strict JSON codec for the device-oriented push.v2.json WebSocket protocol.
 *
 * This class contains no socket or Android lifecycle logic. It only translates
 * between Protocol v2 JSON frames and validated Java values.
 */
final class PushProtocolV2 {
    static final int PROTOCOL_VERSION = 2;
    static final String SUBPROTOCOL = "push.v2.json";

    enum ServerFrameType {
        CHALLENGE,
        CONNECTED,
        PUSH_MESSAGE,
        PING,
        ERROR
    }

    static final class ServerFrame {
        final ServerFrameType type;
        final Challenge challenge;
        final Connected connected;
        final PushMessage pushMessage;
        final Ping ping;
        final ErrorFrame error;

        private ServerFrame(ServerFrameType type, Challenge challenge, Connected connected,
                PushMessage pushMessage, Ping ping, ErrorFrame error) {
            this.type = type;
            this.challenge = challenge;
            this.connected = connected;
            this.pushMessage = pushMessage;
            this.ping = ping;
            this.error = error;
        }

        static ServerFrame challenge(Challenge value) {
            return new ServerFrame(ServerFrameType.CHALLENGE, value, null, null, null, null);
        }

        static ServerFrame connected(Connected value) {
            return new ServerFrame(ServerFrameType.CONNECTED, null, value, null, null, null);
        }

        static ServerFrame pushMessage(PushMessage value) {
            return new ServerFrame(ServerFrameType.PUSH_MESSAGE, null, null, value, null, null);
        }

        static ServerFrame ping(Ping value) {
            return new ServerFrame(ServerFrameType.PING, null, null, null, value, null);
        }

        static ServerFrame error(ErrorFrame value) {
            return new ServerFrame(ServerFrameType.ERROR, null, null, null, null, value);
        }
    }

    static final class Challenge {
        final String nonceBase64;
        final byte[] nonce;
        final long expiresAtMillis;

        Challenge(String nonceBase64, byte[] nonce, long expiresAtMillis) {
            this.nonceBase64 = nonceBase64;
            this.nonce = nonce.clone();
            this.expiresAtMillis = expiresAtMillis;
        }
    }

    static final class Connected {
        final String sessionId;
        final long heartbeatIntervalMillis;
        final long heartbeatMinIntervalMillis;
        final long heartbeatRecommendedIntervalMillis;
        final long heartbeatMaxIntervalMillis;
        final int heartbeatPolicyVersion;

        Connected(String sessionId, long heartbeatIntervalMillis,
                long heartbeatMinIntervalMillis, long heartbeatRecommendedIntervalMillis,
                long heartbeatMaxIntervalMillis, int heartbeatPolicyVersion) {
            this.sessionId = sessionId;
            this.heartbeatIntervalMillis = heartbeatIntervalMillis;
            this.heartbeatMinIntervalMillis = heartbeatMinIntervalMillis;
            this.heartbeatRecommendedIntervalMillis = heartbeatRecommendedIntervalMillis;
            this.heartbeatMaxIntervalMillis = heartbeatMaxIntervalMillis;
            this.heartbeatPolicyVersion = heartbeatPolicyVersion;
        }
    }

    /**
     * Server delivery envelope.
     *
     * notificationJson/dataJson deliberately stay as JSON strings here. Mapping
     * them to the public application-facing payload belongs to the inbox layer,
     * not to the wire codec.
     */
    static final class PushMessage {
        final String messageId;
        final long sequence;
        final String installationId;
        final long expiresAtMillis;
        final String priority;
        final String collapseKey;
        final String notificationJson;
        final String dataJson;
        final String rawJson;

        PushMessage(String messageId, long sequence, String installationId,
                long expiresAtMillis, String priority, String collapseKey,
                String notificationJson, String dataJson, String rawJson) {
            this.messageId = messageId;
            this.sequence = sequence;
            this.installationId = installationId;
            this.expiresAtMillis = expiresAtMillis;
            this.priority = priority;
            this.collapseKey = collapseKey;
            this.notificationJson = notificationJson;
            this.dataJson = dataJson;
            this.rawJson = rawJson;
        }
    }

    static final class Ping {
        final long id;

        Ping(long id) {
            this.id = id;
        }
    }

    static final class ErrorFrame {
        final String code;
        final String message;

        ErrorFrame(String code, String message) {
            this.code = code;
            this.message = message;
        }
    }

    private PushProtocolV2() {}

    static String hello(String deviceId) throws JSONException {
        requireValue(deviceId, "deviceId");

        JSONObject body = new JSONObject();
        body.put("device_id", deviceId);
        body.put("protocol_version", PROTOCOL_VERSION);

        JSONObject frame = new JSONObject();
        frame.put("hello", body);
        return frame.toString();
    }

    static String authenticate(String deviceId, String nonceBase64, byte[] signature,
            long lastAckedSequence) throws JSONException {
        requireValue(deviceId, "deviceId");
        requireValue(nonceBase64, "nonceBase64");
        Objects.requireNonNull(signature, "signature");

        if (signature.length == 0) {
            throw new IllegalArgumentException("signature must not be empty");
        }
        if (lastAckedSequence < 0) {
            throw new IllegalArgumentException("lastAckedSequence must not be negative");
        }

        // Reject malformed nonce before transmitting it back to the server.
        decodeBase64(nonceBase64, "nonce");

        JSONObject body = new JSONObject();
        body.put("device_id", deviceId);
        body.put("nonce", nonceBase64);
        body.put("signature", Base64.getEncoder().encodeToString(signature));
        body.put("last_acked_sequence", lastAckedSequence);

        JSONObject frame = new JSONObject();
        frame.put("authenticate", body);
        return frame.toString();
    }

    static String acknowledge(String installationId, String messageId, long sequence)
            throws JSONException {
        requireValue(installationId, "installationId");
        requireValue(messageId, "messageId");

        if (sequence <= 0) {
            throw new IllegalArgumentException("sequence must be positive");
        }

        JSONObject body = new JSONObject();
        body.put("installation_id", installationId);
        body.put("message_id", messageId);
        body.put("sequence", sequence);

        JSONObject frame = new JSONObject();
        frame.put("ack", body);
        return frame.toString();
    }

    static String pong(long id) throws JSONException {
        if (id <= 0) {
            throw new IllegalArgumentException("ping id must be positive");
        }

        JSONObject body = new JSONObject();
        body.put("id", id);

        JSONObject frame = new JSONObject();
        frame.put("pong", body);
        return frame.toString();
    }

    static ServerFrame parseServerFrame(String json) throws JSONException {
        requireValue(json, "json");

        JSONObject frame = new JSONObject(json);
        String type = requireSingleServerFrame(frame);
        JSONObject body = requireObject(frame, type);

        switch (type) {
            case "challenge":
                return ServerFrame.challenge(parseChallenge(body));

            case "connected":
                return ServerFrame.connected(parseConnected(body));

            case "push_message":
                return ServerFrame.pushMessage(parsePushMessage(body));

            case "ping":
                return ServerFrame.ping(parsePing(body));

            case "error":
                return ServerFrame.error(parseError(body));

            default:
                throw new IllegalArgumentException("unsupported server frame: " + type);
        }
    }

    private static Challenge parseChallenge(JSONObject body) throws JSONException {
        String nonceBase64 = requireJsonString(body, "nonce");
        byte[] nonce = decodeBase64(nonceBase64, "nonce");
        long expiresAtMillis = requirePositiveLong(body, "expires_at_ms");

        if (nonce.length < PushDeviceIdentity.MIN_CHALLENGE_BYTES
                || nonce.length > PushDeviceIdentity.MAX_CHALLENGE_BYTES) {
            throw new IllegalArgumentException("challenge length is outside supported bounds");
        }

        return new Challenge(nonceBase64, nonce, expiresAtMillis);
    }

    private static Connected parseConnected(JSONObject body) throws JSONException {
        String sessionId = requireJsonString(body, "session_id");
        long interval = requirePositiveLong(body, "heartbeat_interval_ms");

        long minimum = optionalPositiveLong(
                body, "heartbeat_min_interval_ms", interval);
        long recommended = optionalPositiveLong(
                body, "heartbeat_recommended_interval_ms", interval);
        long maximum = optionalPositiveLong(
                body, "heartbeat_max_interval_ms", interval);

        int policyVersion = body.optInt("heartbeat_policy_version", 1);
        if (policyVersion <= 0) {
            throw new IllegalArgumentException("heartbeat policy version must be positive");
        }

        if (recommended < minimum || maximum < recommended) {
            throw new IllegalArgumentException("invalid heartbeat interval bounds");
        }

        return new Connected(sessionId, interval, minimum, recommended, maximum, policyVersion);
    }

    private static PushMessage parsePushMessage(JSONObject body) throws JSONException {
        String messageId = requireJsonString(body, "message_id");
        long sequence = requirePositiveLong(body, "sequence");
        String installationId = requireJsonString(body, "installation_id");
        long expiresAtMillis = requirePositiveLong(body, "expires_at_ms");

        String priority = body.optString("priority", "normal");
        if (!"normal".equals(priority) && !"high".equals(priority)) {
            throw new IllegalArgumentException("unsupported push priority");
        }

        String collapseKey = body.optString("collapse_key", "");

        JSONObject notification = body.optJSONObject("notification");
        JSONObject data = body.optJSONObject("data");

        return new PushMessage(
                messageId,
                sequence,
                installationId,
                expiresAtMillis,
                priority,
                collapseKey,
                notification == null ? null : notification.toString(),
                data == null ? null : data.toString(),
                body.toString());
    }

    private static Ping parsePing(JSONObject body) throws JSONException {
        return new Ping(requirePositiveLong(body, "id"));
    }

    private static ErrorFrame parseError(JSONObject body) throws JSONException {
        String code = requireJsonString(body, "code");
        String message = body.optString("message", "");
        return new ErrorFrame(code, message);
    }

    private static String requireSingleServerFrame(JSONObject frame) {
        String found = null;
        int known = 0;

        Iterator<String> keys = frame.keys();
        while (keys.hasNext()) {
            String key = keys.next();
            if (!isKnownServerFrame(key)) {
                throw new IllegalArgumentException("unknown server frame field: " + key);
            }
            known++;
            found = key;
        }

        if (known != 1 || found == null) {
            throw new IllegalArgumentException("server frame must contain exactly one frame type");
        }
        return found;
    }

    private static boolean isKnownServerFrame(String key) {
        return "challenge".equals(key)
                || "connected".equals(key)
                || "push_message".equals(key)
                || "ping".equals(key)
                || "error".equals(key);
    }

    private static JSONObject requireObject(JSONObject parent, String name) throws JSONException {
        JSONObject value = parent.optJSONObject(name);
        if (value == null) {
            throw new IllegalArgumentException(name + " must be a JSON object");
        }
        return value;
    }

    private static String requireJsonString(JSONObject object, String name) throws JSONException {
        if (!object.has(name) || object.isNull(name)) {
            throw new IllegalArgumentException(name + " is required");
        }

        Object raw = object.get(name);
        if (!(raw instanceof String)) {
            throw new IllegalArgumentException(name + " must be a string");
        }

        return requireValue((String) raw, name);
    }

    private static long requirePositiveLong(JSONObject object, String name) throws JSONException {
        if (!object.has(name) || object.isNull(name)) {
            throw new IllegalArgumentException(name + " is required");
        }

        long value = object.getLong(name);
        if (value <= 0) {
            throw new IllegalArgumentException(name + " must be positive");
        }
        return value;
    }

    private static long optionalPositiveLong(JSONObject object, String name, long fallback)
            throws JSONException {
        if (!object.has(name) || object.isNull(name)) {
            return fallback;
        }

        long value = object.getLong(name);
        if (value <= 0) {
            throw new IllegalArgumentException(name + " must be positive");
        }
        return value;
    }

    private static byte[] decodeBase64(String value, String name) {
        try {
            byte[] result = Base64.getDecoder().decode(value);
            if (result.length == 0) {
                throw new IllegalArgumentException(name + " must not decode to empty data");
            }
            return result;
        } catch (IllegalArgumentException error) {
            throw new IllegalArgumentException(name + " is not valid standard Base64", error);
        }
    }

    private static String requireValue(String value, String name) {
        Objects.requireNonNull(value, name);
        if (value.isBlank()) {
            throw new IllegalArgumentException(name + " must not be blank");
        }
        return value;
    }
}
