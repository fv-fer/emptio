// Package kafka provides shared Kafka plumbing: a Publisher that encodes Avro
// in Confluent wire format with hash-keyed partitioning, a ConsumerBase with
// DLQ support, and a simple read-loop helper.
package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	"github.com/hamba/avro/v2"
	"github.com/segmentio/kafka-go"
)

// MessageWriter abstracts kafka.Writer for testability.
type MessageWriter interface {
	WriteMessages(ctx context.Context, msgs ...kafka.Message) error
	Close() error
}

// Publisher writes one event type to one topic. Keys are hash-partitioned so
// all events for an entity land on the same partition.
type Publisher struct {
	Writer        MessageWriter
	Topic         string
	ValueSchemaID int32
	KeySchemaID   int32
}

// NewPublisher creates a writer for topic, registers {topic}-value and
// {topic}-key subjects in the schema registry, and returns a Publisher.
// Fails if the registry is unreachable (startup ordering matters).
func NewPublisher(brokers []string, topic, schemaRegistryURL, valueSchemaJSON string) (*Publisher, error) {
	valueID, err := sharedavro.EnsureSubject(schemaRegistryURL, topic+"-value", valueSchemaJSON)
	if err != nil {
		return nil, fmt.Errorf("ensure subject %s-value: %w", topic, err)
	}
	keyID, err := sharedavro.EnsureSubject(schemaRegistryURL, topic+"-key", sharedavro.StringKeySchema())
	if err != nil {
		return nil, fmt.Errorf("ensure subject %s-key: %w", topic, err)
	}
	// The writer does NOT pin a topic: the per-message Topic (set in Write)
	// routes it. kafka-go rejects a topic specified on both writer and message.
	//
	// BatchTimeout is 25 ms rather than kafka-go's 1 s default, because a
	// publish here is SYNCHRONOUS and sits inside somebody's request: the
	// default is a throughput setting for producers that write in bulk, and it
	// made every write that publishes wait a full second for a batch of one
	// (measured: POST /api/v1/listings took 1.26 s, of which 1 s was this
	// timer — and the reservation writes, which publish two or three events,
	// took two). BatchSize is unchanged, so a burst still batches; it just
	// flushes what it has instead of counting to a second.
	writer := &kafka.Writer{
		Addr:         kafka.TCP(brokers...),
		Balancer:     &kafka.Hash{},
		RequiredAcks: kafka.RequireAll,
		BatchTimeout: 25 * time.Millisecond,
	}
	return &Publisher{Writer: writer, Topic: topic, ValueSchemaID: valueID, KeySchemaID: keyID}, nil
}

// NewPublisherWithWriter is the test-friendly constructor.
func NewPublisherWithWriter(writer MessageWriter, topic string, valueID, keyID int32) *Publisher {
	return &Publisher{Writer: writer, Topic: topic, ValueSchemaID: valueID, KeySchemaID: keyID}
}

func (p *Publisher) Close() error {
	if p.Writer != nil {
		return p.Writer.Close()
	}
	return nil
}

// Write encodes data with the topic's value schema and sends it keyed by the
// entity id (Confluent wire format on both key and value).
func (p *Publisher) Write(ctx context.Context, key string, schema *avro.RecordSchema, data map[string]interface{}) error {
	value, err := sharedavro.EncodeKafka(schema, data, p.ValueSchemaID)
	if err != nil {
		return fmt.Errorf("avro encode: %w", err)
	}
	msg := kafka.Message{
		Key:   sharedavro.EncodeStringKey(key, p.KeySchemaID),
		Value: value,
		Topic: p.Topic,
	}
	return p.Writer.WriteMessages(ctx, msg)
}

// ConsumerBase carries the shared consumer boilerplate: logger, DLQ writer,
// DLQ schema ID, consumer group, and service name.
type ConsumerBase struct {
	Logger        *slog.Logger
	DLQWriter     MessageWriter
	DLQSchemaID   int32
	ConsumerGroup string
	ServiceName   string
}

func NewConsumerBase(logger *slog.Logger, dlqWriter MessageWriter, dlqSchemaID int32, consumerGroup, serviceName string) *ConsumerBase {
	return &ConsumerBase{
		Logger:        logger,
		DLQWriter:     dlqWriter,
		DLQSchemaID:   dlqSchemaID,
		ConsumerGroup: consumerGroup,
		ServiceName:   serviceName,
	}
}

// WriteDLQ forwards a poison message to the DLQ topic with a Confluent header
// so console tooling can still decode it.
func (b *ConsumerBase) WriteDLQ(ctx context.Context, msg kafka.Message, cause error) {
	if b.DLQWriter == nil {
		b.Logger.Error("dlq skipped (no writer)", "error", cause, "topic", msg.Topic)
		return
	}
	payload := sharedavro.EncodeKafkaPrefix(msg.Value, b.DLQSchemaID)
	if err := b.DLQWriter.WriteMessages(ctx, kafka.Message{Key: msg.Key, Value: payload}); err != nil {
		b.Logger.Error("dlq write failed", "error", err)
	}
	b.Logger.Error("message moved to dlq", "error", cause, "topic", msg.Topic)
}

// MessageReader abstracts kafka.Reader for testability.
type MessageReader interface {
	ReadMessage(ctx context.Context) (kafka.Message, error)
}

// Run loops read → decode (Confluent) → handle. Errors are logged and the
// message is skipped (no commit of the failing offset by design — callers
// needing DLQ/manual commit embed ConsumerBase and write their own loop).
func Run(ctx context.Context, logger *slog.Logger, reader MessageReader, schema *avro.RecordSchema, handle func(ctx context.Context, msg kafka.Message, data map[string]interface{}) error) error {
	for {
		msg, err := reader.ReadMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			logger.Error("kafka read", "error", err)
			continue
		}
		data, err := sharedavro.DecodeKafka(schema, msg.Value)
		if err != nil {
			logger.Error("kafka decode", "error", err, "topic", msg.Topic)
			continue
		}
		if err := handle(ctx, msg, data); err != nil {
			logger.Error("kafka handle", "error", err, "topic", msg.Topic)
		}
	}
}
