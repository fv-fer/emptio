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
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
	"github.com/segmentio/kafka-go"
)

// mockReader queues messages; once exhausted it blocks until the context is
// cancelled, so the Run loop exits deterministically instead of hot-looping.
type mockReader struct {
	messages []kafka.Message
	idx      int
}

func (m *mockReader) ReadMessage(ctx context.Context) (kafka.Message, error) {
	if m.idx >= len(m.messages) {
		<-ctx.Done()
		return kafka.Message{}, ctx.Err()
	}
	msg := m.messages[m.idx]
	m.idx++
	return msg, nil
}

func (m *mockReader) Close() error { return nil }

// mockSearch records index calls made by the consumer.
type mockSearch struct {
	upserts     []map[string]any
	upsertIdx   []string
	deletes     []string
	deleteIdx   []string
	ensureCalls int
	filterable  []string
	sortable    []string
	upsertErr   error
	deleteErr   error
	ensureErr   error
}

func (m *mockSearch) EnsureIndex(_ context.Context, _ string, filterable, sortable []string) error {
	m.ensureCalls++
	m.filterable = filterable
	m.sortable = sortable
	return m.ensureErr
}

func (m *mockSearch) Upsert(_ context.Context, index string, docs []map[string]any) error {
	if m.upsertErr != nil {
		return m.upsertErr
	}
	m.upserts = append(m.upserts, docs...)
	m.upsertIdx = append(m.upsertIdx, index)
	return nil
}

func (m *mockSearch) Delete(_ context.Context, index string, ids []string) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	m.deletes = append(m.deletes, ids...)
	m.deleteIdx = append(m.deleteIdx, index)
	return nil
}

// mockWriter records DLQ messages.
type mockWriter struct {
	messages []kafka.Message
}

func (m *mockWriter) WriteMessages(_ context.Context, msgs ...kafka.Message) error {
	m.messages = append(m.messages, msgs...)
	return nil
}

func (m *mockWriter) Close() error { return nil }

func newConsumer(mr *mockReader, ms *mockSearch, mw *mockWriter) *consumer.Consumer {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &consumer.Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, mw, 1, consumer.ConsumerGroup, "search-service"),
		Reader:       mr,
		Search:       ms,
		Taxonomy:     taxonomy.NewStore(),
	}
}

// newConsumerWithStore builds a consumer sharing the given taxonomy store.
func newConsumerWithStore(mr *mockReader, ms *mockSearch, mw *mockWriter, store *taxonomy.Store) *consumer.Consumer {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &consumer.Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, mw, 1, consumer.ConsumerGroup, "search-service"),
		Reader:       mr,
		Search:       ms,
		Taxonomy:     store,
	}
}

// listingEvent builds a valid ListingEvent payload (lat/lon nil to also
// exercise the null union branches).
func listingEvent(evtType, status string) map[string]interface{} {
	return listingEventWith(evtType, status, nil)
}

// listingEventWith is listingEvent plus the lifecycle fields, so the visibility
// projection can be exercised state by state.
func listingEventWith(evtType, status string, extra map[string]interface{}) map[string]interface{} {
	evt := map[string]interface{}{
		"type": evtType, "id": "lst-1", "seller_id": "user-1", "title": "Road bike",
		"description": "Lightweight", "price_cents": int64(150000), "condition": "used", "category_id": "cat-vehicles",
		"location_id": "loc-vienna", "lat": nil, "lon": nil,
		"attributes": "{}", "status": status, "created_at": int64(1700000000),
		"updated_at": int64(1700000000),
		"image_urls": []interface{}{"http://localhost:8080/api/v1/media/med-1"},
		"expires_at": int64(0), "visible_until": int64(0),
		"sold_at": int64(0), "paused_until": int64(0),
	}
	for k, v := range extra {
		evt[k] = v
	}
	return evt
}

// wrappedMessage serializes data to Confluent-wrapped Avro (schema ID 1).
func wrappedMessage(t *testing.T, data map[string]interface{}) kafka.Message {
	t.Helper()
	value, err := sharedavro.EncodeKafka(sharedavro.ListingEventSchema(), data, 1)
	if err != nil {
		t.Fatalf("encode event: %v", err)
	}
	return kafka.Message{Topic: "listings.created", Value: value}
}

// runConsumer starts the Run loop and cancels it during cleanup, failing the
// test if the loop does not stop promptly.
func runConsumer(t *testing.T, c *consumer.Consumer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run returned error: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("consumer did not stop after cancel")
		}
	})
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

