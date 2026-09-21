// Package avro provides embedded Avro schemas and generic encode/decode
// helpers, plus the Confluent wire format ([0x00][4-byte schema ID][binary])
// used on Kafka.
//
// The schema files (*.avsc) in schemas/ are generated: run `make gen-schemas`
// at the project root to sync them from the canonical schemas/ directory.
package avro

import (
	"embed"
	"encoding/binary"
	"fmt"

	"github.com/hamba/avro/v2"
)

//go:embed schemas/*.avsc
var schemasFS embed.FS

var schemaCache = map[string]*avro.RecordSchema{}

// ParseSchema loads and caches a record schema by file base name
// (e.g. "listing_event" → schemas/listing_event.avsc).
func ParseSchema(name string) (*avro.RecordSchema, error) {
	if s, ok := schemaCache[name]; ok {
		return s, nil
	}
	data, err := schemasFS.ReadFile("schemas/" + name + ".avsc")
	if err != nil {
		return nil, fmt.Errorf("read schema %s: %w", name, err)
	}
	parsed, err := avro.Parse(string(data))
	if err != nil {
		return nil, fmt.Errorf("parse schema %s: %w", name, err)
	}
	rec, ok := parsed.(*avro.RecordSchema)
	if !ok {
		return nil, fmt.Errorf("schema %s is not a record", name)
	}
	schemaCache[name] = rec
	return rec, nil
}

// SchemaJSON returns the raw canonical schema JSON for a family name.
func SchemaJSON(name string) (string, error) {
	data, err := schemasFS.ReadFile("schemas/" + name + ".avsc")
	if err != nil {
		return "", fmt.Errorf("read schema %s: %w", name, err)
	}
	return string(data), nil
}

func ListingEventSchema() *avro.RecordSchema       { return mustSchema("listing_event") }
func ListingReportEventSchema() *avro.RecordSchema { return mustSchema("listing_report_event") }

// SaleConfirmedEventSchema is the buyer's confirmation of a transaction
// (listings -> auth-service): one (seller, buyer) pair is at most one verified
// sale, so consumers must treat it as idempotent rather than as a counter bump.
func SaleConfirmedEventSchema() *avro.RecordSchema { return mustSchema("sale_confirmed_event") }

// ListingReservationEventSchema is a hold on a listing beginning, being answered
// or ending (listings -> messaging). Consumers key it by listing_id and treat it
// as a projection: the deadline it carries IS the fact, so a missed event can
// only ever be too permissive.
func ListingReservationEventSchema() *avro.RecordSchema {
	return mustSchema("listing_reservation_event")
}
func UserViewedEventSchema() *avro.RecordSchema { return mustSchema("user_viewed_event") }

// ListingAvailableEventSchema is a BATCH: one hold ended on one listing, and
// the people who saved it are told. It is its own topic rather than a bigger
// listings.reservation_changed because it is a different fact to a different
// audience — and because the notification service fans one event out into one
// e-mail plus one push per device, which is not something a state-change topic
// should carry.
func ListingAvailableEventSchema() *avro.RecordSchema {
	return mustSchema("listing_available_event")
}
func UserEventSchema() *avro.RecordSchema     { return mustSchema("user_event") }
func MediaEventSchema() *avro.RecordSchema    { return mustSchema("media_event") }
func MessageEventSchema() *avro.RecordSchema  { return mustSchema("message_event") }
func PaymentEventSchema() *avro.RecordSchema  { return mustSchema("payment_event") }
func TrustEventSchema() *avro.RecordSchema    { return mustSchema("trust_event") }
func TaxonomyEventSchema() *avro.RecordSchema { return mustSchema("taxonomy_event") }

// NotificationRequestedEventSchema is the one way anything asks for a letter,
// a push or an SMS: a typed envelope (channel, template, address, when,
// dedupe) around an untyped map of the letter's own fields, so a new letter
// does not need a schema-registry change.
func NotificationRequestedEventSchema() *avro.RecordSchema {
	return mustSchema("notification_requested_event")
}

