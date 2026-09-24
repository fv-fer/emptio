#!/usr/bin/env python3
"""Fail when a YAML file this repository ships is not valid — and when a workflow
calls a make target that does not exist.

This exists because of a real defect: a `chore` edit joined two lines in
`.github/workflows/ci.yml` (`test_cmd: … - module: services/api-gateway`), which
made the whole workflow unparseable. GitHub's answer to an invalid workflow is a
failed run with ZERO jobs and no log to read, so the failure looks like "CI is
broken" rather than "line 34 of your workflow is malformed". Nothing in the
repository checked it: `gofmt` does not read YAML, and the specs had a checker
while the workflows did not.

Checks, in order:
  1. every `docs/api/*.yaml` parses, has no duplicate path key, and every path has
     at least one operation (this is what lint_openapi.py did);
  2. every `.github/workflows/*.yml` parses, every job has `runs-on` and a
     non-empty `steps` list, and every step has `uses` or `run`;
  3. every `make <target>` a workflow calls exists as a target in the Makefile —
     a step calling a target that was removed fails on the runner, which is the
     second way this repository broke CI.

  scripts/lint_yaml.py
"""

import pathlib
import re
import sys

try:
    import yaml
except ImportError:  # pragma: no cover - the Makefile prints the skip message
    print("lint_yaml: pyyaml is not installed, skipping")
    sys.exit(0)

ROOT = pathlib.Path(__file__).resolve().parent.parent
METHODS = ("get", "post", "put", "patch", "delete")

failed = False


def fail(message: str) -> None:
    global failed
    failed = True
    print(message)


# 1. the OpenAPI specs
for spec in sorted((ROOT / "docs" / "api").glob("*.yaml")):
    text = spec.read_text()
    try:
        doc = yaml.safe_load(text)
    except Exception as err:  # noqa: BLE001 - any parse failure is the failure
        fail(f"{spec.name:<20} INVALID  {str(err).splitlines()[0]}")
        continue

    seen: dict[str, int] = {}
    for line in text.split("\n"):
        if line.startswith("  /api/v1") and line.rstrip().endswith(":"):
            key = line.strip()
            seen[key] = seen.get(key, 0) + 1
    dupes = [k for k, n in seen.items() if n > 1]
    if dupes:
        fail(f"{spec.name:<20} INVALID  duplicate path key(s): {', '.join(dupes)}")
        continue

    paths = doc.get("paths") or {}
    if not paths:
        fail(f"{spec.name:<20} INVALID  no paths")
        continue
    empty = [p for p, node in paths.items() if not [m for m in node if m in METHODS]]
    if empty:
        fail(f"{spec.name:<20} INVALID  path(s) with no operation: {', '.join(empty)}")
        continue
    ops = sum(len([m for m in node if m in METHODS]) for node in paths.values())
    print(f"{spec.name:<20} valid    paths={len(paths):<3} operations={ops}")

# 2. and 3. the workflows
makefile = (ROOT / "Makefile").read_text()
targets = set(re.findall(r"^([a-zA-Z][a-zA-Z0-9_.-]*):", makefile, re.M))

workflow_dir = ROOT / ".github" / "workflows"
for flow in sorted(workflow_dir.glob("*.yml")) + sorted(workflow_dir.glob("*.yaml")):
    text = flow.read_text()
    try:
        doc = yaml.safe_load(text)
    except Exception as err:  # noqa: BLE001
        fail(f"{flow.name:<20} INVALID  {str(err).splitlines()[0]}")
        continue
    if not isinstance(doc, dict) or "jobs" not in doc:
        fail(f"{flow.name:<20} INVALID  no jobs: key")
        continue

    problems = []
    for name, job in (doc["jobs"] or {}).items():
        if not isinstance(job, dict):
            problems.append(f"{name}: job is not a mapping")
            continue
        if "runs-on" not in job:
            problems.append(f"{name}: no runs-on")
        steps = job.get("steps")
        if not isinstance(steps, list) or not steps:
            problems.append(f"{name}: no steps")
            continue
        for index, step in enumerate(steps):
            if not isinstance(step, dict):
                problems.append(f"{name}: step {index} is not a mapping")
            elif "uses" not in step and "run" not in step:
                problems.append(f"{name}: step {index} ({step.get('name', '?')}) has neither uses nor run")

    for target in sorted(set(re.findall(r"\bmake ([a-zA-Z][a-zA-Z0-9_.-]*)", text))):
        if target not in targets:
            problems.append(f"calls `make {target}`, which the Makefile does not define")

    if problems:
        fail(f"{flow.name:<20} INVALID")
        for problem in problems:
            print(f"    {problem}")
    else:
        print(f"{flow.name:<20} valid    jobs={len(doc['jobs'])}")

sys.exit(1 if failed else 0)
