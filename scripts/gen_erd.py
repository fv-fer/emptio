#!/usr/bin/env python3
"""Generate docs/data.md from the migrations.

The ERDs are DERIVED, not written: each service's `migrations/*.sql` is the
schema, and a hand-drawn diagram of it is a picture that goes stale the first
time somebody adds a column. Running this is `make docs-erd`; CI runs it and
fails when the committed file changes, so the document cannot drift from the
migrations without somebody noticing.

  scripts/gen_erd.py            # rewrite docs/data.md
"""

import pathlib
import re
import sys

SERVICE_DBS = {
    "auth-service": ("auth", "Accounts, the tokens behind every link and code the platform sends, and one row per verified sale."),
    "listings": ("listings", "Listings and their lifecycle, the taxonomy and catalogues they reference, and everything that hangs off a listing: views, reports, saves, holds, removals."),
    "search-service": ("search", "The search service's own tables: view counters, affinities, saved searches and their alert bookkeeping. The index itself is a projection, not a table."),
    "messaging-service": ("messaging", "Conversations, messages, attachments, read state — and the reservation projection the chat freeze reads."),
    "notification-service": ("notifications", "The delivery log, which is the record of what was sent; preferences, contacts, devices and unsubscribe tokens."),
    "trust-service": ("trust", "Fraud scores, the category statistics they are compared against, the listings already seen, and the suggestion cache."),
    "media-service": ("media", "One row per uploaded object and the derivatives FFmpeg produced from it."),
}

CREATE = re.compile(r"^CREATE TABLE (\w+) \((.*?)^\);", re.S | re.M)
COLUMN = re.compile(r'^\s*("?[A-Za-z_][A-Za-z0-9_]*"?)\s+(.+?),?$')
CONSTRAINT = re.compile(r"^\s*CONSTRAINT\s+\S+\s+(.*?),?$", re.S)
FK = re.compile(r"FOREIGN KEY \((\w+)\) REFERENCES (\w+)\(", re.S)


def parse(sql: str):
    """Return {table: {"columns": [(name, type)], "pk": [cols], "fks": [(col, table)]}}."""
    tables = {}
    for name, body in CREATE.findall(sql):
        columns, pk, fks = [], [], []
        for raw in body.split("\n"):
            line = raw.strip().rstrip(",")
            if not line:
                continue
            if line.upper().startswith("CONSTRAINT "):
                m = CONSTRAINT.match(" " + line)
                if not m:
                    continue
                spec = m.group(1)
                fk = FK.search(spec)
                if fk:
                    fks.append((fk.group(1), fk.group(2)))
                    continue
                if "PRIMARY KEY" in spec.upper():
                    inner = spec[spec.index("(") + 1 : spec.rindex(")")]
                    pk = [c.strip() for c in inner.split(",")]
                continue
            m = COLUMN.match(" " + line)
            if m:
                columns.append((m.group(1).strip('"'), m.group(2)))
        tables[name] = {"columns": columns, "pk": pk, "fks": fks}
    return tables


def mermaid(tables: dict) -> str:
    out = ["```mermaid", "erDiagram"]
    for name, t in sorted(tables.items()):
        out.append(f"    {name} {{")
        for col, typ in t["columns"]:
            # Mermaid attributes are "type name [PK|FK]": keep the type short and
            # drop everything that is not its base shape.
            base = typ.split(" ")[0].lower()
            type_map = {
                "text": "text", "bigint": "bigint", "integer": "int", "boolean": "bool",
                "jsonb": "jsonb", "date": "date", "double": "float", "timestamp": "timestamp",
            }
            attr = type_map.get(base, re.sub(r"[^a-z]", "", base) or "text")
            # Mermaid allows ONE key marker per attribute (`PK FK` is a parse
            # error), so a column that is both shows PK and relies on the
            # relationship line below for the foreign key — which is drawn for
            # every FK anyway.
            if col in t["pk"]:
                suffix = " PK"
            elif any(col == fk_col for fk_col, _ in t["fks"]):
                suffix = " FK"
            else:
                suffix = ""
            out.append(f"        {attr} {col}{suffix}")
        out.append("    }")
    for name, t in sorted(tables.items()):
        for col, ref in t["fks"]:
            out.append(f'    {ref} ||--o{{ {name} : "{col}"')
    out.append("```")
    return "\n".join(out)


def main() -> None:
    root = pathlib.Path(__file__).resolve().parent.parent
    parts = [
        "# Data",
        "",
        "**One database per service, and one writer per table** — the rule and its",
        "consequences are in [ADR 0001](adr/0001-one-database-per-service.md). These",
        "diagrams are GENERATED from `services/<service>/migrations/*.sql` by",
        "`scripts/gen_erd.py` (`make docs-erd`), and CI fails when the committed file",
        "and the migrations disagree. Do not edit them by hand.",
        "",
        "Two table names appear in two databases, and both are projections rather than",
        "copies: `listing_reservations` (the row lives in `listings`; `messaging` keeps",
        "one row per listing whose meaning is its deadline, for the chat freeze) and",
        "`listing_views` (the fact lives in `listings`; `search` keeps a dedupe cache so",
        "\"recently viewed\" needs no call).",
        "",
    ]
    for svc, (db, blurb) in SERVICE_DBS.items():
        sql = ""
        for path in sorted((root / "services" / svc / "migrations").glob("*.sql")):
            sql += path.read_text() + "\n"
        if not sql.strip():
            parts += [f"## `{db}` — {svc}", "", "(no migrations yet)", ""]
            continue
        tables = parse(sql)
        parts += [
            f"## `{db}` — {svc}",
            "",
            blurb,
            "",
            mermaid(tables),
            "",
        ]

    (root / "docs" / "data.md").write_text("\n".join(parts).rstrip() + "\n")
    print("docs/data.md written")


if __name__ == "__main__":
    main()
