// Package consumer ingests sales.confirmed events from Kafka and projects them
// into auth-service's verified-sales table, the source of the verified_sales
// number on a seller's public card.
package consumer

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/segmentio/kafka-go"
)

const (
	// ConsumerGroup is the Kafka consumer group for this service.
	ConsumerGroup = "auth-service"
	// SaleConfirmedTopic carries one message per buyer confirmation, keyed by
	// the listing id (the listings service is the producer).
	SaleConfirmedTopic = "sales.confirmed"
)

// Store is the consumer's view of the verified-sales projection. It is the
// repository, not the service, because the rule this consumer exists for —
// one row per (seller, buyer) no matter how many events arrive — is the
// database's PRIMARY KEY, so there is no business decision left to make
// between decoding the event and writing the row.
type Store interface {
	RecordVerifiedSale(ctx context.Context, sellerID, buyerID, listingID string, confirmedAt time.Time) error
}

// MessageReader abstracts kafka.Reader for testability.
type MessageReader interface {
	ReadMessage(ctx context.Context) (kafka.Message, error)
}

// Consumer reads sales.confirmed into the verified-sales projection. It embeds
// sharedkafka.ConsumerBase for the logger and DLQ plumbing.
//
// The trade-off, deliberately taken: this is a PROJECTION, so the counter is
// eventually consistent — the listings service stays the authority on which
// sales are confirmed, and auth-service only mirrors the confirmations it has
// seen. A missed event under-counts until the next confirmation, and because
// the row is keyed by the pair it is repaired by ANY later confirmation
// between the same two people (the seller's count then catches up whole,
// rather than gaining a second row for the same buyer).
type Consumer struct {
	*sharedkafka.ConsumerBase
	Reader MessageReader
	Store  Store
}

// New wires a kafka.Reader over sales.confirmed (consuming from the first
// offset in the auth-service group, so a fresh deployment counts the
// confirmations that already happened instead of starting every seller at 0)
// with the projection store. Replaying topic history is expected to park any
// pre-Avro legacy message in the DLQ once, after which the group commits past
// it — which is why the loop below treats a poison message as a delay and not
// as a reason to stop.
func New(logger *slog.Logger, brokers []string, dlqWriter sharedkafka.MessageWriter, dlqSchemaID int32, store Store) *Consumer {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:     brokers,
		GroupID:     ConsumerGroup,
		Topic:       SaleConfirmedTopic,
		StartOffset: kafka.FirstOffset,
	})
	return &Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlqWriter, dlqSchemaID, ConsumerGroup, "auth-service"),
		Reader:       reader,
		Store:        store,
	}
}

// Run blocks reading messages until ctx is cancelled. A message that cannot be
// decoded or written is forwarded to the DLQ and the loop continues: one
// unreadable event must never stop the counter, and a consumer that exits on a
// poison message would silently freeze every seller's number until a restart.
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
		data, err := sharedavro.DecodeKafka(sharedavro.SaleConfirmedEventSchema(), msg.Value)
		if err != nil {
			c.WriteDLQ(ctx, msg, err)
			continue
		}
		row, err := decodeSale(data)
		if err != nil {
			c.WriteDLQ(ctx, msg, err)
			continue
		}
		if err := c.Store.RecordVerifiedSale(ctx, row.sellerID, row.buyerID, row.listingID, row.confirmedAt); err != nil {
			c.WriteDLQ(ctx, msg, err)
		}
	}
}

// sale is one decoded confirmation, in the terms the projection stores it.
type sale struct {
	sellerID    string
	buyerID     string
	listingID   string
	confirmedAt time.Time
}

// decodeSale maps a decoded SaleConfirmedEvent onto the row it becomes.
//
// An event missing an id is rejected instead of stored: an empty string is a
// value to Postgres, so an empty buyer_id would make every such event the SAME
// buyer — the one way a bad producer could inflate or collapse the number this
// table exists to get right. A missing listing_id is accepted (it is audit
// detail, not part of the key), but the two ids the PRIMARY KEY is built from
// are not.
func decodeSale(data map[string]interface{}) (sale, error) {
	s := sale{
		sellerID:    sharedavro.GetString(data, "seller_id"),
		buyerID:     sharedavro.GetString(data, "buyer_id"),
		listingID:   sharedavro.GetString(data, "listing_id"),
		confirmedAt: time.Unix(sharedavro.GetInt64(data, "confirmed_at"), 0).UTC(),
	}
	if s.sellerID == "" || s.buyerID == "" {
		return sale{}, fmt.Errorf("sale confirmed event missing seller_id or buyer_id")
	}
	return s, nil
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
