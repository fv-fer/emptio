# Runbook — schema migrations

The rules behind this are in [ADR 0006](../adr/0006-schema-migrations.md). This
is the operational half: what to run, in what order, and what to do when it goes
wrong.

## What the system does on its own

`make up` builds and starts a one-shot **`migrate` container** before any service
starts (`depends_on: service_completed_successfully`). It:

1. creates a missing database (a fresh volume needs no `make db` first),
2. takes a Postgres **session advisory lock**, so two runs cannot interleave,
3. verifies the **checksum** of every already-applied migration file and refuses
   to continue if one changed,
4. applies the pending files in order, recording the version and checksum.

Every service then **verifies** that the database has at least the version its
binary embeds, and refuses to start otherwise:

```
database is behind: migration 0001 applied, 0002 is required — run `make migrate`
```

That message is not a bug. It means the schema was changed while the stack was
running, or a binary newer than the database was deployed.

## Everyday commands

```bash
make migrate                 # apply everything, all services (idempotent)
make migrate SVC=listings    # --service, if the tool accepts it; otherwise run all
make migrate-status          # applied vs pending, applies nothing
make migrate-new SVC=listings NAME=add_foo   # create 0002_add_foo.sql
make migrate-down SVC=listings               # roll back the LAST migration (dev only)
make db-reset                # drop THIS repository's volumes, then up + seeds
```

## Deploying a migration

The order matters, and it is the same in dev and in production:

1. **Merge the migration and the code that needs it together.** A migration
   alone is fine (old code ignores a new nullable column); code alone is not.
2. **Apply the schema first**, then roll the services:
   ```bash
   DATABASE_BASE_URL=postgres://user:pass@host:5432 go run ./internal/go/cmd/migrate -dir services
   ```
   (That is exactly what the container does; `make migrate` runs it in compose.)
3. **Watch the services start.** A service that refuses to start names the
   command to run and the version it needs.
4. **Verify** with `make migrate-status`: every service reports `up to date`.

## Writing one

- `make migrate-new SVC=listings NAME=add_foo` writes
  `services/listings/migrations/0002_add_foo.sql` with an empty `Up` and `Down`.
- Write the `Up` half; write the `Down` half too (it is what forces you to think
  about reversal), even though production never uses it.
- **One migration per PR**, named for the change, so the deployment log reads as
  a history of the schema.

## Rules that exist because they were learned

- **An applied migration is immutable.** Editing one changes a file that has
  already produced a schema somewhere; the tool detects it and stops. Add the
  next migration instead.
- **Assume the table is in use.** `ADD COLUMN` with a non-null default rewrites
  the table (or takes a lock, depending on the version); `CREATE INDEX` needs
  `CONCURRENTLY` on a live table, and `CONCURRENTLY` cannot run inside a
  transaction (`-- +goose NO TRANSACTION`).
- **A `CHECK` constraint cannot be altered in place** — it is part of the table
  definition. Widening one is `DROP CONSTRAINT` + `ADD CONSTRAINT` in a
  migration.
- **Expand, then contract** for a rename or a retype: add the new column,
  backfill, ship code that writes both, switch reads, drop the old — each step its
  own migration, each step deployable alone.
- **Forward-only in production.** A rollback that drops a column destroys the
  data written since; the production rollback is "deploy the previous image and
  add a forward fix".

## When it goes wrong

| Symptom | Cause | What to do |
|---|---|---|
| `database schema is unversioned (no goose_db_version table)` | the database predates migrations, or was created by hand | `make migrate` — but if the tables already exist, this database needs a rebuild (`make db-reset` in dev; restore + replay in production) |
| `0001_init.sql was applied and has since changed` | somebody edited an applied migration | restore the file from git, or, if the change was intentional and unreleased, add it as `0002_…` |
| a service restart-loops with `database is behind` | the migrate container did not run (or failed) | `docker compose logs migrate`, then `make migrate` |
| `partial migration error` | a statement failed mid-file | the file is transactional: nothing from it was recorded. Fix the SQL, then re-run. If the failure was a lock timeout, re-run when the table is quieter |
| two migrations applied at once | a manual run raced the container | impossible in practice (advisory lock); if you see it, `make migrate-status` on every service and reconcile before continuing |

## What production still needs

Honest gaps, so nobody assumes they are done:

- **No backup or restore procedure exists yet** — `pg_dump` per database is the
  starting point, and the rule "a backup nobody has restored is a hope" applies.
- **No hosted migration step in CI/CD** — the `migrate` container is the unit;
  whatever deploys must run it before the services, exactly as `make up` does.
- **No automated drift check between environments** — `docs/data.md` is generated
  from the migrations and checked in CI, but nothing yet compares a live database
  with the migration series.
