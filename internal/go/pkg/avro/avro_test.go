package avro_test

import (
	"encoding/binary"
	"testing"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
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
	for _, name := range []string{"listing_event", "user_event", "media_event", "message_event", "payment_event", "trust_event"} {
		if _, err := sharedavro.ParseSchema(name); err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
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
