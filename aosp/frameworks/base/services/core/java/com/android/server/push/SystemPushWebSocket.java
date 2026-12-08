// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import android.util.Slog;

import java.io.BufferedInputStream;
import java.io.BufferedOutputStream;
import java.io.ByteArrayOutputStream;
import java.io.EOFException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.ProtocolException;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.Base64;
import java.util.Locale;
import java.util.Objects;
import java.util.concurrent.atomic.AtomicBoolean;

import javax.net.ssl.HttpsURLConnection;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.SSLSocketFactory;

/**
 * Owns one WSS connection to the system push gateway.
 *
 * Reconnect policy and Protocol v2 state belong to PushTransportCore.
 */
final class SystemPushWebSocket {
    private static final String TAG = "SystemPushWebSocket";
    static final String SUBPROTOCOL = "push.v2.json";

    interface Listener {
        void onOpen();

        void onTextMessage(String message);

        void onClosed();
    }

    private static final String WEBSOCKET_GUID =
            "258EAFA5-E914-47DA-95CA-C5AB0DC85B11";

    private static final int MAX_HTTP_HEADER_BYTES = 16 * 1024;

    private final String mHost;
    private final int mPort;
    private final String mPath;
    private final Listener mListener;
    private final SecureRandom mRandom = new SecureRandom();

    private final AtomicBoolean mClosed = new AtomicBoolean();

    private SSLSocket mSocket;
    private SystemPushWebSocketSession mSession;

    SystemPushWebSocket(
            String host,
            int port,
            String path,
            Listener listener) {
        mHost = Objects.requireNonNull(host, "host");
        mPort = port;
        mPath = Objects.requireNonNull(path, "path");
        mListener = Objects.requireNonNull(listener, "listener");

        if (host.isEmpty()) {
            throw new IllegalArgumentException("host is empty");
        }
        if (port < 1 || port > 65535) {
            throw new IllegalArgumentException("invalid port");
        }
        if (!path.startsWith("/")) {
            throw new IllegalArgumentException(
                    "path must start with /");
        }
    }

    /**
     * Blocking connect + reader loop.
     *
     * Must run on a dedicated transport thread, never the system_server main thread.
     */
    void run() {
        try {
            connectAndRead();
        } catch (IOException | RuntimeException error) {
            Slog.e(TAG, "P5 WS_FAILURE host=" + mHost
                    + " port=" + mPort
                    + " path=" + mPath, error);
            // Connection failure is reported uniformly through onClosed().
        } finally {
            closeSocket();
            notifyClosedOnce();
        }
    }

    synchronized void sendText(String message)
            throws IOException {
        if (mSession == null || mClosed.get()) {
            throw new IOException("websocket is not open");
        }

        mSession.sendText(message);
    }

    synchronized void close(int code, String reason) {
        if (mClosed.get()) {
            return;
        }

        if (mSession != null) {
            try {
                mSession.sendClose(code, reason);
            } catch (IOException ignored) {
                // Socket is closed below regardless.
            }
        }

        closeSocket();
    }

    void abort() {
        closeSocket();
    }

    private void connectAndRead() throws IOException {
        SSLSocketFactory factory =
                (SSLSocketFactory) SSLSocketFactory.getDefault();

        SSLSocket socket =
                (SSLSocket) factory.createSocket(mHost, mPort);

        synchronized (this) {
            if (mClosed.get()) {
                socket.close();
                return;
            }
            mSocket = socket;
        }

        socket.setTcpNoDelay(true);
        socket.setKeepAlive(true);
        socket.setSoTimeout(0);

        socket.startHandshake();

        if (!HttpsURLConnection
                .getDefaultHostnameVerifier()
                .verify(mHost, socket.getSession())) {
            throw new ProtocolException(
                    "TLS hostname verification failed");
        }

        InputStream input =
                new BufferedInputStream(socket.getInputStream());
        OutputStream output =
                new BufferedOutputStream(socket.getOutputStream());

        byte[] nonce = new byte[16];
        mRandom.nextBytes(nonce);

        String key =
                Base64.getEncoder().encodeToString(nonce);

        writeUpgradeRequest(output, key);
        verifyUpgradeResponse(input, key);

        SystemPushWebSocketSession session =
                new SystemPushWebSocketSession(
                        input,
                        output,
                        mRandom,
                        new SystemPushWebSocketSession.Listener() {
                            @Override
                            public void onTextMessage(String message) {
                                mListener.onTextMessage(message);
                            }

                            @Override
                            public void onClose(int code, String reason) {
                                closeSocket();
                            }
                        });

        synchronized (this) {
            if (mClosed.get()) {
                closeSocket();
                return;
            }
            mSession = session;
        }

        mListener.onOpen();

        while (!mClosed.get()) {
            session.readNextFrame();
        }
    }

