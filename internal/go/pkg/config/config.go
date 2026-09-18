// Package config loads service configuration from environment variables.
// Defaults work against a local docker-compose stack.
package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	ListenAddr        string
	DatabaseURL       string
	KafkaBrokers      []string
	SchemaRegistryURL string
	JWTSecret         string
	RedisAddr         string
	MinioEndpoint     string
	MinioAccessKey    string
	MinioSecretKey    string
	MeiliURL          string
	MeiliAPIKey       string
	// Mail is the SMTP transport for transactional e-mail (verification links,
	// password resets). MAIL_HOST empty means "not configured" — the mailer then
	// refuses loudly instead of silently doing nothing. AppBaseURL is the public
	// site the links in those letters point at.
	MailHost     string
	MailPort     int
	MailUser     string
	MailPassword string
	MailFrom     string
	MailFromName string
	MailTLS      string
	AppBaseURL   string
	// APIBaseURL is the public origin that serves /api/v1 — the gateway. It is a
	// SECOND setting rather than a reuse of AppBaseURL because the two are
	// different hosts in every deployment: the site (emptio.hr) renders pages,
	// the API (api.emptio.hr) answers them, and a link that mixes the two is a
	// link that 404s. The one place it is needed today is the unsubscribe link,
	// which points at a page only the API can serve.
	APIBaseURL string
	// BrandName is the PRODUCT's name — what the letters and their From line say.
	// The web app keeps the same value in front of the browser
	// (frontend/packages/i18n, BRAND_NAME); these two must agree, and each side
	// spells it once.
	BrandName           string
	AuthServiceURL      string
	ListingsServiceURL  string
	SearchServiceURL    string
	MediaServiceURL     string
	MessagingServiceURL string
	TrustServiceURL     string
	// NotificationServiceURL is the 8th service's address (letters, push,
	// preferences). It has no public read surface: what the gateway exposes is
	// the caller's own settings plus a signed unsubscribe link.
	NotificationServiceURL string
	// Vision is OPTIONAL infrastructure: a local model on another machine that
	// looks at a seller's photo and suggests a category (vision/ in this repo is
	// the half that runs there). VISION_URL empty means the feature is off and
	// the title heuristic answers, which is what happens without a GPU.
	VisionURL string
	// VisionToken is the shared secret the model server checks (its --token).
	// Empty means no Authorization header, which is fine on a trusted LAN and
	// wrong on anything else.
	VisionToken string
	// VisionTimeoutMS bounds one call. A timeout is a heuristic answer, never an
	// error the seller sees.
	VisionTimeoutMS int
	// VisionMinConfidence is the bar a vision answer has to clear to beat the
	// title heuristic: a wrong suggestion is worse than none, because accepting
	// it is one click.
	VisionMinConfidence float64
}

func Load() *Config {
	return &Config{
		ListenAddr:        Getenv("LISTEN_ADDR", ":8080"),
		DatabaseURL:       Getenv("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/emptio?sslmode=disable"),
		KafkaBrokers:      splitCSV(Getenv("KAFKA_BROKERS", "localhost:9092")),
		SchemaRegistryURL: Getenv("SCHEMA_REGISTRY_URL", "http://localhost:8081"),
		JWTSecret:         Getenv("JWT_SECRET", "dev-secret-change-me"),
		RedisAddr:         Getenv("REDIS_ADDR", "localhost:6379"),
		MinioEndpoint:     Getenv("MINIO_ENDPOINT", "localhost:9000"),
		MinioAccessKey:    Getenv("MINIO_ACCESS_KEY", "emptio"),
		MinioSecretKey:    Getenv("MINIO_SECRET_KEY", "emptio12345"),
		MeiliURL:          Getenv("MEILI_URL", "http://localhost:7700"),
		MeiliAPIKey:       Getenv("MEILI_API_KEY", "emptio"),
		MailHost:          Getenv("MAIL_HOST", ""),
		MailPort:          GetenvInt("MAIL_PORT", 587),
		MailUser:          Getenv("MAIL_USER", ""),
		MailPassword:      Getenv("MAIL_PASSWORD", ""),
		MailFrom:          Getenv("MAIL_FROM", "no-reply@emptio.local"),
		// Empty means "the product's name" (BRAND_NAME), which is what a
		// deployment wants unless it deliberately sends under another one.
		MailFromName:        Getenv("MAIL_FROM_NAME", ""),
		MailTLS:             Getenv("MAIL_TLS", "starttls"),
		AppBaseURL:          Getenv("APP_BASE_URL", "http://localhost:3000"),
		APIBaseURL:          Getenv("API_BASE_URL", "http://localhost:8080"),
		BrandName:           Getenv("BRAND_NAME", "emptio"),
		AuthServiceURL:      Getenv("AUTH_SERVICE_URL", "http://auth-service:8080"),
		ListingsServiceURL:  Getenv("LISTINGS_SERVICE_URL", "http://listings:8080"),
		SearchServiceURL:    Getenv("SEARCH_SERVICE_URL", "http://search-service:8080"),
		MediaServiceURL:     Getenv("MEDIA_SERVICE_URL", "http://media-service:8080"),
		MessagingServiceURL: Getenv("MESSAGING_SERVICE_URL", "http://messaging-service:8080"),
		TrustServiceURL:     Getenv("TRUST_SERVICE_URL", "http://trust-service:8080"),

		NotificationServiceURL: Getenv("NOTIFICATION_SERVICE_URL", "http://notification-service:8080"),

		VisionURL:           Getenv("VISION_URL", ""),
		VisionToken:         Getenv("VISION_TOKEN", ""),
		VisionTimeoutMS:     GetenvInt("VISION_TIMEOUT_MS", 2500),
		VisionMinConfidence: GetenvFloat("VISION_MIN_CONFIDENCE", 0.55),
	}
}

// Getenv returns the env var value or def when unset/empty.
func Getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// GetenvInt reads a numeric setting, falling back to def when it is unset or
// unparseable (a typo in MAIL_PORT must not take a service down at boot).
func GetenvInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// GetenvFloat reads a float setting, falling back to def when it is unset or
// unparseable (a comma instead of a dot in VISION_MIN_CONFIDENCE must not take
// a service down at boot).
func GetenvFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
