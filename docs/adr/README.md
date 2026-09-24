# Architecture decision records

One file per decision that would otherwise have to be re-argued. The format is
short on purpose: context, the decision, what it costs, and what was rejected.

| # | Decision | Status |
|---|---|---|
| [0001](0001-one-database-per-service.md) | One database per service, and projections instead of shared tables | Accepted |
| [0002](0002-kafka-avro-confluent-wire-format.md) | Kafka with Avro in Confluent wire format, one topic per event type | Accepted |
| [0003](0003-search-index-is-a-projection.md) | The search index is a projection, never a source of truth | Accepted |
| [0004](0004-deadlines-compared-where-they-are-read.md) | A deadline is compared where it is read; a derived state is never stored | Accepted |
| [0005](0005-reserved-is-a-derived-state.md) | `reserved` is a derived state, and `onOffer` is the question to ask | Accepted |
| [0006](0006-schema-migrations.md) | The schema is a migration series, applied by one tool, never by a service | Accepted |

## Writing one

Copy the shape of an existing record:

```markdown
# N. The decision, as a sentence

- **Status:** Accepted · Superseded by [NNNN](NNNN-....md) · Proposed
- **Date:** YYYY-MM-DD
- **Related:** [NNNN](NNNN-....md)

## Context
What was true, and what forced a choice. Include the numbers if there are any.

## Decision
What we do, in the present tense, specific enough to check against the code.

## Consequences
What this buys, and what it costs — including the failure mode it makes possible.

## Alternatives considered
What was rejected and why. A record with no alternatives is a description, not a decision.
```

Rules that keep the set useful:

- **A decision that is reversed gets a new record**, and the old one's Status
  line becomes `Superseded by NNNN`. Records are not edited into agreement with
  the present.
- **Name files `NNNN-kebab-case-title.md`**, numbered in order, never renumbered.
- **Reference the code, not a memory of it**: file paths, table and topic names,
  error codes.
- Decisions that are still open belong in the working plan, not here.
