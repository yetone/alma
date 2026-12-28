# CLI and Herdr regression fixtures exceeded their test deadlines

Reported by later0day on GitHub.

The macOS Intel unit suite timed out in the skill-uninstall traversal case
and the Herdr no-auto-archive service scenario, both at the default five
seconds. The remaining 9,215 tests passed, with 24 existing skips. The two
fixtures exercised unrelated product behavior but shared test overhead
that grew under full-suite load.

The CLI case launched twenty real Node processes sequentially inside one
test: create a valid skill, then reject an invalid uninstall name, repeated
for ten payloads. Each payload is now a separate parameterized test with a
fresh sandbox and the normal deadline. All ten payloads, real subprocesses,
error checks, and sentinel-file preservation assertions remain. This is a
follow-up to the path-safety regression coverage introduced in #116.

The Herdr scenario provides its own snapshots and explicitly invokes the
sweeps, yet constructing each service also started its real Hub. Advancing
three service instances through 25 hours each ran the missing-socket poller
repeatedly, including the instances representing earlier app restarts. The
fixture now stops its unused Hub immediately and cleans its temporary data
folders after each case. It still exercises fourteen chats, three restarts
on one data folder, 150 sweeps, 75 simulated hours, idle sleep, zero close
calls, and the persisted empty archive. The two archive-restoration cases
also stop their unused Hubs. The fixture's internal test seam is explicitly
typed so the normal lint hook passes.

The timeout fix changes fixtures; its production services, test deadlines,
and test selection are unchanged.
The existing no-auto-archive behavior is documented in postmortem/356.

## Verification of the original fix

Six related suites passed 80 tests in each of three focused rounds and a
fourth round after the fixture type cleanup. The full local Node suite
passed 9,231 tests with 19 existing environment skips. Strict TypeScript,
touched-file ESLint, and the normal commit hook passed on the fork.

The same fixture files at fork commit
`d879b371cd0d4695d578975d9351dca1863d1702` passed the full macOS Intel CI
suite on both branches: 9,226 tests passed, 24 existing skips, zero failures.
Native-runtime, desktop-native fences, and Android chat fences passed too.

- [dev CI](https://github.com/later0day/alma/actions/runs/52104082440)
- [main CI](https://github.com/later0day/alma/actions/runs/52104090728)

The Herdr file finished in 622 ms and 808 ms on those runners. The CLI file
finished in 9,261 ms and 9,002 ms across its fourteen independent cases,
illustrating why a single five-second budget for all ten uninstall
payloads was unreliable. No tests were newly skipped. These links record
the fork validation; checks for the upstream pull request run separately.

## Verification on the upstream PR base

The two fixture files were also tested on upstream main
`c2293a0d26881493deac36dcd4457c0b6ea5f5b1` (0.4.3135). The same six
suites passed all 80 tests without skips in three further rounds, and
touched-file ESLint passed. Upstream's 382 existing TypeScript diagnostics
are identical before and after this patch; neither fixture has a diagnostic.
That baseline typecheck repair is tracked separately in #599 and #602.

## Upstream full-suite CI follow-up

The first upstream run of #651 passed both timeout fixture files (223 ms
for Herdr and 3,239 ms for the fourteen CLI cases). It also exposed three
suite failures and ten failed tests across eleven other files: stale
Node/Go golden data, outdated resolver/permission stubs, an old thread-row
expectation, CLI alias parsing and a child stdin pipe, a historical clock,
OpenCode's short-absence grace, and an incomplete channel mapping.

While that run was executing, Thauma109 opened #653 for precisely these
baseline failures. This branch reuses that PR's original commit,
`bbfb560f7414ae569625f3f08fc022425dbef069`, through a merge, retaining its
author and history. #651 depends on #653; landing #653 first leaves the two
timeout fixtures and this report as #651's effective changes.

The dependency updates Go's generated terminal-width table and shared
screen golden to Node 22's Unicode 17, refreshes the source/token golden
contracts, and repairs the CLI/Herdr rigs. Its optional scan timestamp
preserves production callers' existing default clock. The timeout files
themselves remain byte-identical to the earlier fork validation.

The combined branch passed all 230 tests in eighteen related suites in
three rounds, without skips. Go's Herdr golden tests and turntools suite
also passed. TypeScript's 382 existing diagnostics are unchanged, and the
dependency's existing touched-file lint count remains 56; the two timeout
fixtures remain lint-clean. Full local and upstream CI results are recorded
in the pull request as the combined head is checked.
