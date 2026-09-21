// Package publisher emits listing events (Avro, Confluent wire format) on the
// listings.created / listings.updated / listings.status_changed topics, plus
// the lifecycle events of their own (a sale confirmed, a hold on a listing).
package publisher

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/segmentio/kafka-go"
)

type Publisher struct {
	created       *sharedkafka.Publisher
	updated       *sharedkafka.Publisher
	status        *sharedkafka.Publisher
	reported      *sharedkafka.Publisher
	viewed        *sharedkafka.Publisher
	sales         *sharedkafka.Publisher
	reservations  *sharedkafka.Publisher
	notifications *sharedkafka.Publisher
	available     *sharedkafka.Publisher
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
	reservationSchema, err := sharedavro.SchemaJSON("listing_reservation_event")
	if err != nil {
		return nil, err
	}
	reservations, err := sharedkafka.NewPublisher(brokers, "listings.reservation_changed", schemaRegistryURL, reservationSchema)
	if err != nil {
		return nil, err
	}
	// The letters this service asks for: the shared notifications.requested
	// envelope (the same one auth-service publishes its own letters on), and the
	// batch of "the listing you saved is free again".
	notifySchema, err := sharedavro.SchemaJSON("notification_requested_event")
	if err != nil {
		return nil, err
	}
	notifications, err := sharedkafka.NewPublisher(brokers, "notifications.requested", schemaRegistryURL, notifySchema)
	if err != nil {
		return nil, err
	}
	availableSchema, err := sharedavro.SchemaJSON("listing_available_event")
	if err != nil {
		return nil, err
	}
	available, err := sharedkafka.NewPublisher(brokers, "listing_available", schemaRegistryURL, availableSchema)
	if err != nil {
		return nil, err
	}
	return &Publisher{created: created, updated: updated, status: status, reported: reported,
		viewed: viewed, sales: sales, reservations: reservations,
		notifications: notifications, available: available}, nil
}

// NewWithWriter is the test-friendly constructor (schema IDs 1/2 are fine for
// tests).
func NewWithWriter(w sharedkafka.MessageWriter) *Publisher {
	return &Publisher{
		created:       sharedkafka.NewPublisherWithWriter(w, "listings.created", 1, 2),
		updated:       sharedkafka.NewPublisherWithWriter(w, "listings.updated", 1, 2),
		status:        sharedkafka.NewPublisherWithWriter(w, "listings.status_changed", 1, 2),
		reported:      sharedkafka.NewPublisherWithWriter(w, "listings.reported", 1, 2),
		viewed:        sharedkafka.NewPublisherWithWriter(w, "user.viewed", 1, 2),
		sales:         sharedkafka.NewPublisherWithWriter(w, "sales.confirmed", 1, 2),
		reservations:  sharedkafka.NewPublisherWithWriter(w, "listings.reservation_changed", 1, 2),
		notifications: sharedkafka.NewPublisherWithWriter(w, "notifications.requested", 1, 2),
		available:     sharedkafka.NewPublisherWithWriter(w, "listing_available", 1, 2),
	}
}

