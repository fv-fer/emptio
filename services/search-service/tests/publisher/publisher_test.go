package publisher_test

import (
	"context"
	"testing"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	"github.com/fv-fer/emptio/services/search-service/internal/model"
	"github.com/fv-fer/emptio/services/search-service/internal/publisher"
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

// TestPublishAlertNamesEveryField: a field left out of the payload does not
// error — Avro fills the schema default and notification-service silently sees
// an empty title or a zero price. This test is the tripwire.
func TestPublishAlertNamesEveryField(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)
	window := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Second)

	alert := model.SearchAlert{
		SearchID: "srch-1",
		UserID:   "usr-1",
		Title:    "Bicikl · Zagreb · do 300 €",
		QueryURL: "https://emptio.test/search?q=bicikl",
		Listings: []model.AlertListing{{
			ID: "lst-1", Title: "Trek Marlin 5", PriceCents: 30000,
			ImageURL: "https://emptio.test/i/1.webp", LocationName: "Zagreb",
		}},
		Total:       7,
		WindowStart: window,
		CreatedAt:   time.Now().UTC().Truncate(time.Second),
	}
	if err := p.PublishAlert(context.Background(), alert); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("wrote %d messages, want 1", len(w.messages))
	}
	msg := w.messages[0]
	if msg.Topic != "search_alert_matched" {
		t.Fatalf("topic = %q", msg.Topic)
	}
	if string(msg.Key) != string(sharedavro.EncodeStringKey("srch-1", 2)) {
		t.Fatalf("key = %x, want the search id keyed with schema ID 2", msg.Key)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.SearchAlertMatchedEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := sharedavro.GetString(raw, "search_id"); got != "srch-1" {
		t.Errorf("search_id = %q", got)
	}
	if got := sharedavro.GetString(raw, "user_id"); got != "usr-1" {
		t.Errorf("user_id = %q", got)
	}
	if got := sharedavro.GetString(raw, "title"); got != alert.Title {
		t.Errorf("title = %q", got)
	}
	if got := sharedavro.GetString(raw, "query_url"); got != alert.QueryURL {
		t.Errorf("query_url = %q", got)
	}
	if got := sharedavro.GetInt(raw, "total"); got != 7 {
		t.Errorf("total = %d", got)
	}
	if got := sharedavro.GetInt64(raw, "window_start"); got != window.Unix() {
		t.Errorf("window_start = %d, want %d", got, window.Unix())
	}
	if got := sharedavro.GetInt64(raw, "created_at"); got != alert.CreatedAt.Unix() {
		t.Errorf("created_at = %d", got)
	}
	listings, ok := raw["listings"].([]interface{})
	if !ok || len(listings) != 1 {
		t.Fatalf("listings = %v", raw["listings"])
	}
	card, ok := listings[0].(map[string]interface{})
	if !ok {
		t.Fatalf("listing = %T", listings[0])
	}
	if got := sharedavro.GetString(card, "id"); got != "lst-1" {
		t.Errorf("listing id = %q", got)
	}
	if got := sharedavro.GetString(card, "title"); got != "Trek Marlin 5" {
		t.Errorf("listing title = %q", got)
	}
	if got := sharedavro.GetInt64(card, "price_cents"); got != 30000 {
		t.Errorf("listing price = %d", got)
	}
	if got := sharedavro.GetString(card, "image_url"); got != "https://emptio.test/i/1.webp" {
		t.Errorf("listing image = %q", got)
	}
	if got := sharedavro.GetString(card, "location_name"); got != "Zagreb" {
		t.Errorf("listing location = %q", got)
	}
}

// TestPublishAlertWithoutListingsIsStillValid: the schema's listings array is
// required, so a search that matched nothing must not produce an undecodable
// record (nil slices are their own trap: pgx and avro both prefer an empty one).
func TestPublishAlertWithoutListingsIsStillValid(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)
	if err := p.PublishAlert(context.Background(), model.SearchAlert{
		SearchID: "srch-1", UserID: "usr-1", Title: "Bicikl", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.SearchAlertMatchedEventSchema(), w.messages[0].Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if listings, ok := raw["listings"].([]interface{}); !ok || len(listings) != 0 {
		t.Fatalf("listings = %v, want an empty array", raw["listings"])
	}
}
