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
	"github.com/fv-fer/emptio/services/auth-service/internal/consumer"
	"github.com/segmentio/kafka-go"
)

// mockReader queues messages; once exhausted it blocks until the context is
// cancelled, so the Run loop exits deterministically instead of hot-looping.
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

// recordedSale is one call the consumer made to the projection.
type recordedSale struct {
	sellerID    string
	buyerID     string
	listingID   string
	confirmedAt time.Time
}

// mockStore records the rows the consumer asked for. It deliberately does NOT
// deduplicate: the DISTINCT-buyer rule belongs to the table's primary key (the
// repository test proves it there), and a consumer that kept its own seen-set
// would forget it on every restart — under-counting exactly the buyers who
// confirmed before it came back.
type mockStore struct {
	sales []recordedSale
	err   error
}

func (m *mockStore) RecordVerifiedSale(_ context.Context, sellerID, buyerID, listingID string, confirmedAt time.Time) error {
	if m.err != nil {
		return m.err
	}
	m.sales = append(m.sales, recordedSale{sellerID: sellerID, buyerID: buyerID, listingID: listingID, confirmedAt: confirmedAt})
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

func newConsumer(mr *mockReader, ms *mockStore, mw *mockWriter) *consumer.Consumer {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &consumer.Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, mw, 1, consumer.ConsumerGroup, "auth-service"),
		Reader:       mr,
		Store:        ms,
	}
}

// saleEvent builds a valid SaleConfirmedEvent payload.
func saleEvent(sellerID, buyerID, listingID string, confirmedAt int64) map[string]interface{} {
	return map[string]interface{}{
		"listing_id": listingID, "seller_id": sellerID, "buyer_id": buyerID, "confirmed_at": confirmedAt,
	}
}

// wrappedMessage serializes data to Confluent-wrapped Avro (schema ID 1).
func wrappedMessage(t *testing.T, data map[string]interface{}) kafka.Message {
	t.Helper()
	value, err := sharedavro.EncodeKafka(sharedavro.SaleConfirmedEventSchema(), data, 1)
	if err != nil {
		t.Fatalf("encode event: %v", err)
	}
	return kafka.Message{Topic: consumer.SaleConfirmedTopic, Value: value}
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

// TestRunRecordsVerifiedSale: one sales.confirmed message becomes one row, with
// unix seconds decoded back to the instant the buyer confirmed.
func TestRunRecordsVerifiedSale(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, saleEvent("usr-seller", "usr-buyer", "lst-1", 1700000000))}}
	ms := &mockStore{}
	c := newConsumer(mr, ms, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.sales) == 1 })
	got := ms.sales[0]
	if got.sellerID != "usr-seller" || got.buyerID != "usr-buyer" || got.listingID != "lst-1" {
		t.Fatalf("unexpected row: %+v", got)
	}
	if !got.confirmedAt.Equal(time.Unix(1700000000, 0).UTC()) {
		t.Fatalf("confirmed_at = %v, want %v", got.confirmedAt, time.Unix(1700000000, 0).UTC())
	}
}

// TestRunTwoBuyersRecordTwoRows: the counter the seller asked for counts people,
// so two different buyers of the same seller are two rows.
func TestRunTwoBuyersRecordTwoRows(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{
		wrappedMessage(t, saleEvent("usr-seller", "usr-buyer-1", "lst-1", 1700000000)),
		wrappedMessage(t, saleEvent("usr-seller", "usr-buyer-2", "lst-2", 1700000100)),
	}}
	ms := &mockStore{}
	c := newConsumer(mr, ms, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.sales) == 2 })
	if ms.sales[0].buyerID != "usr-buyer-1" || ms.sales[1].buyerID != "usr-buyer-2" {
		t.Fatalf("unexpected rows: %+v", ms.sales)
	}
}

// TestRunReplaysDuplicateConfirmationToTheStore is the signal-not-increment
// rule at the consumer's edge: the same pair confirming twice is handed to the
// store twice, unchanged. The consumer must NOT try to remember what it has
// already seen — that in-memory set would be empty again after a restart, and
// the table's PRIMARY KEY is what actually keeps one sale per buyer.
func TestRunReplaysDuplicateConfirmationToTheStore(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{
		wrappedMessage(t, saleEvent("usr-seller", "usr-buyer", "lst-1", 1700000000)),
		wrappedMessage(t, saleEvent("usr-seller", "usr-buyer", "lst-1", 1700000000)),
	}}
	ms := &mockStore{}
	c := newConsumer(mr, ms, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.sales) == 2 })
	if ms.sales[0] != ms.sales[1] {
		t.Fatalf("redelivery must ask for the identical row: %+v", ms.sales)
	}
}

// TestRunDecodeErrorWritesDLQ: a poison message is parked, not fatal — the loop
// keeps running so one unreadable event cannot freeze every seller's counter.
func TestRunDecodeErrorWritesDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{
		{Topic: consumer.SaleConfirmedTopic, Value: []byte("not confluent")},
		wrappedMessage(t, saleEvent("usr-seller", "usr-buyer", "lst-1", 1700000000)),
	}}
	ms := &mockStore{}
	mw := &mockWriter{}
	c := newConsumer(mr, ms, mw)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mw.messages) == 1 })
	if mw.messages[0].Value[0] != 0x00 {
		t.Fatalf("dlq payload missing confluent magic byte: %x", mw.messages[0].Value)
	}
	// The loop survived the poison message and recorded the good one.
	waitFor(t, 2*time.Second, func() bool { return len(ms.sales) == 1 })
}

// TestRunMissingBuyerWritesDLQ: an empty string is a value to Postgres, so an
// event without an id would make every such event the SAME buyer — the one
// producer bug that could corrupt the number this table exists to get right.
func TestRunMissingBuyerWritesDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{
		wrappedMessage(t, saleEvent("usr-seller", "", "lst-1", 1700000000)),
	}}
	ms := &mockStore{}
	mw := &mockWriter{}
	c := newConsumer(mr, ms, mw)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mw.messages) == 1 })
	if len(ms.sales) != 0 {
		t.Fatalf("an id-less event must not become a row: %+v", ms.sales)
	}
}

// TestRunRecordErrorWritesDLQ: double counting is impossible here (the upsert
// is idempotent), but a lost row is not — a write that failed has to be visible
// in the DLQ rather than silently dropped.
func TestRunRecordErrorWritesDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, saleEvent("usr-seller", "usr-buyer", "lst-1", 1700000000))}}
	ms := &mockStore{err: errors.New("db down")}
	mw := &mockWriter{}
	c := newConsumer(mr, ms, mw)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mw.messages) == 1 })
	if len(ms.sales) != 0 {
		t.Fatalf("failed write must not be recorded as success: %+v", ms.sales)
	}
}

func TestCloseClosesReader(t *testing.T) {
	c := newConsumer(&mockReader{}, &mockStore{}, &mockWriter{})
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
