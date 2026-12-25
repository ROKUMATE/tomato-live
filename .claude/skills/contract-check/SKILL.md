---
name: contract-check
description: Run the black-box contract tests against a running server and report every BRIEF.md requirement as pass or fail. Use before finishing a step, after a deploy, or when asked whether the API meets the brief.
---

# contract-check

Checks a running server the way the judges will: over HTTP only.

## Without a named server: CI's result

The laptop overheats (CLAUDE.md "Laptop"), and CI already runs `make contract` on every push, in the jobs `build` and `production`. Use that:

```sh
gh run list --workflow ci.yml --commit "$(git rev-parse HEAD)"
gh run view ID --log | grep -E '^(build|production)\b.*(--- (PASS|FAIL|SKIP)|ORDERS|RESULT)'
```

A push of only documents or pictures has no run. Then take the last run before it, and say which commit it tested. Without a run for the code, say so; don't run the tests here instead. Then write the report below, with the run's address in place of the target URL.

## With a server that the user names

1. The target is that server.
2. Check it is up: `curl -fsS "$BASE_URL/readyz"`. If it isn't, and the user asked for a server here, run `make dev`. If it still isn't, stop and say so. Don't report results for a server you couldn't reach.
   Check that it is ours: `/healthz` must answer `{"status":"ok","version":"<commit>"}`, and the version tells you which code you are testing. Something else may be on port 8080; then use `APP_PORT=18080 make dev`.
   The target needs `EVAL_MODE=true`, `MOCK_PAYMENTS=true`, and `WEBHOOK_SECRET` as in the brief (or pass the same `WEBHOOK_SECRET` to `make contract`).
3. Run `make contract BASE_URL=<target>` and keep the full output. It takes about two minutes. The three `Bonus_...` tests need `RATE_LIMIT`, `BATCHING` and `SURGE` on, which is the default. G2 runs the simulator first, and then M3, M4 and M5 wait for the brief's real 30 and 60 seconds, and for a quiet stream.

## Report

One row per requirement, in brief order: M1 to M7, the contract endpoints, the test hooks, G1, G2, then the bonus features.

| Requirement | Result | Evidence |
|---|---|---|
| M1 Auth and roles | pass / FAIL | subtest name, or the failing assertion |

- Result comes from the matching `TestBrief/<id>_...` subtest and nothing else.
- A requirement with no subtest is a FAIL with "no contract test" as evidence.
- G1 can't be seen over HTTP. Take it from the `race-check` skill, or write "not run".
- G2 is `G2_simulator`: 200 orders and 100 riders, all of whom answer. Its evidence is the `ORDERS` and `RESULT` lines of the summary. The harder run, with riders who ignore offers, is part of `race-check`.
- Finish with the target URL, the date and the pass count.

## Rules for test/contract

- Black-box HTTP only. No imports from `internal/`, no database or Redis access.
- Use the exact paths, headers and field names from `docs/BRIEF.md`.
- Each run creates its own data, so it is safe to repeat against a deployment.
- When a step implements a requirement, add a real behaviour test to `TestBrief` in the same commit.
