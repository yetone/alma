# Headless type contracts and Herdr timer isolation

Reported by later0day on GitHub.

Tracks https://github.com/yetone/alma/issues/599.

## Reproduction on upstream 0.4.3128

At upstream `2485bc6a2bc094ae3319a59f6db0b7f4d41b3663`, strict TypeScript reports 382 diagnostics. The headless bundle can still build because bundling does not run the type checker. Most failures are incomplete structural contracts in the headless facade, a circular MCP loader type, required ambient environment variables that are optional under Node, nullable boundaries, and stale test hosts.

A three-iteration shuffled race run of the later-timer, scheduler and transcript discovery tests reproduces a data race in `TestHerdrLaterExpiryTimerBroadcasts`, reading the captured timer variable at later.go:126 while the caller writes it at later.go:125. Repeated discovery fixtures also fail `TestPsEachPidMatchesPs` and `TestCodexSessionGolden` because their global caches survive iterations.

## Repair

The type repair keeps strict and unused checks and the source include list. Controlled browser scripts declare their return contracts; arbitrary results stay `unknown`. MCP imports remain lazy. Nullable database values, Node Buffer/Blob boundaries and current host fixtures are handled explicitly. The personal-agent voice reply hook is moved to the host that consumes it. No retired Electron window, renderer or React UI is restored.

Herdr's later-tab timer captures an immutable generation instead of a mutable timer pointer assigned after `time.AfterFunc`. Every arm/cancel advances that generation under the existing mutex; an old expiry cannot cancel a replacement. A deterministic regression tests both stale and current callbacks.

The scheduler fixture's fake clock is synchronized with asynchronous persistence. Discovery fixtures reset and restore their caches, and the thread-hub close hook belongs to its service instead of a mutable global shared with another live hub.

The login-shell read uses `spawn`, which forwards `detached`, unlike `execFile`. Both the process and its result promise have a 15-second deadline, output is bounded, only known Herdr environment names are accepted, and an unavailable shell falls back to the process environment. Tests cover a descendant keeping stdout open after its shell.

## Validation boundaries

Validation details and the results from the rebased upstream-only branch are recorded in the linked PR. Earlier local integration checks covered complete Node, SQLite and Go suites, three shuffled Herdr/transcript and ACP/thread/storage race iterations, repeated native credential/stop tests, and encrypted-storage readback after an idle-only restart.

Repository-wide ESLint is not clean on the starting revision. The new TypeScript files pass lint; the existing backlog is not suppressed. An expanded native GUI search race run exceeded its existing 10-second polling budget without data-race warnings; the ordinary search tests passed three iterations. This change does not modify native search or increase that budget. These diagnostic boundaries must not be represented as a clean desktop-wide race sweep.

## Verification on the upstream-only PR branch

The branch is based directly on upstream 2485bc6a2. It carries this repair, without the fork's earlier local compatibility or keychain patches. All tests use separate temporary data directories.

| Check | Observed result |
| --- | --- |
| Strict TypeScript | 382 diagnostics on the untouched base; zero with this patch |
| Affected Herdr/transcript/thread race cases, shuffle, three iterations | 24 top-level passes; zero failures or race warnings |
| Focused Node regressions, three rounds | 518 passes in each round |
| Native SQLite tests | 188 passed, one skipped |
| ACP/thread/stop/storage, nine packages, three shuffled race iterations | 1,296 top-level passes, three skips; zero failures or race warnings |
| Native ledger and entry-motion fences | passed; 11 app fence cases passed |
| Node server/workers and Go server builds | passed |
| New TypeScript files ESLint | passed |
| Full Node run | 9,190 passed, 13 failed, 19 skipped; all 13 failures reproduced on the untouched base |
| Full Go server run | 224 packages passed, six failed, 19 had no tests; all 13 failed top-level cases reproduced on the untouched base |
| Entire Herdr/transcript shuffled race run, three iterations | 2,799 top-level passes, 18 failures, 30 skips; the six repeated failing cases reproduce on the untouched base; zero data-race warnings |

The baseline comparison replays the failing suites, rather than claiming a second full baseline sweep: all 13 failing Node cases occur in both isolated replays (141 passed / 13 failed each), and every observed failing Go case also occurs in the baseline replay. The retained failures concern CLI/help/schema or golden fixtures, old-Git expectations, Windows-shell fixtures, bundled-skill metadata, process-enumeration churn, and the existing startup/route-word expectations. This is not a claim of a completely green upstream suite.

The earlier local integration branch f23f2580e separately passed 9,212 Node tests, 188 SQLite tests, all 230 tested Go packages, three complete Herdr/transcript race iterations and three ACP/thread/storage race iterations. That branch includes pre-existing local compatibility fixes; those counts must not be attributed to the upstream-only PR. Its native + Go + Node restart and three encrypted-storage readbacks retained existing user data and settings. No private database, credentials or chat transcript is included here.
