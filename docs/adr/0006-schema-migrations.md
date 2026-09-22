# 6. The schema is a migration series, applied by one tool, never by a service

- **Status:** Accepted
- **Date:** 2026-09-22
- **Related:** [0001](0001-one-database-per-service.md), [0002](0002-kafka-avro-confluent-wire-format.md)

## Context

Every service used to build its own schema at start: `NewPostgresRepository`
called `initSchema`, a Go slice of `CREATE TABLE IF NOT EXISTS` statements
followed by `ALTER TABLE ... ADD COLUMN IF NOT EXISTS` for every change since.
It worked, and it hid three problems.

1. **The slice was a diff log, not a schema.** `CREATE TABLE listings` declared
   the pre-lifecycle shape and **twenty-two `ALTER`s** followed it — the whole
   six-state lifecycle, the pin columns, and a `condition` column the `CREATE`
   already declared, written twice. Reading the most important table in the
   platform meant reconstructing its final shape in your head.
2. **Every replica mutated the schema on every start.** A rolling deploy had
   several processes racing the same DDL, and the application needed DDL rights
   to serve traffic.
3. **Nothing recorded what shape a database was in.** "Did this environment get
   that change?" had no answer, and a `DROP CONSTRAINT`/`ADD CONSTRAINT` pair
   (the one change that cannot be written `IF NOT EXISTS`) made it worse: a
   database that already existed kept the constraint it was created with.

The data is mock and the platform is not deployed, so the baseline could be
rewritten rather than migrated. **That window closes on the first real
deployment and never reopens.**

## Decision

- **One migration directory per service**: `services/<svc>/migrations/0001_init.sql`,
  embedded in the binary with `//go:embed` so a service can tell whether the
  database it was pointed at is the shape it expects.
- **`0001_init` is the final schema, written once** — every `ALTER` folded back
  into the `CREATE TABLE` it was amending, every constraint inline and
  name-preserving, tables in foreign-key dependency order.
- **`internal/go/cmd/migrate` is the only thing that changes a schema**
  (`make migrate`, run by the one-shot `migrate` container). It uses
  [goose](https://github.com/pressly/goose) with a Postgres session advisory
  lock, creates a missing database, and applies each service's migrations to the
  database that service owns. Every container that owns a database declares
  `depends_on: migrate: condition: service_completed_successfully`.
- **A service refuses to start when it is behind.** `migrate.Verify`
  (`internal/pkg/migrate`) compares the highest embedded migration with what the
  database has applied and fails with the command to run. A service that starts
  against a schema it does not understand is worse than one that does not start.
- **An applied migration is immutable.** goose records versions but no
  checksums, so the tool records a SHA-256 per applied file in
  `schema_migration_checksums` and refuses to run when a file changed after it
  was applied. The promise in the original plan ("checksums built in") was
  wrong about goose; this closes it.
- **Forward-only in production.** The `-- +goose Down` half is written and
  tested in dev; a production rollback is "deploy the previous image and add a
  forward fix", because a rollback that drops a column destroys the data written
  since.
- **The repository tests run against migrated databases**, one per service, and
  CI builds them from nothing: an empty server, every migration, then the
  suites. That is the only check that catches a migration which drops something
  the code still reads.

## Consequences

- **The schema is readable.** `services/listings/migrations/0001_init.sql` is the
  listings schema, top to bottom, in the order the columns matter.
- **A service needs no DDL rights**, and a rolling deploy cannot race itself.
- **`make migrate` is part of every deployment**, and `make up` runs it before
  any service starts. Forgetting it is not silent: services refuse to start and
  name the command.
- **A schema change is a file, not an edit to Go.** Adding a column means
  `make migrate-new SVC=listings NAME=add_foo`, writing the `Up` half, and
  running `make migrate`. The alternative — editing `initSchema` — no longer
  exists, which is the point.
- **The dev databases had to be rebuilt once** (`make db-reset`), because a
  database that already has the tables cannot have `0001_init` applied to it.
  This is why the baseline could be a rewrite at all.
- **`go.mod` grew.** goose v3.26 is a direct dependency of the shared module: it
  pulls three small helpers and patch-level bumps of `golang.org/x/*`. It is
  compiled only into the migrate tool — `go list -deps ./cmd/migrate` contains
  no database driver other than pgx, and services compile none of it.
- **Repository tests need a migrated database.** They used to get their schema
  from the constructor; now they get it from the migration, one database per
  service (which also ended the older habit of every suite running against the
  listings database and leaving its indexes there).

## Alternatives considered

- **Keep `initSchema`, add only a version number.** Rejected: it keeps the diff
  log, the boot-time DDL race and the DDL privileges, and buys nothing.
- **A hand-rolled runner (~120 lines: `schema_migrations` + embedded files +
  `pg_advisory_lock`).** Tempting in a repository that dislikes dependencies, and
  it would put versions and checksums in one table instead of two. Rejected
  because goose's file parsing, ordering, transaction handling and status output
  are the parts worth not owning — but it remains the fallback if the
  dependency ever becomes a problem.
- **golang-migrate.** Equivalent capability; needs a CLI or an `iofs` driver
  bolted on, and its checksum behaviour is the same.
- **Atlas (declarative diffing).** Excellent later, when there are real
  environments to diff against; it wants a dev database and adds a second source
  of truth today.
- **Services migrating themselves at start** (the original plan's C3). Rejected
  on review: it re-introduces the boot-time race and the DDL privilege, and it
  makes "who changed the schema?" a question about whichever replica started
  first. `Verify` + a one-shot is the same convenience without either.
