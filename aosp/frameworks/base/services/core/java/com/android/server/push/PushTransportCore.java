// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.util.Slog;

import java.util.Objects;

/**
 * Android-independent state machine for the Protocol v2 system push transport.
 *
 * Socket ownership, scheduling and network observation belong to the Host.
 * Wire encoding/decoding belongs to PushProtocolV2.
 */
final class PushTransportCore {
    private static final String TAG = "PushTransportCore";
    enum State {
        STOPPED,
        WAITING_FOR_NETWORK,
        CONNECTING,
        AUTHENTICATING,
        CONNECTED,
        BACKOFF
    }

    interface Host {
        void connect(long generation);
        void send(long generation, String frame);
        void close(long generation, int code, String reason);
        void scheduleReconnect(long generation, long delayMillis);
        void cancelReconnect();
        void scheduleEstablishmentTimeout(long generation, long delayMillis);
        void cancelEstablishmentTimeout(String reason);
        void scheduleServerLiveness(long generation, long delayMillis);
        void cancelServerLiveness();
    }

    interface Identity {
        String getAssignedDeviceId() throws Exception;
        byte[] signChallenge(byte[] challenge) throws Exception;
    }

    interface RandomSource {
        long nextLong(long exclusiveUpperBound);
    }

    interface DeliveryHandler {
        void receive(
                PushProtocolV2.PushMessage message,
                InboxCoordinator.DeviceAcknowledger acknowledger)
                throws Exception;
    }

    private static final long INITIAL_BACKOFF_MILLIS = 1_000;
    private static final long MAX_BACKOFF_MILLIS = 60_000;
    private static final long ESTABLISHMENT_TIMEOUT_MILLIS = 60_000;
    private static final long MIN_HEARTBEAT_MILLIS = 30_000;
    private static final long MAX_HEARTBEAT_MILLIS = 30 * 60_000;
    private static final long SERVER_LIVENESS_HEARTBEAT_INTERVALS = 3;

    /*
     * Protocol v2 carries last_acked_sequence, but the current server does not
     * yet consume it for replay/resume. Do not substitute the durable inbox
     * commit cursor here: COMMIT != server-observed ACK.
     */
    private static final long LAST_ACKED_SEQUENCE_UNIMPLEMENTED = 0;

    private final Host mHost;
    private final Identity mIdentity;
    private final RandomSource mRandom;
    private final DeliveryHandler mDeliveryHandler;

    private long mGeneration;
    private long mHeartbeatRecommendedIntervalMillis;
    private int mReconnectAttempt;
    private boolean mNetworkAvailable;
    private State mState = State.STOPPED;

    PushTransportCore(Host host, Identity identity, RandomSource random) {
        this(host, identity, random, null);
    }

    PushTransportCore(Host host, Identity identity, RandomSource random,
            DeliveryHandler deliveryHandler) {
        mHost = Objects.requireNonNull(host, "host");
        mIdentity = Objects.requireNonNull(identity, "identity");
        mRandom = Objects.requireNonNull(random, "random");
        mDeliveryHandler = deliveryHandler;
    }

    synchronized void start() {
        start(true);
    }

    synchronized void start(boolean networkAvailable) {
        if (mState != State.STOPPED) {
            return;
        }

        mNetworkAvailable = networkAvailable;
        if (networkAvailable) {
            openNextGeneration();
        } else {
            mState = State.WAITING_FOR_NETWORK;
        }
    }

    synchronized void stop() {
        if (mState == State.STOPPED) {
            return;
        }

        long previousGeneration = mGeneration;
        mGeneration++;
        mNetworkAvailable = false;
        mState = State.STOPPED;

        mHost.cancelReconnect();
        mHost.cancelEstablishmentTimeout("stop");
        mHost.cancelServerLiveness();
        mHost.close(previousGeneration, 1000, "system push transport stopped");
    }

    synchronized void onSocketOpened(long generation) {
        if (!isCurrent(generation, State.CONNECTING)) {
            return;
        }

        try {
            String deviceId = requireDeviceId();
            mState = State.AUTHENTICATING;
            mHost.send(generation, PushProtocolV2.hello(deviceId));
        } catch (Exception error) {
            failConnection(generation, "device identity unavailable");
        }
    }

