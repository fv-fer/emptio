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
	"github.com/fv-fer/emptio/internal/pkg/cardattrs"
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

// soldSearchGraceSeconds mirrors the listings service's sold grace window (24
// h). It is duplicated, not imported, because it crosses a service boundary:
// `services/listings/internal/...` is not importable from here. The projection
// only uses it as a fallback for events that carry sold_at but no
// visible_until — the upstream value always wins when it is there, and the
// drift test in the listings repository keeps the two in step.
const soldSearchGraceSeconds = 24 * 60 * 60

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
// hidden / hidden_until / visible_until are the visibility terms: every search
// filters on them (search.BuildFilterFor emits them unconditionally), so an
// index that does not declare them cannot answer a query at all.
// Two of these are not like the others:
//
//	id          the listing page's "Nedavno pregledano" row and "Slični oglasi"
//	            resolve specific ids in one bounded query (an IN filter) rather
//	            than one request per id — Meilisearch drops a document whose
//	            FILTERED field is missing, so a field used in a filter has to be
//	            declared here too.
//	created_at  a saved search's sweep asks for "published after the last time I
//	            looked", which is a numeric range filter and nothing else.
var baseFilterable = []string{"id", "location_id", "category_id", "price_cents", "condition", "status", "_geo", "hidden", "hidden_until", "visible_until", "created_at"}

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

// process applies one decoded listing event to the category's index.
//
// Every event type now writes the SAME full document: the index is a projection
// of the listing, and a status change alters the projection (a sold listing's
// advertising deadline, a paused listing's hidden window) rather than only its
// status field. Deleting a document is reserved for the one state that leaves
// the index — `removed` (and its legacy spelling `archived`, which is why that
// symbol is still in the Avro enum: replaying topic history must not DLQ).
//
// Events for categories not yet known from a taxonomy snapshot fall back to
// the legacy index without attribute typing.
func (c *Consumer) process(ctx context.Context, msg kafka.Message, data map[string]interface{}) error {
	evtType := sharedavro.GetString(data, "type")
	id := sharedavro.GetString(data, "id")
	status := sharedavro.GetString(data, "status")
	root := c.Taxonomy.RootOf(sharedavro.GetString(data, "category_id"))
	index := LegacyIndex
	var schema []taxonomy.AttrDef
	if root != "" {
		index = IndexPrefix + root
		schema = c.Taxonomy.Schema(sharedavro.GetString(data, "category_id"))
	}

	switch evtType {
	case "created", "updated", "status_changed":
		if status == "removed" || status == "archived" {
			return c.Search.Delete(ctx, index, []string{id})
		}
		return c.Search.Upsert(ctx, index, []map[string]any{c.buildDoc(data, schema)})
	default:
		return fmt.Errorf("unknown listing event type %q", evtType)
	}
}

