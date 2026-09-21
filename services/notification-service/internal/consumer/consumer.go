// Package consumer ingests the events this service acts on:
//
//	notifications.requested   → deliver one letter/push/sms
//	search_alert_matched      → one e-mail plus one push per device
//	listing_available         → the same fan-out for a listing that is free again
//	users.created|updated     → keep the minimal contact directory in step
//
// All three share one loop (below) because they differ only in topic, schema
// and decoder; the DLQ is per group, as everywhere else in this repo.
package consumer

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/notification-service/internal/model"
	"github.com/fv-fer/emptio/services/notification-service/internal/templates"
	"github.com/hamba/avro/v2"
	"github.com/segmentio/kafka-go"
)

// Consumer groups, one per event family: a poison message in one stream must
// not stall another.
const (
	GroupRequests = "notification-service"
	GroupAlerts   = "notification-service-alerts"
	GroupUsers    = "notification-service-users"
	// GroupAvailable is its own group for the same reason the others are: a
	// poison message about somebody's saved listing must not stall the letters
	// this service is already delivering.
	GroupAvailable = "notification-service-listing-available"
)

// Topics.
const (
	TopicRequested  = "notifications.requested"
	TopicAlert      = "search_alert_matched"
	TopicAvailable  = "listing_available"
	TopicUserCreate = "users.created"
	TopicUserUpdate = "users.updated"
)

// Processor is the consumer's view of the service.
type Processor interface {
	Process(ctx context.Context, req model.Request) error
	Alert(ctx context.Context, a model.SearchAlert) error
	ListingAvailable(ctx context.Context, a model.ListingAvailable) error
	Contact(ctx context.Context, c model.Contact) error
}

// MessageReader abstracts kafka.Reader for testability.
type MessageReader interface {
	ReadMessage(ctx context.Context) (kafka.Message, error)
}

// Consumer reads one event family and hands each decoded record to Handle.
type Consumer struct {
	*sharedkafka.ConsumerBase
	Reader MessageReader
	Topic  string
	Schema *avro.RecordSchema
	Handle func(ctx context.Context, data map[string]interface{}) error
}

// NewRequests consumes notifications.requested.
func NewRequests(logger *slog.Logger, brokers []string, dlq sharedkafka.MessageWriter, dlqSchemaID int32, svc Processor) *Consumer {
	return &Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlq, dlqSchemaID, GroupRequests, "notification-service"),
		Reader:       reader(brokers, GroupRequests, []string{TopicRequested}),
		Topic:        TopicRequested,
		Schema:       sharedavro.NotificationRequestedEventSchema(),
		Handle: func(ctx context.Context, data map[string]interface{}) error {
			return svc.Process(ctx, decodeRequest(data))
		},
	}
}

// NewAlerts consumes search_alert_matched.
func NewAlerts(logger *slog.Logger, brokers []string, dlq sharedkafka.MessageWriter, dlqSchemaID int32, svc Processor) *Consumer {
	return &Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlq, dlqSchemaID, GroupAlerts, "notification-service"),
		Reader:       reader(brokers, GroupAlerts, []string{TopicAlert}),
		Topic:        TopicAlert,
		Schema:       sharedavro.SearchAlertMatchedEventSchema(),
		Handle: func(ctx context.Context, data map[string]interface{}) error {
			return svc.Alert(ctx, decodeAlert(data))
		},
	}
}

// NewAvailable consumes listing_available: a hold ended, and these people saved
// the listing. It fans out exactly like an alert — one e-mail to the contact on
// file, one push per registered device — because that is the same job.
func NewAvailable(logger *slog.Logger, brokers []string, dlq sharedkafka.MessageWriter, dlqSchemaID int32, svc Processor) *Consumer {
	return &Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlq, dlqSchemaID, GroupAvailable, "notification-service"),
		Reader:       reader(brokers, GroupAvailable, []string{TopicAvailable}),
		Topic:        TopicAvailable,
		Schema:       sharedavro.ListingAvailableEventSchema(),
		Handle: func(ctx context.Context, data map[string]interface{}) error {
			return svc.ListingAvailable(ctx, decodeAvailable(data))
		},
	}
}

// NewUsers consumes users.created and users.updated into the contact
// directory.
func NewUsers(logger *slog.Logger, brokers []string, dlq sharedkafka.MessageWriter, dlqSchemaID int32, svc Processor) *Consumer {
	return &Consumer{
		ConsumerBase: sharedkafka.NewConsumerBase(logger, dlq, dlqSchemaID, GroupUsers, "notification-service"),
		Reader:       reader(brokers, GroupUsers, []string{TopicUserCreate, TopicUserUpdate}),
		Topic:        TopicUserCreate,
		Schema:       sharedavro.UserEventSchema(),
		Handle: func(ctx context.Context, data map[string]interface{}) error {
			return svc.Contact(ctx, model.Contact{
				UserID: sharedavro.GetString(data, "id"),
				Email:  sharedavro.GetString(data, "email"),
				Name:   sharedavro.GetString(data, "name"),
			})
		},
	}
}