func TestRunCreatedUpsertsDocument(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEvent("created", "active"))}}
	ms := &mockSearch{}
	c := newConsumer(mr, ms, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
	doc := ms.upserts[0]
	if doc["id"] != "lst-1" || doc["title"] != "Road bike" || doc["description"] != "Lightweight" {
		t.Fatalf("unexpected doc: %v", doc)
	}
	if doc["price_cents"] != int64(150000) || doc["category_id"] != "cat-vehicles" || doc["location_id"] != "loc-vienna" {
		t.Fatalf("unexpected doc: %v", doc)
	}
	if doc["status"] != "active" || doc["created_at"] != int64(1700000000) {
		t.Fatalf("unexpected doc: %v", doc)
	}
	if doc["condition"] != "used" {
		t.Fatalf("condition = %v, want used", doc["condition"])
	}
	imgs, ok := doc["image_urls"].([]string)
	if !ok || len(imgs) != 1 || imgs[0] != "http://localhost:8080/api/v1/media/med-1" {
		t.Fatalf("image_urls = %v, want one media URL", doc["image_urls"])
	}
	// lat/lon were nil in the event: no plain lat/lon fields and no _geo
	// object (Meilisearch geo filters match on _geo only).
	if _, ok := doc["lat"]; ok {
		t.Fatalf("nil lat should be omitted, got %v", doc["lat"])
	}
	if _, ok := doc["_geo"]; ok {
		t.Fatalf("nil lat/lon should not attach _geo, got %v", doc["_geo"])
	}
	if len(ms.deletes) != 0 {
		t.Fatalf("unexpected deletes: %v", ms.deletes)
	}
}

// TestRunCreatedWithGeoAttachesGeoObject verifies lat/lon present in the
// event become a Meilisearch _geo object (required for _geoRadius filters).
func TestRunCreatedWithGeoAttachesGeoObject(t *testing.T) {
	data := listingEvent("created", "active")
	data["lat"] = 45.55
	data["lon"] = 18.69
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, data)}}
	ms := &mockSearch{}
	c := newConsumer(mr, ms, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
	doc := ms.upserts[0]
	geo, ok := doc["_geo"].(map[string]any)
	if !ok {
		t.Fatalf("expected _geo object, got %v", doc["_geo"])
	}
	if geo["lat"] != 45.55 || geo["lng"] != 18.69 {
		t.Fatalf("unexpected _geo: %v", geo)
	}
}

func TestRunUpdatedUpsertsDocument(t *testing.T) {
	data := listingEvent("updated", "active")
	data["title"] = "Mountain bike"
	data["price_cents"] = int64(99900)
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, data)}}
	ms := &mockSearch{}
	c := newConsumer(mr, ms, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
	doc := ms.upserts[0]
	if doc["id"] != "lst-1" || doc["title"] != "Mountain bike" || doc["price_cents"] != int64(99900) {
		t.Fatalf("unexpected doc: %v", doc)
	}
	if len(ms.deletes) != 0 {
		t.Fatalf("unexpected deletes: %v", ms.deletes)
	}
}

func TestRunStatusChangedArchivedDeletes(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEvent("status_changed", "archived"))}}
	ms := &mockSearch{}
	c := newConsumer(mr, ms, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.deletes) == 1 })
	if ms.deletes[0] != "lst-1" {
		t.Fatalf("deleted ids = %v, want [lst-1]", ms.deletes)
	}
	if len(ms.upserts) != 0 {
		t.Fatalf("unexpected upserts: %v", ms.upserts)
	}
}

