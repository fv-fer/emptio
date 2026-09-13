package publisher_test

import (
	"context"
	"errors"
	"testing"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/fv-fer/emptio/services/listings/internal/publisher"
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

func testEvent() model.ListingEvent {
	now := time.Now().UTC()
	lat, lon := 48.2082, 16.3738
	return model.ListingEvent{
		Type:        "created",
		ID:          "lst-1",
		SellerID:    "user-1",
		Title:       "Road bike",
		Description: "Lightweight",
		CategoryID:  "vehicles",
		LocationID:  "centar",
		PriceCents:  150000,
		Condition:   "new",
		Lat:         &lat,
		Lon:         &lon,
		Attributes:  map[string]string{"brand": "cannondale"},
		Status:      model.StatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func TestPublishCreatedWritesToCreatedTopic(t *testing.T) {
	w := &fakeWriter{}
	p := newPublisher(t, w)
	evt := testEvent()

	if err := p.PublishCreated(context.Background(), evt); err != nil {
		t.Fatalf("PublishCreated: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(w.messages))
	}
	msg := w.messages[0]
	if msg.Topic != "listings.created" {
		t.Fatalf("topic = %q, want listings.created", msg.Topic)
	}
	wantKey := sharedavro.EncodeStringKey(evt.ID, 2)
	if string(msg.Key) != string(wantKey) {
		t.Fatalf("key = %x, want %x", msg.Key, wantKey)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.ListingEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	if got := sharedavro.GetString(raw, "type"); got != "created" {
		t.Fatalf("type = %q, want created", got)
	}
	if got := sharedavro.GetString(raw, "id"); got != "lst-1" {
		t.Fatalf("id = %q", got)
	}
	if got := sharedavro.GetString(raw, "seller_id"); got != "user-1" {
		t.Fatalf("seller_id = %q", got)
	}
	if got := sharedavro.GetString(raw, "title"); got != "Road bike" {
		t.Fatalf("title = %q", got)
	}
	if got := sharedavro.GetString(raw, "description"); got != "Lightweight" {
		t.Fatalf("description = %q", got)
	}
	if got := sharedavro.GetInt64(raw, "price_cents"); got != 150000 {
		t.Fatalf("price_cents = %d", got)
	}
	if got := sharedavro.GetString(raw, "condition"); got != "new" {
		t.Fatalf("condition = %q, want new", got)
	}
	if got := sharedavro.GetString(raw, "category_id"); got != "vehicles" {
		t.Fatalf("category_id = %q", got)
	}
	if got := sharedavro.GetString(raw, "location_id"); got != "centar" {
		t.Fatalf("location_id = %q", got)
	}
	if got := sharedavro.GetFloat64(raw, "lat"); got != 48.2082 {
		t.Fatalf("lat = %v", got)
	}
	if got := sharedavro.GetFloat64(raw, "lon"); got != 16.3738 {
		t.Fatalf("lon = %v", got)
	}
	if got := sharedavro.GetString(raw, "attributes"); got != `{"brand":"cannondale"}` {
		t.Fatalf("attributes = %q", got)
	}
	if got := sharedavro.GetString(raw, "status"); got != "active" {
		t.Fatalf("status = %q", got)
	}
	if got := sharedavro.GetInt64(raw, "created_at"); got != evt.CreatedAt.Unix() {
		t.Fatalf("created_at = %d, want %d", got, evt.CreatedAt.Unix())
	}
	if got := sharedavro.GetInt64(raw, "updated_at"); got != evt.UpdatedAt.Unix() {
		t.Fatalf("updated_at = %d, want %d", got, evt.UpdatedAt.Unix())
	}
}

func TestPublishUpdatedWritesToUpdatedTopic(t *testing.T) {
	w := &fakeWriter{}
	p := newPublisher(t, w)
	evt := testEvent()
	evt.Type = "updated"

	if err := p.PublishUpdated(context.Background(), evt); err != nil {
		t.Fatalf("PublishUpdated: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(w.messages))
	}
	msg := w.messages[0]
	if msg.Topic != "listings.updated" {
		t.Fatalf("topic = %q, want listings.updated", msg.Topic)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.ListingEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	if got := sharedavro.GetString(raw, "type"); got != "updated" {
		t.Fatalf("type = %q, want updated", got)
	}
	if got := sharedavro.GetString(raw, "id"); got != "lst-1" {
		t.Fatalf("id = %q", got)
	}
}

func TestPublishStatusChangedWritesToStatusChangedTopic(t *testing.T) {
	w := &fakeWriter{}
	p := newPublisher(t, w)
	evt := testEvent()
	evt.Type = "status_changed"
	evt.Status = model.StatusSold

	if err := p.PublishStatusChanged(context.Background(), evt); err != nil {
		t.Fatalf("PublishStatusChanged: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(w.messages))
	}
	msg := w.messages[0]
	if msg.Topic != "listings.status_changed" {
		t.Fatalf("topic = %q, want listings.status_changed", msg.Topic)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.ListingEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	if got := sharedavro.GetString(raw, "type"); got != "status_changed" {
		t.Fatalf("type = %q, want status_changed", got)
	}
	if got := sharedavro.GetString(raw, "status"); got != "sold" {
		t.Fatalf("status = %q", got)
	}
}

func TestPublishNilLatLonAndAttributes(t *testing.T) {
	w := &fakeWriter{}
	p := newPublisher(t, w)
	evt := testEvent()
	evt.Lat = nil
	evt.Lon = nil
	evt.Attributes = nil

	if err := p.PublishCreated(context.Background(), evt); err != nil {
		t.Fatalf("PublishCreated: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(w.messages))
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.ListingEventSchema(), w.messages[0].Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	if v := raw["lat"]; v != nil {
		t.Fatalf("lat = %v, want nil", v)
	}
	if v := raw["lon"]; v != nil {
		t.Fatalf("lon = %v, want nil", v)
	}
	if got := sharedavro.GetString(raw, "attributes"); got != "{}" {
		t.Fatalf("attributes = %q, want {}", got)
	}
}

func TestPublishWriteErrorPropagates(t *testing.T) {
	w := &fakeWriter{writeErr: errors.New("kafka down")}
	p := newPublisher(t, w)
	evt := testEvent()
	if err := p.PublishCreated(context.Background(), evt); err == nil {
		t.Fatal("expected write error, got nil")
	}
	if len(w.messages) != 0 {
		t.Fatalf("expected no recorded messages, got %d", len(w.messages))
	}
}

func TestCloseClosesAllWriters(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if w.closeCount != 6 {
		t.Fatalf("closeCount = %d, want 6 (one per topic)", w.closeCount)
	}
}

// TestPublishViewedRoundTrip encodes a user.viewed event and decodes it back
// with the real shared schema.
func TestPublishViewedRoundTrip(t *testing.T) {
	w := &fakeWriter{}
	p := publisher.NewWithWriter(w)

	evt := model.UserViewedEvent{
		UserID: "user-9", ListingID: "lst-1", CategoryID: "vehicles", LocationID: "osijek",
		ViewedAt:   time.Now().UTC(),
		Attributes: map[string]string{"make": "BMW", "model": "3 Series"},
	}
	if err := p.PublishViewed(context.Background(), evt); err != nil {
		t.Fatalf("PublishViewed: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(w.messages))
	}
	msg := w.messages[0]
	if msg.Topic != "user.viewed" {
		t.Fatalf("topic = %q, want user.viewed", msg.Topic)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.UserViewedEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	if got := sharedavro.GetString(raw, "user_id"); got != "user-9" {
		t.Fatalf("user_id = %q", got)
	}
	if got := sharedavro.GetString(raw, "listing_id"); got != "lst-1" {
		t.Fatalf("listing_id = %q", got)
	}
	if got := sharedavro.GetString(raw, "category_id"); got != "vehicles" {
		t.Fatalf("category_id = %q", got)
	}
	if attrs := sharedavro.GetStringMap(raw, "attrs"); attrs["make"] != "BMW" || attrs["model"] != "3 Series" {
		t.Fatalf("attrs = %v, want make=BMW model=3 Series", attrs)
	}
	if got := sharedavro.GetString(raw, "location_id"); got != "osijek" {
		t.Fatalf("location_id = %q", got)
	}
	if got := sharedavro.GetInt64(raw, "viewed_at"); got != evt.ViewedAt.Unix() {
		t.Fatalf("viewed_at = %d, want %d", got, evt.ViewedAt.Unix())
	}
}

// TestPublishReportedRoundTrip encodes a report event and decodes it back
// with the real shared schema, proving the payload carries the report count.
func TestPublishReportedRoundTrip(t *testing.T) {
	w := &fakeWriter{}
	p := newPublisher(t, w)

	err := p.PublishReported(context.Background(), model.ListingReportEvent{
		ListingID:   "lst-1",
		ReporterID:  "user-9",
		Reason:      "fraud",
		ReportCount: 5,
		CreatedAt:   time.Unix(1700000000, 0).UTC(),
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(w.messages) != 1 {
		t.Fatalf("wrote %d messages, want 1", len(w.messages))
	}
	msg := w.messages[0]
	if msg.Topic != "listings.reported" {
		t.Fatalf("topic = %q, want listings.reported", msg.Topic)
	}
	data, err := sharedavro.DecodeKafka(sharedavro.ListingReportEventSchema(), msg.Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if sharedavro.GetString(data, "listing_id") != "lst-1" {
		t.Fatalf("listing_id = %v", data["listing_id"])
	}
	if int(sharedavro.GetInt64(data, "report_count")) != 5 {
		t.Fatalf("report_count = %v, want 5", data["report_count"])
	}
}

// TestPublishReportNoteRoundTrip is the same regression guard for the reporter's
// own words: the field exists on the struct AND in the schema WITH A DEFAULT, so
// a publisher that forgets to name it produces a perfectly valid message with an
// empty note — no error anywhere, and the moderator reads nothing.
func TestPublishReportNoteRoundTrip(t *testing.T) {
	w := &fakeWriter{}
	p := newPublisher(t, w)

	err := p.PublishReported(context.Background(), model.ListingReportEvent{
		ListingID:   "lst-1",
		ReporterID:  "user-9",
		Reason:      "counterfeit",
		Note:        "ista slika se vrti na tri oglasa",
		ReportCount: 2,
		CreatedAt:   time.Unix(1700000000, 0).UTC(),
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	data, err := sharedavro.DecodeKafka(sharedavro.ListingReportEventSchema(), w.messages[0].Value)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got := sharedavro.GetString(data, "note"); got != "ista slika se vrti na tri oglasa" {
		t.Fatalf("note = %q, want the reporter's words (a missing field silently becomes the default)", got)
	}
}

// TestPublishDeadlinesRoundTrip is the regression test for the one mistake this
// projection cannot survive: the lifecycle fields exist on the event struct, the
// Avro schema carries them WITH DEFAULTS, so forgetting to put them in the
// payload does not fail — Avro silently encodes "no deadline" (0) and every
// document in the search index looks permanently visible. The symptom is not an
// error anywhere; it is a marketplace that keeps advertising expired ads.
func TestPublishDeadlinesRoundTrip(t *testing.T) {
	w := &fakeWriter{}
	p := newPublisher(t, w)

	expires := time.Unix(1800000000, 0).UTC()
	visible := time.Unix(1800000000, 0).UTC()
	sold := time.Unix(1799990000, 0).UTC()
	paused := time.Unix(1799900000, 0).UTC()
	evt := testEvent()
	evt.Type = "status_changed"
	evt.Status = model.StatusSuspended
	evt.ExpiresAt = expires.Unix()
	evt.VisibleUntil = visible.Unix()
	evt.SoldAt = sold.Unix()
	evt.PausedUntil = paused.Unix()

	if err := p.PublishStatusChanged(context.Background(), evt); err != nil {
		t.Fatalf("PublishStatusChanged: %v", err)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.ListingEventSchema(), w.messages[0].Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	for _, tc := range []struct {
		key  string
		want int64
	}{
		{"expires_at", expires.Unix()},
		{"visible_until", visible.Unix()},
		{"sold_at", sold.Unix()},
		{"paused_until", paused.Unix()},
	} {
		if got := sharedavro.GetInt64(raw, tc.key); got != tc.want {
			t.Errorf("%s = %d, want %d (the index builds its visibility terms from these)", tc.key, got, tc.want)
		}
	}
}

// TestPublishZeroDeadlinesStayZero: "no deadline" must travel as 0 and never as
// the epoch, because 0 is what the search filter reads as "never expires".
func TestPublishZeroDeadlinesStayZero(t *testing.T) {
	w := &fakeWriter{}
	p := newPublisher(t, w)
	evt := testEvent()
	if err := p.PublishCreated(context.Background(), evt); err != nil {
		t.Fatalf("PublishCreated: %v", err)
	}
	raw, err := sharedavro.DecodeKafka(sharedavro.ListingEventSchema(), w.messages[0].Value)
	if err != nil {
		t.Fatalf("decode value: %v", err)
	}
	for _, key := range []string{"expires_at", "visible_until", "sold_at", "paused_until"} {
		if got := sharedavro.GetInt64(raw, key); got != 0 {
			t.Errorf("%s = %d, want 0 (an unlimited listing has no deadline)", key, got)
		}
	}
}
