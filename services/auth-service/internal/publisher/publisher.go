// Package publisher publishes auth-domain events to Kafka (users.created).
package publisher

import (
	"context"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

const topic = "users.created"

// Publisher is a thin wrapper over the shared Kafka publisher for the
// users.created topic.
type Publisher struct {
	*sharedkafka.Publisher
}

// New creates a publisher for users.created, registering the value/key
// subjects in the schema registry.
func New(brokers []string, schemaRegistryURL string) (*Publisher, error) {
	schemaJSON, err := sharedavro.SchemaJSON("user_event")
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

// PublishCreated emits a users.created event for a freshly registered user.
func (p *Publisher) PublishCreated(ctx context.Context, evt model.UserEvent) error {
	accountType := evt.AccountType
	if accountType == "" {
		accountType = "person"
	}
	data := map[string]interface{}{
		"type":         "created",
		"id":           evt.ID,
		"email":        evt.Email,
		"name":         evt.Name,
		"account_type": accountType,
		"created_at":   evt.CreatedAt.Unix(),
	}
	return p.Write(ctx, evt.ID, sharedavro.UserEventSchema(), data)
}