    synchronized void onServerFrame(long generation, String json) {
        final PushProtocolV2.ServerFrame frame;
        try {
            frame = PushProtocolV2.parseServerFrame(json);
        } catch (Exception error) {
            failConnection(generation, "invalid server frame");
            return;
        }

        switch (frame.type) {
            case CHALLENGE:
                onChallenge(generation, frame.challenge);
                break;

            case CONNECTED:
                onConnected(generation, frame.connected);
                break;

            case PING:
                onPing(generation, frame.ping);
                break;

            case ERROR:
                failConnection(generation, "gateway protocol error");
                break;

            case PUSH_MESSAGE:
                onPushMessage(generation, frame.pushMessage);
                break;

            default:
                failConnection(generation, "unsupported server frame");
                break;
        }
    }

    synchronized void onClosed(long generation) {
        if (generation != mGeneration
                || mState == State.STOPPED
                || mState == State.BACKOFF) {
            return;
        }

        mHost.cancelEstablishmentTimeout("socket_closed");
        mHost.cancelServerLiveness();

        if (mNetworkAvailable) {
            enterBackoff(generation);
        } else {
            mState = State.WAITING_FOR_NETWORK;
        }
    }

    synchronized void onEstablishmentTimer(long generation) {
        if (generation != mGeneration
                || (mState != State.CONNECTING && mState != State.AUTHENTICATING)) {
            return;
        }

        failConnection(generation, "connection establishment timeout");
    }

    synchronized void onReconnectTimer(long generation) {
        if (!isCurrent(generation, State.BACKOFF)) {
            return;
        }

        if (mNetworkAvailable) {
            openNextGeneration();
        } else {
            mState = State.WAITING_FOR_NETWORK;
        }
    }

    synchronized void onServerLivenessTimer(long generation) {
        if (!isCurrent(generation, State.CONNECTED)) {
            return;
        }

        failConnection(generation, "server liveness timeout");
    }

    synchronized void onNetworkAvailable(boolean networkChanged) {
        if (mState == State.STOPPED) {
            return;
        }

        if (mNetworkAvailable && !networkChanged) {
            return;
        }

        if (mNetworkAvailable) {
            invalidateConnection("network changed");
        }

        mNetworkAvailable = true;

        if (mState == State.WAITING_FOR_NETWORK) {
            scheduleNetworkRecovery();
        }
    }

    synchronized void onNetworkLost() {
        if (mState == State.STOPPED || !mNetworkAvailable) {
            return;
        }

        mNetworkAvailable = false;
        invalidateConnection("network lost");
        mState = State.WAITING_FOR_NETWORK;
    }

    synchronized State stateForTest() {
        return mState;
    }

    synchronized long generationForTest() {
        return mGeneration;
    }

    private void onChallenge(long generation, PushProtocolV2.Challenge challenge) {
        if (!isCurrent(generation, State.AUTHENTICATING)) {
            return;
        }

        if (challenge.expiresAtMillis <= System.currentTimeMillis()) {
            failConnection(generation, "authentication challenge expired");
            return;
        }

        try {
            String deviceId = requireDeviceId();
            byte[] signature = mIdentity.signChallenge(challenge.nonce);

            mHost.send(generation, PushProtocolV2.authenticate(
                    deviceId,
                    challenge.nonceBase64,
                    signature,
                    LAST_ACKED_SEQUENCE_UNIMPLEMENTED));
        } catch (Exception error) {
            failConnection(generation, "cannot authenticate device");
        }
    }

    private void onConnected(long generation, PushProtocolV2.Connected connected) {
        if (!isCurrent(generation, State.AUTHENTICATING)) {
            return;
        }

        long heartbeat = connected.heartbeatRecommendedIntervalMillis;
        if (heartbeat < MIN_HEARTBEAT_MILLIS || heartbeat > MAX_HEARTBEAT_MILLIS) {
            failConnection(generation, "unsafe heartbeat interval");
            return;
        }

        mReconnectAttempt = 0;
        mState = State.CONNECTED;
        mHost.cancelEstablishmentTimeout("protocol_connected");
        mHeartbeatRecommendedIntervalMillis = heartbeat;
        refreshServerLiveness(generation);
    }

