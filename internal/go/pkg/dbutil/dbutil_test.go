package dbutil_test

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"

	shareddbutil "github.com/fv-fer/emptio/internal/pkg/dbutil"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestNewPoolInvalidDSN(t *testing.T) {
	_, err := shareddbutil.NewPool(context.Background(), "://bad")
	if err == nil {
		t.Fatal("want error for invalid DSN")
	}
	if !strings.Contains(err.Error(), "new pool") {
		t.Fatalf("want wrapped 'new pool' error, got %v", err)
	}
}

func TestNewPoolPingFailure(t *testing.T) {
	// Port 1 refuses connections instantly; connect_timeout bounds the ping.
	_, err := shareddbutil.NewPool(context.Background(), "postgres://u:p@127.0.0.1:1/db?sslmode=disable&connect_timeout=2")
	if err == nil {
		t.Fatal("want error for unreachable postgres")
	}
	if !strings.Contains(err.Error(), "ping") {
		t.Fatalf("want wrapped 'ping' error, got %v", err)
	}
}

func TestInitSchemaNoQueries(t *testing.T) {
	if err := shareddbutil.InitSchema(context.Background(), nil, nil); err != nil {
		t.Fatalf("InitSchema with no queries = %v, want nil", err)
	}
}

func TestInitSchemaExecFailure(t *testing.T) {
	// A listener that accepts and immediately closes the connection makes
	// every Exec fail without needing a real postgres.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	dsn := fmt.Sprintf("postgres://u:p@%s/db?sslmode=disable&connect_timeout=2", ln.Addr().String())
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer pool.Close()

	err = shareddbutil.InitSchema(context.Background(), pool, []string{"SELECT 1"})
	if err == nil {
		t.Fatal("want error when Exec fails")
	}
	if !strings.Contains(err.Error(), "init schema") {
		t.Fatalf("want wrapped 'init schema' error, got %v", err)
	}
}
