// Package consumer ingests listing events from Kafka and mirrors them into
// the Meilisearch index.
package consumer

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/segmentio/kafka-go"
)

const (
	// IndexName is the Meilisearch index holding listing documents.
	IndexName = "listings"
	// ConsumerGroup is the Kafka consumer group for this service.
	ConsumerGroup = "search-service"
)

// ListingTopics are the topics the consumer reads from.
var ListingTopics = []string{"listings.created", "listings.updated", "listings.status_changed"}

// MessageReader abstracts kafka.Reader for testability.
type MessageReader interface {
	ReadMessage(ctx context.Context) (kafka.Message, error)
}

// SearchClient is the consumer's view of the search index.
type SearchClient interface {
	EnsureIndex(ctx context.Context, name string, filterable, sortable []string) error
	Upsert(ctx context.Context, index string, docs []map[string]any) error
	Delete(ctx context.Context, index string, ids []string) error
}

// Consumer reads listing events and mirrors them into Meilisearch. It embeds
// sharedkafka.ConsumerBase for the logger and DLQ plumbing.
type Consumer struct {
	*sharedkafka.ConsumerBase
	Reader MessageReader
	Search SearchClient
	Index  string
}

// New wires a kafka.Reader over the listing topics (consuming from the first
// offset in the search-service group) with the search client.
func New(logger *slog.Logger, brokers []string, dlqWriter sharedkafka.MessageWriter, dlqSchemaID int32, searchClient SearchClient) *Consumer {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:     brokers,
		GroupID:     ConsumerGroup,
		GroupTopics: ListingTopics,
		StartOffset: kafka.FirstOffset,
	})
	return &Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlqWriter, dlqSchemaID, ConsumerGroup, "search-service"),
		Reader:       reader,
		Search:       searchClient,
		Index:        IndexName,
	}
}

// EnsureIndex configures the index filterable/sortable attributes so filters
// (city_id, category_id, price, status, geo radius) and sorting (price,
// created_at) work. _geo must be filterable for _geoRadius to be accepted.
func (c *Consumer) EnsureIndex(ctx context.Context) error {
	return c.Search.EnsureIndex(ctx, c.Index,
		[]string{"location_id", "category_id", "price_cents", "status", "_geo"},
		[]string{"price_cents", "created_at"})
}

// Run blocks reading messages until ctx is cancelled. Messages that fail to
// decode and events that fail to process are forwarded to the DLQ.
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
		if err := c.process(ctx, msg, data); err != nil {
			c.WriteDLQ(ctx, msg, err)
		}
	}
}

// Close closes the reader and the search client (when it exposes Close).
func (c *Consumer) Close() error {
	var errs []error
	if c.Reader != nil {
		if closer, ok := c.Reader.(io.Closer); ok {
			if err := closer.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if c.Search != nil {
		if closer, ok := c.Search.(interface{ Close() }); ok {
			closer.Close()
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("close consumer: %v", errs)
	}
	return nil
}

// process applies one decoded listing event to the index: created/updated
// upsert the document, status_changed to archived deletes it.
func (c *Consumer) process(ctx context.Context, msg kafka.Message, data map[string]interface{}) error {
	evtType := sharedavro.GetString(data, "type")
	id := sharedavro.GetString(data, "id")
	switch evtType {
	case "created", "updated":
		doc := map[string]any{
			"id":          id,
			"title":       sharedavro.GetString(data, "title"),
			"description": sharedavro.GetString(data, "description"),
			"price_cents": sharedavro.GetInt64(data, "price_cents"),
			"category_id": sharedavro.GetString(data, "category_id"),
			"location_id": sharedavro.GetString(data, "location_id"),
			"status":      sharedavro.GetString(data, "status"),
			"created_at":  sharedavro.GetInt64(data, "created_at"),
		}
		// Meilisearch geo filters (_geoRadius) match on the reserved _geo
		// object, not on arbitrary lat/lon fields — only attach it when the
		// event actually carries coordinates (Avro null → Go nil, not 0).
		if lat, ok := data["lat"].(float64); ok {
			if lon, ok := data["lon"].(float64); ok {
				doc["_geo"] = map[string]any{"lat": lat, "lng": lon}
			}
		}
		return c.Search.Upsert(ctx, c.Index, []map[string]any{doc})
	case "status_changed":
		if sharedavro.GetString(data, "status") == "archived" {
			return c.Search.Delete(ctx, c.Index, []string{id})
		}
		// Other status changes leave the document in the index as-is.
		return nil
	default:
		return fmt.Errorf("unknown listing event type %q", evtType)
	}
}
