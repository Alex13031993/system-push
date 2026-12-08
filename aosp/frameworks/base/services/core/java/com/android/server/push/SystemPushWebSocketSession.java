// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.ProtocolException;
import java.nio.ByteBuffer;
import java.nio.charset.CharacterCodingException;
import java.nio.charset.CodingErrorAction;
import java.nio.charset.StandardCharsets;
import java.util.Objects;
import java.util.Random;

/**
 * Processes RFC 6455 frames for one established system push WebSocket.
 *
 * HTTP Upgrade and socket ownership belong to SystemPushWebSocket.
 */
final class SystemPushWebSocketSession {
    interface Listener {
        void onTextMessage(String message);

        void onClose(int code, String reason);
    }

    private static final int MAX_MESSAGE_BYTES = 64 * 1024;

    private final InputStream mInput;
    private final OutputStream mOutput;
    private final Random mRandom;
    private final Listener mListener;

    private ByteArrayOutputStream mFragmentedMessage;

    SystemPushWebSocketSession(
            InputStream input,
            OutputStream output,
            Random random,
            Listener listener) {
        mInput = Objects.requireNonNull(input, "input");
        mOutput = Objects.requireNonNull(output, "output");
        mRandom = Objects.requireNonNull(random, "random");
        mListener = Objects.requireNonNull(listener, "listener");
    }

    void readNextFrame() throws IOException {
        SystemPushWebSocketFrameCodec.Frame frame =
                SystemPushWebSocketFrameCodec.readServerFrame(mInput);

        switch (frame.opcode) {
            case SystemPushWebSocketFrameCodec.OPCODE_TEXT:
                onTextFrame(frame);
                return;

            case SystemPushWebSocketFrameCodec.OPCODE_CONTINUATION:
                onContinuationFrame(frame);
                return;

            case SystemPushWebSocketFrameCodec.OPCODE_PING:
                SystemPushWebSocketFrameCodec.writePong(
                        mOutput, frame.payload, mRandom);
                return;

            case SystemPushWebSocketFrameCodec.OPCODE_PONG:
                return;

            case SystemPushWebSocketFrameCodec.OPCODE_CLOSE:
                onCloseFrame(frame.payload);
                return;

            default:
                throw new ProtocolException(
                        "unsupported websocket opcode");
        }
    }

    void sendText(String message) throws IOException {
        SystemPushWebSocketFrameCodec.writeText(
                mOutput, message, mRandom);
    }

    void sendClose(int code, String reason) throws IOException {
        SystemPushWebSocketFrameCodec.writeClose(
                mOutput, code, reason, mRandom);
    }

    private void onTextFrame(
            SystemPushWebSocketFrameCodec.Frame frame)
            throws IOException {
        if (mFragmentedMessage != null) {
            throw new ProtocolException(
                    "new text frame during fragmented message");
        }

        if (frame.finalFrame) {
            checkMessageSize(frame.payload.length);
            mListener.onTextMessage(decodeUtf8(frame.payload, 0, frame.payload.length));
            return;
        }

        mFragmentedMessage = new ByteArrayOutputStream();
        appendFragment(frame.payload);
    }

    private void onContinuationFrame(
            SystemPushWebSocketFrameCodec.Frame frame)
            throws IOException {
        if (mFragmentedMessage == null) {
            throw new ProtocolException(
                    "continuation without initial text frame");
        }

        appendFragment(frame.payload);

        if (!frame.finalFrame) {
            return;
        }

        byte[] message = mFragmentedMessage.toByteArray();
        mFragmentedMessage = null;

        mListener.onTextMessage(decodeUtf8(message, 0, message.length));
    }

    private void appendFragment(byte[] payload)
            throws IOException {
        long newSize =
                (long) mFragmentedMessage.size() + payload.length;

        checkMessageSize(newSize);
        mFragmentedMessage.write(payload);
    }

    private static void checkMessageSize(long size)
            throws ProtocolException {
        if (size > MAX_MESSAGE_BYTES) {
            throw new ProtocolException(
                    "websocket message too large");
        }
    }

    private static String decodeUtf8(
            byte[] bytes, int offset, int length)
            throws ProtocolException {
        try {
            return StandardCharsets.UTF_8
                    .newDecoder()
                    .onMalformedInput(CodingErrorAction.REPORT)
                    .onUnmappableCharacter(CodingErrorAction.REPORT)
                    .decode(ByteBuffer.wrap(bytes, offset, length))
                    .toString();
        } catch (CharacterCodingException e) {
            throw new ProtocolException("invalid websocket UTF-8");
        }
    }

    private void onCloseFrame(byte[] payload)
            throws IOException {
        if (payload.length == 1) {
            throw new ProtocolException(
                    "invalid websocket close payload");
        }

        int code = 1005;
        String reason = "";

        if (payload.length >= 2) {
            code =
                    ((payload[0] & 0xff) << 8)
                            | (payload[1] & 0xff);

            reason =
                    decodeUtf8(
                            payload,
                            2,
                            payload.length - 2);
        }

        mListener.onClose(code, reason);
    }
}
