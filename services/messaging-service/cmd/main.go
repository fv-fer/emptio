// Command server runs the messaging service: chat REST API + WebSocket.
package main

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	sharedmedia "github.com/fv-fer/emptio/internal/pkg/media"
	sharedredis "github.com/fv-fer/emptio/internal/pkg/redis"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	sharedstorage "github.com/fv-fer/emptio/internal/pkg/storage"
	"github.com/fv-fer/emptio/services/messaging-service/internal/consumer"
	"github.com/fv-fer/emptio/services/messaging-service/internal/handler"
	"github.com/fv-fer/emptio/services/messaging-service/internal/publisher"
	"github.com/fv-fer/emptio/services/messaging-service/internal/repository"
	"github.com/fv-fer/emptio/services/messaging-service/internal/service"
	"github.com/fv-fer/emptio/services/messaging-service/internal/ws"
	"github.com/redis/go-redis/v9"
	"github.com/segmentio/kafka-go"
)

var (
	repo    *repository.PostgresRepository
	pub     *publisher.Publisher
	resCons *consumer.Consumer
	svc     *service.Service
)

func main() {
	if err := serverutil.Run(serverutil.Options{
		ServiceName: "messaging-service",
		Routes:      registerRoutes,
		OnStart:     startConsumers,
		ShutdownHooks: []serverutil.ShutdownHook{
			func(context.Context) error {
				if repo != nil {
					repo.Close()
				}
				return nil
			},
			func(context.Context) error {
				if pub != nil {
					return pub.Close()
				}
				return nil
			},
			func(context.Context) error {
				if resCons != nil {
					return resCons.Close()
				}
				return nil
			},
		},
	}); err != nil {
		log.Fatal(err)
	}
}

func registerRoutes(mux *http.ServeMux, cfg *sharedconfig.Config, logger *slog.Logger) {
	ctx := context.Background()
	var err error
	repo, err = repository.NewPostgresRepository(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("repository", "error", err)
		os.Exit(1)
	}
	pub, err = publisher.New(cfg.KafkaBrokers, cfg.SchemaRegistryURL)
	if err != nil {
		logger.Error("publisher", "error", err)
		os.Exit(1)
	}
	rds, err := sharedredis.NewClient(cfg.RedisAddr, "")
	if err != nil {
		logger.Error("redis", "error", err)
		os.Exit(1)
	}
	st, err := sharedstorage.New(cfg.MinioEndpoint, cfg.MinioAccessKey, cfg.MinioSecretKey, false)
	if err != nil {
		logger.Error("storage", "error", err)
		os.Exit(1)
	}
	proc := sharedmedia.NewFFmpegProcessor()
	svc = service.New(repo, pub, rds, st, proc, logger)
	h := handler.New(svc)
	wsH := ws.New(cfg.JWTSecret, svc, &wsClientAdapter{Client: rds}, logger)
	protected := sharedauth.AuthMiddleware(cfg.JWTSecret)

	mux.Handle("POST /api/v1/conversations", protected(http.HandlerFunc(h.CreateConversation)))
	mux.Handle("GET /api/v1/conversations", protected(http.HandlerFunc(h.ListConversations)))
	// Reading state: the count for the nav badge, and "I have read this thread".
	// The literal path wins over any {id} pattern (Go 1.22 mux precedence).
	mux.Handle("GET /api/v1/conversations/unread", protected(http.HandlerFunc(h.Unread)))
	mux.Handle("POST /api/v1/conversations/{id}/read", protected(http.HandlerFunc(h.MarkRead)))
	mux.Handle("POST /api/v1/conversations/{id}/messages", protected(http.HandlerFunc(h.SendMessage)))
	mux.Handle("GET /api/v1/conversations/{id}/messages", protected(http.HandlerFunc(h.ListMessages)))
	mux.Handle("POST /api/v1/conversations/{id}/attachments", protected(http.HandlerFunc(h.UploadAttachment)))
	mux.Handle("GET /api/v1/conversations/{id}/attachments/{attID}/{size}", protected(http.HandlerFunc(h.AttachmentURL)))
	mux.Handle("GET /api/v1/conversations/{id}/attachments/{attID}/{size}/raw", protected(http.HandlerFunc(h.AttachmentBytes)))
	mux.Handle("GET /api/v1/ws", wsH) // token passed via query param (WS cannot set headers)

	// The hold projection's consumer, DLQ included: this service reads exactly
	// one topic, and it is the one that tells it a listing is spoken for.
	dlq, dlqID := reservationDLQ(cfg, logger)
	resCons = consumer.New(logger, cfg.KafkaBrokers, dlq, dlqID, svc)
}

// startConsumers runs the reservation consumer and the projection's pruning
// loop.
//
// The freeze does NOT depend on the consumer being alive: every read of the
// projection compares the row's deadline against NOW(), so a hold that has run
// out stops freezing anything the second it does. The consumer only has to
// record the start and the (early) end.
func startConsumers(ctx context.Context, cfg *sharedconfig.Config, logger *slog.Logger) error {
	if resCons == nil || svc == nil {
		return errors.New("reservation consumer not initialized")
	}
	go func() {
		if err := resCons.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("reservation consumer stopped", "error", err)
		}
	}()
	go pruneReservations(ctx, logger)
	return nil
}

// pruneReservations deletes projection rows whose deadline is well past. The
// grace window is deliberate: a row is still READ for a while after it stops
// mattering, and removing it the instant it expires would make an in-flight
// decision flip for no reason.
func pruneReservations(ctx context.Context, logger *slog.Logger) {
	grace := time.Duration(sharedconfig.GetenvInt("MESSAGING_RESERVATION_RETENTION_HOURS", 24)) * time.Hour
	if grace <= 0 {
		logger.Info("reservation projection pruning disabled")
		return
	}
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := svc.PruneReservations(ctx, time.Now().UTC().Add(-grace))
			if err != nil {
				logger.Error("prune reservation projection", "error", err)
				continue
			}
			if n > 0 {
				logger.Info("pruned reservation projection", "rows", n)
			}
		}
	}
}

// reservationDLQ registers the topic's value subject and returns its writer and
// schema id — a DLQ nobody can decode is a DLQ nobody reads.
func reservationDLQ(cfg *sharedconfig.Config, logger *slog.Logger) (sharedkafka.MessageWriter, int32) {
	const topic = "messaging-service-reservations-dlq"
	schemaJSON, err := sharedavro.SchemaJSON("listing_reservation_event")
	if err != nil {
		logger.Error("dlq schema", "error", err)
		os.Exit(1)
	}
	id, err := sharedavro.EnsureSubject(cfg.SchemaRegistryURL, topic+"-value", schemaJSON)
	if err != nil {
		logger.Error("dlq subject", "error", err, "topic", topic)
		os.Exit(1)
	}
	return &kafka.Writer{Addr: kafka.TCP(cfg.KafkaBrokers...), Topic: topic}, id
}

// wsClientAdapter adapts *redis.Client to ws.RedisPubSub: Subscribe must
// return *ws.Subscriber, not *redis.PubSub (no covariant return types).
type wsClientAdapter struct {
	*redis.Client
}

func (a *wsClientAdapter) Subscribe(ctx context.Context, channels ...string) *ws.Subscriber {
	return ws.NewSubscriber(a.Client.Subscribe(ctx, channels...))
}
