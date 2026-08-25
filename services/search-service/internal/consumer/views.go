// Package consumer ingests user.viewed events: it upserts the durable
// category/location counts (repository) and pushes the listing id into the
// recent-views dedup cache (history).
package consumer

import (
	"context"
	"io"
	"log/slog"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/segmentio/kafka-go"
)

// ViewsConsumerGroup is the Kafka consumer group for view events (separate
// from the listing-scoring group so offsets advance independently).
const ViewsConsumerGroup = "search-service-views"

// UserViewedTopic is the topic of view events.
const UserViewedTopic = "user.viewed"

// ViewsProcessor is the consumer's view of the service.
type ViewsProcessor interface {
	RecordView(ctx context.Context, userID, listingID, categoryID, locationID string, attrs map[string]string, viewedAt time.Time) error
}

// ViewsConsumer reads user.viewed events and records view profiles. It
// embeds sharedkafka.ConsumerBase for the logger and DLQ.
type ViewsConsumer struct {
	*sharedkafka.ConsumerBase
	Reader MessageReader
	Svc    ViewsProcessor
}

// NewViewsConsumer wires a kafka.Reader over the user.viewed topic.
func NewViewsConsumer(logger *slog.Logger, brokers []string, dlqWriter sharedkafka.MessageWriter, dlqSchemaID int32, svc ViewsProcessor) *ViewsConsumer {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:     brokers,
		GroupID:     ViewsConsumerGroup,
		Topic:       UserViewedTopic,
		StartOffset: kafka.FirstOffset,
	})
	return &ViewsConsumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlqWriter, dlqSchemaID, ViewsConsumerGroup, "search-service-views"),
		Reader:       reader,
		Svc:          svc,
	}
}

// Run blocks reading messages until ctx is cancelled. Decode and processing
// failures are forwarded to the DLQ.
func (c *ViewsConsumer) Run(ctx context.Context) error {
	for {
		msg, err := c.Reader.ReadMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			c.Logger.Error("kafka read", "error", err)
			continue
		}
		data, err := sharedavro.DecodeKafka(sharedavro.UserViewedEventSchema(), msg.Value)
		if err != nil {
			c.WriteDLQ(ctx, msg, err)
			continue
		}
		evt := decodeViewed(data)
		if err := c.Svc.RecordView(ctx, evt.UserID, evt.ListingID, evt.CategoryID, evt.LocationID, evt.Attrs, evt.ViewedAt); err != nil {
			c.WriteDLQ(ctx, msg, err)
		}
	}
}

// decodeViewed maps a decoded UserViewedEvent map onto a flat struct.
type viewedEvent struct {
	UserID     string
	ListingID  string
	CategoryID string
	LocationID string
	Attrs      map[string]string
	ViewedAt   time.Time
}

func decodeViewed(data map[string]interface{}) viewedEvent {
	return viewedEvent{
		UserID:     sharedavro.GetString(data, "user_id"),
		ListingID:  sharedavro.GetString(data, "listing_id"),
		CategoryID: sharedavro.GetString(data, "category_id"),
		LocationID: sharedavro.GetString(data, "location_id"),
		Attrs:      sharedavro.GetStringMap(data, "attrs"),
		ViewedAt:   time.Unix(sharedavro.GetInt64(data, "viewed_at"), 0).UTC(),
	}
}

// Close closes the underlying reader.
func (c *ViewsConsumer) Close() error {
	if c.Reader != nil {
		if closer, ok := c.Reader.(io.Closer); ok {
			return closer.Close()
		}
	}
	return nil
}
