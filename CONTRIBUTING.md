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
make setup    # first boot: infra -> dbs/topics -> services -> seed-taxonomy
make up       # rebuild + start everything
make test     # unit/black-box suites — no infra needed
```

Read `AGENTS.md` first — it documents conventions, architecture decisions and
pitfalls. It is the source of truth for how this repo is structured.

## Pull request checklist

- Run `gofmt -w` on changed Go files; CI fails on unformatted code.
- `go build ./... && go vet ./...` and `go test ./tests/... -count=1` in each
  changed module (`internal/go` uses `go test ./...`).
- Frontend changes: keep the monorepo layout (`frontend/packages/*` for shared
  code, `frontend/apps/web` / `frontend/apps/mobile` for apps) and run
  `pnpm install && pnpm dev:web` for local checks.
- UI copy is Croatian; no em-dashes (use – or ·).
- Keep commits focused; a PR that fixes one thing is easier to review.
- Reference the issue number in the PR description when there is one.

## Review & merge

All PRs are reviewed and merged by the project owner. If you want to take on
an issue, comment on it first so nobody works on the same thing twice.
