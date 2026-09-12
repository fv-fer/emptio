package avro_test

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	avro "github.com/hamba/avro/v2"
)

func TestListingEventRoundTrip(t *testing.T) {
	schema := sharedavro.ListingEventSchema()
	data := map[string]interface{}{
		"type":        "created",
		"id":          "list-1",
		"seller_id":   "user-1",
		"title":       "Canon EOS R6",
		"description": "like new",
		"price_cents": int64(1200000),
		"category_id": "electronics",
		"location_id": "osijek",
		"lat":         nil,
		"lon":         nil,
		"attributes":  `{"brand":"Canon"}`,
		"status":      "active",
		"created_at":  int64(1700000000),
		"updated_at":  int64(1700000000),
	}
	raw, err := sharedavro.Encode(schema, data)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := sharedavro.Decode(schema, raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if sharedavro.GetString(got, "id") != "list-1" {
		t.Fatalf("id = %q", sharedavro.GetString(got, "id"))
	}
	if sharedavro.GetInt64(got, "price_cents") != 1200000 {
		t.Fatalf("price_cents = %d", sharedavro.GetInt64(got, "price_cents"))
	}
	if sharedavro.GetString(got, "status") != "active" {
		t.Fatalf("status = %q", sharedavro.GetString(got, "status"))
	}
}

func TestEncodeKafkaWireFormat(t *testing.T) {
	schema := sharedavro.ListingEventSchema()
	data := map[string]interface{}{
		"type": "created", "id": "l1", "seller_id": "u1", "title": "t",
		"price_cents": int64(100), "category_id": "c", "location_id": "z",
		"lat": nil, "lon": nil, "attributes": "{}", "status": "active",
		"created_at": int64(1), "updated_at": int64(1),
	}
	payload, err := sharedavro.EncodeKafka(schema, data, 42)
	if err != nil {
		t.Fatalf("encode kafka: %v", err)
	}
	if len(payload) < 5 || payload[0] != 0x00 {
		t.Fatalf("missing magic byte, got %x", payload)
	}
	if id := binary.BigEndian.Uint32(payload[1:5]); id != 42 {
		t.Fatalf("schema id = %d, want 42", id)
	}
	decoded, err := sharedavro.DecodeKafka(schema, payload)
	if err != nil {
		t.Fatalf("decode kafka: %v", err)
	}
	if sharedavro.GetString(decoded, "id") != "l1" {
		t.Fatalf("id = %q", sharedavro.GetString(decoded, "id"))
	}
}

func TestDecodeKafkaRejectsRawAvro(t *testing.T) {
	schema := sharedavro.ListingEventSchema()
	data := map[string]interface{}{
		"type": "created", "id": "l1", "seller_id": "u1", "title": "t",
		"price_cents": int64(100), "category_id": "c", "location_id": "z",
		"lat": nil, "lon": nil, "attributes": "{}", "status": "active",
		"created_at": int64(1), "updated_at": int64(1),
	}
	raw, err := sharedavro.Encode(schema, data)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if _, err := sharedavro.DecodeKafka(schema, raw); err == nil {
		t.Fatal("expected error decoding raw avro as confluent")
	}
}

func TestEncodeStringKey(t *testing.T) {
	key := sharedavro.EncodeStringKey("list-1", 7)
	if len(key) < 5 || key[0] != 0x00 {
		t.Fatalf("bad key header: %x", key)
	}
	if id := binary.BigEndian.Uint32(key[1:5]); id != 7 {
		t.Fatalf("key schema id = %d, want 7", id)
	}
}

func TestAllSchemasParse(t *testing.T) {
	for _, name := range []string{"listing_event", "user_event", "media_event", "message_event", "payment_event", "trust_event", "taxonomy_event"} {
		if _, err := sharedavro.ParseSchema(name); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
	}
}

// The taxonomy snapshot now carries the full location hierarchy. Rows carry
// display fields + the parent link only: coordinates deliberately stay out of
// this event (a listing's pin comes from the listing event, which resolves
// the location row's centroid at publish time).
func TestTaxonomyEventLocationsRoundTrip(t *testing.T) {
	schema := sharedavro.TaxonomyEventSchema()
	data := map[string]interface{}{
		"type": "changed",
		"categories": []map[string]interface{}{
			{"id": "vehicles", "name": "Vehicles", "parent_id": nil, "attributes": []map[string]interface{}{}, "card_attrs": []interface{}{}},
		},
		"locations": []map[string]interface{}{
			{"id": "hr-21-zagreb", "name": "Zagreb", "type": "city", "parent_id": nil},
			{"id": "hr-21-zagreb-centar", "name": "Centar", "type": "neighbourhood", "parent_id": "hr-21-zagreb"},
		},
	}
	raw, err := sharedavro.Encode(schema, data)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := sharedavro.Decode(schema, raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	locs, ok := got["locations"].([]interface{})
	if !ok || len(locs) != 2 {
		t.Fatalf("locations = %#v", got["locations"])
	}
	z := locs[0].(map[string]interface{})
	if sharedavro.GetString(z, "id") != "hr-21-zagreb" || sharedavro.GetString(z, "type") != "city" {
		t.Fatalf("location city = %#v", z)
	}
	if sharedavro.GetString(z, "name") != "Zagreb" {
		t.Fatalf("location city name = %#v", z["name"])
	}
	if _, ok := z["lat"]; ok {
		t.Fatalf("taxonomy locations must not carry coordinates: %#v", z)
	}
	hood := locs[1].(map[string]interface{})
	if p := sharedavro.GetString(hood, "parent_id"); p != "hr-21-zagreb" {
		t.Fatalf("hood parent_id = %q", p)
	}
}

// Producers predating the locations field still encode (the field has a
// default); consumers must not choke on its absence.
func TestTaxonomyEventWithoutLocationsDecodes(t *testing.T) {
	schema := sharedavro.TaxonomyEventSchema()
	data := map[string]interface{}{
		"type":       "changed",
		"categories": []map[string]interface{}{},
	}
	raw, err := sharedavro.Encode(schema, data)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := sharedavro.Decode(schema, raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := got["categories"]; !ok {
		t.Fatalf("categories missing: %#v", got)
	}
}

func TestSchemaJSONRoundTrips(t *testing.T) {
	json, err := sharedavro.SchemaJSON("listing_event")
	if err != nil {
		t.Fatalf("schema json: %v", err)
	}
	if len(json) == 0 {
		t.Fatal("empty schema json")
	}
}

// Additive-evolution rule, learned the hard way (see docs/plans/listing-pins.md):
// every consumer decodes with its OWN embedded copy of the schema —
// sharedavro.DecodeKafka ignores the registry schema id — so a new field may
// only ever be APPENDED. A field added mid-record shifts every later field for
// a consumer that has not been rebuilt yet and the message decodes as garbage,
// which is exactly how trust-service DLQ'd a whole republish run. This test
// freezes the rule: bytes written with today's schema must still decode with
// yesterday's.
func TestListingEventTrailingFieldKeepsOlderConsumersWorking(t *testing.T) {
	previous, err := schemaWithoutLastField("listing_event")
	if err != nil {
		t.Fatalf("build previous schema: %v", err)
	}
	data := map[string]interface{}{
		"type": "updated", "id": "list-1", "seller_id": "user-1",
		"title": "Canon EOS R6", "description": "like new", "price_cents": int64(1200000),
		"condition": "used", "category_id": "electronics", "location_id": "osijek",
		"lat": 45.5549, "lon": 18.6955, "attributes": `{"brand":"Canon"}`,
		"image_urls": []string{"a.jpg", "b.jpg"}, "status": "active",
		"created_at": int64(1700000000), "updated_at": int64(1700000000),
		"pin_source": "location",
	}
	raw, err := sharedavro.Encode(sharedavro.ListingEventSchema(), data)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	got, err := sharedavro.Decode(previous, raw)
	if err != nil {
		t.Fatalf("a consumer built before the last field must still decode: %v", err)
	}
	// Every field the older consumer knows about must come back intact — the
	// array last in line is the one that breaks first when a field is inserted
	// mid-record.
	if sharedavro.GetString(got, "id") != "list-1" || sharedavro.GetString(got, "status") != "active" {
		t.Fatalf("older consumer decoded wrong values: %#v", got)
	}
	if imgs := sharedavro.GetStringSlice(got, "image_urls"); len(imgs) != 2 || imgs[0] != "a.jpg" {
		t.Fatalf("image_urls = %#v", got["image_urls"])
	}
	if sharedavro.GetString(got, "attributes") != `{"brand":"Canon"}` {
		t.Fatalf("attributes = %#v", got["attributes"])
	}
}

// schemaWithoutLastField parses the named schema with its final record field
// removed — "the schema as a consumer that has not been rebuilt yet sees it".
func schemaWithoutLastField(name string) (*avro.RecordSchema, error) {
	raw, err := sharedavro.SchemaJSON(name)
	if err != nil {
		return nil, err
	}
	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, err
	}
	fields, ok := doc["fields"].([]interface{})
	if !ok || len(fields) == 0 {
		return nil, errNoFields
	}
	doc["fields"] = fields[:len(fields)-1]
	trimmed, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	parsed, err := avro.Parse(string(trimmed))
	if err != nil {
		return nil, err
	}
	rec, ok := parsed.(*avro.RecordSchema)
	if !ok {
		return nil, errNoFields
	}
	return rec, nil
}

var errNoFields = errors.New("schema has no fields to drop")