// TestRunStatusChangedProjection is the projection table from the plan,
// asserted document by document: one index document per non-removed listing
// (D6), with visibility expressed as hidden / hidden_until / visible_until.
//
// The two hidden states are deliberately opposite in hidden_until: a paused
// listing comes back BY ITSELF at paused_until, a suspended one has no
// auto-return at all (hidden_until = 0) — only a moderator's decision brings it
// back. Getting that backwards would either resurrect a suspended listing
// silently or hide a paused one forever, so both are asserted.
func TestRunStatusChangedProjection(t *testing.T) {
	const expires = int64(1700000000 + 30*24*3600)
	const pauseEnd = int64(1700000000 + 3*24*3600)

	cases := []struct {
		name          string
		status        string
		extra         map[string]interface{}
		wantHidden    bool
		wantHiddenTil int64
		wantVisible   int64
	}{
		{
			name: "active timed", status: "active",
			extra:       map[string]interface{}{"expires_at": expires, "visible_until": expires},
			wantVisible: expires,
		},
		{
			name: "active unlimited", status: "active",
			extra: map[string]interface{}{"expires_at": int64(0), "visible_until": int64(0)},
		},
		{
			name: "sold keeps its grace window", status: "sold",
			extra: map[string]interface{}{
				"expires_at": expires, "sold_at": int64(1700000000),
				"visible_until": int64(1700000000) + 24*3600,
			},
			wantVisible: int64(1700000000) + 24*3600,
		},
		{
			// An event written before visible_until existed still carries
			// sold_at: the grace must be folded in here too, or a sold listing
			// would never leave search.
			name: "sold without visible_until falls back to sold_at", status: "sold",
			extra:       map[string]interface{}{"sold_at": int64(1700000000)},
			wantVisible: int64(1700000000) + 24*3600,
		},
		{
			name: "expired is hidden with no auto-return", status: "expired",
			extra:       map[string]interface{}{"expires_at": int64(1699999999), "visible_until": int64(1699999999)},
			wantHidden:  true,
			wantVisible: int64(1699999999),
		},
		{
			name: "paused returns by itself", status: "paused",
			extra: map[string]interface{}{
				"expires_at": expires, "visible_until": expires, "paused_until": pauseEnd,
			},
			wantHidden:    true,
			wantHiddenTil: pauseEnd,
			wantVisible:   expires,
		},
		{
			name: "suspended needs a decision", status: "suspended",
			extra:       map[string]interface{}{"expires_at": expires, "visible_until": expires},
			wantHidden:  true,
			wantVisible: expires,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEventWith("status_changed", tc.status, tc.extra))}}
			ms := &mockSearch{}
			c := newConsumer(mr, ms, &mockWriter{})
			runConsumer(t, c)

			waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
			doc := ms.upserts[0]
			if doc["hidden"] != tc.wantHidden {
				t.Errorf("hidden = %v, want %v", doc["hidden"], tc.wantHidden)
			}
			if doc["hidden_until"] != tc.wantHiddenTil {
				t.Errorf("hidden_until = %v, want %v", doc["hidden_until"], tc.wantHiddenTil)
			}
			if doc["visible_until"] != tc.wantVisible {
				t.Errorf("visible_until = %v, want %v", doc["visible_until"], tc.wantVisible)
			}
			// A status change must never delete the document: a pause's
			// auto-return and a suspended listing's approval both depend on the
			// document still being there to un-hide.
			if len(ms.deletes) != 0 {
				t.Errorf("unexpected deletes: %v", ms.deletes)
			}
		})
	}
}

// TestRunStatusChangedRemovedDeletes: `removed` is the ONLY state that leaves
// the index.
func TestRunStatusChangedRemovedDeletes(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEvent("status_changed", "removed"))}}
	ms := &mockSearch{}
	c := newConsumer(mr, ms, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.deletes) == 1 })
	if ms.deletes[0] != "lst-1" {
		t.Fatalf("deleted ids = %v, want [lst-1]", ms.deletes)
	}
	if len(ms.upserts) != 0 {
		t.Fatalf("unexpected upserts: %v", ms.upserts)
	}
}

func TestRunDecodeErrorWritesDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{{Topic: "listings.created", Value: []byte("not confluent")}}}
	ms := &mockSearch{}
	mw := &mockWriter{}
	c := newConsumer(mr, ms, mw)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mw.messages) == 1 })
	dlq := mw.messages[0]
	if string(dlq.Value[5:]) != "not confluent" {
		t.Fatalf("dlq payload = %x, want original value re-wrapped", dlq.Value)
	}
	if dlq.Value[0] != 0x00 {
		t.Fatalf("dlq payload missing confluent magic byte: %x", dlq.Value)
	}
	if len(ms.upserts) != 0 {
		t.Fatalf("unexpected upserts: %v", ms.upserts)
	}
}

func TestRunProcessErrorWritesDLQ(t *testing.T) {
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEvent("created", "active"))}}
	ms := &mockSearch{upsertErr: errors.New("meili down")}
	mw := &mockWriter{}
	c := newConsumer(mr, ms, mw)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(mw.messages) == 1 })
	if len(ms.upserts) != 0 {
		t.Fatalf("failed upsert must not be recorded as success: %v", ms.upserts)
	}
}

