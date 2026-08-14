// Package publisher emits messaging-domain events to Kafka (messages.created).
package publisher

import (
	"context"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
)

const topic = "messages.created"

// Publisher is a thin wrapper over the shared Kafka publisher for the
// messages.created topic.
type Publisher struct {
	*sharedkafka.Publisher
}

// New creates a publisher for messages.created, registering the value/key
// subjects in the schema registry.
func New(brokers []string, schemaRegistryURL string) (*Publisher, error) {
	schemaJSON, err := sharedavro.SchemaJSON("message_event")
	if err != nil {
		return nil, err
	}
	p, err := sharedkafka.NewPublisher(brokers, topic, schemaRegistryURL, schemaJSON)
	if err != nil {
		return nil, err
	}
	return &Publisher{p}, nil
}

// NewWithWriter is the test-friendly constructor (value schema ID 1, key
// schema ID 2).
func NewWithWriter(w sharedkafka.MessageWriter) *Publisher {
	return &Publisher{sharedkafka.NewPublisherWithWriter(w, topic, 1, 2)}
}

// PublishCreated emits a messages.created event (key = message id).
func (p *Publisher) PublishCreated(ctx context.Context, evt model.MessageCreatedEvent) error {
	data := map[string]interface{}{
		"type":            "created",
		"id":              evt.ID,
		"conversation_id": evt.ConversationID,
		"sender_id":       evt.SenderID,
		"text":            evt.Text,
		"created_at":      evt.CreatedAt.Unix(),
	}
	return p.Write(ctx, evt.ID, sharedavro.MessageEventSchema(), data)
}
