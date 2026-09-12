// Package consumer ingests listing events from Kafka and mirrors them into
// per-category Meilisearch indexes, plus taxonomy.changed snapshots that drive
// index configuration and attribute typing.
package consumer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strconv"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/search-service/internal/taxonomy"
	"github.com/segmentio/kafka-go"
)

const (
	// LegacyIndex is the fallback index for listing events whose category is
	// not yet known from a taxonomy snapshot (bootstrap ordering).
	LegacyIndex = "listings"
	// IndexPrefix is prepended to the root category id for per-category
	// indexes, e.g. listings_vehicles.
	IndexPrefix = "listings_"
	// ConsumerGroup is the Kafka consumer group for this service.
	ConsumerGroup = "search-service"
	// TaxonomyTopic carries the canonical category/attribute snapshots.
	TaxonomyTopic = "taxonomy.changed"
)

// ListingTopics are the topics the consumer reads from.
var ListingTopics = []string{"listings.created", "listings.updated", "listings.status_changed"}

// AllTopics includes the taxonomy snapshot topic.
var AllTopics = append(append([]string{}, ListingTopics...), TaxonomyTopic)

// MessageReader abstracts kafka.Reader for testability.
type MessageReader interface {
	ReadMessage(ctx context.Context) (kafka.Message, error)
}

// SearchClient is the consumer's view of the search index.
type SearchClient interface {
	EnsureIndex(ctx context.Context, name string, filterable, sortable []string) error
	Upsert(ctx context.Context, index string, docs []map[string]any) error
	Delete(ctx context.Context, index string, ids []string) error
}

// baseFilterable are the filterable attributes every listing index shares.
var baseFilterable = []string{"location_id", "category_id", "price_cents", "condition", "status", "_geo"}

var sortable = []string{"price_cents", "created_at", "views"}

// Consumer reads listing events and taxonomy snapshots and mirrors them into
// Meilisearch. It embeds sharedkafka.ConsumerBase for the logger and DLQ
// plumbing.
type Consumer struct {
	*sharedkafka.ConsumerBase
	Reader   MessageReader
	Search   SearchClient
	Taxonomy *taxonomy.Store
}

// New wires a kafka.Reader over the listing + taxonomy topics (consuming from
// the first offset in the search-service group) with the search client and
// taxonomy store.
func New(logger *slog.Logger, brokers []string, dlqWriter sharedkafka.MessageWriter, dlqSchemaID int32, searchClient SearchClient, store *taxonomy.Store) *Consumer {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:     brokers,
		GroupID:     ConsumerGroup,
		GroupTopics: AllTopics,
		StartOffset: kafka.FirstOffset,
	})
	return &Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlqWriter, dlqSchemaID, ConsumerGroup, "search-service"),
		Reader:       reader,
		Search:       searchClient,
		Taxonomy:     store,
	}
}

// EnsureIndex configures the legacy fallback index plus one index per
// top-level category (root), each with the union of filterable attributes in
// its subtree. _geo must be filterable for _geoRadius to be accepted.
func (c *Consumer) EnsureIndex(ctx context.Context) error {
	if err := c.ensureOne(ctx, LegacyIndex, nil); err != nil {
		return err
	}
	for _, root := range c.Taxonomy.Roots() {
		if err := c.ensureOne(ctx, IndexPrefix+root, c.Taxonomy.AllKeys(root)); err != nil {
			return err
		}
	}
	return nil
}

func (c *Consumer) ensureOne(ctx context.Context, index string, attrKeys []string) error {
	filterable := append([]string{}, baseFilterable...)
	for _, k := range attrKeys {
		filterable = append(filterable, "attrs."+k)
	}
	return c.Search.EnsureIndex(ctx, index, filterable, sortable)
}

