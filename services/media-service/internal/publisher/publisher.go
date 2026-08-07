// Package publisher emits media-domain events to Kafka (media.processed).
package publisher

import (
	"context"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/media-service/internal/model"
)

const topic = "media.processed"

// Publisher is a thin wrapper over the shared Kafka publisher for the
// media.processed topic.
type Publisher struct {
	*sharedkafka.Publisher
}

// New creates a publisher for media.processed, registering the value/key
// subjects in the schema registry.
func New(brokers []string, schemaRegistryURL string) (*Publisher, error) {
	schemaJSON, err := sharedavro.SchemaJSON("media_event")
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

// PublishProcessed emits a media.processed event once all sizes are stored.
func (p *Publisher) PublishProcessed(ctx context.Context, evt model.MediaProcessedEvent) error {
	data := map[string]interface{}{
		"type":         "processed",
		"id":           evt.ID,
		"listing_id":   evt.ListingID,
		"urls":         evt.URLs,
		"processed_at": evt.ProcessedAt.Unix(),
	}
	return p.Write(ctx, evt.ID, sharedavro.MediaEventSchema(), data)
}