func TestEnsureIndexConfiguresAttributes(t *testing.T) {
	ms := &mockSearch{}
	c := newConsumer(&mockReader{}, ms, &mockWriter{})
	if err := c.EnsureIndex(context.Background()); err != nil {
		t.Fatalf("EnsureIndex: %v", err)
	}
	if ms.ensureCalls != 1 {
		t.Fatalf("ensureCalls = %d, want 1", ms.ensureCalls)
	}
	// created_at is filterable as well as sortable (the sweep's window) and id
	// is filterable because the listing page's rows resolve ids in one query.
	wantFilterable := []string{"id", "location_id", "category_id", "price_cents", "condition", "status", "_geo", "hidden", "hidden_until", "visible_until", "created_at"}
	if len(ms.filterable) != len(wantFilterable) {
		t.Fatalf("filterable = %v, want %v", ms.filterable, wantFilterable)
	}
	for i := range wantFilterable {
		if ms.filterable[i] != wantFilterable[i] {
			t.Fatalf("filterable = %v, want %v", ms.filterable, wantFilterable)
		}
	}
	wantSortable := []string{"price_cents", "created_at", "views"}
	if len(ms.sortable) != len(wantSortable) {
		t.Fatalf("sortable = %v, want %v", ms.sortable, wantSortable)
	}
	for i := range wantSortable {
		if ms.sortable[i] != wantSortable[i] {
			t.Fatalf("sortable = %v, want %v", ms.sortable, wantSortable)
		}
	}
}

func TestEnsureIndexErrorPropagates(t *testing.T) {
	ms := &mockSearch{ensureErr: errors.New("meili down")}
	c := newConsumer(&mockReader{}, ms, &mockWriter{})
	if err := c.EnsureIndex(context.Background()); err == nil {
		t.Fatal("expected EnsureIndex error, got nil")
	}
}

func TestCloseClosesReader(t *testing.T) {
	mr := &mockReader{}
	c := newConsumer(mr, &mockSearch{}, &mockWriter{})
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

// --- taxonomy + per-category routing ---

// taxonomyEvent builds a valid TaxonomyEvent payload.
func taxonomyEvent(cats []map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"type": "changed", "categories": cats}
}

// taxonomyEventWithLocations builds a full-snapshot TaxonomyEvent payload
// (categories + locations), matching the current canonical schema.
func taxonomyEventWithLocations(cats []map[string]interface{}, locs []map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"type": "changed", "categories": cats, "locations": locs}
}

// locDef builds a taxonomy location row: display fields + parent link only
// (coordinates are not part of the taxonomy event).
func locDef(id, name, typ string, parent *string) map[string]interface{} {
	return map[string]interface{}{"id": id, "name": name, "type": typ, "parent_id": parent}
}

func catDef(id, name string, parent *string, attrs []map[string]interface{}) map[string]interface{} {
	if attrs == nil {
		attrs = []map[string]interface{}{}
	}
	return map[string]interface{}{"id": id, "name": name, "parent_id": parent, "attributes": attrs}
}

func attrDef(key, label, typ string, required, searchable bool) map[string]interface{} {
	return map[string]interface{}{
		"key": key, "label": label, "type": typ, "required": required, "searchable": searchable,
	}
}

func attrDefUnit(key, label, typ string, required, searchable bool, unit string) map[string]interface{} {
	return map[string]interface{}{
		"key": key, "label": label, "type": typ, "required": required, "searchable": searchable, "unit": unit,
	}
}

func wrappedTaxonomy(t *testing.T, data map[string]interface{}) kafka.Message {
	t.Helper()
	value, err := sharedavro.EncodeKafka(sharedavro.TaxonomyEventSchema(), data, 1)
	if err != nil {
		t.Fatalf("encode taxonomy event: %v", err)
	}
	return kafka.Message{Topic: consumer.TaxonomyTopic, Value: value}
}

