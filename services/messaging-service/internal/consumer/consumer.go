// Package consumer ingests listings.reservation_changed into the hold projection
// this service freezes threads from. It learns about a hold from an EVENT, never
// from a call to listings-service, so the projection can only ever be too
// permissive — see docs/flows/chat-and-reservations.md.
package consumer

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/hamba/avro/v2"
	"github.com/segmentio/kafka-go"
)

// ConsumerGroup is this consumer's own group: a poison message about
// reservations must never stall anything else this service reads later.
const ConsumerGroup = "messaging-service-reservations"

// TopicReservations is the single topic this consumer reads.
const TopicReservations = "listings.reservation_changed"

// Processor is the consumer's view of the projection.
type Processor interface {
	ReservationChanged(ctx context.Context, evt ReservationEvent) error
}

// ReservationEvent is one decoded listings.reservation_changed record.
type ReservationEvent struct {
	ListingID     string
	ReservationID string
	SellerID      string
	BuyerID       string
	Status        string
	Days          int
	EndsAt        time.Time
	Reason        string
	At            time.Time
}

// MessageReader abstracts kafka.Reader for testability.
type MessageReader interface {
	ReadMessage(ctx context.Context) (kafka.Message, error)
}

// Consumer reads the topic and hands each record to Handle.
type Consumer struct {
	*sharedkafka.ConsumerBase
	Reader MessageReader
	Handle func(ctx context.Context, data map[string]interface{}) error
}

// New wires the reader, the DLQ and the decoder.
func New(logger *slog.Logger, brokers []string, dlq sharedkafka.MessageWriter, dlqSchemaID int32, svc Processor) *Consumer {
	c := newBase(logger, dlq, dlqSchemaID, svc)
	// FirstOffset, like every other consumer here: a hold accepted while this
	// service is being rebuilt must not be missed, and replaying is safe because
	// the projection is an upsert keyed by the listing.
	c.Reader = kafka.NewReader(kafka.ReaderConfig{
		Brokers:     brokers,
		GroupID:     ConsumerGroup,
		GroupTopics: []string{TopicReservations},
		StartOffset: kafka.FirstOffset,
	})
	return c
}

// NewWithReader is the test-friendly constructor: the same base and decoder with
// an injected reader, so no broker is needed (and an empty broker list, which
// kafka.NewReader refuses outright, never reaches it).
func NewWithReader(logger *slog.Logger, r MessageReader, dlq sharedkafka.MessageWriter, dlqSchemaID int32, svc Processor) *Consumer {
	c := newBase(logger, dlq, dlqSchemaID, svc)
	c.Reader = r
	return c
}

func newBase(logger *slog.Logger, dlq sharedkafka.MessageWriter, dlqSchemaID int32, svc Processor) *Consumer {
	return &Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlq, dlqSchemaID, ConsumerGroup, "messaging-service"),
		Handle: func(ctx context.Context, data map[string]interface{}) error {
			return svc.ReservationChanged(ctx, decodeEvent(data))
		},
	}
}

// Schema is the record schema this consumer decodes with (its own embedded
// copy, which is why new fields may only ever be appended).
var Schema *avro.RecordSchema = sharedavro.ListingReservationEventSchema()

// Run reads until ctx is cancelled, forwarding decode and processing failures to
// the DLQ, and the offset moves on: an event that cannot be projected must not
// block the ones behind it, and the deadline bounds what a lost event costs.
func (c *Consumer) Run(ctx context.Context) error {
	for {
		msg, err := c.Reader.ReadMessage(ctx)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, io.EOF) {
				return nil
			}
			c.Logger.Error("kafka read", "error", err, "topic", TopicReservations)
			continue
		}
		data, err := sharedavro.DecodeKafka(Schema, msg.Value)
		if err != nil {
			c.WriteDLQ(ctx, msg, err)
			continue
		}
		if err := c.Handle(ctx, data); err != nil {
			c.WriteDLQ(ctx, msg, err)
		}
	}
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

// decodeEvent maps one record onto the domain type. ends_at travels as unix
// seconds with 0 = "none" (a request nobody has answered has no deadline yet).
func decodeEvent(data map[string]interface{}) ReservationEvent {
	return ReservationEvent{
		ListingID:     sharedavro.GetString(data, "listing_id"),
		ReservationID: sharedavro.GetString(data, "reservation_id"),
		SellerID:      sharedavro.GetString(data, "seller_id"),
		BuyerID:       sharedavro.GetString(data, "buyer_id"),
		Status:        sharedavro.GetString(data, "status"),
		Days:          sharedavro.GetInt(data, "days"),
		EndsAt:        unixOrZero(sharedavro.GetInt64(data, "ends_at")),
		Reason:        sharedavro.GetString(data, "reason"),
		At:            unixOrZero(sharedavro.GetInt64(data, "at")),
	}
}

// unixOrZero turns an Avro long into a time, with 0 meaning "unset" rather than
// 1970.
func unixOrZero(sec int64) time.Time {
	if sec == 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}