// Run blocks reading messages until ctx is cancelled. Messages that fail to
// decode and events that fail to process are forwarded to the DLQ.
func (c *Consumer) Run(ctx context.Context) error {
	for {
		msg, err := c.Reader.ReadMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			c.Logger.Error("kafka read", "error", err)
			continue
		}
		if msg.Topic == TaxonomyTopic {
			if err := c.processTaxonomy(ctx, msg); err != nil {
				c.WriteDLQ(ctx, msg, err)
			}
			continue
		}
		data, err := sharedavro.DecodeKafka(sharedavro.ListingEventSchema(), msg.Value)
		if err != nil {
			c.WriteDLQ(ctx, msg, err)
			continue
		}
		if err := c.process(ctx, msg, data); err != nil {
			c.WriteDLQ(ctx, msg, err)
		}
	}
}

// processTaxonomy applies a taxonomy.changed snapshot and re-configures the
// per-category indexes.
func (c *Consumer) processTaxonomy(ctx context.Context, msg kafka.Message) error {
	data, err := sharedavro.DecodeKafka(sharedavro.TaxonomyEventSchema(), msg.Value)
	if err != nil {
		return fmt.Errorf("decode taxonomy: %w", err)
	}
	rawCats, ok := data["categories"].([]interface{})
	if !ok {
		return fmt.Errorf("taxonomy event missing categories")
	}
	cats := make([]taxonomy.Category, 0, len(rawCats))
	for _, rc := range rawCats {
		cm, ok := rc.(map[string]interface{})
		if !ok {
			return fmt.Errorf("taxonomy event: category not a record")
		}
		cat := taxonomy.Category{
			ID:   sharedavro.GetString(cm, "id"),
			Name: sharedavro.GetString(cm, "name"),
		}
		if p, ok := cm["parent_id"].(string); ok {
			cat.ParentID = &p
		}
		cat.CardAttrs = sharedavro.GetStringSlice(cm, "card_attrs")
		if rawAttrs, ok := cm["attributes"].([]interface{}); ok {
			for _, ra := range rawAttrs {
				am, ok := ra.(map[string]interface{})
				if !ok {
					continue
				}
				cat.Attributes = append(cat.Attributes, taxonomy.AttrDef{
					Key:        sharedavro.GetString(am, "key"),
					Label:      sharedavro.GetString(am, "label"),
					Type:       taxonomy.AttrType(sharedavro.GetString(am, "type")),
					Required:   getBool(am, "required"),
					Searchable: getBool(am, "searchable"),
					Unit:       sharedavro.GetString(am, "unit"),
				})
			}
		}
		cats = append(cats, cat)
	}
	// The locations array is optional (snapshots predating it have none) —
	// older consumers already tolerated that shape, and a missing array just
	// means docs cannot be name-enriched until the next snapshot.
	var locs []taxonomy.Location
	if rawLocs, ok := data["locations"].([]interface{}); ok {
		for _, rl := range rawLocs {
			lm, ok := rl.(map[string]interface{})
			if !ok {
				continue
			}
			loc := taxonomy.Location{
				ID:   sharedavro.GetString(lm, "id"),
				Type: sharedavro.GetString(lm, "type"),
				Name: sharedavro.GetString(lm, "name"),
			}
			if p, ok := lm["parent_id"].(string); ok {
				loc.ParentID = &p
			}
			locs = append(locs, loc)
		}
	}
	c.Taxonomy.Apply(cats, locs)
	return c.EnsureIndex(ctx)
}