func (p *Publisher) Close() error {
	var errs []error
	for _, pub := range []*sharedkafka.Publisher{p.created, p.updated, p.status, p.reported, p.viewed,
		p.sales, p.reservations, p.notifications, p.available} {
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

// PublishReservationChanged emits a listings.reservation_changed event keyed by
// the listing id.
//
// Keyed by the LISTING and not by the reservation on purpose: messaging keeps
// one row per listing, and two events about the same listing must land in one
// partition in the order they happened — otherwise a redelivered `accepted`
// could arrive after the `ended` that followed it and freeze a listing nobody
// holds. (The row's deadline bounds the damage anyway; this is what stops it
// happening.)
func (p *Publisher) PublishReservationChanged(ctx context.Context, evt model.ListingReservationEvent) error {
	value, err := sharedavro.EncodeKafka(sharedavro.ListingReservationEventSchema(), map[string]interface{}{
		"listing_id":     evt.ListingID,
		"reservation_id": evt.ReservationID,
		"seller_id":      evt.SellerID,
		"buyer_id":       evt.BuyerID,
		"status":         evt.Status,
		"days":           evt.Days,
		"ends_at":        unixOrZeroTime(evt.EndsAt),
		"reason":         evt.Reason,
		"at":             evt.At.Unix(),
	}, p.reservations.ValueSchemaID)
	if err != nil {
		return fmt.Errorf("avro encode: %w", err)
	}
	msg := kafka.Message{
		Topic: p.reservations.Topic,
		Key:   sharedavro.EncodeStringKey(evt.ListingID, p.reservations.KeySchemaID),
		Value: value,
	}
	return p.reservations.Writer.WriteMessages(ctx, msg)
}

// unixOrZeroTime keeps "no deadline" distinct from 1970: a request that has not
// been accepted yet carries no ends_at at all, and the consumer must read that
// as "no end" rather than as a deadline that expired in 1970.
func unixOrZeroTime(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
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
		// reserved_until is display-only on the other side (the card's
		// "Rezervirano" badge) and 0 means "nobody holds it". It is on EVERY
		// listing event, so a price edit an hour after an acceptance cannot blank
		// a badge that is still true.
		"reserved_until": evt.ReservedUntil,
	}
}

// PublishNotificationRequested asks for one letter, keyed by the account it is
// for.
//
// The key is the USER and not the letter: a person's letters are delivered in
// the order they happened, which is the only ordering that matters to somebody
// reading "somebody wants to hold your listing" and then "the hold was
// cancelled".
func (p *Publisher) PublishNotificationRequested(ctx context.Context, req model.NotificationRequest) error {
	data := req.Data
	if data == nil {
		data = map[string]string{}
	}
	value, err := sharedavro.EncodeKafka(sharedavro.NotificationRequestedEventSchema(), map[string]interface{}{
		"id":         req.ID,
		"user_id":    req.UserID,
		"channel":    channelOrDefault(req.Channel),
		"template":   req.Template,
		"to":         req.To, // empty for e-mail: the consumer resolves it
		"data":       data,
		"dedupe_key": req.DedupeKey,
		"not_before": unixOrZeroTime(req.NotBefore),
		"created_at": req.At.Unix(),
	}, p.notifications.ValueSchemaID)
	if err != nil {
		return fmt.Errorf("avro encode: %w", err)
	}
	msg := kafka.Message{
		Topic: p.notifications.Topic,
		Key:   sharedavro.EncodeStringKey(req.UserID, p.notifications.KeySchemaID),
		Value: value,
	}
	return p.notifications.Writer.WriteMessages(ctx, msg)
}

// channelOrDefault: an unset channel is an e-mail, which is what the notification
// service itself defaults to — spelled out here so the Avro enum is never handed
// an empty symbol.
func channelOrDefault(channel string) string {
	if channel == "" {
		return "email"
	}
	return channel
}

// PublishListingAvailable announces that a hold ended and a listing is free
// again, to the people who saved it — keyed by the LISTING, because it is one
// fact about one listing however many people it reaches.
func (p *Publisher) PublishListingAvailable(ctx context.Context, evt model.ListingAvailableEvent) error {
	value, err := sharedavro.EncodeKafka(sharedavro.ListingAvailableEventSchema(), map[string]interface{}{
		"listing_id":     evt.ListingID,
		"reservation_id": evt.ReservationID,
		"title":          evt.Title,
		"price_cents":    evt.PriceCents,
		"image_url":      evt.ImageURL,
		"location_name":  evt.LocationName,
		"ends_at":        unixOrZeroTime(evt.EndsAt),
		// Named explicitly, like every field: an Avro field left out of this map
		// does not error, it silently takes the schema default — and the default
		// here is "nobody to tell".
		"user_ids": evt.UserIDs,
		"at":       evt.At.Unix(),
	}, p.available.ValueSchemaID)
	if err != nil {
		return fmt.Errorf("avro encode: %w", err)
	}
	msg := kafka.Message{
		Topic: p.available.Topic,
		Key:   sharedavro.EncodeStringKey(evt.ListingID, p.available.KeySchemaID),
		Value: value,
	}
	return p.available.Writer.WriteMessages(ctx, msg)
}
