package consumer_test

import (
	"context"
	"errors"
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

// mockReader queues messages; once exhausted it blocks until the context is
// cancelled, so the Run loop exits deterministically.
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

// mockProcessor records processed listings.
type mockProcessor struct {
	listings   []model.Listing
	processErr error
}

func (m *mockProcessor) Process(_ context.Context, l model.Listing) error {
	if m.processErr != nil {
		return m.processErr
	}
	m.listings = append(m.listings, l)
	return nil
}

// mockWriter records DLQ messages.
type mockWriter struct {
	messages []kafka.Message
}

func (m *mockWriter) WriteMessages(_ context.Context, msgs ...kafka.Message) error {
	m.messages = append(m.messages, msgs...)
	return nil
}

func (m *mockWriter) Close() error { return nil }

func newConsumer(mr *mockReader, mp *mockProcessor, mw *mockWriter) *consumer.Consumer {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &consumer.Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, mw, 1, consumer.ConsumerGroup, "trust-service"),
		Reader:       mr,
		Svc:          mp,
	}
}

// listingEvent builds a valid ListingEvent payload.
func listingEvent(evtType string, imageURLs []any) map[string]interface{} {
	return map[string]interface{}{
		"type": evtType, "id": "lst-1", "seller_id": "user-1", "title": "Road bike",
		"description": "Lightweight", "price_cents": int64(150000), "category_id": "cat-vehicles",
		"location_id": "loc-vienna", "lat": nil, "lon": nil,
		"attributes": "{}", "image_urls": imageURLs, "status": "active",
		"created_at": int64(1700000000), "updated_at": int64(1700000000),
	}
}

// wrappedMessage serializes data to Confluent-wrapped Avro (schema ID 1).
func wrappedMessage(t *testing.T, data map[string]interface{}) kafka.Message {
	t.Helper()
	value, err := sharedavro.EncodeKafka(sharedavro.ListingEventSchema(), data, 1)
	if err != nil {
		t.Fatalf("encode event: %v", err)
	}
	return kafka.Message{Topic: consumer.ListingCreatedTopic, Value: value}
}

func runConsumer(t *testing.T, c *consumer.Consumer) {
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

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

func TestRunProcessesListing(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEvent("created", []any{"http://minio/1.webp"}))}}
	mp := &mockProcessor{}
	c := newConsumer(mr, mp, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mp.listings) == 1 })
	l := mp.listings[0]
	if l.ID != "lst-1" || l.SellerID != "user-1" || l.Title != "Road bike" {
		t.Fatalf("unexpected listing: %+v", l)
	}
	if l.PriceCents != int64(150000) || l.CategoryID != "cat-vehicles" || l.LocationID != "loc-vienna" {
		t.Fatalf("unexpected listing: %+v", l)
	}
	if l.Status != "active" || !l.CreatedAt.Equal(time.Unix(1700000000, 0).UTC()) {
		t.Fatalf("unexpected listing: %+v", l)
	}
	if len(l.ImageURLs) != 1 || l.ImageURLs[0] != "http://minio/1.webp" {
		t.Fatalf("image urls = %v", l.ImageURLs)
	}
}

func TestRunNoImagesYieldsEmptySlice(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEvent("created", []any{}))}}
	mp := &mockProcessor{}
	c := newConsumer(mr, mp, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mp.listings) == 1 })
	if len(mp.listings[0].ImageURLs) != 0 {
		t.Fatalf("image urls = %v, want empty", mp.listings[0].ImageURLs)
	}
}

func TestRunDecodeErrorWritesDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{{Topic: consumer.ListingCreatedTopic, Value: []byte("not confluent")}}}
	mp := &mockProcessor{}
	mw := &mockWriter{}
	c := newConsumer(mr, mp, mw)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mw.messages) == 1 })
	if mw.messages[0].Value[0] != 0x00 {
		t.Fatalf("dlq payload missing confluent magic byte: %x", mw.messages[0].Value)
	}
	if len(mp.listings) != 0 {
		t.Fatalf("unexpected processed listings: %v", mp.listings)
	}
}

func TestRunProcessErrorWritesDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEvent("created", []any{}))}}
	mp := &mockProcessor{processErr: errors.New("db down")}
	mw := &mockWriter{}
	c := newConsumer(mr, mp, mw)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mw.messages) == 1 })
	if len(mp.listings) != 0 {
		t.Fatalf("failed process must not be recorded as success: %v", mp.listings)
	}
}

func TestCloseClosesReader(t *testing.T) {
	c := newConsumer(&mockReader{}, &mockProcessor{}, &mockWriter{})
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