// reader builds the kafka reader for a group.
//
// FirstOffset on purpose, even for a brand-new group: a request published while
// this service is being rebuilt must not be skipped, and reading history is
// safe because nothing is sent before its dedupe key is claimed in the log.
// LastOffset would trade a replay nobody sees for a letter nobody gets.
func reader(brokers []string, group string, topics []string) MessageReader {
	return kafka.NewReader(kafka.ReaderConfig{
		Brokers:     brokers,
		GroupID:     group,
		GroupTopics: topics,
		StartOffset: kafka.FirstOffset,
	})
}

// Run blocks reading messages until ctx is cancelled. Decode and processing
// failures are forwarded to the DLQ; the offset moves on regardless, which is
// what "a failed notification never fails the thing that asked for it" means
// mechanically.
func (c *Consumer) Run(ctx context.Context) error {
	for {
		msg, err := c.Reader.ReadMessage(ctx)
		if err != nil {
			// io.EOF is a closed reader, not a message to retry: the loop ends
			// the way it does when the context is cancelled.
			if ctx.Err() != nil || errors.Is(err, io.EOF) {
				return nil
			}
			c.Logger.Error("kafka read", "error", err, "topic", c.Topic)
			continue
		}
		data, err := sharedavro.DecodeKafka(c.Schema, msg.Value)
		if err != nil {
			c.WriteDLQ(ctx, msg, err)
			continue
		}
		if err := c.Handle(ctx, data); err != nil {
			c.WriteDLQ(ctx, msg, err)
		}
	}
}

// Close closes the underlying reader.
func (c *Consumer) Close() error {
	if c.Reader != nil {
		if closer, ok := c.Reader.(io.Closer); ok {
			return closer.Close()
		}
	}
	return nil
}

// decodeRequest maps a notifications.requested record onto the domain type.
// The letter's own fields arrive as strings (data), which is what keeps a new
// letter from needing a schema-registry change.
func decodeRequest(data map[string]interface{}) model.Request {
	return model.Request{
		ID:        sharedavro.GetString(data, "id"),
		UserID:    sharedavro.GetString(data, "user_id"),
		Channel:   sharedavro.GetString(data, "channel"),
		Template:  sharedavro.GetString(data, "template"),
		To:        sharedavro.GetString(data, "to"),
		Data:      templates.FromMap(sharedavro.GetStringMap(data, "data")),
		DedupeKey: sharedavro.GetString(data, "dedupe_key"),
		NotBefore: unixOrZero(sharedavro.GetInt64(data, "not_before")),
		CreatedAt: unixOrZero(sharedavro.GetInt64(data, "created_at")),
	}
}

// decodeAlert maps a search_alert_matched record, including its nested array of
// listings, onto the domain type.
func decodeAlert(data map[string]interface{}) model.SearchAlert {
	a := model.SearchAlert{
		SearchID:    sharedavro.GetString(data, "search_id"),
		UserID:      sharedavro.GetString(data, "user_id"),
		Title:       sharedavro.GetString(data, "title"),
		QueryURL:    sharedavro.GetString(data, "query_url"),
		Total:       sharedavro.GetInt(data, "total"),
		WindowStart: unixOrZero(sharedavro.GetInt64(data, "window_start")),
		CreatedAt:   unixOrZero(sharedavro.GetInt64(data, "created_at")),
	}
	if raw, ok := data["listings"].([]interface{}); ok {
		for _, item := range raw {
			rec, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			a.Listings = append(a.Listings, model.AlertListing{
				ID:           sharedavro.GetString(rec, "id"),
				Title:        sharedavro.GetString(rec, "title"),
				PriceCents:   sharedavro.GetInt64(rec, "price_cents"),
				ImageURL:     sharedavro.GetString(rec, "image_url"),
				LocationName: sharedavro.GetString(rec, "location_name"),
			})
		}
	}
	return a
}

// decodeAvailable maps a listing_available record onto the domain type.
func decodeAvailable(data map[string]interface{}) model.ListingAvailable {
	a := model.ListingAvailable{
		ListingID:     sharedavro.GetString(data, "listing_id"),
		ReservationID: sharedavro.GetString(data, "reservation_id"),
		Title:         sharedavro.GetString(data, "title"),
		PriceCents:    sharedavro.GetInt64(data, "price_cents"),
		ImageURL:      sharedavro.GetString(data, "image_url"),
		LocationName:  sharedavro.GetString(data, "location_name"),
		EndsAt:        unixOrZero(sharedavro.GetInt64(data, "ends_at")),
		At:            unixOrZero(sharedavro.GetInt64(data, "at")),
	}
	a.UserIDs = sharedavro.GetStringSlice(data, "user_ids")
	return a
}

// unixOrZero turns an Avro long into a time, with 0 meaning "unset" rather than
// 1970 (a zero time is what every "is this set?" check in this service asks).
func unixOrZero(sec int64) time.Time {
	if sec == 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}