// buildDoc projects one listing event into its search document. The visibility
// terms are the whole point of the projection (plan D6):
//
//	hidden         expired, paused and suspended are present but not advertised
//	hidden_until   when a PAUSE ends and the listing returns by itself;
//	               0 for a suspension (no auto-return — a moderator decides) and
//	               0 for an expiry (only a renewal brings it back)
//	visible_until  when advertising stops for a listing that IS listed: the
//	               duration deadline while active, sold_at + the 24 h grace
//	               once sold, 0 for an unlimited listing
//
// Every field is written on every event, with 0 as the "none" value, so no
// document can be excluded by a filter on a field it does not carry.
func (c *Consumer) buildDoc(data map[string]interface{}, schema []taxonomy.AttrDef) map[string]any {
	id := sharedavro.GetString(data, "id")
	status := sharedavro.GetString(data, "status")
	expiresAt := sharedavro.GetInt64(data, "expires_at")
	visibleUntil := sharedavro.GetInt64(data, "visible_until")
	soldAt := sharedavro.GetInt64(data, "sold_at")
	pausedUntil := sharedavro.GetInt64(data, "paused_until")
	reservedUntil := sharedavro.GetInt64(data, "reserved_until")

	// The row is the authority: when the event carries a deadline, that IS the
	// deadline. The derivations below only fill in for events that predate the
	// fields (0 = "not sent"), because a sold listing must not stay advertised
	// forever over one missing value — and an active one must not become
	// permanent over another.
	if visibleUntil == 0 {
		switch {
		case status == "sold" && soldAt > 0:
			visibleUntil = soldAt + soldSearchGraceSeconds
		case status == "active":
			visibleUntil = expiresAt
		}
	}
	// hidden_until is the pause end and nothing else: a suspension has no
	// auto-return (a moderator decides) and an expiry is not undone by time.
	hiddenUntil := int64(0)
	if status == "paused" {
		hiddenUntil = pausedUntil
	}

	doc := map[string]any{
		"id":            id,
		"title":         sharedavro.GetString(data, "title"),
		"description":   sharedavro.GetString(data, "description"),
		"price_cents":   sharedavro.GetInt64(data, "price_cents"),
		"condition":     sharedavro.GetString(data, "condition"),
		"category_id":   sharedavro.GetString(data, "category_id"),
		"location_id":   sharedavro.GetString(data, "location_id"),
		"status":        status,
		"created_at":    sharedavro.GetInt64(data, "created_at"),
		"image_urls":    sharedavro.GetStringSlice(data, "image_urls"),
		"hidden":        hiddenStatus(status),
		"hidden_until":  hiddenUntil,
		"visible_until": visibleUntil,
		// The raw deadlines, written so a READER can derive the listing's state
		// against its own clock. They are display-only — never filterable, never
		// sortable, and no query reads them — and they exist because the
		// alternative is a `state` word baked in at projection time, which is
		// stale the second a hold ends. internal/pkg/search.DecorateHits turns
		// them into `state` on every hit, through the same shared rule
		// listings-service uses.
		"expires_at":   expiresAt,
		"paused_until": pausedUntil,
		// The hold's deadline, display-only for the same reason. 0 means
		// "nobody holds it", which is also what a document written before the
		// field existed reads as.
		"reserved_until": reservedUntil,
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
	return doc
}

// hiddenStatus is the status half of the visibility rule: these three states
// are mirrored in the index but never advertised. `sold` is NOT hidden here —
// it leaves the results when its grace deadline passes, which the filter's
// visible_until term decides.
func hiddenStatus(status string) bool {
	switch status {
	case "expired", "paused", "suspended":
		return true
	default:
		return false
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
// and the category's resolved schema (labels + units).
//
// It is a thin adapter over the SHARED rules (internal/pkg/cardattrs), and that
// is the point of the package: listings-service renders the same chips onto its
// own listing payload with the same two functions, so a card cannot look
// different depending on which service answered. This half feeds them the TYPED
// values the document's attrs object holds; that half feeds them the raw strings
// its JSONB column stores, and both render identically because the renderer
// types a value from its definition.
//
// The keys come from the store, which has already applied the curated-else-
// derived rule, so they are passed as the curated list.
func cardAttrsFor(attrs map[string]any, schema []taxonomy.AttrDef, keys []string) []map[string]any {
	if len(attrs) == 0 || len(keys) == 0 {
		return nil
	}
	pairs := cardattrs.Pairs(func(k string) (any, bool) { v, ok := attrs[k]; return v, ok }, cardDefs(schema), keys)
	if len(pairs) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, map[string]any{
			"key":   p.Key,
			"label": p.Label,
			"value": p.Value,
			"unit":  p.Unit,
		})
	}
	return out
}

// cardDefs maps this service's attribute definitions onto the shape the shared
// card rules take.
func cardDefs(schema []taxonomy.AttrDef) []cardattrs.Def {
	out := make([]cardattrs.Def, 0, len(schema))
	for _, a := range schema {
		out = append(out, cardattrs.Def{
			Key:        a.Key,
			Label:      a.Label,
			Unit:       a.Unit,
			Type:       cardattrs.Type(a.Type),
			Searchable: a.Searchable,
		})
	}
	return out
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
