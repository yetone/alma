# Recovering a turn across a network outage

On a laptop, the normal generation retry budget can run out before the network comes back. This optional server feature lets a running turn wait for its own endpoint to come back, preserving finished steps. A user can still stop or replace the turn. Restarting the server ends the wait.

## Enable for selected models

Set these variables on the server process before starting it. The example uses fictitious provider and model IDs.

```sh
export ALMA_NETWORK_RESUME_ROUTES='{"example:chat":"https://model.example","proxy:worker":"http://127.0.0.1:9000"}'
export ALMA_GO_IDLE_TURN=0
```

Each key must match the provider ID and model ID exactly. Each value must match the origin of that provider's base URL. Use HTTPS, or HTTP on loopback. Leave off paths, trailing slashes and credentials. A model on the same gateway needs its own entry. Unset the variables and restart to return to the defaults.

The wait runs in Node. Disabling Go's idle fast path makes the first request after Node parks use the same path. This affects the whole server. The feature skips enrolled turns with a configured time or cost cap and excludes scheduled sources.

### Optional settings

- If a loopback gateway answers even while the computer is offline, set `ALMA_NETWORK_RESUME_UPLINK=https://model.example` to require a response from a second origin. It must be HTTPS and already present in the route map. Choose a service that may receive connectivity checks. Any HTTP response from this second origin proves connectivity.
- Long generations and long-running tools have their own watchdogs. For an overnight test, `ALMA_ACTIVE_TURN_HOURS=12` raises the generation watchdog for enrolled attempts and `ALMA_TOOL_TIMEOUT_LONG_MS=43200000` sets the existing server-wide long-tool timeout to 12 hours. Explicit tool deadlines still apply.

## What to expect

On an eligible network failure, the server requests `HEAD /` on the enrolled origin with no model payload, API key, cookies or followed redirects. It backs off to one check per minute per wait. A response from the front door cannot guarantee that inference will work. Normal retry limits still apply, and the additional wait is bounded to 12 hours cumulatively per recovery instance.

Authentication, billing, policy and quota errors stay on the ordinary error path. The server rechecks the configured provider before resuming. Model retries can still be billable. Applications performing external side effects should reconcile their own receipts.

A child can restart an interrupted model step at most twice per run. This covers text or reasoning, transport timeouts and a single unfinished input for a local tool with no input callbacks. A timeout or incomplete tool input requires evidence of an outage. The child does not use this restart path after input ends, a call or approval appears, execution starts, or the step finishes.

## Local check

Use a development server and a local test provider. Complete a tool step, stop the provider for several minutes, then start it again. Verify one user message, one final result and no repeat of the finished operation. Try the same test with Stop during the wait. The operation should stay stopped.

```sh
pnpm exec vitest run electron/services/networkRecovery.test.ts electron/network-probe.test.ts electron/retry-status.test.ts
```
