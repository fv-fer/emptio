// Command migrate applies each service's SQL migrations to the database that
// service owns. It is the ONLY thing that changes the schema: services check their
// version and refuse to boot when they are behind (internal/pkg/migrate). Usage is
// in the Makefile; the checksum and locking rules are docs/adr/0006-schema-migrations.md.
package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib" // the database/sql driver goose runs on
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// service is a directory holding migrations and the database those migrations
// build. The directory name is the service's directory under services/.
type service struct {
	Dir string
	DB  string
}

var services = []service{
	{"auth-service", "auth"},
	{"listings", "listings"},
	{"search-service", "search"},
	{"media-service", "media"},
	{"messaging-service", "messaging"},
	{"trust-service", "trust"},
	{"notification-service", "notifications"},
}

// checksumTable records the hash of every applied migration file. goose's own
// version table carries no checksum, so without this an edited migration is
// invisible on a database that already ran it.
const (
	checksumTableName = "schema_migration_checksums"
	checksumTableDDL  = `CREATE TABLE IF NOT EXISTS ` + checksumTableName + ` (
	version    BIGINT PRIMARY KEY,
	checksum   TEXT NOT NULL,
	applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`
)

func main() {
	var (
		root   = flag.String("dir", envOr("MIGRATIONS_DIR", "/migrations"), "root directory holding <service>/0001_init.sql")
		base   = flag.String("base", os.Getenv("DATABASE_BASE_URL"), "server URL without a database, e.g. postgres://emptio:secret@postgres:5432")
		only   = flag.String("service", "", "comma-separated service directories (default: every service)")
		check  = flag.Bool("check", false, "report drift and pending migrations, apply nothing (exit 1 when behind)")
		status = flag.Bool("status", false, "print applied and pending migrations per service, apply nothing")
		down   = flag.Bool("down", false, "roll back the last applied migration (development only)")
	)
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	if *base == "" {
		fail("DATABASE_BASE_URL is not set (or pass -base)")
	}
	selected, err := selectServices(*only)
	if err != nil {
		fail(err.Error())
	}

	ctx := context.Background()
	failures := 0
	for _, svc := range selected {
		outcome, err := run(ctx, log, svc, *root, *base, modes{check: *check, status: *status, down: *down})
		if err != nil {
			// Every service is attempted even after one fails: a broken
			// migration in one database must not hide the state of the others.
			log.Error("service failed", "service", svc.Dir, "database", svc.DB, "error", err)
			failures++
			continue
		}
		fmt.Printf("%-20s %s\n", svc.Dir, outcome)
	}
	if failures > 0 {
		os.Exit(1)
	}
}

type modes struct {
	check, status, down bool
}