func TestWarmTaxonomyPopulatesStore(t *testing.T) {
	store := taxonomy.NewStore()
	m := wrappedTaxonomy(t, taxonomyEvent([]map[string]interface{}{
		catDef("vehicles", "Vehicles", nil, nil),
		catDef("cars", "Cars", ptr("vehicles"), []map[string]interface{}{
			attrDef("mileage_km", "Mileage (km)", "number", true, true),
		}),
	}))
	m.Offset = 0
	m.HighWaterMark = 1
	mr := &mockReader{messages: []kafka.Message{m}}
	c := newConsumerWithStore(mr, &mockSearch{}, &mockWriter{}, store)
	if err := c.WarmTaxonomy(context.Background(), nil); err != nil {
		t.Fatalf("warm taxonomy: %v", err)
	}
	if store.RootOf("cars") != "vehicles" {
		t.Fatalf("root of cars = %q, want vehicles", store.RootOf("cars"))
	}
	if got := store.SearchableKeys("vehicles"); len(got) != 1 || got[0] != "mileage_km" {
		t.Fatalf("searchable keys = %v", got)
	}
}

func TestRunTaxonomyPopulatesStore(t *testing.T) {
	store := taxonomy.NewStore()
	mr := &mockReader{messages: []kafka.Message{wrappedTaxonomy(t, taxonomyEvent([]map[string]interface{}{
		catDef("vehicles", "Vehicles", nil, nil),
		catDef("cars", "Cars", ptr("vehicles"), []map[string]interface{}{
			attrDef("mileage_km", "Mileage (km)", "number", true, true),
		}),
	}))}}
	ms := &mockSearch{}
	c := newConsumerWithStore(mr, ms, &mockWriter{}, store)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return store.RootOf("cars") == "vehicles" })
	if store.RootOf("vehicles") != "vehicles" {
		t.Fatalf("root of vehicles = %q", store.RootOf("vehicles"))
	}
	if got := store.SearchableKeys("vehicles"); len(got) != 1 || got[0] != "mileage_km" {
		t.Fatalf("searchable keys = %v", got)
	}
	if got := store.Schema("cars"); len(got) != 1 || got[0].Key != "mileage_km" || got[0].Type != taxonomy.TypeNumber {
		t.Fatalf("schema = %v", got)
	}
}

func TestRunListingRoutesToRootIndex(t *testing.T) {
	store := taxonomy.NewStore()
	store.Apply([]taxonomy.Category{{ID: "vehicles", Name: "Vehicles"}, {ID: "cars", Name: "Cars", ParentID: ptr("vehicles")}}, nil)

	data := listingEvent("created", "active")
	data["category_id"] = "cars"
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, data)}}
	ms := &mockSearch{}
	c := newConsumerWithStore(mr, ms, &mockWriter{}, store)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
	if ms.upsertIdx[0] != "listings_vehicles" {
		t.Fatalf("upsert index = %q, want listings_vehicles", ms.upsertIdx[0])
	}
}

func TestRunListingUnknownCategoryFallsBackToLegacy(t *testing.T) {
	// Empty store: the category is unknown, so the doc lands in the legacy index.
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEvent("created", "active"))}}
	ms := &mockSearch{}
	c := newConsumer(mr, ms, &mockWriter{})
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
	if ms.upsertIdx[0] != consumer.LegacyIndex {
		t.Fatalf("upsert index = %q, want %s", ms.upsertIdx[0], consumer.LegacyIndex)
	}
}

func TestRunListingTypedAttrs(t *testing.T) {
	store := taxonomy.NewStore()
	store.Apply([]taxonomy.Category{{ID: "vehicles", Name: "Vehicles"}, {ID: "cars", Name: "Cars", ParentID: ptr("vehicles"), Attributes: []taxonomy.AttrDef{
		{Key: "mileage_km", Label: "Mileage (km)", Type: taxonomy.TypeNumber, Required: true},
		{Key: "fuel", Label: "Fuel", Type: taxonomy.TypeString, Required: true},
		{Key: "furnished", Label: "Furnished", Type: taxonomy.TypeBoolean, Required: false},
	}}}, nil)

	data := listingEvent("created", "active")
	data["category_id"] = "cars"
	data["attributes"] = `{"mileage_km":"45000","fuel":"diesel","furnished":"true"}`
	mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, data)}}
	ms := &mockSearch{}
	c := newConsumerWithStore(mr, ms, &mockWriter{}, store)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
	doc := ms.upserts[0]
	attrs, ok := doc["attrs"].(map[string]any)
	if !ok {
		t.Fatalf("expected typed attrs object, got %v", doc["attrs"])
	}
	if attrs["mileage_km"] != float64(45000) {
		t.Fatalf("mileage_km = %v (%T), want float64(45000)", attrs["mileage_km"], attrs["mileage_km"])
	}
	if attrs["fuel"] != "diesel" {
		t.Fatalf("fuel = %v", attrs["fuel"])
	}
	if attrs["furnished"] != true {
		t.Fatalf("furnished = %v", attrs["furnished"])
	}
}

