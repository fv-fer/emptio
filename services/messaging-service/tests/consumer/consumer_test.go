package consumer_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/messaging-service/internal/consumer"
	"github.com/segmentio/kafka-go"
)

// The reservation consumer: it decodes listings.reservation_changed and hands
// each record to the service. These tests are about the wire and the loop — the
// projection's own rules are asserted next to the service.

type mockReader struct {
	messages []kafka.Message
	idx      int
}

func (m *mockReader) ReadMessage(ctx context.Context) (kafka.Message, error) {
	if m.idx >= len(m.messages) {
		<-ctx.Done()
		return kafka.Message{}, ctx.Err()
	}
	msg := m.messages[m.idx]
	m.idx++
	return msg, nil
}

func (m *mockReader) Close() error { return nil }

// mockProcessor records what the consumer decoded.
type mockProcessor struct {
	events []consumer.ReservationEvent
	err    error
}

func (m *mockProcessor) ReservationChanged(_ context.Context, evt consumer.ReservationEvent) error {
	m.events = append(m.events, evt)
	return m.err
}

// mockWriter stands in for the DLQ producer.
type mockWriter struct {
	messages []kafka.Message
}

func (m *mockWriter) WriteMessages(_ context.Context, msgs ...kafka.Message) error {
	m.messages = append(m.messages, msgs...)
	return nil
}

func (m *mockWriter) Close() error { return nil }

func newTestConsumer(r *mockReader, p *mockProcessor, w *mockWriter) *consumer.Consumer {
	return consumer.NewWithReader(
		slog.New(slog.NewTextHandler(io.Discard, nil)), r, w, 1, p)
}

// wrapped encodes one reservation event the way listings-service publishes it.
func wrapped(t *testing.T, data map[string]interface{}) kafka.Message {
	t.Helper()
	value, err := sharedavro.EncodeKafka(sharedavro.ListingReservationEventSchema(), data, 1)
	if err != nil {
		t.Fatalf("encode event: %v", err)
	}
	key := sharedavro.EncodeStringKey(sharedavro.GetString(data, "listing_id"), 2)
	return kafka.Message{Topic: consumer.TopicReservations, Key: key, Value: value}
}

func runConsumer(t *testing.T, c *consumer.Consumer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = c.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

func TestRunDecodesTheEvent(t *testing.T) {
	endsAt := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	r := &mockReader{messages: []kafka.Message{wrapped(t, map[string]interface{}{
		"listing_id": "listing-1", "reservation_id": "res-1",
		"seller_id": "seller-1", "buyer_id": "buyer-1", "status": "active",
		"days": int32(2), "ends_at": endsAt.Unix(), "reason": "", "at": time.Now().Unix(),
	})}}
	p := &mockProcessor{}
	runConsumer(t, newTestConsumer(r, p, &mockWriter{}))

	waitFor(t, 2*time.Second, func() bool { return len(p.events) == 1 })
	got := p.events[0]
	if got.ListingID != "listing-1" || got.BuyerID != "buyer-1" || got.Status != "active" || got.Days != 2 {
		t.Fatalf("event = %+v", got)
	}
	if !got.EndsAt.Equal(endsAt) {
		t.Fatalf("ends_at = %v, want %v", got.EndsAt, endsAt)
	}
}

// TestRunRequestCarriesNoDeadline: a request has no ends_at, and 0 on the wire
// has to read as "no deadline" rather than as 1970 — the projection refuses a
// hold without one, so getting this wrong would be a thread frozen for fifty
// years.
func TestRunRequestCarriesNoDeadline(t *testing.T) {
	r := &mockReader{messages: []kafka.Message{wrapped(t, map[string]interface{}{
		"listing_id": "listing-1", "reservation_id": "res-1",
		"seller_id": "seller-1", "buyer_id": "buyer-1", "status": "requested",
		"days": int32(1), "ends_at": int64(0), "reason": "", "at": time.Now().Unix(),
	})}}
	p := &mockProcessor{}
	runConsumer(t, newTestConsumer(r, p, &mockWriter{}))

	waitFor(t, 2*time.Second, func() bool { return len(p.events) == 1 })
	if !p.events[0].EndsAt.IsZero() {
		t.Fatalf("ends_at = %v, want the zero time", p.events[0].EndsAt)
	}
}

// TestRunDecodeErrorWritesDLQ: one unreadable record must not stop the ones
// behind it.
func TestRunDecodeErrorWritesDLQ(t *testing.T) {
	r := &mockReader{messages: []kafka.Message{{Topic: consumer.TopicReservations, Value: []byte("not avro")}}}
	p := &mockProcessor{}
	w := &mockWriter{}
	runConsumer(t, newTestConsumer(r, p, w))

	waitFor(t, 2*time.Second, func() bool { return len(w.messages) == 1 })
	if len(p.events) != 0 {
		t.Fatal("an undecodable record must not reach the projection")
	}
}

// TestRunProcessingErrorWritesDLQ: a projection failure is a DLQ row, not a
// stalled consumer — the deadline bounds what a lost event costs.
func TestRunProcessingErrorWritesDLQ(t *testing.T) {
	r := &mockReader{messages: []kafka.Message{wrapped(t, map[string]interface{}{
		"listing_id": "listing-1", "reservation_id": "res-1",
		"seller_id": "seller-1", "buyer_id": "buyer-1", "status": "active",
		"days": int32(1), "ends_at": time.Now().Add(time.Hour).Unix(), "reason": "",
		"at": time.Now().Unix(),
	})}}
	p := &mockProcessor{err: context.DeadlineExceeded}
	w := &mockWriter{}
	runConsumer(t, newTestConsumer(r, p, w))

	waitFor(t, 2*time.Second, func() bool { return len(w.messages) == 1 })
}

// TestConsumerTopicAndGroupAreItsOwn: a poison message about reservations must
// never stall anything else this service reads, which is why the group (and so
// the DLQ) is not the service's name.
func TestConsumerTopicAndGroupAreItsOwn(t *testing.T) {
	if consumer.ConsumerGroup != "messaging-service-reservations" {
		t.Fatalf("group = %q", consumer.ConsumerGroup)
	}
	if consumer.TopicReservations != "listings.reservation_changed" {
		t.Fatalf("topic = %q", consumer.TopicReservations)
	}
}

// TestDLQWriterIsTheSharedOne keeps the interface honest: the consumer writes
// poison messages through sharedkafka.MessageWriter, like every other consumer
// in this repository.
var _ sharedkafka.MessageWriter = (*mockWriter)(nil)
