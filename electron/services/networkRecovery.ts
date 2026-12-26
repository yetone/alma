import { setTimeout as sleep } from 'node:timers/promises';
import { canWaitForNetwork, modelTransportTimeout } from '../retry-classify';
import { isStreamTerminationError } from '../stream-termination';

const HOUR = 3_600_000;
export const NETWORK_WAIT_LIMIT_MS = 12 * HOUR;
const probeIntervals = [2_000, 5_000, 10_000, 20_000, 30_000, 60_000];
// A front door can accept HEAD even when the model behind it is still down.
// Space out further model calls without granting a single extra attempt.
const healthyDelays = [0, 15_000, 60_000, 180_000, 600_000];

// Gateways can serve both subscription and metered models. Match both the
// original provider:model and its expected origin, never the host alone.
export function recoveryOrigin(
    model: string,
    baseURL: string | undefined | null,
    source: string | undefined,
    settings: () => string | undefined
): string | undefined {
    const enabled = process.env.ALMA_NETWORK_RESUME_ROUTES;
    if (
        !model.includes(':') ||
        !baseURL ||
        !enabled ||
        (source && !['weixin', 'bot', 'chat', 'app', 'desktop', 'web', 'api', 'user', 'thread-send'].includes(source))
    )
        return;
    try {
        const url = new URL(baseURL);
        if (url.username || url.password) return;
        if (url.protocol !== 'https:' && !(url.protocol === 'http:' && ['127.0.0.1', '[::1]', 'localhost'].includes(url.hostname))) return;
        const routes = JSON.parse(enabled);
        if (!routes || !Object.hasOwn(routes, model) || routes[model] !== url.origin) return;
        // The Go runner owns per-turn limits (runlimits.go). Never move a
        // capped turn to a different runner or resume it after a cap is set.
        const saved = settings();
        if (!saved) return;
        const chat = JSON.parse(saved).chat;
        if (Number(chat?.maxTurnMinutes ?? 0) !== 0 || Number(chat?.maxTurnCostUsd ?? 0) !== 0) return;
        return url.origin;
    } catch {
        // A malformed setting never opts in.
    }
}

// A loopback proxy can keep answering while the machine is offline. Optionally
// check connectivity through a second, explicitly enrolled HTTPS origin.
function uplinkFor(origin: string): string | undefined {
    const uplink = process.env.ALMA_NETWORK_RESUME_UPLINK;
    if (!uplink) return;
    try {
        if (!['127.0.0.1', '[::1]', 'localhost'].includes(new URL(origin).hostname)) return;
        const url = new URL(uplink);
        if (url.protocol !== 'https:' || url.origin !== uplink || uplink === origin) return;
        const routes = JSON.parse(process.env.ALMA_NETWORK_RESUME_ROUTES ?? '{}');
        if (Object.values(routes).includes(uplink)) return uplink;
    } catch {
        // Never contact an invalid or unlisted destination.
    }
}

export function activeTurnLimit(origin: string | undefined, defaultMs: number): number {
    const hours = Number(process.env.ALMA_ACTIVE_TURN_HOURS);
    return origin && Number.isInteger(hours) && hours > 0 && hours <= 12 ? Math.max(defaultMs, hours * HOUR) : defaultMs;
}

// A stream can end between a tool receipt and the next model step. In that
// case the stored reason describes the tool, not the failed turn. Once Node
// parks, both run-status readers use this row instead of the live outcome.
export function failedNetworkReplyId(
    interruptedId: string | undefined,
    reply: { messageId: string; turnEndReason?: string } | null
): string | undefined {
    if (!interruptedId || reply?.messageId !== interruptedId) return;
    const reason = reply.turnEndReason?.toLowerCase();
    if (!reason || reason === 'tool_calls' || reason === 'tool-calls' || reason === 'tool_use') return interruptedId;
}

// A subagent's SDK cannot retry after the response headers have arrived.
// A single local tool's unfinished input is still just a draft. Its input
// ending, a second tool, an execution start or a completed step closes it.
export class PendingStepRecovery {
    private state: 'empty' | 'text' | 'draft' | 'closed' = 'closed';
    private inputId?: string;
    private remaining = 2;

