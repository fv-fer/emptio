package config_test

import (
	"reflect"
	"testing"

	sharedconfig "github.com/fv-fer/emptio/internal/pkg/config"
)

var envKeys = []string{
	"LISTEN_ADDR", "DATABASE_URL", "KAFKA_BROKERS", "SCHEMA_REGISTRY_URL",
	"JWT_SECRET", "REDIS_ADDR", "MINIO_ENDPOINT", "MINIO_ACCESS_KEY",
	"MINIO_SECRET_KEY", "MEILI_URL", "MEILI_API_KEY", "AUTH_SERVICE_URL",
	"LISTINGS_SERVICE_URL", "SEARCH_SERVICE_URL", "MEDIA_SERVICE_URL",
	"MESSAGING_SERVICE_URL", "TRUST_SERVICE_URL",
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range envKeys {
		t.Setenv(k, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)

	cfg := sharedconfig.Load()
	cases := []struct {
		name string
		got  any
		want any
	}{
		{"ListenAddr", cfg.ListenAddr, ":8080"},
		{"DatabaseURL", cfg.DatabaseURL, "postgres://emptio:emptio@localhost:5432/emptio?sslmode=disable"},
		{"SchemaRegistryURL", cfg.SchemaRegistryURL, "http://localhost:8081"},
		{"JWTSecret", cfg.JWTSecret, "dev-secret-change-me"},
		{"RedisAddr", cfg.RedisAddr, "localhost:6379"},
		{"MinioEndpoint", cfg.MinioEndpoint, "localhost:9000"},
		{"MinioAccessKey", cfg.MinioAccessKey, "emptio"},
		{"MinioSecretKey", cfg.MinioSecretKey, "emptio12345"},
		{"MeiliURL", cfg.MeiliURL, "http://localhost:7700"},
		{"MeiliAPIKey", cfg.MeiliAPIKey, "emptio"},
		{"AuthServiceURL", cfg.AuthServiceURL, "http://auth-service:8080"},
		{"ListingsServiceURL", cfg.ListingsServiceURL, "http://listings:8080"},
		{"SearchServiceURL", cfg.SearchServiceURL, "http://search-service:8080"},
		{"MediaServiceURL", cfg.MediaServiceURL, "http://media-service:8080"},
		{"MessagingServiceURL", cfg.MessagingServiceURL, "http://messaging-service:8080"},
		{"TrustServiceURL", cfg.TrustServiceURL, "http://trust-service:8080"},
	}
	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}

	if want := []string{"localhost:9092"}; !reflect.DeepEqual(cfg.KafkaBrokers, want) {
		t.Errorf("KafkaBrokers = %v, want %v", cfg.KafkaBrokers, want)
	}
}

func TestLoadOverrides(t *testing.T) {
	for _, k := range envKeys {
		t.Setenv(k, "ov-"+k)
	}

	cfg := sharedconfig.Load()
	for _, k := range envKeys {
		want := "ov-" + k
		var got string
		switch k {
		case "KAFKA_BROKERS":
			got = cfg.KafkaBrokers[0]
		case "LISTEN_ADDR":
			got = cfg.ListenAddr
		case "DATABASE_URL":
			got = cfg.DatabaseURL
		case "SCHEMA_REGISTRY_URL":
			got = cfg.SchemaRegistryURL
		case "JWT_SECRET":
			got = cfg.JWTSecret
		case "REDIS_ADDR":
			got = cfg.RedisAddr
		case "MINIO_ENDPOINT":
			got = cfg.MinioEndpoint
		case "MINIO_ACCESS_KEY":
			got = cfg.MinioAccessKey
		case "MINIO_SECRET_KEY":
			got = cfg.MinioSecretKey
		case "MEILI_URL":
			got = cfg.MeiliURL
		case "MEILI_API_KEY":
			got = cfg.MeiliAPIKey
		case "AUTH_SERVICE_URL":
			got = cfg.AuthServiceURL
		case "LISTINGS_SERVICE_URL":
			got = cfg.ListingsServiceURL
		case "SEARCH_SERVICE_URL":
			got = cfg.SearchServiceURL
		case "MEDIA_SERVICE_URL":
			got = cfg.MediaServiceURL
		case "MESSAGING_SERVICE_URL":
			got = cfg.MessagingServiceURL
		case "TRUST_SERVICE_URL":
			got = cfg.TrustServiceURL
		}
		if got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if len(cfg.KafkaBrokers) != 1 {
		t.Fatalf("KafkaBrokers = %v, want 1 element", cfg.KafkaBrokers)
	}
}

func TestLoadSplitsKafkaBrokers(t *testing.T) {
	clearEnv(t)
	t.Setenv("KAFKA_BROKERS", "a:9092, b:9092, ,c:9092")

	cfg := sharedconfig.Load()
	want := []string{"a:9092", "b:9092", "c:9092"}
	if !reflect.DeepEqual(cfg.KafkaBrokers, want) {
		t.Fatalf("KafkaBrokers = %v, want %v", cfg.KafkaBrokers, want)
	}
}

func TestGetenv(t *testing.T) {
	t.Setenv("EMPTIO_TEST_VAR", "set")
	if got := sharedconfig.Getenv("EMPTIO_TEST_VAR", "def"); got != "set" {
		t.Errorf("Getenv set = %q, want %q", got, "set")
	}
	t.Setenv("EMPTIO_TEST_VAR", "")
	if got := sharedconfig.Getenv("EMPTIO_TEST_VAR", "def"); got != "def" {
		t.Errorf("Getenv empty = %q, want %q", got, "def")
	}
	t.Setenv("EMPTIO_TEST_ABSENT", "")
	if got := sharedconfig.Getenv("EMPTIO_TEST_ABSENT", "def"); got != "def" {
		t.Errorf("Getenv absent = %q, want %q", got, "def")
	}
}
