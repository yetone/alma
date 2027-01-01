import { afterEach, describe, expect, it, vi } from 'vitest';
import { canWaitForNetwork, fatalProviderError, modelTransportTimeout } from '../retry-classify';
import { activeTurnLimit, failedNetworkReplyId, NETWORK_WAIT_LIMIT_MS, NetworkRecovery, recoveryOrigin, PendingStepRecovery } from './networkRecovery';
import { lastReplyOnPath, outcomeFromReply } from '../threadFanout';

const direct = 'https://model.example';
const local = 'http://127.0.0.1:9000';
const routes = JSON.stringify({ 'a:direct': direct, 'b:worker': local });
const settings = () => '{}';
const gatewayError = () => Object.assign(new Error('Unavailable'), { statusCode: 503 });
const gate = (controller = new AbortController()) => ({ signal: controller.signal, current: () => true, notify: vi.fn() });

afterEach(() => {
    vi.unstubAllEnvs();
    vi.restoreAllMocks();
});

describe('network recovery opt-in', () => {
    it('never guesses an origin, widens to another model or enrolls a scheduled send', () => {
        const read = vi.fn(settings);
        vi.stubEnv('ALMA_NETWORK_RESUME_ROUTES', '');
        expect(recoveryOrigin('b:worker', local, 'app', read)).toBeUndefined();
        expect(read).not.toHaveBeenCalled();
        vi.stubEnv('ALMA_NETWORK_RESUME_ROUTES', routes);
        expect(recoveryOrigin('a:direct', direct + '/v1?api-key=ignored', 'weixin', read)).toBe(direct);
        expect(recoveryOrigin('b:worker', local, undefined, read)).toBe(local);
        expect(recoveryOrigin('b:other', local, 'app', read)).toBeUndefined();
        expect(recoveryOrigin('b:worker', direct, 'app', read)).toBeUndefined();
        expect(recoveryOrigin('a:direct', 'https://a:b@model.example', 'app', read)).toBeUndefined();
        for (const source of ['cron', 'team', 'scheduled-send', 'background-resume', 'unknown']) {
            expect(recoveryOrigin('a:direct', direct, source, read)).toBeUndefined();
        }
    });

    it('fails closed for invalid configuration, plain HTTP off loopback and user time or cost limits', () => {
        vi.stubEnv('ALMA_NETWORK_RESUME_ROUTES', routes);
        for (const data of [undefined, '{', '{"chat":{"maxTurnMinutes":3}}', '{"chat":{"maxTurnCostUsd":0.01}}']) {
            expect(recoveryOrigin('b:worker', local, 'app', () => data)).toBeUndefined();
        }
        vi.stubEnv('ALMA_NETWORK_RESUME_ROUTES', '{"a:m":"http://model.example"}');
        expect(recoveryOrigin('a:m', 'http://model.example', 'bot', settings)).toBeUndefined();
        vi.stubEnv('ALMA_NETWORK_RESUME_ROUTES', 'bad');
        expect(recoveryOrigin('b:worker', local, 'app', settings)).toBeUndefined();
    });

    it('does not implicitly change the generation watchdog', () => {
        const original = 4 * 3_600_000;
        for (const value of ['', '-1', '1', 'bad', '24']) {
            vi.stubEnv('ALMA_ACTIVE_TURN_HOURS', value);
            expect(activeTurnLimit(local, original)).toBe(original);
        }
        vi.stubEnv('ALMA_ACTIVE_TURN_HOURS', '12');
        expect(activeTurnLimit(undefined, original)).toBe(original);
        expect(activeTurnLimit(direct, original)).toBe(12 * 3_600_000);
    });
});

describe('network fault classification', () => {
    it('finds DNS, transport and gateway faults without changing the default fatal classification', () => {
        for (const code of ['ENOTFOUND', 'ECONNREFUSED', 'ENETUNREACH', 'EAI_AGAIN', 'ECONNRESET']) {
            const wrapped = Object.assign(new Error('fetch failed'), { cause: { code } });
            expect(canWaitForNetwork(wrapped)).toBe(true);
        }
        expect(fatalProviderError(new Error('getaddrinfo ENOTFOUND'))).toBe('unreachable');
        expect(canWaitForNetwork(new Error('Cannot connect to API: Post "https://model.example/v1": EOF'))).toBe(true);
        expect(canWaitForNetwork(new TypeError('terminated'))).toBe(true);
        for (const status of [502, 503, 504]) expect(canWaitForNetwork(Object.assign(new Error(), { lastError: { status } }))).toBe(true);
        expect(canWaitForNetwork(new Error('unrelated server error'))).toBe(false);
    });

    it('gives a hard failure anywhere in the chain priority over a retryable fault', () => {
        for (const statusCode of [400, 401, 402, 403, 404, 408, 409, 429, 499]) {
            expect(canWaitForNetwork(Object.assign(gatewayError(), { errors: [{ code: 'ENOTFOUND' }, { statusCode }] }))).toBe(false);
        }
        for (const message of ['insufficient_quota', 'Insufficient Balance', '含余额不足', 'certificate has expired', 'cancelled', 'usage limit']) {
            expect(canWaitForNetwork(Object.assign(gatewayError(), { responseBody: message }))).toBe(false);
        }
        expect(canWaitForNetwork(Object.assign(gatewayError(), { name: 'AbortError' }))).toBe(false);
        expect(canWaitForNetwork(Object.assign(gatewayError(), { responseHeaders: { 'retry-after': '90' } }))).toBe(false);
    });

    it('recognizes model timers without treating user or tool timeouts as transport faults', () => {
        const idle = new Error('STREAM_INACTIVITY_TIMEOUT');
        const body = Object.assign(new Error('body'), { cause: { code: 'UND_ERR_BODY_TIMEOUT' } });
        for (const err of [idle, body, new Error('Request timeout: no response headers within 10s (model)')]) {
            expect(modelTransportTimeout(err)).toBe(true);
            expect(canWaitForNetwork(err)).toBe(true);
        }
        expect(canWaitForNetwork(new Error('Bash timed out after 30s'))).toBe(false);
        expect(canWaitForNetwork(Object.assign(idle, { name: 'AbortError' }))).toBe(false);
    });
});

