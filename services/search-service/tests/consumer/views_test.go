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
	"github.com/fv-fer/emptio/services/search-service/internal/consumer"
	"github.com/segmentio/kafka-go"
)

// mockViewsSvc records RecordView calls.
type mockViewsSvc struct {
	views []viewCall
	err   error
}

type viewCall struct {
	userID, listingID, categoryID, locationID string
	attrs                                     map[string]string
	viewedAt                                  time.Time
}

func (m *mockViewsSvc) RecordView(_ context.Context, userID, listingID, categoryID, locationID string, attrs map[string]string, viewedAt time.Time) error {
	m.views = append(m.views, viewCall{userID, listingID, categoryID, locationID, attrs, viewedAt})
	return m.err
}

// newViewsConsumer wires a ViewsConsumer with the given mocks, bypassing the
// kafka.Reader constructor (tests never touch real brokers).
func newViewsConsumer(mr *mockReader, mw *mockWriter, svc *mockViewsSvc) *consumer.ViewsConsumer {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &consumer.ViewsConsumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, mw, 1, consumer.ViewsConsumerGroup, "search-service-views"),
		Reader:       mr,
		Svc:          svc,
	}
}

// wrappedViewedMessage serializes a user.viewed payload to Confluent-wrapped
// Avro (schema ID 1).
func wrappedViewedMessage(t *testing.T, data map[string]interface{}) kafka.Message {
	t.Helper()
	value, err := sharedavro.EncodeKafka(sharedavro.UserViewedEventSchema(), data, 1)
	if err != nil {
		t.Fatalf("encode viewed event: %v", err)
	}
	return kafka.Message{Topic: consumer.UserViewedTopic, Value: value}
}

// runViewsConsumer starts the views consumer Run loop and cancels it during
// cleanup.
func runViewsConsumer(t *testing.T, c *consumer.ViewsConsumer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("views consumer did not stop after cancel")
		}
	})
}

func TestViewsConsumerDecodesAndRecords(t *testing.T) {
	viewedAt := time.Now().UTC().Truncate(time.Second)
	mr := &mockReader{messages: []kafka.Message{
		wrappedViewedMessage(t, map[string]interface{}{
			"user_id": "user-1", "listing_id": "lst-1", "category_id": "vehicles",
			"location_id": "osijek", "viewed_at": viewedAt.Unix(),
			"attrs": map[string]interface{}{"make": "BMW", "model": "3 Series"},
		}),
	}}
	svc := &mockViewsSvc{}
	c := newViewsConsumer(mr, &mockWriter{}, svc)
	c.Reader = mr
	runViewsConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(svc.views) == 1 })
	v := svc.views[0]
	if v.userID != "user-1" || v.listingID != "lst-1" || v.categoryID != "vehicles" || v.locationID != "osijek" {
		t.Fatalf("view = %+v", v)
	}
	if !v.viewedAt.Equal(viewedAt) {
		t.Fatalf("viewed_at = %v, want %v", v.viewedAt, viewedAt)
	}
	if v.attrs["make"] != "BMW" || v.attrs["model"] != "3 Series" {
		t.Fatalf("attrs = %v, want make=BMW model=3 Series", v.attrs)
	}
}

func TestViewsConsumerDecodeErrorGoesToDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{
		{Topic: consumer.UserViewedTopic, Value: []byte("not-avro")},
	}}
	svc := &mockViewsSvc{}
	mw := &mockWriter{}
	c := newViewsConsumer(mr, mw, svc)
	c.Reader = mr
	runViewsConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mw.messages) == 1 })
	if len(svc.views) != 0 {
		t.Fatalf("service must not be called on decode error, got %d calls", len(svc.views))
	}
}

func TestViewsConsumerServiceErrorGoesToDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{
		wrappedViewedMessage(t, map[string]interface{}{
			"user_id": "user-1", "listing_id": "lst-1", "category_id": "vehicles",
			"location_id": "osijek", "viewed_at": time.Now().Unix(),
		}),
	}}
	svc := &mockViewsSvc{err: errors.New("db down")}
	mw := &mockWriter{}
	c := newViewsConsumer(mr, mw, svc)
	c.Reader = mr
	runViewsConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mw.messages) == 1 })
}
