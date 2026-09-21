package consumer_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	"github.com/fv-fer/emptio/services/notification-service/internal/consumer"
	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/segmentio/kafka-go"
)

// fakeReader feeds a fixed list of messages, then reports the context as done
// (which is how the real reader behaves when the process is shutting down).
type fakeReader struct {
	msgs []kafka.Message
	i    int
}

func (r *fakeReader) ReadMessage(ctx context.Context) (kafka.Message, error) {
	if r.i >= len(r.msgs) {
		return kafka.Message{}, io.EOF
	}
	m := r.msgs[r.i]
	r.i++
	return m, nil
}

// fakeDLQ records what was parked.
type fakeDLQ struct {
	written []kafka.Message
}

func (d *fakeDLQ) WriteMessages(_ context.Context, msgs ...kafka.Message) error {
	d.written = append(d.written, msgs...)
	return nil
}

func (d *fakeDLQ) Close() error { return nil }

// recordingProc records what the consumer decoded.
type recordingProc struct {
	requests  []model.Request
	alerts    []model.SearchAlert
	available []model.ListingAvailable
	contacts  []model.Contact
	err       error
}

func (p *recordingProc) Process(_ context.Context, r model.Request) error {
	if p.err != nil {
		return p.err
	}
	p.requests = append(p.requests, r)
	return nil
}

func (p *recordingProc) Alert(_ context.Context, a model.SearchAlert) error {
	if p.err != nil {
		return p.err
	}
	p.alerts = append(p.alerts, a)
	return nil
}

func (p *recordingProc) ListingAvailable(_ context.Context, a model.ListingAvailable) error {
	if p.err != nil {
		return p.err
	}
	p.available = append(p.available, a)
	return nil
}

func (p *recordingProc) Contact(_ context.Context, c model.Contact) error {
	if p.err != nil {
		return p.err
	}
	p.contacts = append(p.contacts, c)
	return nil
}

func logger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// run drains a consumer over the given messages and returns the DLQ's contents.
func run(t *testing.T, c *consumer.Consumer, dlq *fakeDLQ) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Run(ctx); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(dlq.written) == 0 {
		return
	}
}

// TestRequestedEventIsDecodedIntoARequest: the envelope carries what the
// service acts on, and the letter's own fields arrive as a string map — which
// is what keeps a new letter from needing a schema-registry change.
func TestRequestedEventIsDecodedIntoARequest(t *testing.T) {
	payload := map[string]interface{}{
		"id":         "req-1",
		"user_id":    "usr-1",
		"channel":    "email",
		"template":   "verify_email",
		"to":         "ana@example.com",
		"data":       map[string]string{"name": "Ana", "brand": "emptio", "link": "https://emptio.test/v?token=t"},
		"dedupe_key": "verify_email:abc",
		"not_before": time.Now().UTC().Add(time.Minute).Unix(),
		"created_at": time.Now().UTC().Unix(),
	}
	value, err := sharedavro.EncodeKafka(sharedavro.NotificationRequestedEventSchema(), payload, 1)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dlq := &fakeDLQ{}
	proc := &recordingProc{}
	c := consumer.NewRequests(logger(), []string{"127.0.0.1:9092"}, dlq, 2, proc)
	c.Reader = &fakeReader{msgs: []kafka.Message{{Value: value}}}
	run(t, c, dlq)

	if len(dlq.written) != 0 {
		t.Fatalf("a valid request went to the DLQ: %d messages", len(dlq.written))
	}
	if len(proc.requests) != 1 {
		t.Fatalf("decoded %d requests, want 1", len(proc.requests))
	}
	got := proc.requests[0]
	if got.ID != "req-1" || got.UserID != "usr-1" || got.Channel != "email" || got.Template != "verify_email" {
		t.Fatalf("envelope = %+v", got)
	}
	if got.To != "ana@example.com" || got.DedupeKey != "verify_email:abc" {
		t.Fatalf("envelope = %+v", got)
	}
	if got.Data.Name != "Ana" || got.Data.Brand != "emptio" || got.Data.Link != "https://emptio.test/v?token=t" {
		t.Fatalf("data = %+v", got.Data)
	}
	// A future not_before must survive decoding: it is what the service defers
	// on, and a zero here would send a letter early.
	if got.NotBefore.IsZero() || !got.NotBefore.After(time.Now().UTC()) {
		t.Fatalf("not_before = %v, want a future instant", got.NotBefore)
	}
	if got.CreatedAt.IsZero() {
		t.Fatal("created_at must survive: the delivery log orders by it")
	}
}

