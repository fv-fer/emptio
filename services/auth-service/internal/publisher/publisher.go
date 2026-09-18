// Package publisher publishes auth-domain events to Kafka: users.created,
// users.updated, and notifications.requested (the letters).
package publisher

import (
	"context"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	"github.com/fv-fer/emptio/services/auth-service/internal/model"
)

// One topic per event type: the topic name IS the event name, and both user
// events use the same user_event schema (its type enum is created|updated).
const (
	topicCreated = "users.created"
	topicUpdated = "users.updated"
	// topicRequested is how a letter is sent now: auth-service asks, the
	// notification service renders and delivers.
	topicRequested = "notifications.requested"
)

// Publisher wraps one shared Kafka publisher per topic.
type Publisher struct {
	created   *sharedkafka.Publisher
	updated   *sharedkafka.Publisher
	requested *sharedkafka.Publisher
}

// New creates the publishers for users.created, users.updated and
// notifications.requested, registering their value/key subjects in the schema
// registry. Fails if the registry is unreachable (startup ordering matters).
func New(brokers []string, schemaRegistryURL string) (*Publisher, error) {
	schemaJSON, err := sharedavro.SchemaJSON("user_event")
	if err != nil {
		return nil, err
	}
	created, err := sharedkafka.NewPublisher(brokers, topicCreated, schemaRegistryURL, schemaJSON)
	if err != nil {
		return nil, err
	}
	updated, err := sharedkafka.NewPublisher(brokers, topicUpdated, schemaRegistryURL, schemaJSON)
	if err != nil {
		return nil, err
	}
	requestSchema, err := sharedavro.SchemaJSON("notification_requested_event")
	if err != nil {
		return nil, err
	}
	requested, err := sharedkafka.NewPublisher(brokers, topicRequested, schemaRegistryURL, requestSchema)
	if err != nil {
		return nil, err
	}
	return &Publisher{created: created, updated: updated, requested: requested}, nil
}

// NewWithWriter is the test-friendly constructor (value schema ID 1, key
// schema ID 2). Both user topics share the injected writer, which is what lets
// a test assert which topic a message was written to.
func NewWithWriter(w sharedkafka.MessageWriter) *Publisher {
	return &Publisher{
		created:   sharedkafka.NewPublisherWithWriter(w, topicCreated, 1, 2),
		updated:   sharedkafka.NewPublisherWithWriter(w, topicUpdated, 1, 2),
		requested: sharedkafka.NewPublisherWithWriter(w, topicRequested, 1, 2),
	}
}

// Close releases every writer.
func (p *Publisher) Close() error {
	var errs []error
	for _, pub := range []*sharedkafka.Publisher{p.created, p.updated, p.requested} {
		if pub != nil {
			if err := pub.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// PublishNotificationRequested asks the notification service to send one
// letter. It is not a fire-and-forget log line: a failure is returned, because
// the caller is usually a registration that would rather log it than pretend
// somebody was e-mailed.
func (p *Publisher) PublishNotificationRequested(ctx context.Context, req model.NotificationRequest) error {
	return p.requested.Write(ctx, req.ID, sharedavro.NotificationRequestedEventSchema(), notificationPayload(req))
}

// notificationPayload names every field of the record. A field left out does
// not error: Avro fills the schema default and the consumer silently sees the
// default instead of the value.
func notificationPayload(req model.NotificationRequest) map[string]interface{} {
	data := req.Data
	if data == nil {
		data = map[string]string{}
	}
	channel := req.Channel
	if channel == "" {
		channel = "email"
	}
	createdAt := req.CreatedAt.Unix()
	if req.CreatedAt.IsZero() {
		createdAt = 0
	}
	return map[string]interface{}{
		"id":         req.ID,
		"user_id":    req.UserID,
		"channel":    channel,
		"template":   req.Template,
		"to":         req.To,
		"data":       data,
		"dedupe_key": req.DedupeKey,
		"not_before": int64(0),
		"created_at": createdAt,
	}
}

// PublishCreated emits a users.created event for a freshly registered user.
func (p *Publisher) PublishCreated(ctx context.Context, evt model.UserEvent) error {
	return p.created.Write(ctx, evt.ID, sharedavro.UserEventSchema(), userEventPayload("created", evt))
}

// PublishUpdated emits a users.updated event for a committed profile, phone or
// provider change. Nothing had ever published this topic even though the topic
// and the schema's `updated` symbol existed from the start; emitting it now
// means a consumer that needs seller data (the search index is the next one) has
// the stream already flowing.
func (p *Publisher) PublishUpdated(ctx context.Context, evt model.UserEvent) error {
	return p.updated.Write(ctx, evt.ID, sharedavro.UserEventSchema(), userEventPayload("updated", evt))
}

// userEventPayload builds the record both topics carry: the same schema, only
// the type symbol differs, which is exactly why they share a builder.
func userEventPayload(eventType string, evt model.UserEvent) map[string]interface{} {
	accountType := evt.AccountType
	if accountType == "" {
		accountType = "person"
	}
	return map[string]interface{}{
		"type":         eventType,
		"id":           evt.ID,
		"email":        evt.Email,
		"name":         evt.Name,
		"account_type": accountType,
		"created_at":   evt.CreatedAt.Unix(),
	}
}