func run(ctx context.Context, log *slog.Logger, svc service, root, base string, m modes) (string, error) {
	dir, err := migrationsDir(root, svc)
	if err != nil {
		return "", err
	}
	created, err := ensureDatabase(ctx, base, svc.DB)
	if err != nil {
		return "", err
	}
	if created {
		log.Info("created database", "database", svc.DB)
	}
	dsn, err := dsnFor(base, svc.DB)
	if err != nil {
		return "", err
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", svc.DB, err)
	}
	defer db.Close()
	// One connection: the session locker holds an advisory lock on a specific
	// session, and DDL concurrent with itself is the thing being prevented.
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		return "", fmt.Errorf("connect to %s: %w", svc.DB, err)
	}

	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return "", err
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS(dir),
		goose.WithSessionLocker(locker),
		goose.WithSlog(log),
	)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", dir, err)
	}
	defer func() { _ = provider.Close() }()

	statuses, err := provider.Status(ctx)
	if err != nil {
		return "", err
	}
	applied := map[int64]bool{}
	pending := make([]string, 0, len(statuses))
	for _, st := range statuses {
		if st.State == goose.StateApplied {
			applied[st.Source.Version] = true
			continue
		}
		pending = append(pending, fmt.Sprintf("%04d %s", st.Source.Version, st.Source.Path))
	}

	if err := verifyChecksums(ctx, db, os.DirFS(dir), applied); err != nil {
		return "", err
	}

	switch {
	case m.status:
		return summarise(len(applied), pending), nil
	case m.check:
		if len(pending) > 0 {
			return "", fmt.Errorf("behind: %s", strings.Join(pending, ", "))
		}
		return summarise(len(applied), nil), nil
	case m.down:
		result, err := provider.Down(ctx) // one migration, by design
		if err != nil {
			return "", err
		}
		if result == nil || result.Source == nil {
			return "nothing applied to roll back", nil
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM `+checksumTableName+` WHERE version = $1`, result.Source.Version); err != nil {
			return "", fmt.Errorf("forget checksum %d: %w", result.Source.Version, err)
		}
		return fmt.Sprintf("rolled back %04d %s", result.Source.Version, result.Source.Path), nil
	}

	results, err := provider.Up(ctx)
	if err != nil {
		return "", err
	}
	// Record a checksum for everything now applied, including what was applied
	// before this tool existed: the row's meaning is "this is the file that
	// produced the current schema", and from here on a change is detectable.
	for _, st := range statuses {
		sum, err := checksum(os.DirFS(dir), st.Source.Path)
		if err != nil {
			return "", err
		}
		if _, err := db.ExecContext(ctx,
			`INSERT INTO `+checksumTableName+` (version, checksum) VALUES ($1, $2)
			 ON CONFLICT (version) DO UPDATE SET checksum = EXCLUDED.checksum, applied_at = now()`,
			st.Source.Version, sum); err != nil {
			return "", fmt.Errorf("record checksum %d: %w", st.Source.Version, err)
		}
	}
	return fmt.Sprintf("applied %d, %s", len(results), summarise(len(applied)+len(results), nil)), nil
}

// verifyChecksums compares every applied version with the file that claims it. It
// runs BEFORE anything is applied: a mismatch means the file on disk is not what
// built this database, and applying what follows would build on an unknown shape.
func verifyChecksums(ctx context.Context, db *sql.DB, fsys fs.FS, applied map[int64]bool) error {
	if _, err := db.ExecContext(ctx, checksumTableDDL); err != nil {
		return fmt.Errorf("create %s: %w", checksumTableName, err)
	}
	rows, err := db.QueryContext(ctx, `SELECT version, checksum FROM `+checksumTableName)
	if err != nil {
		return err
	}
	defer rows.Close()
	recorded := map[int64]string{}
	for rows.Next() {
		var version int64
		var sum string
		if err := rows.Scan(&version, &sum); err != nil {
			return err
		}
		recorded[version] = sum
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for version, want := range recorded {
		if !applied[version] {
			// Rolled back outside this tool, or applied and then reverted by
			// hand. Not fatal — the next Up re-applies it and records it again.
			continue
		}
		path, err := pathForVersion(fsys, version)
		if err != nil {
			return err
		}
		got, err := checksum(fsys, path)
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf(
				"%s was applied and has since changed (recorded %s, on disk %s) — an applied migration is immutable; add the next migration instead",
				path, short(want), short(got))
		}
	}
	return nil
}

func pathForVersion(fsys fs.FS, version int64) (string, error) {
	matches, err := fs.Glob(fsys, fmt.Sprintf("%04d_*.sql", version))
	if err != nil {
		return "", err
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("migration %04d: %d files match, want exactly one", version, len(matches))
	}
	return matches[0], nil
}

func checksum(fsys fs.FS, path string) (string, error) {
	content, err := fs.ReadFile(fsys, path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]), nil
}

func summarise(applied int, pending []string) string {
	if len(pending) == 0 {
		return fmt.Sprintf("up to date at %04d", applied)
	}
	return fmt.Sprintf("%d applied, %d pending: %s", applied, len(pending), strings.Join(pending, ", "))
}

// migrationsDir finds a service's migration files. Two layouts are supported on
// purpose: `<root>/<service>/*.sql` (the container) and
// `<root>/<service>/migrations/*.sql` (the repository, so `-dir services` works).
func migrationsDir(root string, svc service) (string, error) {
	for _, candidate := range []string{
		filepath.Join(root, svc.Dir),
		filepath.Join(root, svc.Dir, "migrations"),
	} {
		if info, err := os.Stat(candidate); err != nil || !info.IsDir() {
			continue
		}
		if files, _ := filepath.Glob(filepath.Join(candidate, "*.sql")); len(files) > 0 {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no migrations for %s under %s", svc.Dir, root)
}

// ensureDatabase creates the service's database when it is not there yet: a step
// that needs a human to run `make db` first fails on a fresh volume, which is
// exactly when it matters. The maintenance connection targets database `postgres`.
func ensureDatabase(ctx context.Context, base, database string) (bool, error) {
	dsn, err := dsnFor(base, "postgres")
	if err != nil {
		return false, err
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		return false, fmt.Errorf("open maintenance connection: %w", err)
	}
	defer admin.Close()

	var exists bool
	if err := admin.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, database).Scan(&exists); err != nil {
		return false, fmt.Errorf("look for database %s: %w", database, err)
	}
	if exists {
		return false, nil
	}
	// CREATE DATABASE takes no parameters and cannot run inside a transaction;
	// the name is one of ours (the table above), never user input.
	if _, err := admin.ExecContext(ctx, `CREATE DATABASE "`+database+`"`); err != nil {
		return false, fmt.Errorf("create database %s: %w", database, err)
	}
	return true, nil
}

func dsnFor(base, database string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("DATABASE_BASE_URL is not a URL: %w", err)
	}
	if u.Host == "" {
		return "", errors.New("DATABASE_BASE_URL has no host")
	}
	u.Path = "/" + database
	if u.RawQuery == "" {
		u.RawQuery = "sslmode=disable"
	}
	return u.String(), nil
}

func selectServices(only string) ([]service, error) {
	if strings.TrimSpace(only) == "" {
		return services, nil
	}
	var selected []service
	for _, name := range strings.Split(only, ",") {
		name = strings.TrimSpace(name)
		found := false
		for _, svc := range services {
			if svc.Dir == name {
				selected = append(selected, svc)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown service %q (known: %s)", name, strings.Join(dirs(), " "))
		}
	}
	return selected, nil
}

func dirs() []string {
	names := make([]string, 0, len(services))
	for _, svc := range services {
		names = append(names, svc.Dir)
	}
	return names
}

func short(sum string) string {
	if len(sum) > 12 {
		return sum[:12]
	}
	return sum
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, "migrate: "+message)
	os.Exit(1)
}
