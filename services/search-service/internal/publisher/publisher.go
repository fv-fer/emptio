// Package publisher emits the search service's events: search_alert_matched,
// one record per saved search per sweep window.
package publisher

import (
	"context"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/search-service/internal/model"
)

// TopicAlert is the topic the alert events go to.
const TopicAlert = "search_alert_matched"

// Publisher writes search_alert_matched.
type Publisher struct {
	alert *sharedkafka.Publisher
}

// New creates the publisher and registers the {topic}-value/{topic}-key
// subjects. Fails if the schema registry is unreachable (startup ordering
// matters).
func New(brokers []string, schemaRegistryURL string) (*Publisher, error) {
	schema, err := sharedavro.SchemaJSON("search_alert_matched_event")
	if err != nil {
		return nil, err
	}
	alert, err := sharedkafka.NewPublisher(brokers, TopicAlert, schemaRegistryURL, schema)
	if err != nil {
		return nil, err
	}
	return &Publisher{alert: alert}, nil
}

// NewWithWriter is the test-friendly constructor.
func NewWithWriter(w sharedkafka.MessageWriter) *Publisher {
	return &Publisher{alert: sharedkafka.NewPublisherWithWriter(w, TopicAlert, 1, 2)}
}

func (p *Publisher) Close() error {
	if p.alert != nil {
		return p.alert.Close()
	}
	return nil
}

// PublishAlert reports one window's matches for one saved search. The record is
// keyed by the search id, so a search's letters stay in order.
func (p *Publisher) PublishAlert(ctx context.Context, alert model.SearchAlert) error {
	return p.alert.Write(ctx, alert.SearchID, sharedavro.SearchAlertMatchedEventSchema(), toMap(alert))
}

// toMap names every field of the record, including every field of every nested
// listing: a value left out does not error, Avro fills the schema default and
// the consumer silently sees the default instead of the listing.
func toMap(alert model.SearchAlert) map[string]interface{} {
	listings := make([]interface{}, 0, len(alert.Listings))
	for _, l := range alert.Listings {
		listings = append(listings, map[string]interface{}{
			"id":            l.ID,
			"title":         l.Title,
			"price_cents":   l.PriceCents,
			"image_url":     l.ImageURL,
			"location_name": l.LocationName,
		})
	}
	windowStart := int64(0)
	if !alert.WindowStart.IsZero() {
		windowStart = alert.WindowStart.Unix()
	}
	createdAt := int64(0)
	if !alert.CreatedAt.IsZero() {
		createdAt = alert.CreatedAt.Unix()
	}
	return map[string]interface{}{
		"search_id":    alert.SearchID,
		"user_id":      alert.UserID,
		"title":        alert.Title,
		"query_url":    alert.QueryURL,
		"listings":     listings,
		"total":        alert.Total,
		"window_start": windowStart,
		"created_at":   createdAt,
	}
}
