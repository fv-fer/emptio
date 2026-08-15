// Package config loads service configuration from environment variables.
// Defaults work against a local docker-compose stack.
package config

import (
	"os"
	"strings"
)

type Config struct {
	ListenAddr          string
	DatabaseURL         string
	KafkaBrokers        []string
	SchemaRegistryURL   string
	JWTSecret           string
	RedisAddr           string
	MinioEndpoint       string
	MinioAccessKey      string
	MinioSecretKey      string
	MeiliURL            string
	MeiliAPIKey         string
	AuthServiceURL      string
	ListingsServiceURL  string
	SearchServiceURL    string
	MediaServiceURL     string
	MessagingServiceURL string
	TrustServiceURL     string
}

func Load() *Config {
	return &Config{
		ListenAddr:          Getenv("LISTEN_ADDR", ":8080"),
		DatabaseURL:         Getenv("DATABASE_URL", "postgres://emptio:emptio@localhost:5432/emptio?sslmode=disable"),
		KafkaBrokers:        splitCSV(Getenv("KAFKA_BROKERS", "localhost:9092")),
		SchemaRegistryURL:   Getenv("SCHEMA_REGISTRY_URL", "http://localhost:8081"),
		JWTSecret:           Getenv("JWT_SECRET", "dev-secret-change-me"),
		RedisAddr:           Getenv("REDIS_ADDR", "localhost:6379"),
		MinioEndpoint:       Getenv("MINIO_ENDPOINT", "localhost:9000"),
		MinioAccessKey:      Getenv("MINIO_ACCESS_KEY", "emptio"),
		MinioSecretKey:      Getenv("MINIO_SECRET_KEY", "emptio12345"),
		MeiliURL:            Getenv("MEILI_URL", "http://localhost:7700"),
		MeiliAPIKey:         Getenv("MEILI_API_KEY", "emptio"),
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
