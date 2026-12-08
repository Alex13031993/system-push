// SPDX-License-Identifier: Apache-2.0

package com.android.server.push;

import java.io.IOException;
import java.util.Objects;

/**
 * Bridges the non-blocking PushTransportCore host contract to one blocking
 * WebSocket reader thread.
 *
 * Generation checks prevent stale callbacks or operations from affecting a
 * newer connection.
 */
final class SystemPushSocketConnector
        implements SystemPushTransport.SocketConnector {

    interface WebSocket {
        void run();

        void sendText(String frame) throws IOException;

        void close(int code, String reason);

        void abort();
    }

    interface WebSocketFactory {
        WebSocket create(SystemPushWebSocket.Listener listener);
    }

    private final WebSocketFactory mWebSocketFactory;

    private Connection mCurrent;

    SystemPushSocketConnector(
            String host,
            int port,
            String path) {
        this(
                listener -> {
                    SystemPushWebSocket socket =
                            new SystemPushWebSocket(
                                    host,
                                    port,
                                    path,
                                    listener);

                    return new WebSocket() {
                        @Override
                        public void run() {
                            socket.run();
                        }

                        @Override
                        public void sendText(String frame)
                                throws IOException {
                            socket.sendText(frame);
                        }

                        @Override
                        public void close(int code, String reason) {
                            socket.close(code, reason);
                        }

                        @Override
                        public void abort() {
                            socket.abort();
                        }
                    };
                });
    }

    /*
     * Test seam. Production uses the host/port/path constructor above.
     */
    SystemPushSocketConnector(WebSocketFactory webSocketFactory) {
        mWebSocketFactory =
                Objects.requireNonNull(
                        webSocketFactory, "webSocketFactory");
    }

    @Override
    public void connect(
            long generation,
            SystemPushTransport.SocketConnector.Listener listener) {
        Objects.requireNonNull(listener, "listener");

        final Connection connection =
                new Connection(generation, listener);

        final Connection previous;

        synchronized (this) {
            previous = mCurrent;
            mCurrent = connection;
        }

        /*
         * Abort outside the connector monitor. A late callback from the old
         * connection is fenced by Connection identity.
         */
        if (previous != null) {
            previous.socket.abort();
        }

        Thread thread =
                new Thread(
                        connection.socket::run,
                        "SystemPushWebSocket-" + generation);
        thread.setDaemon(true);
        thread.start();
    }

    @Override
    public void send(long generation, String frame) {
        final Connection connection;

        synchronized (this) {
            connection = mCurrent;

            if (connection == null
                    || connection.generation != generation) {
                return;
            }
        }

        try {
            connection.socket.sendText(frame);
        } catch (IOException e) {
            /*
             * Abort wakes the reader loop. Its onClosed callback remains the
             * single connection-failure path back into PushTransportCore.
             */
            connection.socket.abort();
        }
    }

    @Override
    public void close(
            long generation,
            int code,
            String reason) {
        final Connection connection;

        synchronized (this) {
            connection = mCurrent;

            if (connection == null
                    || connection.generation != generation) {
                return;
            }
        }

        connection.socket.close(code, reason);
    }

    private synchronized boolean isCurrent(Connection connection) {
        return mCurrent == connection;
    }

    private final class Connection
            implements SystemPushWebSocket.Listener {

        final long generation;
        final SystemPushTransport.SocketConnector.Listener listener;
        final WebSocket socket;

        Connection(
                long generation,
                SystemPushTransport.SocketConnector.Listener listener) {
            this.generation = generation;
            this.listener = listener;
            socket = mWebSocketFactory.create(this);
        }

        @Override
        public void onOpen() {
            if (isCurrent(this)) {
                listener.onOpened(generation);
            }
        }

        @Override
        public void onTextMessage(String message) {
            if (isCurrent(this)) {
                listener.onTextFrame(generation, message);
            }
        }

        @Override
        public void onClosed() {
            boolean notify;

            synchronized (SystemPushSocketConnector.this) {
                notify = mCurrent == this;

                if (notify) {
                    mCurrent = null;
                }
            }

            if (notify) {
                listener.onClosed(generation);
            }
        }
    }
}
