package redis_test

import (
	"strings"
	"testing"

	sharedredis "github.com/fv-fer/emptio/internal/pkg/redis"
)

func TestNewClientEmptyAddr(t *testing.T) {
	_, err := sharedredis.NewClient("", "")
	if err == nil {
		t.Fatal("want error for empty addr")
	}
	if !strings.Contains(err.Error(), "addr is empty") {
		t.Fatalf("err = %v, want 'addr is empty'", err)
	}
}

func TestNewClientPingFailure(t *testing.T) {
	// Port 1 refuses connections instantly; NewClient bounds the ping at 3s.
	_, err := sharedredis.NewClient("127.0.0.1:1", "")
	if err == nil {
		t.Fatal("want error for unreachable redis")
	}
	if !strings.Contains(err.Error(), "redis ping") {
		t.Fatalf("err = %v, want wrapped 'redis ping' error", err)
	}
}