// WarmTaxonomy replays taxonomy.changed from the very first offset (no
// consumer group, so offsets never matter) into the in-memory store, then
// re-configures the indexes. The main consumer resumes from its committed
// group offset and would otherwise never see the snapshot again after a
// restart, leaving the store empty and RootOf() routing everything to the
// legacy index.
func (c *Consumer) WarmTaxonomy(ctx context.Context, brokers []string) error {
	if len(brokers) == 0 {
		// Test path: a reader is injected via the mockReader.
		return c.warmTaxonomyReader(ctx, c.Reader)
	}
	c.Logger.Info("warming taxonomy from kafka", "brokers", brokers)
	conn, err := kafka.Dial("tcp", brokers[0])
	if err != nil {
		return fmt.Errorf("warm taxonomy dial: %w", err)
	}
	partitions, err := conn.ReadPartitions(TaxonomyTopic)
	conn.Close()
	if err != nil {
		return fmt.Errorf("warm taxonomy partitions: %w", err)
	}
	for _, p := range partitions {
		// Skip empty partitions: the groupless reader would otherwise block
		// forever waiting for a message that never arrives.
		pconn, err := kafka.DialLeader(ctx, "tcp", brokers[0], TaxonomyTopic, p.ID)
		if err != nil {
			continue
		}
		first, last, err := pconn.ReadOffsets()
		pconn.Close()
		if err != nil || last <= first {
			continue
		}
		r := kafka.NewReader(kafka.ReaderConfig{
			Brokers:     brokers,
			Topic:       TaxonomyTopic,
			Partition:   p.ID,
			GroupID:     "",
			StartOffset: kafka.FirstOffset,
		})
		for i := 0; i < int(last-first); i++ {
			msg, err := r.ReadMessage(ctx)
			if err != nil {
				r.Close()
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("warm taxonomy read partition %d: %w", p.ID, err)
			}
			// Tolerate messages from an older schema format (the topic's
			// history predates the current taxonomy_event.avsc). Each
			// snapshot replaces the whole store, so the newest decodable
			// message wins; an undecodable one is simply skipped.
			if err := c.processTaxonomy(ctx, msg); err != nil {
				c.Logger.Warn("warm taxonomy skip undecodable message", "partition", p.ID, "offset", msg.Offset, "error", err)
				continue
			}
		}
		r.Close()
	}
	c.Logger.Info("warm taxonomy done")
	return nil
}

// warmTaxonomyReader applies every taxonomy message from the given reader
// (shared by WarmTaxonomy and its tests).
func (c *Consumer) warmTaxonomyReader(ctx context.Context, r MessageReader) error {
	for {
		msg, err := r.ReadMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("warm taxonomy read: %w", err)
		}
		if err := c.processTaxonomy(ctx, msg); err != nil {
			return fmt.Errorf("warm taxonomy apply: %w", err)
		}
		if msg.HighWaterMark == 0 || msg.Offset == msg.HighWaterMark-1 {
			break
		}
	}
	return nil
}

