package publisher_test

import (
	"context"
	"testing"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
	"github.com/fv-fer/emptio/services/auth-service/internal/publisher"
	"github.com/segmentio/kafka-go"
)

// fakeWriter implements sharedkafka.MessageWriter for tests.
type fakeWriter struct {
	messages []kafka.Message
	writeErr error
	closeErr error
}

func (f *fakeWriter) WriteMessages(_ context.Context, msgs ...kafka.Message) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.messages = append(f.messages, msgs...)
	return nil
}

func (f *fakeWriter) Close() error { return f.closeErr }

func TestPublishCreatedWritesMessage(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)

	evt := model.UserEvent{
		ID:        "usr-1",
		Email:     "alice@example.com",
		Name:      "Alice",
		CreatedAt: time.Now().UTC().Truncate(time.Second),
	}
	if err := p.PublishCreated(context.Background(), evt); err != nil {
		t.Fatalf("publish created: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(w.messages))
	}
	msg := w.messages[0]

	// The topic is the event name, so a created event can only land on
	// users.created.
	if msg.Topic != "users.created" {
		t.Fatalf("topic = %q, want users.created", msg.Topic)
	}

	// Key: Confluent-wrapped string key with key schema ID 2.
	wantKey := sharedavro.EncodeStringKey(evt.ID, 2)
	if string(msg.Key) != string(wantKey) {
		t.Fatalf("key = %x, want %x", msg.Key, wantKey)
	}

	// Value: Confluent wire format decodable with the user_event schema.
	raw, err := sharedavro.DecodeKafka(sharedavro.UserEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	if got := sharedavro.GetString(raw, "type"); got != "created" {
		t.Errorf("type = %q, want created", got)
	}
	if got := sharedavro.GetString(raw, "id"); got != evt.ID {
		t.Errorf("id = %q, want %q", got, evt.ID)
	}
	if got := sharedavro.GetString(raw, "email"); got != evt.Email {
		t.Errorf("email = %q, want %q", got, evt.Email)
	}
	if got := sharedavro.GetString(raw, "name"); got != evt.Name {
		t.Errorf("name = %q, want %q", got, evt.Name)
	}
	if got := sharedavro.GetInt64(raw, "created_at"); got != evt.CreatedAt.Unix() {
		t.Errorf("created_at = %d, want %d", got, evt.CreatedAt.Unix())
	}
}

func TestClosePropagates(t *testing.T) {
	w := &fakeWriter{closeErr: nil}
	p := publisher.NewWithWriter(w)
	if err := p.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}

// TestPublishUpdatedWritesMessage covers the topic nothing had ever published:
// same schema as users.created, type symbol "updated", and the update must not
// be written to the created topic (a consumer counting signups would read it as
// one).
func TestPublishUpdatedWritesMessage(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)

	evt := model.UserEvent{
		ID:          "usr-1",
		Email:       "alice@example.com",
		Name:        "Alice",
		AccountType: "business",
		CreatedAt:   time.Now().UTC().Truncate(time.Second),
	}
	if err := p.PublishUpdated(context.Background(), evt); err != nil {
		t.Fatalf("publish updated: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(w.messages))
	}
	msg := w.messages[0]
	if msg.Topic != "users.updated" {
		t.Fatalf("topic = %q, want users.updated", msg.Topic)
	}
	if string(msg.Key) != string(sharedavro.EncodeStringKey(evt.ID, 2)) {
		t.Fatalf("key = %x, want the user id keyed with schema ID 2", msg.Key)
	}

	raw, err := sharedavro.DecodeKafka(sharedavro.UserEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	if got := sharedavro.GetString(raw, "type"); got != "updated" {
		t.Errorf("type = %q, want updated", got)
	}
	if got := sharedavro.GetString(raw, "id"); got != evt.ID {
		t.Errorf("id = %q, want %q", got, evt.ID)
	}
	if got := sharedavro.GetString(raw, "account_type"); got != "business" {
		t.Errorf("account_type = %q, want business", got)
	}
	if got := sharedavro.GetInt64(raw, "created_at"); got != evt.CreatedAt.Unix() {
		t.Errorf("created_at = %d, want %d", got, evt.CreatedAt.Unix())
	}
}

// TestPublishUpdatedDefaultsAccountType: the schema's account_type default only
// applies when the field is absent, and an empty string would be written as "".
func TestPublishUpdatedDefaultsAccountType(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)

	if err := p.PublishUpdated(context.Background(), model.UserEvent{ID: "usr-1", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("publish updated: %v", err)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.UserEventSchema(), w.messages[0].Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	if got := sharedavro.GetString(raw, "account_type"); got != "person" {
		t.Errorf("account_type = %q, want person", got)
	}
}