    prepare(): void {
        this.state = 'empty';
        this.inputId = undefined;
    }

    get unfinishedInput(): string | undefined {
        return this.state === 'draft' ? this.inputId : undefined;
    }

    observe(type: string, localInputId?: string): void {
        if (this.state === 'closed') return;
        if (this.state === 'draft') {
            if (type !== 'error' && !(type === 'tool-input-delta' && localInputId === this.inputId)) this.state = 'closed';
            return;
        }
        switch (type) {
            case 'tool-input-start':
                this.inputId = localInputId;
                this.state = localInputId ? 'draft' : 'closed';
                return;
            case 'start':
            case 'start-step':
            case 'error':
                return;
            case 'text-start':
            case 'text-delta':
            case 'text-end':
            case 'reasoning-start':
            case 'reasoning-delta':
            case 'reasoning-end':
                this.state = 'text';
                return;
            default:
                this.state = 'closed';
        }
    }

    take(error: unknown): boolean {
        if (this.state === 'closed' || !this.remaining || !canWaitForNetwork(error)) return false;
        if (!modelTransportTimeout(error) && !(this.state !== 'empty' && isStreamTerminationError(error))) return false;
        this.state = 'closed';
        this.remaining--;
        return true;
    }
}

type Probe = (origin: string, signal: AbortSignal) => Promise<number>;
interface Gate {
    signal: AbortSignal;
    current: () => boolean;
    notify: (delayMs: number) => void;
    requireOutage?: boolean;
}

// Scope is one logical generation. Never enqueue a new send, synthesize a
// user message, hold an RPC open or copy a conversation out of the server.
export class NetworkRecovery {
    private waited = 0;
    private streak = 0;

    constructor(
        private readonly probe: Probe,
        private readonly pause: (ms: number, signal: AbortSignal) => Promise<void> = (ms, signal) => sleep(ms, undefined, { signal })
    ) {}

    progressed(): void {
        this.streak = 0;
    }

    eligible(origin: string | undefined, error: unknown): origin is string {
        return !!origin && this.waited < NETWORK_WAIT_LIMIT_MS && canWaitForNetwork(error);
    }

    async wait(origin: string, { signal, current, notify, requireOutage }: Gate): Promise<'ready' | 'stopped' | 'expired' | 'online'> {
        const start = Date.now();
        const deadline = start + NETWORK_WAIT_LIMIT_MS - this.waited;
        const firstDelay = healthyDelays[Math.min(this.streak++, healthyDelays.length - 1)];
        const uplink = uplinkFor(origin);
        let interval = 0;
        const owned = () => !signal.aborted && current();
        try {
            while (owned()) {
                const remaining = deadline - Date.now();
                if (remaining <= 0) return 'expired';
                const timeout = AbortSignal.timeout(Math.min(remaining, 5_000));
                const check = AbortSignal.any([signal, timeout]);
                const status = await this.probe(origin, check).catch(() => 0);
                let reachable = status >= 200 && status < 500 && ![408, 425, 429].includes(status);
                if (reachable && uplink && owned()) {
                    // Any HTTP response from a second service proves connectivity.
                    reachable = (await this.probe(uplink, check).catch(() => 0)) >= 100;
                }
                if (!owned()) return 'stopped';
                if (Date.now() >= deadline) return 'expired';
                // A single slow model response at a reachable endpoint is
                // insufficient evidence to reissue a timed-out child step.
                if (requireOutage && !interval && reachable) return 'online';
                if (reachable && Date.now() - start >= firstDelay) return 'ready';
                let delay = probeIntervals[Math.min(interval++, probeIntervals.length - 1)];
                if (reachable) delay = Math.min(firstDelay - (Date.now() - start), 60_000);
                delay = Math.max(1, Math.min(delay, deadline - Date.now()));
                notify(delay);
                try {
                    await this.pause(delay, signal);
                } catch (err) {
                    if (!signal.aborted) throw err;
                    return 'stopped';
                }
            }
            return 'stopped';
        } finally {
            this.waited += Math.max(0, Date.now() - start);
        }
    }
}