    private void onPing(long generation, PushProtocolV2.Ping ping) {
        if (!isCurrent(generation, State.CONNECTED)) {
            return;
        }

        // A valid Protocol v2 PING proves bidirectional server activity.
        refreshServerLiveness(generation);

        try {
            mHost.send(generation, PushProtocolV2.pong(ping.id));
        } catch (Exception error) {
            failConnection(generation, "cannot send pong");
        }
    }

    private void onPushMessage(long generation, PushProtocolV2.PushMessage message) {
        if (!isCurrent(generation, State.CONNECTED)) {
            return;
        }
        // A valid push frame is also authoritative server activity.
        refreshServerLiveness(generation);

        if (mDeliveryHandler == null) {
            failConnection(generation, "push delivery is not enabled");
            return;
        }

        Slog.i(TAG, "P5 PUSH_RECEIVED generation=" + generation
                + " messageId=" + message.messageId
                + " installationId=" + message.installationId
                + " sequence=" + message.sequence);

        try {
            mDeliveryHandler.receive(message, (installationId, messageId, sequence) -> {
                if (!isCurrent(generation, State.CONNECTED)) {
                    throw new IllegalStateException(
                            "push connection is no longer current");
                }
                mHost.send(generation,
                        PushProtocolV2.acknowledge(
                                installationId, messageId, sequence));
            });
        } catch (Exception error) {
            Slog.e(TAG, "P5 DELIVERY_FAILURE generation=" + generation
                    + " messageId=" + message.messageId
                    + " sequence=" + message.sequence, error);
            failConnection(generation, "cannot commit push delivery");
        }
    }

    private void failConnection(long generation, String reason) {
        if (generation != mGeneration || mState == State.STOPPED) {
            return;
        }

        mHost.cancelEstablishmentTimeout("fail:" + reason);
        mHost.cancelServerLiveness();

        mHost.close(generation, 1002, reason);

        if (mNetworkAvailable) {
            enterBackoff(generation);
        } else {
            mState = State.WAITING_FOR_NETWORK;
        }
    }

    private void enterBackoff(long generation) {
        if (generation != mGeneration
                || mState == State.STOPPED
                || mState == State.BACKOFF
                || !mNetworkAvailable) {
            return;
        }

        mState = State.BACKOFF;

        long ceiling = INITIAL_BACKOFF_MILLIS << Math.min(mReconnectAttempt, 6);
        ceiling = Math.min(ceiling, MAX_BACKOFF_MILLIS);
        mReconnectAttempt++;

        mHost.scheduleReconnect(
                generation,
                mRandom.nextLong(ceiling + 1));
    }

    private void openNextGeneration() {
        if (!mNetworkAvailable) {
            mState = State.WAITING_FOR_NETWORK;
            return;
        }

        mGeneration++;
        mState = State.CONNECTING;
        mHost.scheduleEstablishmentTimeout(
                mGeneration, ESTABLISHMENT_TIMEOUT_MILLIS);
        mHost.connect(mGeneration);
    }

    private void scheduleNetworkRecovery() {
        mState = State.BACKOFF;
        long generation = mGeneration;

        mHost.scheduleReconnect(
                generation,
                mRandom.nextLong(INITIAL_BACKOFF_MILLIS + 1));
    }

    private void invalidateConnection(String reason) {
        long previousGeneration = mGeneration;
        mGeneration++;

        mHost.cancelReconnect();
        mHost.cancelEstablishmentTimeout("invalidate:" + reason);
        mHost.cancelServerLiveness();
        mHost.close(previousGeneration, 1001, reason);
    }

    private void refreshServerLiveness(long generation) {
        if (!isCurrent(generation, State.CONNECTED)) {
            return;
        }
        mHost.scheduleServerLiveness(
                generation,
                mHeartbeatRecommendedIntervalMillis
                        * SERVER_LIVENESS_HEARTBEAT_INTERVALS);
    }

    private boolean isCurrent(long generation, State expectedState) {
        return generation == mGeneration && mState == expectedState;
    }

    private String requireDeviceId() throws Exception {
        String deviceId = mIdentity.getAssignedDeviceId();
        if (deviceId == null || deviceId.isBlank()) {
            throw new IllegalStateException("assigned device ID is unavailable");
        }
        return deviceId;
    }
}
