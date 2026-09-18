// Command auth-service runs the auth HTTP service.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"

	sharedauth "github.com/fv-fer/emptio/internal/pkg/auth"
	sharedavro "github.com/fv-fer/emptio/internal/pkg/avro"
	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
	"github.com/fv-fer/emptio/internal/pkg/serverutil"
	"github.com/fv-fer/emptio/services/auth-service/internal/consumer"
	"github.com/fv-fer/emptio/services/auth-service/internal/handler"
	"github.com/fv-fer/emptio/services/auth-service/internal/oauth"
	"github.com/fv-fer/emptio/services/auth-service/internal/publisher"
	"github.com/fv-fer/emptio/services/auth-service/internal/repository"
	"github.com/fv-fer/emptio/services/auth-service/internal/service"
	"github.com/segmentio/kafka-go"
)

// Package-level handles so shutdown hooks can close them (Routes runs before
// the server starts; hooks run during graceful shutdown).
var (
	repo *repository.PostgresRepository
	pub  *publisher.Publisher
	cons *consumer.Consumer
)

// authServiceDLQTopic is the DLQ for every consumer this service runs. The
// Makefile's TOPICS already creates it (topics are not auto-created).
const authServiceDLQTopic = "auth-service-dlq"

// brandName is the name the letters are signed with. It comes from
// configuration (BRAND_NAME) rather than from a constant because the product's
// name is a deployment decision — see
// docs/plans/reporting-unread-email-and-brand.md §5, and note that the web app
// keeps the same value in frontend/packages/i18n (BRAND_NAME). It defaults to the
// project's name until that decision lands.
//
// The name travels to notification-service inside each request, so the letters
// this service asks for say what this deployment says. The From display name
// (MAIL_FROM_NAME) belongs to notification-service, which is the service that
// actually speaks SMTP now.
func brandName() string { return sharedconfig.Getenv("BRAND_NAME", "emptio") }

func main() {
	err := serverutil.Run(serverutil.Options{
		ServiceName: "auth-service",
		Routes:      registerRoutes,
		OnStart:     startConsumer,
		ShutdownHooks: []serverutil.ShutdownHook{
			func(context.Context) error {
				if repo != nil {
					repo.Close()
				}
				return nil
			},
			func(context.Context) error {
				if pub != nil {
					pub.Close()
				}
				return nil
			},
			func(context.Context) error {
				if cons != nil {
					return cons.Close()
				}
				return nil
			},
		},
	})
	if err != nil {
		os.Exit(1)
	}
}

