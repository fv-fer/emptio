package kafka_test

import (
	"context"
	"testing"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/segmentio/kafka-go"
)

type fakeWriter struct {
	messages []kafka.Message
	writeErr error
}

func (f *fakeWriter) WriteMessages(_ context.Context, msgs ...kafka.Message) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.messages = append(f.messages, msgs...)
	return nil
}

func (f *fakeWriter) Close() error { return nil }

func TestPublisherWriteConfluent(t *testing.T) {
	w := &fakeWriter{}
	p := sharedkafka.NewPublisherWithWriter(w, "listings.created", 11, 22)

	data := map[string]interface{}{
		"type": "created", "id": "l1", "seller_id": "u1", "title": "t",
		"price_cents": int64(100), "category_id": "c", "location_id": "z",
		"lat": nil, "lon": nil, "attributes": "{}", "status": "active",
		"created_at": int64(1), "updated_at": int64(1),
	}
	if err := p.Write(context.Background(), "l1", sharedavro.ListingEventSchema(), data); err != nil {
		t.Fatalf("write: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(w.messages))
	}
	msg := w.messages[0]
	if string(msg.Key) != string(sharedavro.EncodeStringKey("l1", 22)) {
		t.Fatal("key not confluent-wrapped with key schema id")
	}
	if len(msg.Value) < 5 || msg.Value[0] != 0x00 {
		t.Fatalf("value missing confluent header: %x", msg.Value)
	}
	decoded, err := sharedavro.DecodeKafka(sharedavro.ListingEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if sharedavro.GetString(decoded, "id") != "l1" {
		t.Fatalf("id = %q", sharedavro.GetString(decoded, "id"))
	}
}

func TestPublisherWritePropagatesWriterError(t *testing.T) {
	w := &fakeWriter{writeErr: context.DeadlineExceeded}
	p := sharedkafka.NewPublisherWithWriter(w, "t", 1, 2)
	err := p.Write(context.Background(), "k", sharedavro.UserEventSchema(), map[string]interface{}{
		"type": "created", "id": "u1", "email": "a@b.c", "name": "Ann", "created_at": int64(1),
	})
	if err == nil {
		t.Fatal("expected writer error to propagate")
	}
}
