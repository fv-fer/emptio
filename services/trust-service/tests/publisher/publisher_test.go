package publisher_test

import (
	"context"
	"errors"
	"testing"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	"github.com/fv-fer/emptio/services/trust-service/internal/model"
	"github.com/fv-fer/emptio/services/trust-service/internal/publisher"
	"github.com/segmentio/kafka-go"
)

// fakeWriter implements sharedkafka.MessageWriter.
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

// TestCategorySuggestedCarriesItsSource is the tripwire for this repo's oldest
// event bug: a field the payload builder does not name is not an error — Avro
// fills the schema default, and every consumer silently sees "heuristic" for an
// answer that came from a photograph.
func TestCategorySuggestedCarriesItsSource(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)

	evt := model.TrustEvent{
		Type:              model.EventCategorySuggested,
		ListingID:         "lst-1",
		SuggestedCategory: "bicycles",
		Confidence:        0.82,
		CreatedAt:         time.Now().UTC().Truncate(time.Second),
		Source:            model.SourceVision,
		Model:             "qwen2.5-vl-7b",
	}
	if err := p.PublishCategorySuggested(context.Background(), evt); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("wrote %d messages, want 1", len(w.messages))
	}
	msg := w.messages[0]
	if msg.Topic != "trust.category_suggested" {
		t.Fatalf("topic = %q", msg.Topic)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.TrustEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := sharedavro.GetString(raw, "source"); got != model.SourceVision {
		t.Errorf("source = %q, want vision (the payload builder forgot to name it)", got)
	}
	if got := sharedavro.GetString(raw, "model"); got != "qwen2.5-vl-7b" {
		t.Errorf("model = %q", got)
	}
	if got := sharedavro.GetString(raw, "suggested_category"); got != "bicycles" {
		t.Errorf("suggested_category = %q", got)
	}
	if got := sharedavro.GetFloat64(raw, "confidence"); got != 0.82 {
		t.Errorf("confidence = %v", got)
	}
}

// TestAnEventWithoutASourceSaysHeuristic: the older callers (the listing
// consumer) predate vision, and an empty string would be a third, meaningless
// value in a field consumers group by.
func TestAnEventWithoutASourceSaysHeuristic(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)
	if err := p.PublishCategorySuggested(context.Background(), model.TrustEvent{
		Type: model.EventCategorySuggested, ListingID: "lst-1", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.TrustEventSchema(), w.messages[0].Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := sharedavro.GetString(raw, "source"); got != model.SourceHeuristic {
		t.Fatalf("source = %q, want heuristic", got)
	}
}

// TestFlaggedEventsFitTheSameRecord: both topics share one schema, so the new
// fields must not break the other event type.
func TestFlaggedEventsFitTheSameRecord(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)
	if err := p.PublishFlagged(context.Background(), model.TrustEvent{
		Type: model.EventFlagged, ListingID: "lst-1", Score: 70,
		Reasons: []string{"forbidden keyword 'bitcoin'"}, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.TrustEventSchema(), w.messages[0].Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := sharedavro.GetInt(raw, "score"); got != 70 {
		t.Fatalf("score = %d", got)
	}
	if reasons := sharedavro.GetStringSlice(raw, "reasons"); len(reasons) != 1 {
		t.Fatalf("reasons = %v", reasons)
	}
	if got := sharedavro.GetString(raw, "source"); got != model.SourceHeuristic {
		t.Fatalf("source = %q", got)
	}
}

func TestClosePropagates(t *testing.T) {
	p := publisher.NewWithWriter(&fakeWriter{writeErr: errors.New("nope")})
	if err := p.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}