func TestEnsureIndexPerRootIncludesAttrKeys(t *testing.T) {
	store := taxonomy.NewStore()
	store.Apply([]taxonomy.Category{
		{ID: "vehicles", Name: "Vehicles"},
		{ID: "cars", Name: "Cars", ParentID: ptr("vehicles"), Attributes: []taxonomy.AttrDef{
			{Key: "mileage_km", Label: "Mileage", Type: taxonomy.TypeNumber, Searchable: true},
			{Key: "fuel", Label: "Fuel", Type: taxonomy.TypeString, Searchable: true},
		}},
		{ID: "realestate", Name: "Real estate"},
		{ID: "flats", Name: "Flats", ParentID: ptr("realestate"), Attributes: []taxonomy.AttrDef{
			{Key: "area_m2", Label: "Area", Type: taxonomy.TypeNumber, Searchable: true},
		}},
	}, nil)

	ms := &mockSearch{}
	c := newConsumerWithStore(&mockReader{}, ms, &mockWriter{}, store)
	if err := c.EnsureIndex(context.Background()); err != nil {
		t.Fatalf("EnsureIndex: %v", err)
	}
	if ms.ensureCalls != 3 {
		t.Fatalf("ensureCalls = %d, want 3 (legacy + 2 roots)", ms.ensureCalls)
	}
	// The mock only retains the LAST filterable set (sorted roots: realestate,
	// vehicles — vehicles wins); assert its subtree keys are present.
	for _, k := range []string{"attrs.fuel", "attrs.mileage_km"} {
		if !contains(ms.filterable, k) {
			t.Fatalf("filterable missing %s: %v", k, ms.filterable)
		}
	}
}

func contains(hay []string, needle string) bool {
	for _, s := range hay {
		if s == needle {
			return true
		}
	}
	return false
}

func ptr[T any](v T) *T { return &v }

// catDefCard builds a category def with a curated card_attrs list.
func catDefCard(id, name string, parent *string, attrs []map[string]interface{}, card []string) map[string]interface{} {
	m := catDef(id, name, parent, attrs)
	items := make([]interface{}, 0, len(card))
	for _, k := range card {
		items = append(items, k)
	}
	m["card_attrs"] = items
	return m
}

// listingEventWithAttrs is listingEvent with a custom attributes payload and
// the category id replaced.
func listingEventWithAttrs(evtType, status, attrs string) map[string]interface{} {
	m := listingEvent(evtType, status)
	m["category_id"] = "cars"
	m["attributes"] = attrs
	return m
}

func TestRunCreatedUpsertsCardAttrs(t *testing.T) {
	store := taxonomy.NewStore()
	mr := &mockReader{messages: []kafka.Message{
		wrappedTaxonomy(t, taxonomyEvent([]map[string]interface{}{
			catDef("vehicles", "Vehicles", nil, nil),
			catDefCard("cars", "Cars", ptr("vehicles"), []map[string]interface{}{
				attrDef("year", "Godište", "number", true, true),
				attrDefUnit("mileage_km", "Kilometraža (km)", "number", false, true, "km"),
				attrDefUnit("power_hp", "Snaga (KS)", "number", false, true, "KS"),
			}, []string{"year", "mileage_km", "power_hp"}),
		})),
		wrappedMessage(t, listingEventWithAttrs("created", "active", `{"year":"2015","mileage_km":"132000","power_hp":"140","brand":"Ford"}`)),
	}}
	ms := &mockSearch{}
	c := newConsumerWithStore(mr, ms, &mockWriter{}, store)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) > 0 })
	if len(ms.upserts) != 1 {
		t.Fatalf("upserts = %d, want 1", len(ms.upserts))
	}
	doc := ms.upserts[0]
	cards, ok := doc["card_attrs"].([]map[string]any)
	if !ok || len(cards) != 3 {
		t.Fatalf("card_attrs = %#v, want three label/value pairs", doc["card_attrs"])
	}
	if cards[0]["key"] != "year" || cards[0]["label"] != "Godište" || cards[0]["value"] != "2015" || cards[0]["unit"] != "" {
		t.Fatalf("card_attrs[0] = %v, want year/Godište/2015 with empty unit", cards[0])
	}
	if cards[1]["key"] != "mileage_km" || cards[1]["label"] != "Kilometraža (km)" || cards[1]["value"] != "132000" || cards[1]["unit"] != "km" {
		t.Fatalf("card_attrs[1] = %v, want mileage_km/Kilometraža (km)/132000 with unit km", cards[1])
	}
	if cards[2]["key"] != "power_hp" || cards[2]["label"] != "Snaga (KS)" || cards[2]["value"] != "140" || cards[2]["unit"] != "KS" {
		t.Fatalf("card_attrs[2] = %v, want power_hp/Snaga (KS)/140 with unit KS", cards[2])
	}
	// Raw attrs stay available for filtering.
	if _, ok := doc["attrs"]; !ok {
		t.Fatalf("attrs missing from doc: %#v", doc)
	}
}