describe('interrupted subagent output', () => {
    const cut = new TypeError('terminated');
    it('allows at most two text-only restarts per child, even across steps', () => {
        const state = new PendingStepRecovery();
        expect(state.take(cut)).toBe(false);
        for (const allowed of [true, true, false]) {
            state.prepare();
            for (const type of ['start-step', 'reasoning-start', 'text-delta', 'error']) state.observe(type);
            expect(state.take(cut)).toBe(allowed);
            expect(state.take(cut)).toBe(false);
        }
    });

    it('can discard one unfinished local input before there is a tool call', () => {
        const state = new PendingStepRecovery();
        state.prepare();
        state.observe('start-step');
        state.observe('tool-input-start', 'local');
        state.observe('tool-input-delta', 'local');
        state.observe('error');
        expect(state.unfinishedInput).toBe('local');
        expect(state.take(cut)).toBe(true);
        expect(state.take(cut)).toBe(false);
        expect(state.unfinishedInput).toBeUndefined();
        state.prepare();
        expect(state.unfinishedInput).toBeUndefined();
        expect(state.take(cut)).toBe(false);
    });

    it('closes the draft on a second input, a mismatched id, input end, dispatch or approval', () => {
        const state = new PendingStepRecovery();
        for (const event of ['tool-input-start', 'tool-input-delta', 'tool-input-end', 'tool-call', 'tool-approval-request', 'tool-result', 'finish-step']) {
            state.prepare();
            state.observe('tool-input-start', 'first');
            state.observe(event, 'other');
            state.observe('error');
            expect(state.unfinishedInput).toBeUndefined();
            expect(state.take(cut)).toBe(false);
        }
        state.prepare();
        state.observe('tool-call');
        state.observe('tool-input-start', 'new');
        expect(state.take(cut)).toBe(false);
    });

    it('will not restart a tool, completed step, unknown event or policy failure', () => {
        const state = new PendingStepRecovery();
        for (const type of ['tool-call', 'tool-input-start', 'tool-result', 'finish-step', 'unknown', 'abort']) {
            state.prepare();
            for (const event of ['text-start', type, 'text-delta']) state.observe(event);
            expect(state.take(cut)).toBe(false);
        }
        state.prepare();
        state.observe('text-start');
        expect(state.take(gatewayError())).toBe(false);
        expect(state.take(new Error('terminated: insufficient quota'))).toBe(false);
    });

    it('permits an unstarted model call after a header timeout but rules out any tool', () => {
        const state = new PendingStepRecovery();
        const error = new Error('Request timeout: no response headers within 10s');
        state.prepare();
        expect(state.take(error)).toBe(true);
        state.prepare();
        state.observe('tool-call');
        expect(state.take(error)).toBe(false);
    });
});

