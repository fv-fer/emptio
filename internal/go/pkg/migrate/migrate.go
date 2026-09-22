// Package migrate answers one question at process start: is the database in front
// of me the shape this binary expects? It deliberately does NOT apply migrations —
// a replica that alters tables on start races the same DDL on every rolling deploy
// and needs DDL rights to serve traffic. See docs/adr/0006-schema-migrations.md.
package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// versionTable is where the migration tool (github.com/pressly/goose, run by
// cmd/migrate) records what it applied. This is the ONE place that knows the name:
// a rename fails loudly, every service naming `make migrate`, rather than silently.
const versionTable = "goose_db_version"

// Latest returns the highest migration version in fsys. Migration files are
// named `<version>_<description>.sql` (0001_init.sql); the same convention the
// tool applies them by.
func Latest(fsys fs.FS) (int64, error) {
	entries, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return 0, fmt.Errorf("list migrations: %w", err)
	}
	var latest int64
	for _, name := range entries {
		base := strings.TrimSuffix(path.Base(name), ".sql")
		version, _, found := strings.Cut(base, "_")
		if !found {
			return 0, fmt.Errorf("migration %q is not named <version>_<description>.sql", name)
		}
		n, err := strconv.ParseInt(version, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("migration %q has an unreadable version: %w", name, err)
		}
		if n > latest {
			latest = n
		}
	}
	if latest == 0 {
		return 0, errors.New("no migrations embedded — the binary was built without services/<svc>/migrations")
	}
	return latest, nil
}

// Verify fails when the database has not had every embedded migration applied.
// A database with no migration table at all is not "fine": it is a database
// nobody has migrated, which is the same failure one step earlier.
func Verify(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) error {
	latest, err := Latest(fsys)
	if err != nil {
		return err
	}
	var applied int64
	err = pool.QueryRow(ctx,
		`SELECT COALESCE(MAX(version_id), 0) FROM `+versionTable+` WHERE is_applied`).Scan(&applied)
	if err != nil {
		return fmt.Errorf("database schema is unversioned (no %s table): run `make migrate`", versionTable)
	}
	if applied < latest {
		return fmt.Errorf(
			"database is behind: migration %04d applied, %04d is required — run `make migrate`",
			applied, latest)
	}
	return nil
}