// The taxonomy snapshot now carries locations; the consumer stamps the
// location row's name + type into listing docs for map popups/cards.
func TestRunCreatedStampsLocationNameAndType(t *testing.T) {
	store := taxonomy.NewStore()
	data := listingEvent("created", "active")
	data["category_id"] = "cars"
	data["location_id"] = "loc-retfala"
	mr := &mockReader{messages: []kafka.Message{
		wrappedTaxonomy(t, taxonomyEventWithLocations(
			[]map[string]interface{}{
				catDef("vehicles", "Vehicles", nil, nil),
				catDef("cars", "Cars", ptr("vehicles"), nil),
			},
			[]map[string]interface{}{
				locDef("loc-osijek", "Osijek", "city", nil),
				locDef("loc-retfala", "Retfala", "neighbourhood", ptr("loc-osijek")),
			},
		)),
		wrappedMessage(t, data),
	}}
	ms := &mockSearch{}
	c := newConsumerWithStore(mr, ms, &mockWriter{}, store)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
	doc := ms.upserts[0]
	if got := doc["location_name"]; got != "Retfala" {
		t.Fatalf("location_name = %v, want Retfala", got)
	}
	if got := doc["location_type"]; got != "neighbourhood" {
		t.Fatalf("location_type = %v, want neighbourhood", got)
	}
	if _, ok := doc["location_id"]; !ok {
		t.Fatalf("location_id missing from doc: %#v", doc)
	}
}

// A location the snapshot does not know leaves the doc without name/type —
// consumers render gracefully until the taxonomy snapshot catches up.
func TestRunCreatedUnknownLocationNoStamp(t *testing.T) {
	store := taxonomy.NewStore()
	data := listingEvent("created", "active")
	data["category_id"] = "cars"
	data["location_id"] = "loc-unknown"
	mr := &mockReader{messages: []kafka.Message{
		wrappedTaxonomy(t, taxonomyEventWithLocations(
			[]map[string]interface{}{
				catDef("vehicles", "Vehicles", nil, nil),
				catDef("cars", "Cars", ptr("vehicles"), nil),
			},
			[]map[string]interface{}{},
		)),
		wrappedMessage(t, data),
	}}
	ms := &mockSearch{}
	c := newConsumerWithStore(mr, ms, &mockWriter{}, store)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
	doc := ms.upserts[0]
	if _, ok := doc["location_name"]; ok {
		t.Fatalf("unknown location must not be name-stamped: %#v", doc)
	}
	if _, ok := doc["location_type"]; ok {
		t.Fatalf("unknown location must not be type-stamped: %#v", doc)
	}
}

// TestRunListingsCarryTheReservationDeadline: the hold's deadline, and the raw
// deadlines a READER derives the state from, land in the document on EVERY
// listing event — including `created`, which knows nothing about reservations.
//
// That last part is the rule the search projection keeps paying for: a field
// written on only some events is a field that silently reverts to its default
// (here: "nobody holds this listing") the next time an unrelated edit arrives.
func TestRunListingsCarryTheReservationDeadline(t *testing.T) {
	const expires = int64(1700000000 + 30*24*3600)
	const holdEnds = int64(1700000000 + 2*24*3600)
	const pauseEnd = int64(1700000000 + 24*3600)

	for _, evtType := range []string{"created", "updated", "status_changed"} {
		t.Run(evtType, func(t *testing.T) {
			mr := &mockReader{messages: []kafka.Message{wrappedMessage(t, listingEventWith(evtType, "active", map[string]interface{}{
				"expires_at": expires, "visible_until": expires,
				"paused_until": pauseEnd, "reserved_until": holdEnds,
			}))}}
			ms := &mockSearch{}
			c := newConsumer(mr, ms, &mockWriter{})
			runConsumer(t, c)

			waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
			doc := ms.upserts[0]
			if doc["reserved_until"] != holdEnds {
				t.Errorf("reserved_until = %v, want %v", doc["reserved_until"], holdEnds)
			}
			// The display-only deadlines the read-time state derivation needs:
			// without them a reader could not tell a paused listing that returns
			// by itself from a suspended one that waits for a moderator.
			if doc["expires_at"] != expires {
				t.Errorf("expires_at = %v, want %v", doc["expires_at"], expires)
			}
			if doc["paused_until"] != pauseEnd {
				t.Errorf("paused_until = %v, want %v", doc["paused_until"], pauseEnd)
			}
		})
	}
}

