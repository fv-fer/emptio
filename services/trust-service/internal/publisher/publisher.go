// Package publisher emits trust events (Avro, Confluent wire format) on the
// trust.flagged and trust.category_suggested topics.
package publisher

import (
	"context"
	"fmt"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/segmentio/kafka-go"
)

type Publisher struct {
	flagged *sharedkafka.Publisher
	suggest *sharedkafka.Publisher
}

// New creates one shared publisher per topic and registers the
// {topic}-value/{topic}-key subjects. Fails if the schema registry is down.
func New(brokers []string, schemaRegistryURL string) (*Publisher, error) {
	schema, err := sharedavro.SchemaJSON("trust_event")
	if err != nil {
		return nil, err
	}
	flagged, err := sharedkafka.NewPublisher(brokers, "trust.flagged", schemaRegistryURL, schema)
	if err != nil {
		return nil, err
	}
	suggest, err := sharedkafka.NewPublisher(brokers, "trust.category_suggested", schemaRegistryURL, schema)
	if err != nil {
		return nil, err
	}
	return &Publisher{flagged: flagged, suggest: suggest}, nil
}

// NewWithWriter is the test-friendly constructor (schema IDs 1/2 are fine for
// tests).
func NewWithWriter(w sharedkafka.MessageWriter) *Publisher {
	return &Publisher{
		flagged: sharedkafka.NewPublisherWithWriter(w, "trust.flagged", 1, 2),
		suggest: sharedkafka.NewPublisherWithWriter(w, "trust.category_suggested", 1, 2),
	}
}

func (p *Publisher) Close() error {
	var errs []error
	for _, pub := range []*sharedkafka.Publisher{p.flagged, p.suggest} {
		if pub != nil {
			if err := pub.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("close publisher: %v", errs)
	}
	return nil
}

func (p *Publisher) PublishFlagged(ctx context.Context, evt model.TrustEvent) error {
	return p.write(ctx, p.flagged, evt)
}

func (p *Publisher) PublishCategorySuggested(ctx context.Context, evt model.TrustEvent) error {
	return p.write(ctx, p.suggest, evt)
}

// write encodes evt with the topic's value schema (Confluent wire format) and
// writes a message keyed by the listing id.
func (p *Publisher) write(ctx context.Context, pub *sharedkafka.Publisher, evt model.TrustEvent) error {
	value, err := sharedavro.EncodeKafka(sharedavro.TrustEventSchema(), toMap(evt), pub.ValueSchemaID)
	if err != nil {
		return fmt.Errorf("avro encode: %w", err)
	}
	msg := kafka.Message{
		Topic: pub.Topic,
		Key:   sharedavro.EncodeStringKey(evt.ListingID, pub.KeySchemaID),
		Value: value,
	}
	return pub.Writer.WriteMessages(ctx, msg)
}

func toMap(evt model.TrustEvent) map[string]interface{} {
	reasons := evt.Reasons
	if reasons == nil {
		reasons = []string{}
	}
	// source and model are the two additive fields at the END of the record.
	// They are named here explicitly because a field left out of the payload
	// does not error: Avro fills the schema default and every consumer silently
	// sees "heuristic" for an answer that came from a photograph.
	source := evt.Source
	if source == "" {
		source = model.SourceHeuristic
	}
	return map[string]interface{}{
		"type": evt.Type, "listing_id": evt.ListingID, "score": evt.Score,
		"reasons": reasons, "suggested_category": evt.SuggestedCategory,
		"confidence": evt.Confidence, "created_at": evt.CreatedAt.Unix(),
		"source": source, "model": evt.Model,
	}
}
