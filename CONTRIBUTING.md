# Contributing

Thanks for helping with emptio! This project is licensed under the
[PolyForm Noncommercial License 1.0.0](LICENSE) — contributions are welcome,
but the project itself stays noncommercial. By contributing you agree to the
terms below.

## What you can do

- Open issues for bugs, questions and feature ideas.
- Fork the repo and send pull requests with fixes or improvements.
- By submitting a contribution (issue content, pull request, or code), you
  grant the project owner a perpetual, worldwide, royalty-free, non-exclusive
  license to use and incorporate it into the project under the project's
  license terms. (GitHub's Terms of Service already cover this for PRs; this
  just makes it explicit.)

## What you cannot do

- Use the project commercially — for example selling it, or using it to
  build a commercial product or service. Noncommercial, personal, research,
  educational and hobby use is fine (see the license for the full list).
- Relicense or sublicense the code to third parties.

## Getting started

```bash
make setup    # first boot: infra -> dbs/topics -> migrations -> services -> seeds
make up       # rebuild + start everything (runs the migrations first)
make test     # unit/black-box suites — no infra needed
make test-repo  # repository tests against real Postgres (requires make up)
```

Read `AGENTS.md` first — it documents conventions, architecture decisions and
pitfalls. It is the source of truth for how this repo is structured.
`docs/architecture.md` is the map of the system, and `docs/adr/` is why it is
built this way.

## Branches and commits

- **Branch off `main`**, one piece of work per branch, named for the area:
  `feat/listing-saving-reservations`, `fix/heart-count-race`.
- **Conventional Commits** (`feat(listings): …`, `fix(web): …`, `perf(kafka): …`,
  `docs(adr): …`), because the changelog is generated from them and a reviewer
  reads the log before the diff.
- **The subject says what changed and why it matters**, not which files moved:
  `perf(kafka): flush publishes in 25ms, not kafka-go's default second` is the
  register; `updated kafka.go` is not.
- **Small commits, one area each.** A refactor that moves 3,500 lines is
  unreviewable in one commit and fine in twenty of 150 lines. Moves, renames and
  behaviour changes never share a commit.
- **Never commit** `docs/plans/` (gitignored on purpose: working notes, deleted
  when the work lands), `.env`, `seed/**/*.json`,
  `internal/go/pkg/avro/schemas/*.avsc`, `bin/` or `maps/data/`.

## Pull request checklist

- Run `gofmt -w` on changed Go files; CI fails on unformatted code.
- `go build ./... && go vet ./...` and `go test ./tests/... -count=1` in each
  changed module (`internal/go` uses `go test ./...`).
- `make check-nouns check-layers` — the two structural rules (a file per noun,
  no import across a layer boundary).
- Schema change? It is a migration file (`make migrate-new SVC=… NAME=…`), never
  an edit to Go, and never an edit to an already-applied migration.
- Frontend changes: keep the monorepo layout (`frontend/packages/*` for shared
  code, `frontend/apps/web` / `frontend/apps/mobile` for apps) and run
  `pnpm install && pnpm dev:web` for local checks.
- UI copy is Croatian; no em-dashes (use – or ·).
- Keep commits focused; a PR that fixes one thing is easier to review.
- Reference the issue number in the PR description when there is one.
- Say **what you did to check it**. That is what a reviewer reads second, after
  the diff, and it is what makes a review fast.

CI (`.github/workflows/ci.yml`) runs, on every push and PR:

| Job | What it proves |
|---|---|
| `gofmt` | formatting, and that `make gen-schemas` leaves no diff |
| `build-vet-test` | every module builds, vets and tests — no infra needed |
| `migrate-and-repository-tests` | an EMPTY Postgres, every migration applied, then the repository suites against **one database per service** |
| `lint` | `staticcheck`, `deadcode -test` (no unreachable exported function), `check-nouns`, `check-layers` |

## The testing layers, and which one a change needs

| Layer | Runs against | Use it for |
|---|---|---|
| `tests/model`, `tests/scorer`, `tests/templates`, `tests/channels` | nothing | pure rules: a state derivation, a price band, a letter's copy |
| `tests/service` | mocks that live next to the test | the service's decisions: which transition is refused, with what status |
| `tests/handler` | `httptest` | the HTTP contract: status codes, the error shape, auth |
| `tests/consumer`, `tests/publisher` | mocks | event decoding, DLQ behaviour, the payload builder's fields |
| `tests/repository` | **real Postgres** (`TEST_DATABASE_URL`, self-skips without it) | anything with a query in it — including the one place where the column list and the scan order must agree |
| `bin/scratch/verify_*.py` | the running stack | end-to-end: a letter in Mailpit, an SMS in the simulator, a UI flow |

Two rules that come from experience here:

- **A repository test builds its own fixtures and asserts on those**, never on
  whatever the seed happens to contain — a test that goes red when the seed is
  translated is a test nobody trusts.
- **A test that ages rows must age only its own.** One that ran
  `UPDATE listings SET expires_at = …` unqualified wiped a developer's database.

## Recipes

**Add an endpoint.** Handler method → service method → repository query, then the
gateway pattern in `services/api-gateway/internal/router/router.go` (with a
comment saying why that route has the auth level it has) and a handler test. If
the route is new and public, say so in the PR: the gateway is the only place that
decides.

**Add an event.** A schema in `schemas/<name>_event.avsc` (`make gen-schemas`),
the payload builder in `internal/publisher` naming **every** field (a field left
out does not error — Avro fills the schema default and the consumer silently
reads it), the topic in `TOPICS` in the Makefile plus its DLQ, and an entry in
`docs/events.md`.

**Add a letter.** A directory under
`services/notification-service/internal/templates/<purpose>/` with `body.txt`
(the only required file) plus `subject.txt`/`body.html` for e-mail, a
`model.KindFor` entry (the default is transactional `auth`, which is how a letter
can ship without a switch), a `dedupe_key` that identifies the logical message,
and an entry in `tests/model/kind_test.go`. SMS copy stays ASCII — one Croatian
diacritic switches it to UCS-2 and doubles the bill.

**Add a migration.** `make migrate-new SVC=listings NAME=add_foo`, write the
`-- +goose Up` half, `make migrate`. Never edit an applied migration: the tool
records a checksum per applied file and refuses to run when one changed.
Forward-only in production (`docs/runbooks/migrations.md`).

**Add a noun.** A file per layer with the same name — `model/foo.go`,
`repository/foo.go`, `service/foo.go`, `tests/service/foo_test.go` — and no
`helpers.go`/`utils.go`/`misc.go`, ever.

**Add a service.** Copy the shape of an existing one (it is uniform on purpose):
`cmd/main.go` calling `serverutil.Run`, the four layers, `migrations/` with
`0001_init.sql`, a `Dockerfile` with a `server` target, a compose entry, a module
in the CI matrix (the list is explicit — a service missing from it is a module CI
never builds), and a row in the migrate tool's service table.

## Reviewing

Ask, in this order: does it do what the description says; is data ownership still
one writer per table; does the new code have a test that would fail if the
behaviour broke; is any comment longer than the code it describes (that is a
document, and it belongs in `docs/`); and would somebody reading the commit log
in six months understand why.

## Review & merge

All PRs are reviewed and merged by the project owner. If you want to take on
an issue, comment on it first so nobody works on the same thing twice.