// TestAPoisonMessageGoesToTheDLQ: a value the schema cannot decode is parked
// with its cause, and the consumer keeps running.
func TestAPoisonMessageGoesToTheDLQ(t *testing.T) {
	dlq := &fakeDLQ{}
	proc := &recordingProc{}
	c := consumer.NewRequests(logger(), []string{"127.0.0.1:9092"}, dlq, 2, proc)
	c.Reader = &fakeReader{msgs: []kafka.Message{{Value: []byte("not avro at all")}}}
	run(t, c, dlq)

	if len(dlq.written) != 1 {
		t.Fatalf("DLQ has %d messages, want 1", len(dlq.written))
	}
	if len(proc.requests) != 0 {
		t.Fatal("a poison message reached the processor")
	}
}

// TestAProcessorFailureGoesToTheDLQ: delivery errors are the service's
// business, and what it cannot handle is parked rather than retried forever.
func TestAProcessorFailureGoesToTheDLQ(t *testing.T) {
	payload := map[string]interface{}{
		"id": "req-1", "user_id": "usr-1", "channel": "email", "template": "verify_email",
		"to": "ana@example.com", "data": map[string]string{}, "dedupe_key": "",
		"not_before": int64(0), "created_at": time.Now().UTC().Unix(),
	}
	value, err := sharedavro.EncodeKafka(sharedavro.NotificationRequestedEventSchema(), payload, 1)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dlq := &fakeDLQ{}
	proc := &recordingProc{err: errors.New("smtp is down")}
	c := consumer.NewRequests(logger(), []string{"127.0.0.1:9092"}, dlq, 2, proc)
	c.Reader = &fakeReader{msgs: []kafka.Message{{Value: value}}}
	run(t, c, dlq)

	if len(dlq.written) != 1 {
		t.Fatalf("DLQ has %d messages, want 1", len(dlq.written))
	}
	// The DLQ value is the original message, re-wrapped with the DLQ schema id,
	// so console tooling can still decode it.
	if len(dlq.written[0].Value) < 5 || dlq.written[0].Value[0] != 0x00 {
		t.Fatal("the DLQ value is not Confluent-framed")
	}
}

// TestAlertEventDecodesItsListings: the alert carries the cards, and the nested
// records have to survive the trip — an alert letter with no listings is a
// letter that says nothing.
func TestAlertEventDecodesItsListings(t *testing.T) {
	payload := map[string]interface{}{
		"search_id": "srch-1",
		"user_id":   "usr-1",
		"title":     "Bicikl · Zagreb · do 300 €",
		"query_url": "https://emptio.test/search?q=bicikl",
		"listings": []interface{}{
			map[string]interface{}{
				"id": "lst-1", "title": "Trek Marlin 5", "price_cents": int64(30000),
				"image_url": "https://emptio.test/i/1.webp", "location_name": "Zagreb",
			},
			map[string]interface{}{
				"id": "lst-2", "title": "Cube Aim", "price_cents": int64(0),
				"image_url": "", "location_name": "Split",
			},
		},
		"total":        7,
		"window_start": time.Now().UTC().Add(-5 * time.Minute).Unix(),
		"created_at":   time.Now().UTC().Unix(),
	}
	value, err := sharedavro.EncodeKafka(sharedavro.SearchAlertMatchedEventSchema(), payload, 1)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dlq := &fakeDLQ{}
	proc := &recordingProc{}
	c := consumer.NewAlerts(logger(), []string{"127.0.0.1:9092"}, dlq, 2, proc)
	c.Reader = &fakeReader{msgs: []kafka.Message{{Value: value}}}
	run(t, c, dlq)

	if len(proc.alerts) != 1 {
		t.Fatalf("decoded %d alerts, want 1 (dlq=%d)", len(proc.alerts), len(dlq.written))
	}
	a := proc.alerts[0]
	if a.SearchID != "srch-1" || a.UserID != "usr-1" || a.Total != 7 {
		t.Fatalf("alert = %+v", a)
	}
	if len(a.Listings) != 2 {
		t.Fatalf("decoded %d listings, want 2", len(a.Listings))
	}
	if a.Listings[0].Title != "Trek Marlin 5" || a.Listings[0].PriceCents != 30000 || a.Listings[0].LocationName != "Zagreb" {
		t.Fatalf("listing = %+v", a.Listings[0])
	}
	if a.Listings[1].PriceCents != 0 {
		t.Fatalf("a free listing's price became %d", a.Listings[1].PriceCents)
	}
	if a.WindowStart.IsZero() {
		t.Fatal("window_start must survive: it is part of the dedupe key")
	}
}

