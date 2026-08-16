// Package consumer ingests listings.reported events and escalates listings
// whose report count crosses the threshold (publishing trust.flagged).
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

// ReportConsumerGroup is the Kafka consumer group for report events (separate
// from the listing-scoring group so offsets advance independently).
const ReportConsumerGroup = "trust-service-reports"

// ListingReportedTopic is the topic of report events.
const ListingReportedTopic = "listings.reported"

// ReportProcessor is the consumer's view of the service.
type ReportProcessor interface {
	OnReport(ctx context.Context, r model.ListingReport) error
}

// ReportConsumer reads listings.reported events and escalates past the
// threshold. It embeds sharedkafka.ConsumerBase for the logger and DLQ.
type ReportConsumer struct {
	*sharedkafka.ConsumerBase
	Reader MessageReader
	Svc    ReportProcessor
}

// NewReportConsumer wires a kafka.Reader over the listings.reported topic.
func NewReportConsumer(logger *slog.Logger, brokers []string, dlqWriter sharedkafka.MessageWriter, dlqSchemaID int32, svc ReportProcessor) *ReportConsumer {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:     brokers,
		GroupID:     ReportConsumerGroup,
		Topic:       ListingReportedTopic,
		StartOffset: kafka.FirstOffset,
	})
	return &ReportConsumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlqWriter, dlqSchemaID, ReportConsumerGroup, "trust-service-reports"),
		Reader:       reader,
		Svc:          svc,
	}
}

// Run blocks reading messages until ctx is cancelled. Decode and processing
// failures are forwarded to the DLQ.
func (c *ReportConsumer) Run(ctx context.Context) error {
	for {
		msg, err := c.Reader.ReadMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			c.Logger.Error("kafka read", "error", err)
			continue
		}
		data, err := sharedavro.DecodeKafka(sharedavro.ListingReportEventSchema(), msg.Value)
		if err != nil {
			c.WriteDLQ(ctx, msg, err)
			continue
		}
		r := decodeReport(data)
		if err := c.Svc.OnReport(ctx, r); err != nil {
			c.WriteDLQ(ctx, msg, err)
		}
	}
}

// decodeReport maps a decoded ListingReportEvent map onto the trust model.
func decodeReport(data map[string]interface{}) model.ListingReport {
	return model.ListingReport{
		ListingID:   sharedavro.GetString(data, "listing_id"),
		ReporterID:  sharedavro.GetString(data, "reporter_id"),
		Reason:      sharedavro.GetString(data, "reason"),
		ReportCount: int(sharedavro.GetInt64(data, "report_count")),
		CreatedAt:   time.Unix(sharedavro.GetInt64(data, "created_at"), 0).UTC(),
	}
}

// Close closes the underlying reader.
func (c *ReportConsumer) Close() error {
	if c.Reader != nil {
		if closer, ok := c.Reader.(io.Closer); ok {
			return closer.Close()
		}
	}
	return nil
}
