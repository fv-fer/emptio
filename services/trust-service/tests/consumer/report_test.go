package consumer_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/trust-service/internal/consumer"
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/segmentio/kafka-go"
)

// mockReportProcessor records decoded reports.
type mockReportProcessor struct {
	reports []model.ListingReport
}

func (m *mockReportProcessor) OnReport(_ context.Context, r model.ListingReport) error {
	m.reports = append(m.reports, r)
	return nil
}

func newReportConsumer(mr *mockReader, mp *mockReportProcessor, mw *mockWriter) *consumer.ReportConsumer {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &consumer.ReportConsumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, mw, 1, consumer.ReportConsumerGroup, "trust-service-reports"),
		Reader:       mr,
		Svc:          mp,
	}
}

// reportEvent builds a valid ListingReportEvent payload.
func reportEvent(listingID string, count int) map[string]interface{} {
	return map[string]interface{}{
		"listing_id":   listingID,
		"reporter_id":  "user-9",
		"reason":       "fraud",
		"report_count": count,
		"created_at":   int64(1700000000),
	}
}

func wrappedReportMessage(t *testing.T, data map[string]interface{}) kafka.Message {
	t.Helper()
	value, err := sharedavro.EncodeKafka(sharedavro.ListingReportEventSchema(), data, 1)
	if err != nil {
		t.Fatalf("encode report: %v", err)
	}
	return kafka.Message{Topic: consumer.ListingReportedTopic, Value: value}
}

func TestReportConsumerDecodesAndForwards(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{
		wrappedReportMessage(t, reportEvent("lst-1", 3)),
		wrappedReportMessage(t, reportEvent("lst-2", 7)),
	}}
	mp := &mockReportProcessor{}
	mw := &mockWriter{}
	c := newReportConsumer(mr, mp, mw)
	runReportConsumer(t, c)

	deadline := time.Now().Add(2 * time.Second)
	for len(mp.reports) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(mp.reports) != 2 {
		t.Fatalf("processed %d reports, want 2", len(mp.reports))
	}
	if mp.reports[0].ListingID != "lst-1" || mp.reports[0].ReportCount != 3 || mp.reports[0].Reason != "fraud" {
		t.Fatalf("report[0] = %+v", mp.reports[0])
	}
	if mp.reports[1].ListingID != "lst-2" || mp.reports[1].ReportCount != 7 {
		t.Fatalf("report[1] = %+v", mp.reports[1])
	}
}

func TestReportConsumerDecodeErrorGoesToDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{
		{Topic: consumer.ListingReportedTopic, Value: []byte("not-avro")},
	}}
	mp := &mockReportProcessor{}
	mw := &mockWriter{}
	c := newReportConsumer(mr, mp, mw)
	runReportConsumer(t, c)

	deadline := time.Now().Add(2 * time.Second)
	for len(mw.messages) < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(mw.messages) != 1 {
		t.Fatalf("DLQ got %d messages, want 1", len(mw.messages))
	}
	if len(mp.reports) != 0 {
		t.Fatalf("processor must not see undecodable messages, got %d", len(mp.reports))
	}
}

// runReportConsumer starts the consumer Run loop and cancels on cleanup.
func runReportConsumer(t *testing.T, c *consumer.ReportConsumer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run returned error: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("consumer did not stop after cancel")
		}
	})
}