// TestReservationFieldsAreNotFilterable: reserved_until, expires_at and
// paused_until are for the READER's eyes only. Declaring one filterable would
// invite a query to filter on a value that is stale by design (the deadline is
// compared at read time), and declaring reserved_until sortable would let a
// stranger rank the board by who is holding what.
func TestReservationFieldsAreNotFilterable(t *testing.T) {
	store := taxonomy.NewStore()
	ms := &mockSearch{}
	c := newConsumerWithStore(&mockReader{}, ms, &mockWriter{}, store)
	if err := c.EnsureIndex(context.Background()); err != nil {
		t.Fatalf("ensure index: %v", err)
	}
	for _, forbidden := range []string{"reserved_until", "expires_at", "paused_until", "state"} {
		for _, f := range ms.filterable {
			if f == forbidden {
				t.Fatalf("%s must not be filterable", forbidden)
			}
		}
		for _, s := range ms.sortable {
			if s == forbidden {
				t.Fatalf("%s must not be sortable", forbidden)
			}
		}
	}
}

// TestRunCardAttrsMatchTheListingsSide is the other half of the anti-drift
// fixture: listings-service's TestCardAttrsMatchTheIndexProjection asserts these
// exact pairs from its own side, and the same listing rendered from the typed
// document values must produce them here. If either test changes, a card has
// started to look different depending on which service answered.
func TestRunCardAttrsMatchTheListingsSide(t *testing.T) {
	store := taxonomy.NewStore()
	mr := &mockReader{messages: []kafka.Message{
		wrappedTaxonomy(t, taxonomyEvent([]map[string]interface{}{
			catDef("vehicles", "Vehicles", nil, nil),
			// No curated card list: the derived fallback is part of what is
			// under test (brand, year, mileage — the first three searchable
			// non-booleans, with the boolean dropped by the cap).
			catDef("cars", "Cars", ptr("vehicles"), []map[string]interface{}{
				attrDef("brand", "Marka", "string", false, true),
				attrDef("year", "Godina", "number", false, true),
				attrDefUnit("mileage_km", "Kilometraža", "number", false, true, "km"),
				attrDef("registered", "Registriran", "boolean", false, true),
			}),
		})),
		wrappedMessage(t, listingEventWithAttrs("created", "active",
			`{"year":"2019","mileage_km":"132000.50","brand":"Renault","registered":"true"}`)),
	}}
	ms := &mockSearch{}
	c := newConsumerWithStore(mr, ms, &mockWriter{}, store)
	runConsumer(t, c)

	waitFor(t, 2*time.Second, func() bool { return len(ms.upserts) == 1 })
	cards, ok := ms.upserts[0]["card_attrs"].([]map[string]any)
	if !ok || len(cards) != 3 {
		t.Fatalf("card_attrs = %#v, want three", ms.upserts[0]["card_attrs"])
	}
	// The derived order is the schema's, and the schema is sorted BY KEY (that
	// is how both sides read it: the store sorts, and listings' recursive CTE
	// does too) — so it is brand, mileage_km, year, with the boolean dropped by
	// the three-chip cap. listings-service's test asserts these same three
	// pairs for the same listing.
	want := []map[string]any{
		{"key": "brand", "label": "Marka", "value": "Renault", "unit": ""},
		{"key": "mileage_km", "label": "Kilometraža", "value": "132000.5", "unit": "km"},
		{"key": "year", "label": "Godina", "value": "2019", "unit": ""},
	}
	for i := range want {
		for k, v := range want[i] {
			if cards[i][k] != v {
				t.Fatalf("card_attrs[%d][%s] = %v, want %v — the two writers have drifted",
					i, k, cards[i][k], v)
			}
		}
	}
}
