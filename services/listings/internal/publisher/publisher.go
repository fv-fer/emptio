// Package publisher emits listing events (Avro, Confluent wire format) on the
// listings.created / listings.updated / listings.status_changed topics.
package publisher

import (
	"context"
	"encoding/json"
	"fmt"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/segmentio/kafka-go"
)

type Publisher struct {
	created *sharedkafka.Publisher
	updated *sharedkafka.Publisher
	status  *sharedkafka.Publisher
}

// New creates one shared publisher per topic and registers the
// {topic}-value/{topic}-key subjects. Fails if the schema registry is down.
func New(brokers []string, schemaRegistryURL string) (*Publisher, error) {
	schema, err := sharedavro.SchemaJSON("listing_event")
	if err != nil {
		return nil, err
	}
	created, err := sharedkafka.NewPublisher(brokers, "listings.created", schemaRegistryURL, schema)
	if err != nil {
		return nil, err
	}
	updated, err := sharedkafka.NewPublisher(brokers, "listings.updated", schemaRegistryURL, schema)
	if err != nil {
		return nil, err
	}
	status, err := sharedkafka.NewPublisher(brokers, "listings.status_changed", schemaRegistryURL, schema)
	if err != nil {
		return nil, err
	}
	return &Publisher{created: created, updated: updated, status: status}, nil
}

// NewWithWriter is the test-friendly constructor (schema IDs 1/2 are fine for
// tests).
func NewWithWriter(w sharedkafka.MessageWriter) *Publisher {
	return &Publisher{
		created: sharedkafka.NewPublisherWithWriter(w, "listings.created", 1, 2),
		updated: sharedkafka.NewPublisherWithWriter(w, "listings.updated", 1, 2),
		status:  sharedkafka.NewPublisherWithWriter(w, "listings.status_changed", 1, 2),
	}
}

func (p *Publisher) Close() error {
	var errs []error
	for _, pub := range []*sharedkafka.Publisher{p.created, p.updated, p.status} {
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

func (p *Publisher) PublishCreated(ctx context.Context, evt model.ListingEvent) error {
	return p.write(ctx, p.created, evt)
}

func (p *Publisher) PublishUpdated(ctx context.Context, evt model.ListingEvent) error {
	return p.write(ctx, p.updated, evt)
}

func (p *Publisher) PublishStatusChanged(ctx context.Context, evt model.ListingEvent) error {
	return p.write(ctx, p.status, evt)
}

// write encodes evt with the topic's value schema (Confluent wire format) and
// writes a message carrying the topic, the Confluent-encoded string key, and
// the value.
func (p *Publisher) write(ctx context.Context, pub *sharedkafka.Publisher, evt model.ListingEvent) error {
	value, err := sharedavro.EncodeKafka(sharedavro.ListingEventSchema(), toMap(evt), pub.ValueSchemaID)
	if err != nil {
		return fmt.Errorf("avro encode: %w", err)
	}
	msg := kafka.Message{
		Topic: pub.Topic,
		Key:   sharedavro.EncodeStringKey(evt.ID, pub.KeySchemaID),
		Value: value,
	}
	return pub.Writer.WriteMessages(ctx, msg)
}

func toMap(evt model.ListingEvent) map[string]interface{} {
	attrs := "{}"
	if evt.Attributes != nil {
		if b, err := json.Marshal(evt.Attributes); err == nil {
			attrs = string(b)
		}
	}
	var lat, lon any
	if evt.Lat != nil {
		lat = *evt.Lat
	}
	if evt.Lon != nil {
		lon = *evt.Lon
	}
	imageURLs := evt.ImageURLs
	if imageURLs == nil {
		imageURLs = []string{}
	}
	return map[string]interface{}{
		"type": evt.Type, "id": evt.ID, "seller_id": evt.SellerID, "title": evt.Title,
		"description": evt.Description, "price_cents": evt.PriceCents, "category_id": evt.CategoryID,
		"location_id": evt.LocationID, "lat": lat, "lon": lon,
		"attributes": attrs, "image_urls": imageURLs, "status": evt.Status,
		"created_at": evt.CreatedAt.Unix(), "updated_at": evt.UpdatedAt.Unix(),
	}
}
