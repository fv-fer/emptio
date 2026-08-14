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

func TestPublishCreatedWithAttachment(t *testing.T) {
	w := &mockWriter{}
	p := publisher.NewWithWriter(w)

	evt := model.MessageCreatedEvent{
		ID:             "m-2",
		ConversationID: "c-1",
		SenderID:       "u-1",
		Text:           "photo",
		CreatedAt:      time.Unix(1700000000, 0).UTC(),
		Attachment: &model.Attachment{
			ID:          "att-1",
			Type:        "image",
			Keys:        map[string]string{"thumb": "chat/c-1/att-1/thumb.webp"},
			ContentType: "image/jpeg",
		},
	}
	if err := p.PublishCreated(context.Background(), evt); err != nil {
		t.Fatalf("publish: %v", err)
	}
	data, err := sharedavro.DecodeKafka(sharedavro.MessageEventSchema(), w.msgs[0].Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	// The attachment union decodes to a single-key map keyed by the schema's
	// full name, with the record fields nested inside.
	innerRaw, ok := data["attachment"].(map[string]any)
	if !ok || len(innerRaw) != 1 {
		t.Fatalf("decoded attachment = %v (want 1-key union map)", data["attachment"])
	}
	attRaw, ok := innerRaw["emptio.events.MessageAttachment"].(map[string]any)
	if !ok {
		t.Fatalf("union key missing: %v", innerRaw)
	}
	if attRaw["id"] != "att-1" || attRaw["type"] != "image" {
		t.Fatalf("decoded attachment = %v", attRaw)
	}
	keys, ok := attRaw["keys"].(map[string]any)
	if !ok || keys["thumb"] != "chat/c-1/att-1/thumb.webp" {
		t.Fatalf("decoded keys = %v", attRaw["keys"])
	}
}

func TestPublishCreatedNoAttachmentDefaultsNull(t *testing.T) {
	w := &mockWriter{}
	p := publisher.NewWithWriter(w)

	evt := model.MessageCreatedEvent{
		ID: "m-3", ConversationID: "c-1", SenderID: "u-1", Text: "hi",
		CreatedAt: time.Unix(1700000000, 0).UTC(),
	}
	if err := p.PublishCreated(context.Background(), evt); err != nil {
		t.Fatalf("publish: %v", err)
	}
	data, err := sharedavro.DecodeKafka(sharedavro.MessageEventSchema(), w.msgs[0].Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if data["attachment"] != nil {
		t.Fatalf("decoded attachment = %v, want nil", data["attachment"])
	}
}
