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
	created  *sharedkafka.Publisher
	updated  *sharedkafka.Publisher
	status   *sharedkafka.Publisher
	reported *sharedkafka.Publisher
	viewed   *sharedkafka.Publisher
	sales    *sharedkafka.Publisher
}

// New creates one shared publisher per topic and registers the
// {topic}-value/{topic}-key subjects. Fails if the schema registry is down.
func New(brokers []string, schemaRegistryURL string) (*Publisher, error) {
	schema, err := sharedavro.SchemaJSON("listing_event")
	if err != nil {
		return nil, err
	}
	reportSchema, err := sharedavro.SchemaJSON("listing_report_event")
	if err != nil {
		return nil, err
	}
	viewedSchema, err := sharedavro.SchemaJSON("user_viewed_event")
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
	reported, err := sharedkafka.NewPublisher(brokers, "listings.reported", schemaRegistryURL, reportSchema)
	if err != nil {
		return nil, err
	}
	viewed, err := sharedkafka.NewPublisher(brokers, "user.viewed", schemaRegistryURL, viewedSchema)
	if err != nil {
		return nil, err
	}
	saleSchema, err := sharedavro.SchemaJSON("sale_confirmed_event")
	if err != nil {
		return nil, err
	}
	sales, err := sharedkafka.NewPublisher(brokers, "sales.confirmed", schemaRegistryURL, saleSchema)
	if err != nil {
		return nil, err
	}
	return &Publisher{created: created, updated: updated, status: status, reported: reported, viewed: viewed, sales: sales}, nil
}

// NewWithWriter is the test-friendly constructor (schema IDs 1/2 are fine for
// tests).
func NewWithWriter(w sharedkafka.MessageWriter) *Publisher {
	return &Publisher{
		created:  sharedkafka.NewPublisherWithWriter(w, "listings.created", 1, 2),
		updated:  sharedkafka.NewPublisherWithWriter(w, "listings.updated", 1, 2),
		status:   sharedkafka.NewPublisherWithWriter(w, "listings.status_changed", 1, 2),
		reported: sharedkafka.NewPublisherWithWriter(w, "listings.reported", 1, 2),
		viewed:   sharedkafka.NewPublisherWithWriter(w, "user.viewed", 1, 2),
		sales:    sharedkafka.NewPublisherWithWriter(w, "sales.confirmed", 1, 2),
	}
}

func (p *Publisher) Close() error {
	var errs []error
	for _, pub := range []*sharedkafka.Publisher{p.created, p.updated, p.status, p.reported, p.viewed, p.sales} {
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

// PublishSaleConfirmed emits a sales.confirmed event keyed by the listing id.
// One buyer + one seller = one verified sale on the consuming side, so a
// duplicated event is harmless by construction (the consumer upserts a
// (seller_id, buyer_id) row); this is deliberately NOT a counter increment.
func (p *Publisher) PublishSaleConfirmed(ctx context.Context, evt model.SaleConfirmedEvent) error {
	value, err := sharedavro.EncodeKafka(sharedavro.SaleConfirmedEventSchema(), map[string]interface{}{
		"listing_id":   evt.ListingID,
		"seller_id":    evt.SellerID,
		"buyer_id":     evt.BuyerID,
		"confirmed_at": evt.ConfirmedAt.Unix(),
	}, p.sales.ValueSchemaID)
	if err != nil {
		return fmt.Errorf("avro encode: %w", err)
	}
	msg := kafka.Message{
		Topic: p.sales.Topic,
		Key:   sharedavro.EncodeStringKey(evt.ListingID, p.sales.KeySchemaID),
		Value: value,
	}
	return p.sales.Writer.WriteMessages(ctx, msg)
}

// PublishReported emits a listings.reported event keyed by the listing id.
func (p *Publisher) PublishReported(ctx context.Context, evt model.ListingReportEvent) error {
	value, err := sharedavro.EncodeKafka(sharedavro.ListingReportEventSchema(), map[string]interface{}{
		"listing_id":   evt.ListingID,
		"reporter_id":  evt.ReporterID,
		"reason":       evt.Reason,
		"report_count": evt.ReportCount,
		"created_at":   evt.CreatedAt.Unix(),
		// Named explicitly, like every other field: a field left out of this map
		// does not error — Avro fills the schema default and the consumer
		// silently sees nothing where a value should be.
		"note": evt.Note,
	}, p.reported.ValueSchemaID)
	if err != nil {
		return fmt.Errorf("avro encode: %w", err)
	}
	msg := kafka.Message{
		Topic: p.reported.Topic,
		Key:   sharedavro.EncodeStringKey(evt.ListingID, p.reported.KeySchemaID),
		Value: value,
	}
	return p.reported.Writer.WriteMessages(ctx, msg)
}

// PublishViewed emits a user.viewed event keyed by the user id.
func (p *Publisher) PublishViewed(ctx context.Context, evt model.UserViewedEvent) error {
	value, err := sharedavro.EncodeKafka(sharedavro.UserViewedEventSchema(), map[string]interface{}{
		"user_id":     evt.UserID,
		"listing_id":  evt.ListingID,
		"category_id": evt.CategoryID,
		"location_id": evt.LocationID,
		"viewed_at":   evt.ViewedAt.Unix(),
		"attrs":       normalizeAttrs(evt.Attributes),
	}, p.viewed.ValueSchemaID)
	if err != nil {
		return fmt.Errorf("avro encode: %w", err)
	}
	msg := kafka.Message{
		Topic: p.viewed.Topic,
		Key:   sharedavro.EncodeStringKey(evt.UserID, p.viewed.KeySchemaID),
		Value: value,
	}
	return p.viewed.Writer.WriteMessages(ctx, msg)
}

// normalizeAttrs converts a nil attribute map into an empty (non-nil) map so
// the Avro encoder always emits {}.
func normalizeAttrs(attrs map[string]string) map[string]string {
	if attrs == nil {
		return map[string]string{}
	}
	return attrs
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
	condition := evt.Condition
	if condition == "" {
		condition = "used"
	}
	pinSource := evt.PinSource
	if pinSource == "" {
		// Events built by hand (tests, scripts) predate pin_source: "approximate"
		// is the safe reading, never "exact".
		pinSource = model.PinSourceLocation
	}
	return map[string]interface{}{
		"type": evt.Type, "id": evt.ID, "seller_id": evt.SellerID, "title": evt.Title,
		"description": evt.Description, "price_cents": evt.PriceCents, "condition": condition, "category_id": evt.CategoryID,
		"location_id": evt.LocationID, "lat": lat, "lon": lon, "pin_source": pinSource,
		"attributes": attrs, "image_urls": imageURLs, "status": evt.Status,
		"created_at": evt.CreatedAt.Unix(), "updated_at": evt.UpdatedAt.Unix(),
		// The deadlines the search projection reads. They are not decoration: a
		// document's hidden/hidden_until/visible_until are built from THESE, and
		// those terms are the only thing that hides an expired, paused or
		// suspended listing from a query. Omitting one does not fail loudly —
		// Avro fills the schema default (0 = "no deadline"), the document then
		// looks permanently visible, and the marketplace advertises expired ads.
		// TestPublishDeadlinesRoundTrip asserts each of them survives the wire.
		"expires_at":    evt.ExpiresAt,
		"visible_until": evt.VisibleUntil,
		"sold_at":       evt.SoldAt,
		"paused_until":  evt.PausedUntil,
	}
}
