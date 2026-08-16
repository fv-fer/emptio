// Package consumer ingests listings.created and listings.updated events and
// hands each decoded listing to the trust processor (service).
package consumer

import (
	"context"
	"io"
	"log/slog"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/segmentio/kafka-go"
)

// ConsumerGroup is the Kafka consumer group for this service.
const ConsumerGroup = "trust-service"

// ListingCreatedTopic is the topic of created events (also used as the mock
// topic in tests). The consumer reads created AND updated via GroupTopics.
const ListingCreatedTopic = "listings.created"
const ListingUpdatedTopic = "listings.updated"

var AllListingTopics = []string{ListingCreatedTopic, ListingUpdatedTopic}

// Processor is the consumer's view of the service.
type Processor interface {
	Process(ctx context.Context, listing model.Listing) error
}

// MessageReader abstracts kafka.Reader for testability.
type MessageReader interface {
	ReadMessage(ctx context.Context) (kafka.Message, error)
}

// Consumer reads listings.created events and scores them. It embeds
// sharedkafka.ConsumerBase for the logger and DLQ plumbing.
type Consumer struct {
	*sharedkafka.ConsumerBase
	Reader MessageReader
	Svc    Processor
}

// New wires a kafka.Reader over the listings.created topic (consuming from
// the first offset in the trust-service group).
func New(logger *slog.Logger, brokers []string, dlqWriter sharedkafka.MessageWriter, dlqSchemaID int32, svc Processor) *Consumer {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:     brokers,
		GroupID:     ConsumerGroup,
		GroupTopics: AllListingTopics,
		StartOffset: kafka.FirstOffset,
	})
	return &Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlqWriter, dlqSchemaID, ConsumerGroup, "trust-service"),
		Reader:       reader,
		Svc:          svc,
	}
}

// Run blocks reading messages until ctx is cancelled. Decode and processing
// failures are forwarded to the DLQ.
func (c *Consumer) Run(ctx context.Context) error {
	for {
		msg, err := c.Reader.ReadMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			c.Logger.Error("kafka read", "error", err)
			continue
		}
		data, err := sharedavro.DecodeKafka(sharedavro.ListingEventSchema(), msg.Value)
		if err != nil {
			c.WriteDLQ(ctx, msg, err)
			continue
		}
		listing := decodeListing(data)
		if err := c.Svc.Process(ctx, listing); err != nil {
			c.WriteDLQ(ctx, msg, err)
		}
	}
}

// decodeListing maps a decoded ListingEvent map onto the trust model.
func decodeListing(data map[string]interface{}) model.Listing {
	l := model.Listing{
		ID:          sharedavro.GetString(data, "id"),
		SellerID:    sharedavro.GetString(data, "seller_id"),
		Title:       sharedavro.GetString(data, "title"),
		Description: sharedavro.GetString(data, "description"),
		PriceCents:  sharedavro.GetInt64(data, "price_cents"),
		CategoryID:  sharedavro.GetString(data, "category_id"),
		LocationID:  sharedavro.GetString(data, "location_id"),
		Status:      sharedavro.GetString(data, "status"),
		CreatedAt:   time.Unix(sharedavro.GetInt64(data, "created_at"), 0).UTC(),
	}
	// image_urls is an additive array field; absent values decode as nil.
	if raw, ok := data["image_urls"].([]interface{}); ok {
		for _, u := range raw {
			if s, ok := u.(string); ok {
				l.ImageURLs = append(l.ImageURLs, s)
			}
		}
	}
	return l
}

// Close closes the underlying reader.
func (c *Consumer) Close() error {
	if c.Reader != nil {
		if closer, ok := c.Reader.(io.Closer); ok {
			return closer.Close()
		}
	}
	return nil
}
