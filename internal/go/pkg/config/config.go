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
		BrandName:           Getenv("BRAND_NAME", "emptio"),
		AuthServiceURL:      Getenv("AUTH_SERVICE_URL", "http://auth-service:8080"),
		ListingsServiceURL:  Getenv("LISTINGS_SERVICE_URL", "http://listings:8080"),
		SearchServiceURL:    Getenv("SEARCH_SERVICE_URL", "http://search-service:8080"),
		MediaServiceURL:     Getenv("MEDIA_SERVICE_URL", "http://media-service:8080"),
		MessagingServiceURL: Getenv("MESSAGING_SERVICE_URL", "http://messaging-service:8080"),
		TrustServiceURL:     Getenv("TRUST_SERVICE_URL", "http://trust-service:8080"),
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