    private void writeUpgradeRequest(
            OutputStream output,
            String key)
            throws IOException {
        String hostHeader =
                mPort == 443
                        ? mHost
                        : mHost + ":" + mPort;

        String request =
                "GET " + mPath + " HTTP/1.1\r\n"
                        + "Host: " + hostHeader + "\r\n"
                        + "Upgrade: websocket\r\n"
                        + "Connection: Upgrade\r\n"
                        + "Sec-WebSocket-Key: " + key + "\r\n"
                        + "Sec-WebSocket-Version: 13\r\n"
                        + "Sec-WebSocket-Protocol: "
                        + SUBPROTOCOL + "\r\n"
                        + "\r\n";

        output.write(
                request.getBytes(StandardCharsets.US_ASCII));
        output.flush();
    }

    static void verifyUpgradeResponse(
            InputStream input,
            String key)
            throws IOException {
        String headers = readHttpHeaders(input);

        String[] lines = headers.split("\r\n");

        if (lines.length == 0
                || !lines[0].matches(
                        "HTTP/1\\.[01] 101(?: .*)?")) {
            throw new ProtocolException(
                    "websocket upgrade did not return HTTP 101");
        }

        String upgrade = null;
        String connection = null;
        String accept = null;
        String protocol = null;

        for (int i = 1; i < lines.length; i++) {
            int colon = lines[i].indexOf(':');

            if (colon <= 0) {
                continue;
            }

            String name =
                    lines[i]
                            .substring(0, colon)
                            .trim()
                            .toLowerCase(Locale.ROOT);

            String value =
                    lines[i]
                            .substring(colon + 1)
                            .trim();

            switch (name) {
                case "upgrade":
                    upgrade = value;
                    break;
                case "connection":
                    connection = value;
                    break;
                case "sec-websocket-accept":
                    accept = value;
                    break;
                case "sec-websocket-protocol":
                    protocol = value;
                    break;
                default:
                    break;
            }
        }

        if (upgrade == null
                || !"websocket".equalsIgnoreCase(upgrade)) {
            throw new ProtocolException(
                    "invalid Upgrade header");
        }

        if (!containsToken(connection, "upgrade")) {
            throw new ProtocolException(
                    "invalid Connection header");
        }

        String expectedAccept =
                websocketAccept(key);

        if (!expectedAccept.equals(accept)) {
            throw new ProtocolException(
                    "invalid Sec-WebSocket-Accept");
        }

        if (!SUBPROTOCOL.equals(protocol)) {
            throw new ProtocolException(
                    "server did not select push.v2.json");
        }
    }

    private static String readHttpHeaders(InputStream input)
            throws IOException {
        ByteArrayOutputStream bytes =
                new ByteArrayOutputStream();

        int matched = 0;

        while (bytes.size() < MAX_HTTP_HEADER_BYTES) {
            int value = input.read();

            if (value == -1) {
                throw new EOFException(
                        "EOF during websocket upgrade");
            }

            bytes.write(value);

            switch (matched) {
                case 0:
                    matched = value == '\r' ? 1 : 0;
                    break;
                case 1:
                    matched = value == '\n' ? 2
                            : value == '\r' ? 1 : 0;
                    break;
                case 2:
                    matched = value == '\r' ? 3 : 0;
                    break;
                case 3:
                    if (value == '\n') {
                        return bytes.toString(
                                StandardCharsets.US_ASCII.name());
                    }
                    matched = 0;
                    break;
                default:
                    matched = 0;
            }
        }

        throw new ProtocolException(
                "websocket upgrade headers too large");
    }

    private static boolean containsToken(
            String header,
            String token) {
        if (header == null) {
            return false;
        }

        for (String part : header.split(",")) {
            if (token.equalsIgnoreCase(part.trim())) {
                return true;
            }
        }

        return false;
    }

    static String websocketAccept(String key)
            throws IOException {
        try {
            MessageDigest digest =
                    MessageDigest.getInstance("SHA-1");

            byte[] hash =
                    digest.digest(
                            (key + WEBSOCKET_GUID)
                                    .getBytes(
                                            StandardCharsets.US_ASCII));

            return Base64.getEncoder()
                    .encodeToString(hash);
        } catch (Exception e) {
            throw new IOException(
                    "SHA-1 unavailable", e);
        }
    }

    private synchronized void closeSocket() {
        mSession = null;

        if (mSocket != null) {
            try {
                mSocket.close();
            } catch (IOException ignored) {
            }
            mSocket = null;
        }
    }

    private void notifyClosedOnce() {
        if (mClosed.compareAndSet(false, true)) {
            mListener.onClosed();
        }
    }
}
