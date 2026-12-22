---
name: ci-fix
description: Use when CI or a local gate step is red — locate the failing step from the out/ artifacts, reproduce, fix the root cause, run it again.
---

# Fixing a Red Gate or CI Run

1. Locate the failure:
   - local: `out/reports/gate-latest.json`, the newest `out/logs/xtask/*.log`;
   - CI: `gh run list --limit 5`, `gh run view <id> --log-failed`, or the artifact `out-gate` or
     `out-legacy` (`gh run download <id>`).
2. Reproduce with the narrowest command of `internal/ai/project/16-command-reference.md`.
3. Classify: a defect in the code, formatting (`xtask fmt`), drift of generated files
   (`xtask sync-agents`), a lock file, the toolchain or the environment.
4. Fix the root cause. Forbidden: deleting or ignoring tests, a `//nolint` or `noqa` without a reason, lower
   lint levels, `--no-verify`, repeating until green.
5. Run the failing step again, then `xtask gate --quick`.
6. If a missing or wrong rule was the cause, apply the `rules-evolution` skill.
