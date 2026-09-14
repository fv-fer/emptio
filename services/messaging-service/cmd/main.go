// Command server runs the messaging service: chat REST API + WebSocket.
package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	sharedmedia "github.com/fv-fer/emptio/internal/pkg/media"
	sharedredis "github.com/fv-fer/emptio/internal/pkg/redis"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	sharedstorage "github.com/fv-fer/emptio/internal/pkg/storage"
	"github.com/fv-fer/emptio/services/messaging-service/internal/handler"
	"github.com/fv-fer/emptio/services/messaging-service/internal/publisher"
	"github.com/fv-fer/emptio/services/messaging-service/internal/repository"
	"github.com/fv-fer/emptio/services/messaging-service/internal/service"
	"github.com/fv-fer/emptio/services/messaging-service/internal/ws"
	"github.com/redis/go-redis/v9"
)

var (
	repo *repository.PostgresRepository
	pub  *publisher.Publisher
)

func main() {
	if err := serverutil.Run(serverutil.Options{
		ServiceName: "messaging-service",
		Routes:      registerRoutes,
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
	svc := service.New(repo, pub, rds, st, proc, logger)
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
}

// wsClientAdapter adapts *redis.Client to ws.RedisPubSub: Subscribe must
// return *ws.Subscriber, not *redis.PubSub (no covariant return types).
type wsClientAdapter struct {
	*redis.Client
}

func (a *wsClientAdapter) Subscribe(ctx context.Context, channels ...string) *ws.Subscriber {
	return ws.NewSubscriber(a.Client.Subscribe(ctx, channels...))
}
