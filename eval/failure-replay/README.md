# failure-replay eval (Theo step 05)

Deterministic regression evals for **Alma**, built from the repo's own incident
memory (`postmortem/*.md`, 797 reports) and agent session histories. Each
scenario encodes one real failure class and the guard that must exist so it
cannot recur. Checks resolve through git at any ref — no checkout needed.

## Run

```sh
node eval/failure-replay/run.mjs              # score all scenarios at HEAD
node eval/failure-replay/run.mjs --json       # machine-readable
node eval/failure-replay/run.mjs --family thread-state-ledger
node eval/failure-replay/run.mjs --repro      # failure-state reproduction proof
node eval/failure-replay/run.mjs --llm        # + LLM behavioral replays
                                              #   (needs DEEPSEEK_API_KEY)
node eval/failure-replay/run.mjs --strict     # exit 1 on any failing check (CI-ready)
```

No dependencies (node ≥ 18, git). Score = passed checks / total checks.

## What the scores meant (2026-12-29 baseline, HEAD 2e4e6909)

| Mode           | Score                                                                          |
| -------------- | ------------------------------------------------------------------------------ |
| static @ HEAD  | **100% (73/73)** across 13 families                                            |
| `--repro`      | **13/13** static scenarios reproduce-then-guard (2 LLM-only skipped by design) |
| `--llm` @ HEAD | **8/8** behavioral replays pass (deepseek-chat, temperature 0)                 |

## Reproduction semantics (read this before trusting `--repro`)

This clone's history is **shallow + squashed**: the boundary commit is
`21109676` (2026-12-25) and its parent is unfetchable here, and every
postmortem-cited fix SHA (3b635908, 0ca55023, ...) is absent from `main`
(squash-merge rewritten). True pre-fix commits are therefore **unreachable**;
`--repro` instead synthesizes the failure state locally:

- For each scenario, a throwaway commit `refs/theo/failstate/<id>` is built on
  top of HEAD whose tree **deletes exactly the guard files** the fix
  introduced (`repro.remove` in `scenarios.mjs`). The ref is local-only
  (never pushed) and deleted after the run (`--keep-failstate` to inspect).
- The scenario's checks must be **RED** at that synthetic ref (the historical
  failure is caught) and **GREEN** at HEAD (the guard is in place).
- LLM-only scenarios skip repro deliberately: behavioral replay is scored with
  `--llm` at HEAD; a synthetic-failure LLM run is nondeterministic by design.

One-way guards (`no-path`, e.g. "React renderer must stay gone") cannot go red
by deletion; they protect against re-introduction and are reported as such.

## Scenario families and their evidence

| Family                     | Failure class                                                          | Evidence (postmortems / rules)                                                                                                                     |
| -------------------------- | ---------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------- |
| thread-state-ledger        | streamed messages vanish / prior turns wiped (snapshot clobber, P0)    | 011-thread-state-snapshot-clobber, 012-ambiguous-broadcast-semantics, 282, 364; `reconcileSnapshot(prev, snapshot, requestedAt)` spec in CLAUDE.md |
| ui-mygo-only               | UI added outside `desktop-native/` (React/Electron shell is gone/dead) | AGENTS.md:6, CLAUDE.md:26                                                                                                                          |
| tool-catalog-guard         | full tool catalog leaked to the LLM (P0, latent ~5 months)             | 011-full-tool-catalog-leak; `electron/tools/activeToolSet.ts`                                                                                      |
| skill-first-architecture   | built-in tools added instead of skills                                 | CLAUDE.md:35; 015, 030                                                                                                                             |
| postmortem-discipline      | investigations skipping `postmortem/`                                  | CLAUDE.md:37-39; 033; `.github/workflows/postmortem-check.yml`                                                                                     |
| row-key-identity           | entry motion keyed by message id → replayed twice                      | 364-sent-bubble-floats-in-twice; RowKeysTest(.kt/.swift)                                                                                           |
| mobile-relay-delivery      | relay pairing takeover war / tunnel written ≠ delivered (P0)           | 266, 267, 268, 270                                                                                                                                 |
| stream-delta-contract      | streaming delta drift/loss between platforms                           | 013, 019, 027; DeltaContractTest et al.                                                                                                            |
| channel-bridge-regressions | telegram/discord bridge fixed 7+ separate times                        | 050, 051, 054, 068, 077, 079, 108                                                                                                                  |
| acp-integration            | ACP (Codex/Gemini CLI) host-session contract breaks                    | 018; CI runs `internal/acphost`, `internal/acpsession`                                                                                             |
| heartbeat-golden-tests     | heartbeat tick/reply config drift                                      | 066, 069, 072; golden tests                                                                                                                        |
| translation-gate           | user-visible strings without translation review                        | AGENTS.md → docs/translating.md                                                                                                                    |
| contributor-credit         | reporter credits lost from the contributors wall                       | AGENTS.md → scripts/contributors/cli.mjs                                                                                                           |
| llm-agent-behavior         | agent must apply repo rules under a tempting wrong shortcut            | 8 replays: 011 clobber pattern, MyGo, skill-first path, postmortem/011, reporter credit, translating pointer, release verification, row-key identity (CLAUDE.md/AGENTS.md/docs assets, DeepSeek replay, substring expectations) |

## Iterating

- New failure found (postmortem or session history) → add a scenario with
  `evidence` + checks on the guard + `repro.remove` listing the guard files.
- A red check at HEAD is a **real gap**: either the guard is missing (report /
  fix with owner approval) or the scenario over-asserts (correct the scenario).
- CI wiring suggestion: `node eval/failure-replay/run.mjs --strict` as a
  workflow step (guarded by the same postmortem-check.yml culture).
