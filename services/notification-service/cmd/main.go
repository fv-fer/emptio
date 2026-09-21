// Command notification-service owns every letter, push and (later) SMS the
// platform sends: it renders templates, applies preferences and rate limits,
// retries what is worth retrying, and keeps the delivery log.
//
// It consumes notifications.requested (anything that wants a message sent),
// search_alert_matched (a saved search's sweep result), listing_available (a
// hold ended on a listing somebody saved) and users.created / users.updated
// (the contact directory a letter needs). It publishes nothing: the delivery log
// is the record of what happened.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	sharedkafka "github.com/fv-fer/emptio/internal/pkg/kafka"
	sharedmail "github.com/fv-fer/emptio/internal/pkg/mail"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	"github.com/fv-fer/emptio/services/notification-service/internal/channels"
	"github.com/fv-fer/emptio/services/notification-service/internal/consumer"
	"github.com/fv-fer/emptio/services/notification-service/internal/handler"
	"github.com/fv-fer/emptio/services/notification-service/internal/repository"
	"github.com/fv-fer/emptio/services/notification-service/internal/service"
	"github.com/segmentio/kafka-go"
)

// Package-level handles so the shutdown hooks can close them (Routes runs
// before the server starts; hooks run during graceful shutdown).
var (
	reqCons   *consumer.Consumer
	alertCons *consumer.Consumer
	availCons *consumer.Consumer
	userCons  *consumer.Consumer
	repo      *repository.PostgresRepository
	svc       *service.Service
)

