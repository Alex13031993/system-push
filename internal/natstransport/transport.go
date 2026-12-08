// SPDX-License-Identifier: AGPL-3.0-only

package natstransport

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"pushservice/internal/outbox"
)

const (
	defaultStreamName    = "PUSH_EVENTS"
	defaultSubjectPrefix = "push.events."
)

type Transport struct {
	connection    *nats.Conn
	jetStream     jetstream.JetStream
	streamName    string
	subjectPrefix string
	consumerName  string
}

func Open(url string) (*Transport, error) {
	connection, err := nats.Connect(url, nats.Name("pushservice-outbox"))
	if err != nil {
		return nil, fmt.Errorf("connect to NATS: %w", err)
	}
	js, err := jetstream.New(connection)
	if err != nil {
		connection.Close()
		return nil, fmt.Errorf("create JetStream client: %w", err)
	}
	return &Transport{
		connection: connection, jetStream: js,
		streamName: defaultStreamName, subjectPrefix: defaultSubjectPrefix,
		consumerName: deliveryConsumer,
	}, nil
}

func (t *Transport) Close() error {
	if err := t.connection.Drain(); err != nil {
		t.connection.Close()
		return fmt.Errorf("drain NATS connection: %w", err)
	}
	return nil
}

func (t *Transport) EnsureStream(ctx context.Context) error {
	_, err := t.jetStream.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name: t.streamName, Subjects: []string{t.subjectPrefix + ">"},
		Storage: jetstream.FileStorage, Retention: jetstream.WorkQueuePolicy,
	})
	if err != nil {
		return fmt.Errorf("ensure %s stream: %w", t.streamName, err)
	}
	return nil
}

func (t *Transport) Publish(ctx context.Context, event outbox.Event) error {
	if !validEventType(event.EventType) {
		return fmt.Errorf("invalid event type %q", event.EventType)
	}
	messageID := "outbox-" + strconv.FormatInt(event.ID, 10)
	_, err := t.jetStream.Publish(ctx, t.subjectPrefix+event.EventType, event.Payload, jetstream.WithMsgID(messageID))
	if err != nil {
		return fmt.Errorf("publish %s: %w", messageID, err)
	}
	return nil
}

func validEventType(value string) bool {
	if value == "" || strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") {
		return false
	}
	for _, token := range strings.Split(value, ".") {
		if token == "" || token == "*" || token == ">" {
			return false
		}
		for _, character := range token {
			if character <= ' ' || character == '.' {
				return false
			}
		}
	}
	return true
}