func registerRoutes(mux *http.ServeMux, cfg *sharedconfig.Config, logger *slog.Logger) {
	ctx := context.Background()

	r, err := repository.NewPostgresRepository(ctx, sharedconfig.Getenv("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/auth?sslmode=disable"))
	if err != nil {
		logger.Error("repository init", "error", err)
		os.Exit(1)
	}
	repo = r

	p, err := publisher.New(cfg.KafkaBrokers, cfg.SchemaRegistryURL)
	if err != nil {
		logger.Error("publisher init", "error", err)
		os.Exit(1)
	}
	pub = p

	// Transactional e-mail is no longer sent from here: this service mints the
	// token, builds the link, and publishes notifications.requested. The
	// rendering, the SMTP transport, the retries and the delivery log live in
	// notification-service (docs/plans/notifications-saved-searches-and-vision.md §1).
	svc := service.New(service.Deps{
		Repo: repo,
		Pub:  pub,
		Verifier: oauth.NewVerifier(oauth.Config{
			GoogleClientID:    sharedconfig.Getenv("GOOGLE_CLIENT_ID", ""),
			FacebookAppID:     sharedconfig.Getenv("FACEBOOK_APP_ID", ""),
			FacebookAppSecret: sharedconfig.Getenv("FACEBOOK_APP_SECRET", ""),
		}),
		// Notifier publishes the letter request; it takes the brand (what the
		// signature says) and APP_BASE_URL (where the links point).
		Notifier:    publisher.NewNotifier(pub, brandName(), cfg.AppBaseURL, logger),
		Logger:      logger,
		JWTSecret:   cfg.JWTSecret,
		AdminEmails: sharedconfig.Getenv("ADMIN_EMAILS", ""),
	})

	// Verified-sales consumer: listings publishes one sales.confirmed per buyer
	// confirmation, this service projects it into verified_sales (distinct
	// buyers per seller). Poison messages are re-wrapped with the
	// sale-confirmed schema, so register the DLQ subject under that schema and
	// a DLQ record stays decodable by console tooling.
	dlqSchemaJSON, err := sharedavro.SchemaJSON("sale_confirmed_event")
	if err != nil {
		logger.Error("dlq schema", "error", err)
		os.Exit(1)
	}
	dlqSchemaID, err := sharedavro.EnsureSubject(cfg.SchemaRegistryURL, authServiceDLQTopic+"-value", dlqSchemaJSON)
	if err != nil {
		logger.Error("dlq subject", "error", err)
		os.Exit(1)
	}
	dlqWriter := &kafka.Writer{
		Addr:  kafka.TCP(cfg.KafkaBrokers...),
		Topic: authServiceDLQTopic,
	}
	cons = consumer.New(logger, cfg.KafkaBrokers, dlqWriter, dlqSchemaID, repo)

	h := handler.New(svc)

	// Public routes.
	mux.HandleFunc("POST /api/v1/auth/register", h.Register)
	mux.HandleFunc("POST /api/v1/auth/login", h.Login)
	mux.HandleFunc("POST /api/v1/auth/oauth", h.OAuth)
	mux.HandleFunc("POST /api/v1/auth/refresh", h.Refresh)
	// E-mail you can trust. verify-email, password/forgot, password/reset and
	// email/confirm are PUBLIC: the link mailed to the address is the
	// credential, and the person following it may well be signed out (that is
	// the whole point of a reset).
	mux.HandleFunc("POST /api/v1/auth/verify-email", h.VerifyEmail)
	mux.HandleFunc("POST /api/v1/auth/password/forgot", h.ForgotPassword)
	mux.HandleFunc("POST /api/v1/auth/password/reset", h.ResetPassword)
	mux.HandleFunc("POST /api/v1/auth/email/confirm", h.ConfirmEmailChange)
	// The public seller card behind "Prikaži broj" on a listing page. No session
	// on purpose: the whole point is that a stranger can call about an ad. The
	// number only appears when the seller published it, so this route cannot
	// leak one they hid.
	mux.HandleFunc("GET /api/v1/sellers/{id}", h.SellerProfile)

	// Protected routes (JWT access token required). The gateway proxies
	// /api/v1/auth/ as a public catch-all, so each of these applies the auth
	// middleware itself — exactly like /me always has.
	authMw := sharedauth.AuthMiddleware(cfg.JWTSecret)
	mux.Handle("GET /api/v1/auth/me", authMw(http.HandlerFunc(h.Me)))
	mux.Handle("PATCH /api/v1/auth/me", authMw(http.HandlerFunc(h.UpdateMe)))
	mux.Handle("POST /api/v1/auth/password", authMw(http.HandlerFunc(h.ChangePassword)))
	mux.Handle("POST /api/v1/auth/verify-email/resend", authMw(http.HandlerFunc(h.ResendVerification)))
	mux.Handle("PATCH /api/v1/auth/email", authMw(http.HandlerFunc(h.RequestEmailChange)))
	// The phone code is JWT-only, unlike the e-mail flows: a code is asked for by
	// somebody who is already signed in, and there is no address here to be an
	// oracle about. The verification PROCESS lives in this service — the code, its
	// hash, its lifetime and its attempt limit; the SMS that carries it belongs to
	// notification-service, like every other message.
	mux.Handle("POST /api/v1/auth/phone/request", authMw(http.HandlerFunc(h.RequestPhoneCode)))
	mux.Handle("POST /api/v1/auth/phone/verify", authMw(http.HandlerFunc(h.VerifyPhoneCode)))
	mux.Handle("POST /api/v1/auth/providers/{provider}/link", authMw(http.HandlerFunc(h.LinkProvider)))
	mux.Handle("DELETE /api/v1/auth/providers/{provider}", authMw(http.HandlerFunc(h.UnlinkProvider)))
}

// startConsumer runs the sales.confirmed loop in a goroutine until shutdown —
// the same shape as search-service's OnStart. The projection is filled from
// the first offset of the auth-service group, so a fresh deployment counts the
// confirmations that already happened instead of starting every seller at 0.
func startConsumer(ctx context.Context, _ *sharedconfig.Config, logger *slog.Logger) error {
	if cons == nil {
		return errors.New("consumer not initialized")
	}
	go func() {
		if err := cons.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("consumer stopped", "error", err)
		}
	}()
	return nil
}