// Close closes the reader and the search client (when it exposes Close).
func (c *Consumer) Close() error {
	var errs []error
	if c.Reader != nil {
		if closer, ok := c.Reader.(io.Closer); ok {
			if err := closer.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if c.Search != nil {
		if closer, ok := c.Search.(interface{ Close() }); ok {
			closer.Close()
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("close consumer: %v", errs)
	}
	return nil
}

// process applies one decoded listing event to the category's index:
// created/updated upsert the document, status_changed to archived deletes it.
// Events for categories not yet known from a taxonomy snapshot fall back to
// the legacy index without attribute typing.
func (c *Consumer) process(ctx context.Context, msg kafka.Message, data map[string]interface{}) error {
	evtType := sharedavro.GetString(data, "type")
	id := sharedavro.GetString(data, "id")
	root := c.Taxonomy.RootOf(sharedavro.GetString(data, "category_id"))
	index := LegacyIndex
	var schema []taxonomy.AttrDef
	if root != "" {
		index = IndexPrefix + root
		schema = c.Taxonomy.Schema(sharedavro.GetString(data, "category_id"))
	}

	switch evtType {
	case "created", "updated":
		doc := map[string]any{
			"id":          id,
			"title":       sharedavro.GetString(data, "title"),
			"description": sharedavro.GetString(data, "description"),
			"price_cents": sharedavro.GetInt64(data, "price_cents"),
			"condition":   sharedavro.GetString(data, "condition"),
			"category_id": sharedavro.GetString(data, "category_id"),
			"location_id": sharedavro.GetString(data, "location_id"),
			"status":      sharedavro.GetString(data, "status"),
			"created_at":  sharedavro.GetInt64(data, "created_at"),
			"image_urls":  sharedavro.GetStringSlice(data, "image_urls"),
		}
		// Meilisearch geo filters (_geoRadius) match on the reserved _geo
		// object, not on arbitrary lat/lon fields — only attach it when the
		// event actually carries coordinates (Avro null → Go nil, not 0).
		if lat, ok := data["lat"].(float64); ok {
			if lon, ok := data["lon"].(float64); ok {
				doc["_geo"] = map[string]any{"lat": lat, "lng": lon}
			}
		}
		// How the lat/lon above were resolved: "location" is the deterministic
		// spread around the location row's centroid, "street"/"seller" once the
		// sell page can place a pin (docs/plans/listing-pins.md). Display-only —
		// the maps label exactness with it — so it is never added to the
		// filterable/sortable sets. Docs written before the field existed carry
		// no value, and "location" is the safe reading (never "exact").
		pinSource := sharedavro.GetString(data, "pin_source")
		if pinSource == "" {
			pinSource = "location"
		}
		doc["pin_source"] = pinSource
		// Display-only location enrichment: stamp the location row's name and
		// type (neighbourhood vs city) so map popups and cards can show
		// "Osijek". Docs written before the enrichment carried no
		// location_name — consumers render gracefully without it until the
		// listing is re-published.
		if loc, ok := c.Taxonomy.Location(sharedavro.GetString(data, "location_id")); ok {
			doc["location_name"] = loc.Name
			doc["location_type"] = loc.Type
		}
		if attrs := typedAttrs(data, schema); len(attrs) > 0 {
			doc["attrs"] = attrs
			// Card attrs: the category's curated keys (or derived fallback)
			// rendered as label/value pairs for listing cards. Display-only:
			// never added to filterable/sortable sets.
			if cards := cardAttrsFor(attrs, schema, c.Taxonomy.CardAttrs(sharedavro.GetString(data, "category_id"))); len(cards) > 0 {
				doc["card_attrs"] = cards
			}
		}
		return c.Search.Upsert(ctx, index, []map[string]any{doc})
	case "status_changed":
		if sharedavro.GetString(data, "status") == "archived" {
			return c.Search.Delete(ctx, index, []string{id})
		}
		// Other status changes leave the document in the index as-is.
		return nil
	default:
		return fmt.Errorf("unknown listing event type %q", evtType)
	}
}

// getBool reads an Avro-decoded boolean field (hamba/avro yields bool).
func getBool(m map[string]interface{}, key string) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}
	return false
}

// cardAttrsFor renders the listing-card attribute pairs from the typed attrs
// and the category's resolved schema (labels + units). Missing values are
// skipped; a nil result means the doc carries no card_attrs.
func cardAttrsFor(attrs map[string]any, schema []taxonomy.AttrDef, keys []string) []map[string]any {
	if len(attrs) == 0 || len(keys) == 0 {
		return nil
	}
	labelByKey := make(map[string]string, len(schema))
	unitByKey := make(map[string]string, len(schema))
	for _, a := range schema {
		labelByKey[a.Key] = a.Label
		unitByKey[a.Key] = a.Unit
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		v, ok := attrs[k]
		if !ok {
			continue
		}
		out = append(out, map[string]any{
			"key":   k,
			"label": labelByKey[k],
			"value": cardValue(v),
			"unit":  unitByKey[k],
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// cardValue stringifies a typed attribute value for display; numbers keep
// their raw form (the frontend formats them for the locale).
func cardValue(v any) string {
	switch t := v.(type) {
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(v)
	}
}

// typedAttrs parses the event's JSON-encoded attributes string and types each
// value according to the category's resolved schema. Unknown categories (no
// schema) yield nil so the doc carries no attrs object.
func typedAttrs(data map[string]interface{}, schema []taxonomy.AttrDef) map[string]any {
	raw := sharedavro.GetString(data, "attributes")
	if raw == "" {
		return nil
	}
	var str map[string]string
	if err := json.Unmarshal([]byte(raw), &str); err != nil {
		return nil
	}
	if len(str) == 0 {
		return nil
	}
	byKey := make(map[string]taxonomy.AttrType, len(schema))
	for _, a := range schema {
		byKey[a.Key] = a.Type
	}
	out := map[string]any{}
	for k, v := range str {
		switch byKey[k] {
		case taxonomy.TypeNumber:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				out[k] = f
			}
		case taxonomy.TypeBoolean:
			out[k] = v == "true"
		default:
			out[k] = v
		}
	}
	return out
}