// SearchAlertMatchedEventSchema is a saved search's sweep result
// (search-service -> notification-service): the listings found in one window,
// batched, so three new matches are one letter and not three.
//
// The name matches its topic: there is no notifications.sent event, because the
// delivery log already holds one row per attempt and nothing consumed the
// topic.
func SearchAlertMatchedEventSchema() *avro.RecordSchema {
	return mustSchema("search_alert_matched_event")
}

func mustSchema(name string) *avro.RecordSchema {
	s, err := ParseSchema(name)
	if err != nil {
		panic(err)
	}
	return s
}

// Encode serializes data to raw Avro binary (no Confluent header).
func Encode(schema *avro.RecordSchema, data map[string]interface{}) ([]byte, error) {
	return avro.Marshal(schema, data)
}

// Decode deserializes raw Avro binary (no Confluent header).
func Decode(schema *avro.RecordSchema, data []byte) (map[string]interface{}, error) {
	var result map[string]interface{}
	if err := avro.Unmarshal(schema, data, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// EncodeKafka encodes data and prepends the Confluent header.
func EncodeKafka(schema *avro.RecordSchema, data map[string]interface{}, schemaID int32) ([]byte, error) {
	payload, err := avro.Marshal(schema, data)
	if err != nil {
		return nil, err
	}
	return EncodeKafkaPrefix(payload, schemaID), nil
}

// EncodeKafkaPrefix wraps already-encoded Avro bytes with the Confluent header.
func EncodeKafkaPrefix(payload []byte, schemaID int32) []byte {
	out := make([]byte, 0, 5+len(payload))
	out = append(out, 0x00)
	var idBuf [4]byte
	binary.BigEndian.PutUint32(idBuf[:], uint32(schemaID))
	out = append(out, idBuf[:]...)
	return append(out, payload...)
}

// DecodeKafka strips the Confluent header and decodes the record.
func DecodeKafka(schema *avro.RecordSchema, data []byte) (map[string]interface{}, error) {
	if len(data) < 5 || data[0] != 0x00 {
		return nil, fmt.Errorf("not confluent wire format (magic byte 0x%02x)", data[0])
	}
	return Decode(schema, data[5:])
}

// EncodeStringKey wraps a plain string key with the Confluent header using the
// {"type":"string"} key schema.
func EncodeStringKey(key string, schemaID int32) []byte {
	s, err := avro.Parse(`"string"`)
	if err != nil {
		panic(err)
	}
	payload, err := avro.Marshal(s, key)
	if err != nil {
		panic(err)
	}
	return EncodeKafkaPrefix(payload, schemaID)
}

// StringKeySchema is the subject schema for {topic}-key subjects.
func StringKeySchema() string { return `{"type":"string"}` }

func GetString(m map[string]interface{}, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func GetInt64(m map[string]interface{}, key string) int64 {
	switch v := m[key].(type) {
	case int64:
		return v
	case int32:
		return int64(v)
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

func GetInt(m map[string]interface{}, key string) int {
	return int(GetInt64(m, key))
}

func GetFloat64(m map[string]interface{}, key string) float64 {
	if v, ok := m[key].(float64); ok {
		return v
	}
	return 0
}

// GetStringSlice extracts an array<string> field (Avro array), returning an
// empty slice when absent or of the wrong shape.
func GetStringSlice(m map[string]interface{}, key string) []string {
	out := []string{}
	if v, ok := m[key].([]interface{}); ok {
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

// GetStringMap extracts a map<string,string> field (Avro map), returning an
// empty map when absent or of the wrong shape.
func GetStringMap(m map[string]interface{}, key string) map[string]string {
	out := map[string]string{}
	if v, ok := m[key].(map[string]interface{}); ok {
		for k, val := range v {
			if s, ok := val.(string); ok {
				out[k] = s
			}
		}
	}
	return out
}
