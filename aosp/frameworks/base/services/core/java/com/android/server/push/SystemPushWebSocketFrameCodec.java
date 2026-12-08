// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.io.EOFException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.ProtocolException;
import java.nio.charset.StandardCharsets;
import java.util.Random;

/** Minimal RFC 6455 frame codec used by the system push WebSocket transport. */
final class SystemPushWebSocketFrameCodec {
    static final int OPCODE_CONTINUATION = 0x0;
    static final int OPCODE_TEXT = 0x1;
    static final int OPCODE_CLOSE = 0x8;
    static final int OPCODE_PING = 0x9;
    static final int OPCODE_PONG = 0xA;

    private static final int MASK_FLAG = 0x80;
    private static final int FIN_FLAG = 0x80;
    private static final int OPCODE_MASK = 0x0f;
    private static final int RSV_MASK = 0x70;
    private static final int LENGTH_MASK = 0x7f;

    private static final long MAX_FRAME_PAYLOAD_BYTES = 64 * 1024;

    static final class Frame {
        final boolean finalFrame;
        final int opcode;
        final byte[] payload;

        Frame(boolean finalFrame, int opcode, byte[] payload) {
            this.finalFrame = finalFrame;
            this.opcode = opcode;
            this.payload = payload;
        }

        String text() throws ProtocolException {
            if (opcode != OPCODE_TEXT && opcode != OPCODE_CONTINUATION) {
                throw new ProtocolException("frame is not text data");
            }
            return new String(payload, StandardCharsets.UTF_8);
        }
    }

    private SystemPushWebSocketFrameCodec() {}

    /** Reads one server frame. Server-to-client frames must not be masked. */
    static Frame readServerFrame(InputStream input) throws IOException {
        int first = readByte(input);
        int second = readByte(input);

        if ((first & RSV_MASK) != 0) {
            throw new ProtocolException("websocket extensions are not supported");
        }

        boolean finalFrame = (first & FIN_FLAG) != 0;
        int opcode = first & OPCODE_MASK;

        validateOpcode(opcode);

        boolean control = (opcode & 0x8) != 0;

        if (control && !finalFrame) {
            throw new ProtocolException("fragmented control frame");
        }

        if ((second & MASK_FLAG) != 0) {
            throw new ProtocolException("masked server frame");
        }

        long payloadLength = second & LENGTH_MASK;

        if (payloadLength == 126) {
            payloadLength =
                    ((long) readByte(input) << 8)
                            | readByte(input);
        } else if (payloadLength == 127) {
            payloadLength = readLong(input);

            if (payloadLength < 0) {
                throw new ProtocolException("invalid websocket frame length");
            }
        }

        if (control && payloadLength > 125) {
            throw new ProtocolException("control frame payload too large");
        }

        if (payloadLength > MAX_FRAME_PAYLOAD_BYTES) {
            throw new ProtocolException("websocket frame payload too large");
        }

        byte[] payload = new byte[(int) payloadLength];
        readFully(input, payload);

        return new Frame(finalFrame, opcode, payload);
    }

    static void writeText(
            OutputStream output,
            String text,
            Random random)
            throws IOException {
        writeClientFrame(
                output,
                OPCODE_TEXT,
                text.getBytes(StandardCharsets.UTF_8),
                random);
    }

    static void writePong(
            OutputStream output,
            byte[] payload,
            Random random)
            throws IOException {
        if (payload.length > 125) {
            throw new ProtocolException("pong payload too large");
        }

        writeClientFrame(output, OPCODE_PONG, payload, random);
    }

    static void writeClose(
            OutputStream output,
            int code,
            String reason,
            Random random)
            throws IOException {
        if (code < 1000 || code >= 5000) {
            throw new IllegalArgumentException("invalid close code");
        }

        byte[] reasonBytes =
                reason == null
                        ? new byte[0]
                        : reason.getBytes(StandardCharsets.UTF_8);

        if (reasonBytes.length > 123) {
            throw new ProtocolException("close reason too large");
        }

        byte[] payload = new byte[2 + reasonBytes.length];

        payload[0] = (byte) ((code >>> 8) & 0xff);
        payload[1] = (byte) (code & 0xff);

        System.arraycopy(
                reasonBytes,
                0,
                payload,
                2,
                reasonBytes.length);

        writeClientFrame(
                output,
                OPCODE_CLOSE,
                payload,
                random);
    }

    private static void writeClientFrame(
            OutputStream output,
            int opcode,
            byte[] payload,
            Random random)
            throws IOException {
        output.write(FIN_FLAG | opcode);

        int length = payload.length;

        if (length <= 125) {
            output.write(MASK_FLAG | length);
        } else if (length <= 0xffff) {
            output.write(MASK_FLAG | 126);
            output.write((length >>> 8) & 0xff);
            output.write(length & 0xff);
        } else {
            output.write(MASK_FLAG | 127);

            long value = length;

            for (int shift = 56; shift >= 0; shift -= 8) {
                output.write(
                        (int) ((value >>> shift) & 0xff));
            }
        }

        byte[] mask = new byte[4];
        random.nextBytes(mask);

        output.write(mask);

        for (int i = 0; i < payload.length; i++) {
            output.write(
                    payload[i] ^ mask[i & 3]);
        }

        output.flush();
    }

    private static void validateOpcode(int opcode)
            throws ProtocolException {
        if (opcode != OPCODE_CONTINUATION
                && opcode != OPCODE_TEXT
                && opcode != OPCODE_CLOSE
                && opcode != OPCODE_PING
                && opcode != OPCODE_PONG) {
            throw new ProtocolException(
                    "unsupported websocket opcode: " + opcode);
        }
    }

    private static int readByte(InputStream input)
            throws IOException {
        int value = input.read();

        if (value == -1) {
            throw new EOFException(
                    "unexpected end of websocket frame");
        }

        return value;
    }

    private static long readLong(InputStream input)
            throws IOException {
        long value = 0;

        for (int i = 0; i < 8; i++) {
            value = (value << 8) | readByte(input);
        }

        return value;
    }

    private static void readFully(
            InputStream input,
            byte[] target)
            throws IOException {
        int offset = 0;

        while (offset < target.length) {
            int count =
                    input.read(
                            target,
                            offset,
                            target.length - offset);

            if (count == -1) {
                throw new EOFException(
                        "unexpected end of websocket payload");
            }

            offset += count;
        }
    }
}