func main() {
	err := serverutil.Run(serverutil.Options{
		ServiceName: "notification-service",
		Routes:      registerRoutes,
		OnStart:     startConsumers,
		ShutdownHooks: []serverutil.ShutdownHook{
			func(context.Context) error {
				var errs []error
				if svc != nil {
					// Anything still deferred is recorded as abandoned by the
					// next start rather than delivered from a dying process.
					svc.Stop()
				}
				for _, c := range []*consumer.Consumer{reqCons, alertCons, availCons, userCons} {
					if c != nil {
						if err := c.Close(); err != nil {
							errs = append(errs, err)
						}
					}
				}
				if repo != nil {
					repo.Close()
				}
				if len(errs) > 0 {
					return fmt.Errorf("close: %v", errs)
				}
				return nil
			},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}

func registerRoutes(mux *http.ServeMux, cfg *sharedconfig.Config, logger *slog.Logger) {
	repo = mustRepo(cfg, logger)

	// The mail transport is the shared one (pkg/mail). MAIL_HOST empty yields a
	// sender that refuses loudly, which is what a deployment without SMTP should
	// look like — and the channel classifies that refusal as permanent, so the
	// log says "not configured" instead of retrying it three times.
	mailer := sharedmail.New(sharedmail.Config{
		Host:     cfg.MailHost,
		Port:     cfg.MailPort,
		User:     cfg.MailUser,
		Password: cfg.MailPassword,
		From:     cfg.MailFrom,
		FromName: mailFromName(cfg.MailFromName, cfg.BrandName),
		TLS:      cfg.MailTLS,
	}, logger)

	svc = service.New(repo,
		[]channels.Channel{
			channels.NewEmail(mailer),
			channels.NewPush(sharedconfig.Getenv("EXPO_PUSH_URL", channels.DefaultPushURL),
				sharedconfig.Getenv("EXPO_ACCESS_TOKEN", "")),
			channels.NewSMS(channels.SMSConfig{
				URL:     sharedconfig.Getenv("SMS_URL", ""),
				Token:   sharedconfig.Getenv("SMS_TOKEN", ""),
				From:    smsSenderID(sharedconfig.Getenv("SMS_FROM", ""), cfg.BrandName),
				Timeout: time.Duration(sharedconfig.GetenvInt("SMS_TIMEOUT_MS", 5000)) * time.Millisecond,
			}, logger),
		},
		service.Config{
			Brand:             cfg.BrandName,
			BaseURL:           cfg.AppBaseURL,
			APIBaseURL:        cfg.APIBaseURL,
			UnsubscribeSecret: unsubscribeSecret(cfg, logger),
			DailyCap:          sharedconfig.GetenvInt("NOTIFICATION_DAILY_CAP", 20),
			Attempts:          sharedconfig.GetenvInt("NOTIFICATION_ATTEMPTS", 3),
			Backoff:           time.Duration(sharedconfig.GetenvInt("NOTIFICATION_BACKOFF_MS", 200)) * time.Millisecond,
			DeferTick:         time.Duration(sharedconfig.GetenvInt("NOTIFICATION_DEFER_TICK_MS", 20000)) * time.Millisecond,
		}, logger)

	// One DLQ per consumer group, each registering the subject of the schema
	// its own poison messages carry — a DLQ nobody can decode is a DLQ nobody
	// reads.
	reqDLQ, reqDLQID := dlq(cfg, logger, "notification-service-dlq", "notification_requested_event")
	alertDLQ, alertDLQID := dlq(cfg, logger, "notification-service-alerts-dlq", "search_alert_matched_event")
	userDLQ, userDLQID := dlq(cfg, logger, "notification-service-users-dlq", "user_event")
	availDLQ, availDLQID := dlq(cfg, logger, "notification-service-listing-available-dlq", "listing_available_event")

	reqCons = consumer.NewRequests(logger, cfg.KafkaBrokers, reqDLQ, reqDLQID, svc)
	alertCons = consumer.NewAlerts(logger, cfg.KafkaBrokers, alertDLQ, alertDLQID, svc)
	availCons = consumer.NewAvailable(logger, cfg.KafkaBrokers, availDLQ, availDLQID, svc)
	userCons = consumer.NewUsers(logger, cfg.KafkaBrokers, userDLQ, userDLQID, svc)

	h := handler.New(svc, handler.Meta{Brand: cfg.BrandName, SiteURL: cfg.AppBaseURL})
	mux.HandleFunc("POST /internal/notify", h.InternalNotify)
	// The unsubscribe link is followed from an inbox, so it is public: the
	// signed token in the URL is the credential.
	mux.HandleFunc("GET /api/v1/notifications/unsubscribe", h.Unsubscribe)
	mux.HandleFunc("POST /api/v1/notifications/unsubscribe", h.Unsubscribe)

	// Personal endpoints re-validate the JWT (the gateway only validates at the
	// edge) so the handler can read the user id from context.
	protected := sharedauth.AuthMiddleware(cfg.JWTSecret)
	mux.Handle("GET /api/v1/me/notification-prefs", protected(http.HandlerFunc(h.Prefs)))
	mux.Handle("PUT /api/v1/me/notification-prefs", protected(http.HandlerFunc(h.SetPrefs)))
	mux.Handle("GET /api/v1/me/devices", protected(http.HandlerFunc(h.Devices)))
	mux.Handle("POST /api/v1/me/devices", protected(http.HandlerFunc(h.RegisterDevice)))
	mux.Handle("DELETE /api/v1/me/devices/{token}", protected(http.HandlerFunc(h.RemoveDevice)))
}

// startConsumers runs the three consumer loops, the deferral drain and the
// retention sweep until shutdown.
func startConsumers(ctx context.Context, cfg *sharedconfig.Config, logger *slog.Logger) error {
	if reqCons == nil || alertCons == nil || availCons == nil || userCons == nil || svc == nil {
		return errors.New("consumers not initialized")
	}
	// A row still `queued` from a previous process is a letter that never went
	// out: say so in the log instead of leaving it looking like it is on its
	// way.
	if n, err := repo.AbandonQueued(ctx); err != nil {
		logger.Error("mark interrupted notifications", "error", err)
	} else if n > 0 {
		logger.Warn("marked interrupted notifications as failed", "count", n)
	}

	go svc.Run(ctx)
	for _, c := range []*consumer.Consumer{reqCons, alertCons, availCons, userCons} {
		c := c
		go func() {
			if err := c.Run(ctx); err != nil && ctx.Err() == nil {
				logger.Error("consumer stopped", "error", err, "topic", c.Topic)
			}
		}()
	}
	go pruneLoop(ctx, logger)
	return nil
}

// pruneLoop deletes log rows past the retention window once a day. The log
// answers "what happened to my letter" for a while, not forever: it records who
// was e-mailed, and that is not an archive to keep.
func pruneLoop(ctx context.Context, logger *slog.Logger) {
	days := sharedconfig.GetenvInt("NOTIFICATION_RETENTION_DAYS", 90)
	if days <= 0 {
		logger.Info("notification log retention disabled")
		return
	}
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := repo.Prune(ctx, time.Now().UTC().AddDate(0, 0, -days))
			if err != nil {
				logger.Error("prune notification log", "error", err)
				continue
			}
			if n > 0 {
				logger.Info("pruned notification log", "rows", n, "older_than_days", days)
			}
		}
	}
}

// dlq registers a DLQ topic's value subject and returns its writer and schema
// id.
func dlq(cfg *sharedconfig.Config, logger *slog.Logger, topic, schemaName string) (sharedkafka.MessageWriter, int32) {
	schemaJSON, err := sharedavro.SchemaJSON(schemaName)
	if err != nil {
		logger.Error("dlq schema", "error", err, "schema", schemaName)
		os.Exit(1)
	}
	id, err := sharedavro.EnsureSubject(cfg.SchemaRegistryURL, topic+"-value", schemaJSON)
	if err != nil {
		logger.Error("dlq subject", "error", err, "topic", topic)
		os.Exit(1)
	}
	return &kafka.Writer{Addr: kafka.TCP(cfg.KafkaBrokers...), Topic: topic}, id
}

// unsubscribeSecret reads the HMAC key for unsubscribe links, falling back to
// the JWT secret so a dev stack works without another variable — loudly, because
// rotating one then invalidates the other's links.
func unsubscribeSecret(cfg *sharedconfig.Config, logger *slog.Logger) string {
	if s := sharedconfig.Getenv("UNSUBSCRIBE_SECRET", ""); s != "" {
		return s
	}
	logger.Warn("UNSUBSCRIBE_SECRET is empty, signing unsubscribe links with JWT_SECRET; " +
		"rotating JWT_SECRET will invalidate the unsubscribe links already in inboxes")
	return cfg.JWTSecret
}

// mailFromName is what the recipient's client shows next to the address: the
// configured display name, or the product's own name.
func mailFromName(configured, brand string) string {
	if configured != "" {
		return configured
	}
	if brand != "" {
		return brand
	}
	return "emptio"
}

// smsSenderID is what a recipient sees as the sender of a text message: an
// alphanumeric ID (most providers cap it at 11 characters) or a number the
// provider allocated. Empty falls back to the product's name, the same way the
// letters' From display name does — the gateway is the thing that knows whether
// the name is acceptable, and it says so with a 4xx that the log records.
func smsSenderID(configured, brand string) string {
	if configured != "" {
		return configured
	}
	if brand != "" {
		return brand
	}
	return "emptio"
}

func mustRepo(cfg *sharedconfig.Config, logger *slog.Logger) *repository.PostgresRepository {
	r, err := repository.NewPostgresRepository(context.Background(), cfg.DatabaseURL)
	if err != nil {
		logger.Error("repository", "error", err)
		os.Exit(1)
	}
	return r
}
