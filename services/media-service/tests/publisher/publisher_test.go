package publisher_test

import (
	"context"
	"errors"
	"testing"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	"github.com/fv-fer/emptio/services/media-service/internal/model"
	"github.com/fv-fer/emptio/services/media-service/internal/publisher"
	"github.com/segmentio/kafka-go"
)

type fakeWriter struct {
	messages   []kafka.Message
	writeErr   error
	closeCount int
}

func (f *fakeWriter) WriteMessages(_ context.Context, msgs ...kafka.Message) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.messages = append(f.messages, msgs...)
	return nil
}

func (f *fakeWriter) Close() error {
	f.closeCount++
	return nil
}

func newPublisher(t *testing.T, w *fakeWriter) *publisher.Publisher {
	t.Helper()
	p := publisher.NewWithWriter(w)
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func testEvent() model.MediaProcessedEvent {
	return model.MediaProcessedEvent{
		ID:          "med-1",
		ListingID:   "lst-1",
		URLs:        map[string]string{"thumb": "http://s3/proc/med-1/thumb.webp", "web": "http://s3/proc/med-1/web.webp"},
		ProcessedAt: time.Now().UTC(),
	}
}

func TestPublishProcessedWritesToTopic(t *testing.T) {
	w := &fakeWriter{}
	p := newPublisher(t, w)
	evt := testEvent()

	if err := p.PublishProcessed(context.Background(), evt); err != nil {
		t.Fatalf("PublishProcessed: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(w.messages))
	}
	msg := w.messages[0]
	if msg.Topic != "media.processed" {
		t.Fatalf("topic = %q, want media.processed", msg.Topic)
	}
	wantKey := sharedavro.EncodeStringKey(evt.ID, 2)
	if string(msg.Key) != string(wantKey) {
		t.Fatalf("key = %x, want %x", msg.Key, wantKey)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.MediaEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	if got := sharedavro.GetString(raw, "type"); got != "processed" {
		t.Fatalf("type = %q, want processed", got)
	}
	if got := sharedavro.GetString(raw, "id"); got != "med-1" {
		t.Fatalf("id = %q, want med-1", got)
	}
	if got := sharedavro.GetString(raw, "listing_id"); got != "lst-1" {
		t.Fatalf("listing_id = %q, want lst-1", got)
	}
	urls, ok := raw["urls"].(map[string]interface{})
	if !ok {
		t.Fatalf("urls = %T, want map[string]interface{}", raw["urls"])
	}
	if got := urls["thumb"]; got != "http://s3/proc/med-1/thumb.webp" {
		t.Fatalf("urls[thumb] = %v", got)
	}
	if got := urls["web"]; got != "http://s3/proc/med-1/web.webp" {
		t.Fatalf("urls[web] = %v", got)
	}
	if got := sharedavro.GetInt64(raw, "processed_at"); got != evt.ProcessedAt.Unix() {
		t.Fatalf("processed_at = %d, want %d", got, evt.ProcessedAt.Unix())
	}
}

func TestPublishWriteErrorPropagates(t *testing.T) {
	w := &fakeWriter{writeErr: errors.New("kafka down")}
	p := newPublisher(t, w)
	evt := testEvent()
	if err := p.PublishProcessed(context.Background(), evt); err == nil {
		t.Fatal("expected write error, got nil")
	}
	if len(w.messages) != 0 {
		t.Fatalf("expected no recorded messages, got %d", len(w.messages))
	}
}

func TestCloseClosesWriter(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if w.closeCount != 1 {
		t.Fatalf("closeCount = %d, want 1", w.closeCount)
	}
}
