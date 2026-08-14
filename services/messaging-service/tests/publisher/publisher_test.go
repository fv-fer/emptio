package publisher_test

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	"github.com/fv-fer/emptio/services/messaging-service/internal/model"
	"github.com/fv-fer/emptio/services/messaging-service/internal/publisher"
	"github.com/segmentio/kafka-go"
)

// mockWriter records written messages and satisfies sharedkafka.MessageWriter.
type mockWriter struct {
	msgs []kafka.Message
}

func (m *mockWriter) WriteMessages(_ context.Context, msgs ...kafka.Message) error {
	m.msgs = append(m.msgs, msgs...)
	return nil
}
func (m *mockWriter) Close() error { return nil }

func TestPublishCreated(t *testing.T) {
	w := &mockWriter{}
	p := publisher.NewWithWriter(w)

	evt := model.MessageCreatedEvent{
		ID:             "m-1",
		ConversationID: "c-1",
		SenderID:       "u-1",
		Text:           "hello",
		CreatedAt:      time.Unix(1700000000, 0).UTC(),
	}
	if err := p.PublishCreated(context.Background(), evt); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(w.msgs) != 1 {
		t.Fatalf("wrote %d messages, want 1", len(w.msgs))
	}
	msg := w.msgs[0]

	// Confluent wire format on the value: 0x00 magic + 4-byte schema ID.
	if len(msg.Value) < 5 || msg.Value[0] != 0x00 {
		t.Fatalf("value missing confluent header: %x", msg.Value)
	}
	if id := binary.BigEndian.Uint32(msg.Value[1:5]); id != 1 {
		t.Fatalf("value schema id = %d, want 1", id)
	}
	// Key is the message id in Confluent string-key format.
	key := string(msg.Key)
	if key == "" {
		t.Fatal("empty key")
	}

	// Decode the value with the real shared schema to prove the payload.
	data, err := sharedavro.DecodeKafka(sharedavro.MessageEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if data["type"] != "created" || data["text"] != "hello" {
		t.Fatalf("decoded = %v", data)
	}
	if data["conversation_id"] != "c-1" || data["sender_id"] != "u-1" {
		t.Fatalf("decoded ids = %v", data)
	}
}