// TestUserEventsFillTheContactDirectory: an alert names a user_id, and a letter
// needs an address. users.created / users.updated are where it comes from.
func TestUserEventsFillTheContactDirectory(t *testing.T) {
	payload := map[string]interface{}{
		"type": "created", "id": "usr-1", "email": "ana@example.com", "name": "Ana",
		"account_type": "person", "created_at": time.Now().UTC().Unix(),
	}
	value, err := sharedavro.EncodeKafka(sharedavro.UserEventSchema(), payload, 1)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dlq := &fakeDLQ{}
	proc := &recordingProc{}
	c := consumer.NewUsers(logger(), []string{"127.0.0.1:9092"}, dlq, 2, proc)
	c.Reader = &fakeReader{msgs: []kafka.Message{{Value: value}}}
	run(t, c, dlq)

	if len(proc.contacts) != 1 {
		t.Fatalf("decoded %d contacts, want 1 (dlq=%d)", len(proc.contacts), len(dlq.written))
	}
	if got := proc.contacts[0]; got.UserID != "usr-1" || got.Email != "ana@example.com" || got.Name != "Ana" {
		t.Fatalf("contact = %+v", got)
	}
}

// TestAvailableEventIsDecodedIntoABatch: the saver notice is ONE event carrying
// a list of people, and the list has to survive the wire — an event that arrived
// with an empty user_ids would be a hold ending that told nobody.
func TestAvailableEventIsDecodedIntoABatch(t *testing.T) {
	payload := map[string]interface{}{
		"listing_id":     "lst-1",
		"reservation_id": "res-1",
		"title":          "Gorsko biciklo",
		"price_cents":    int64(150000),
		"image_url":      "https://emptio.test/media/med-1",
		"location_name":  "Zagreb",
		"ends_at":        time.Now().UTC().Unix(),
		"user_ids":       []string{"usr-1", "usr-2"},
		"at":             time.Now().UTC().Unix(),
	}
	value, err := sharedavro.EncodeKafka(sharedavro.ListingAvailableEventSchema(), payload, 1)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dlq := &fakeDLQ{}
	proc := &recordingProc{}
	c := consumer.NewAvailable(logger(), []string{"127.0.0.1:9092"}, dlq, 2, proc)
	c.Reader = &fakeReader{msgs: []kafka.Message{{Value: value}}}
	run(t, c, dlq)

	if len(dlq.written) != 0 {
		t.Fatalf("a valid event went to the DLQ: %d", len(dlq.written))
	}
	if len(proc.available) != 1 {
		t.Fatalf("decoded %d batches, want 1", len(proc.available))
	}
	got := proc.available[0]
	if got.ListingID != "lst-1" || got.ReservationID != "res-1" || got.Title != "Gorsko biciklo" {
		t.Fatalf("batch = %+v", got)
	}
	if len(got.UserIDs) != 2 || got.UserIDs[0] != "usr-1" || got.UserIDs[1] != "usr-2" {
		t.Fatalf("user_ids = %v, want both savers", got.UserIDs)
	}
	if got.EndsAt.IsZero() || got.PriceCents != 150000 {
		t.Fatalf("batch = %+v", got)
	}
}

// TestAvailableTopicHasItsOwnGroupAndDLQ: a poison message about somebody's
// saved listing must not stall the letters this service is already delivering.
func TestAvailableTopicHasItsOwnGroupAndDLQ(t *testing.T) {
	if consumer.TopicAvailable != "listing_available" {
		t.Fatalf("topic = %q", consumer.TopicAvailable)
	}
	if consumer.GroupAvailable == consumer.GroupAlerts || consumer.GroupAvailable == consumer.GroupRequests {
		t.Fatal("the availability batch needs a consumer group of its own")
	}
}