describe('in-flight network wait', () => {
    function testClock() {
        let now = 0;
        vi.spyOn(Date, 'now').mockImplementation(() => now);
        const pause = async (ms: number) => {
            now += ms;
        };
        return { pause, elapsed: () => now };
    }

    it('requires evidence of a real outage before replaying a stalled child request', async () => {
        const clock = testClock();
        const probe = vi.fn(async () => 401);
        const recovery = new NetworkRecovery(probe, clock.pause);
        const owner = { ...gate(), requireOutage: true };
        await expect(recovery.wait(direct, owner)).resolves.toBe('online');
        expect(clock.elapsed()).toBe(0);
        probe.mockResolvedValueOnce(0);
        await expect(recovery.wait(direct, owner)).resolves.toBe('ready');
        expect(clock.elapsed()).toBeGreaterThan(0);
    });

    it('parks for hours without consuming model attempts, then releases on an unauthenticated 401 from the probe', async () => {
        const clock = testClock();
        const probe = vi.fn(async () => (clock.elapsed() < 5 * 3_600_000 ? 503 : 401));
        const recovery = new NetworkRecovery(probe, clock.pause);
        const owner = gate();
        await expect(recovery.wait(direct, owner)).resolves.toBe('ready');
        expect(clock.elapsed()).toBeGreaterThanOrEqual(5 * 3_600_000);
        expect(clock.elapsed()).toBeLessThan(5 * 3_600_000 + 60_000);
        expect(probe.mock.calls.length).toBeLessThan(310);
        expect(owner.notify).toHaveBeenCalledTimes(probe.mock.calls.length - 1);
    });

    it('checks a configured uplink for loopback only, without following a URL from a provider error', async () => {
        vi.stubEnv('ALMA_NETWORK_RESUME_ROUTES', routes);
        vi.stubEnv('ALMA_NETWORK_RESUME_UPLINK', direct);
        const clock = testClock();
        const probe = vi.fn(async (origin: string) => (origin === local ? 200 : clock.elapsed() === 0 ? 0 : 403));
        await expect(new NetworkRecovery(probe, clock.pause).wait(local, gate())).resolves.toBe('ready');
        expect(probe.mock.calls.map(([o]) => o)).toEqual([local, direct, local, direct]);
        probe.mockClear();
        vi.stubEnv('ALMA_NETWORK_RESUME_UPLINK', 'https://unknown.example');
        await new NetworkRecovery(probe, clock.pause).wait(local, gate());
        expect(probe.mock.calls.map(([o]) => o)).toEqual([local]);
    });

    it('does not restart after stop during backoff or takeover during a probe', async () => {
        const controller = new AbortController();
        const owner = gate(controller);
        owner.notify.mockImplementation(() => controller.abort());
        const probe = vi.fn(async () => 503);
        await expect(new NetworkRecovery(probe).wait(direct, owner)).resolves.toBe('stopped');
        expect(probe).toHaveBeenCalledTimes(1);
        let holds = true;
        const replaced = { ...gate(), current: () => holds };
        const change = async () => {
            holds = false;
            return 200;
        };
        await expect(new NetworkRecovery(change).wait(direct, replaced)).resolves.toBe('stopped');
    });

    it('caps cumulative wait even after progress, and separates simultaneous turns', async () => {
        const clock = testClock();
        const recovery = new NetworkRecovery(async () => {
            throw new Error('offline');
        }, clock.pause);
        const other = new NetworkRecovery(async () => 200, clock.pause);
        await expect(recovery.wait(direct, gate())).resolves.toBe('expired');
        expect(clock.elapsed()).toBe(NETWORK_WAIT_LIMIT_MS);
        recovery.progressed();
        expect(recovery.eligible(direct, gatewayError())).toBe(false);
        expect(other.eligible(direct, gatewayError())).toBe(true);
        await expect(other.wait(direct, gate())).resolves.toBe('ready');
    });

    it('shares the wait ceiling across a completed tool step and records the failure on the partial reply', async () => {
        const clock = testClock();
        const probe = vi.fn(async () => (clock.elapsed() < 3_600_000 ? 503 : 200));
        const recovery = new NetworkRecovery(probe, clock.pause);
        await expect(recovery.wait(direct, gate())).resolves.toBe('ready');
        recovery.progressed();
        probe.mockResolvedValue(503);
        await expect(recovery.wait(direct, gate())).resolves.toBe('expired');
        expect(clock.elapsed()).toBe(NETWORK_WAIT_LIMIT_MS);

        const row = { id: 'partial', message: { role: 'assistant', parts: [] }, metadata: { turnEndReason: 'tool_calls' } };
        const read = () => lastReplyOnPath([row.id], () => row).reply;
        expect(failedNetworkReplyId(row.id, read())).toBe(row.id);
        row.metadata.turnEndReason = 'error';
        expect(outcomeFromReply(read())).toBe('error');
    });

    it('does not mark a new reply, a discarded attempt or a finished answer as a network failure', () => {
        expect(failedNetworkReplyId('old', { messageId: 'new' })).toBeUndefined();
        expect(failedNetworkReplyId(undefined, { messageId: 'new' })).toBeUndefined();
        expect(failedNetworkReplyId('old', null)).toBeUndefined();
        for (const turnEndReason of ['stop', 'abort', 'end_turn', 'length', 'error']) {
            expect(failedNetworkReplyId('same', { messageId: 'same', turnEndReason })).toBeUndefined();
        }
    });

    it('backs off when HEAD succeeds but model requests keep failing, and resets on progress', async () => {
        const clock = testClock();
        const recovery = new NetworkRecovery(async () => 405, clock.pause);
        await recovery.wait(direct, gate());
        expect(clock.elapsed()).toBe(0);
        await recovery.wait(direct, gate());
        expect(clock.elapsed()).toBe(15_000);
        recovery.progressed();
        await recovery.wait(direct, gate());
        expect(clock.elapsed()).toBe(15_000);
    });
});
