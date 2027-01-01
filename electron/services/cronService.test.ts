import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
    files: new Map<string, string>(),
    send: vi.fn(),
    nextThread: 0,
    busy: false,
    threadMetadata: new Map<string, unknown>(),
    threadEffort: new Map<string, string | null>(),
    workspaces: new Map<string, { id: string; isTemporary?: boolean; projectConfig?: string | null }>(),
    createThread: vi.fn((..._args: unknown[]) => ({ id: '' })),
    goneThreads: new Set<string>(),
    settings: '{"chat":{"defaultModel":"test:model"}}',
    getMessage: vi.fn((id: string) => ({
        threadId: id.replace(/^reply:/, ''),
        message: { role: 'assistant', parts: [{ type: 'text', text: 'Reminder delivered' }] },
    })),
}));
vi.mock('../headless/electron-shim', () => ({ app: { isPackaged: false } }));
vi.mock('fs', () => ({
    mkdirSync: vi.fn(),
    existsSync: (p: string) => mocks.files.has(p),
    readFileSync: (p: string) => mocks.files.get(p),
    writeFileSync: (p: string, text: string) => mocks.files.set(p, text),
}));
vi.mock('../database-sqlite', () => ({
    databaseService: {
        getThreadById: vi.fn((id: string) =>
            mocks.goneThreads.has(id)
                ? undefined
                : {
                      id,
                      model: 'test:model',
                      isGenerating: mocks.busy,
                      metadata: mocks.threadMetadata.get(id),
                      reasoningEffort: mocks.threadEffort.get(id),
                  }
        ),
        getSettings: () => ({ settingsData: mocks.settings }),
        getWorkspaceById: vi.fn((id: string) => mocks.workspaces.get(id)),
        getOrCreateDefaultWorkspace: () => ({ id: 'workspace' }),
        createThread: (...args: unknown[]) => {
            mocks.createThread(...args);
            return { id: `isolated-${++mocks.nextThread}` };
        },
        updateThread: vi.fn((id: string, patch: { metadata?: unknown }) => {
            if (patch.metadata) mocks.threadMetadata.set(id, patch.metadata);
        }),
        getMessageById: mocks.getMessage,
        getSqlite: () => ({
            prepare: () => ({ all: () => [{ message: JSON.stringify({ role: 'assistant', parts: [{ type: 'text', text: 'Reminder delivered' }] }) }] }),
        }),
    },
}));
import {
    CronDestinationBusy,
    CronService,
    DEFAULT_CRON_TIMEOUT_SECONDS,
    evaluateActiveGeneration,
    normalizeCronReasoningEffort,
    ORPHANED_RUN_IDLE_MS,
    prepareMainSession,
    resolveTimeoutSeconds,
    validateReasoningEffort,
    validateTimeoutSeconds,
    type CronJobPayload,
} from './cronService';
import { readLiveIntervalPhase } from './liveIntervalPhases';

describe('one-shot cron lifecycle', () => {
    let service: CronService;
    beforeEach(() => {
        vi.useFakeTimers();
        vi.setSystemTime(new Date('2026-09-12T16:04:27Z'));
        mocks.files.clear();
        mocks.send.mockClear();
        mocks.nextThread = 0;
        mocks.busy = false;
        mocks.threadMetadata.clear();
        mocks.threadEffort.clear();
        mocks.workspaces.clear();
        mocks.createThread.mockClear();
        mocks.goneThreads.clear();
        service = new CronService(1);
        service['ws'] = { readyState: 1, send: mocks.send, close: vi.fn() } as unknown as NonNullable<(typeof service)['ws']>;
        service.setPostToThread(() => 'posted');
    });
    afterEach(() => {
        service.stop();
        vi.useRealTimers();
    });
    function add(mode: 'main' | 'isolated' = 'main', schedule = '2026-09-12T16:07:27Z') {
        return service.addJob({
            name: 'three-minute reminder',
            scheduleType: 'at',
            schedule,
            executionMode: mode,
            payload: { threadId: 'current-thread', systemEvent: 'Remind me' },
        });
    }
    function complete(jobId: string) {
        const info = service['activeIsolatedGenerations'].get(jobId)!;
        service['handleWsMessage']({
            type: 'generation_completed',
            data: {
                threadId: info.threadId,
                source: 'cron',
                cronRunId: info.runId,
                cronAttemptId: info.attemptId,
                assistantMessageId: `reply:${info.threadId}`,
            },
        });
    }
    it('notifies after persisted mutations and run receipts without letting a UI failure cancel work', async () => {
        service.stop();
        const changed = vi.fn(() => {
            expect([...mocks.files.keys()].some(path => path.endsWith('jobs.json'))).toBe(true);
        });
        service = new CronService(1, changed);
        service['ws'] = { readyState: 1, send: mocks.send, close: vi.fn() } as unknown as NonNullable<(typeof service)['ws']>;
        const job = add();
        expect(changed).toHaveBeenCalledTimes(1);
        service.toggleJob(job.id, false);
        expect(changed).toHaveBeenCalledTimes(2);
        service.updateJob(job.id, { name: 'updated' });
        expect(changed).toHaveBeenCalledTimes(3);
        await service.runJobNow(job.id);
        const startedCalls = changed.mock.calls.length;
        complete(job.id);
        expect(changed.mock.calls.length).toBeGreaterThan(startedCalls);
        expect(service.getJobRuns(job.id)[0].result).toBe('Reminder delivered');
        changed.mockImplementation(() => {
            throw new Error('Disconnected UI');
        });
        expect(() => service.toggleJob(job.id, false)).not.toThrow();
        expect(service.getJob(job.id)?.enabled).toBe(false);
    });
    it('publishes the live interval phase on start and callback, and clears it on pause or stop', async () => {
        const start = Date.now();
        const job = service.addJob({
            name: 'interval phase',
            scheduleType: 'every',
            schedule: '5m',
            executionMode: 'main',
            payload: { threadId: 'current-thread' },
        });
        expect(readLiveIntervalPhase(job.id)?.nextTickAt).toBe(start + 300_000);
        await vi.advanceTimersByTimeAsync(300_000);
        expect(readLiveIntervalPhase(job.id)?.nextTickAt).toBe(start + 600_000);
        complete(job.id);
        service.toggleJob(job.id, false);
        expect(readLiveIntervalPhase(job.id)).toBeNull();
        await vi.advanceTimersByTimeAsync(1000);
        service.toggleJob(job.id, true);
        expect(readLiveIntervalPhase(job.id)?.nextTickAt).toBe(Date.now() + 300_000);
        service.stop();
        expect(readLiveIntervalPhase(job.id)).toBeNull();
    });
    it('rejects invalid interval creation or edits before persisting or destroying the working timer', () => {
        for (const schedule of ['0s', '25d']) {
            expect(() => service.addJob({ name: 'invalid', scheduleType: 'every', schedule })).toThrow();
        }
        expect(service.listJobs()).toHaveLength(0);
        const job = service.addJob({ name: 'valid', scheduleType: 'every', schedule: '5m' });
        const before = readLiveIntervalPhase(job.id);
        expect(() => service.updateJob(job.id, { schedule: '0s', name: 'must not overwrite' })).toThrow();
        expect(service.getJob(job.id)?.name).toBe('valid');
        expect(service.getJob(job.id)?.schedule).toBe('5m');
        expect(readLiveIntervalPhase(job.id)).toEqual(before);
    });
    it.each(['main', 'isolated'] as const)('does not abort %s generation on dispatch; retains its receipt', async mode => {
        const job = add(mode);
        await vi.advanceTimersByTimeAsync(180_000);
        expect(service.getJob(job.id)?.enabled).toBe(false);
        expect(service.getJobRuns(job.id)).toHaveLength(1);
        expect(service.getJobRuns(job.id)[0].completedAt).toBeNull();
        // the run names its conversation, so its history can open it
        expect(service.getJobRuns(job.id)[0].threadId).toBe(service['activeIsolatedGenerations'].get(job.id)!.threadId);
        expect(mocks.send.mock.calls.map(([raw]) => JSON.parse(raw).type)).toEqual(['generate_response']);
        complete(job.id);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(3000);
        expect(service.getJobRuns(job.id)).toHaveLength(1);
        expect(service.getJobRuns(job.id)[0]).toMatchObject({ result: 'Reminder delivered', error: mode === 'main' ? '[Delivery Success]' : null });
        expect(service.getJobRuns(job.id)[0].completedAt).not.toBeNull();
        expect(service['activeIsolatedGenerations'].has(job.id)).toBe(false);
        expect(service.getJob(job.id)?.runCount).toBe(1);
    });
    it.each(['main', 'isolated'] as const)('retries a consumed %s one-shot in the same execution mode and run', async mode => {
        const job = add(mode);
        await vi.advanceTimersByTimeAsync(180_000);
        const first = service['activeIsolatedGenerations'].get(job.id)!;
        const event = {
            type: 'generation_error',
            data: { threadId: first.threadId, error: 'temporary error', source: 'cron', cronRunId: first.runId, cronAttemptId: first.attemptId },
        };
        service['handleWsMessage'](event);
        service['handleWsMessage'](event);
        await vi.advanceTimersByTimeAsync(5000);
        const second = service['activeIsolatedGenerations'].get(job.id)!;
        expect(second.retryCount).toBe(1);
        expect(second.runId).toBe(first.runId);
        expect(second.threadId).not.toBe(first.threadId);
        expect(second.deliverThreadId).toBe(mode === 'main' ? 'current-thread' : undefined);
        expect(service.getJobRuns(job.id)).toHaveLength(1);
        expect(service.getJobRuns(job.id)[0].threadId).toBe(second.threadId);
        expect(mocks.send).toHaveBeenCalledTimes(2);
        service['handleWsMessage'](event); // late duplicate from the prior attempt
        await vi.advanceTimersByTimeAsync(10_000);
        expect(mocks.send).toHaveBeenCalledTimes(2);
    });
    it.each(['main', 'isolated'] as const)('retries a %s run started by hand on a paused job (Discord: pseudoyu)', async mode => {
        const job = add(mode);
        service.toggleJob(job.id, false);
        await service.runJobNow(job.id);
        const first = service['activeIsolatedGenerations'].get(job.id)!;
        service['handleWsMessage']({
            type: 'generation_error',
            data: { threadId: first.threadId, error: 'Cannot connect to API', source: 'cron', cronRunId: first.runId, cronAttemptId: first.attemptId },
        });
        await vi.advanceTimersByTimeAsync(5000);
        const second = service['activeIsolatedGenerations'].get(job.id)!;
        expect(second.retryCount).toBe(1);
        expect(service.getJobRuns(job.id).map(r => r.error)).not.toContain('Job disabled before retry');
        expect(mocks.send).toHaveBeenCalledTimes(2);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(3000);
        expect(service['consumedOneShots'].has(job.id)).toBe(false);
        expect(service.getJob(job.id)?.enabled).toBe(false);
    });
    it('explicit deletion cancels a pending retry, but preserves aborted history', async () => {
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        service['handleWsMessage']({
            type: 'generation_error',
            data: { threadId: info.threadId, error: 'temporary', source: 'cron', cronRunId: info.runId, cronAttemptId: info.attemptId },
        });
        service.removeJob(job.id);
        await vi.advanceTimersByTimeAsync(20_000);
        expect(mocks.send.mock.calls.map(([raw]) => JSON.parse(raw).type)).toEqual(['generate_response']);
        expect(service.getJobRuns(job.id)[0].error).toBe('Job removed while running');
        expect(service.getJob(job.id)).toBeNull();
    });
    it('past-due one-shots are consumed before generation and cannot fire again on reload', async () => {
        const job = add('main', '2026-09-12T16:00:00Z');
        await vi.advanceTimersByTimeAsync(0);
        expect(service.getJob(job.id)?.enabled).toBe(false);
        service['loadAndScheduleAll']();
        expect(mocks.send).toHaveBeenCalledTimes(1);
    });
    it('deleting during delivery does not add a spurious successful run', async () => {
        const job = add();
        service.updateJob(job.id, { payload: { ...job.payload, deliverTo: 'test-chat' } });
        let finish!: () => void;
        service['sendToTelegram'] = () =>
            new Promise(resolve => {
                finish = resolve;
            });
        await vi.advanceTimersByTimeAsync(180_000);
        complete(job.id);
        service.removeJob(job.id);
        finish();
        await vi.advanceTimersByTimeAsync(3000);
        expect(service.getJobRuns(job.id)).toHaveLength(1);
        expect(service.getJobRuns(job.id)[0].error).toBe('Job removed while running');
    });
    it.each([undefined, 'telegram', 'discord', 'weixin', 'feishu', 'lark'] as const)(
        'routes only by explicit platform, not numeric target: %s',
        async deliveryPlatform => {
            const job = add('isolated');
            service.updateJob(job.id, { payload: { deliverTo: '123456789012345678', deliveryPlatform } });
            const telegram = vi.fn(async () => {});
            const discord = vi.fn(async () => {});
            const weixin = vi.fn(async () => {});
            const feishu = vi.fn(async () => {});
            const lark = vi.fn(async () => {});
            service.setSendToTelegram(telegram);
            service.setSendToDiscord(discord);
            service.setSendToWeixin(weixin);
            service.setSendToFeishu(feishu);
            service.setSendToLark(lark);
            await vi.advanceTimersByTimeAsync(180_000);
            const text = 'r'.repeat(5000) + '😀尾部';
            const info = service['activeIsolatedGenerations'].get(job.id)!;
            mocks.getMessage.mockReturnValueOnce({ threadId: info.threadId, message: { role: 'assistant', parts: [{ type: 'text', text }] } });
            complete(job.id);
            await vi.advanceTimersByTimeAsync(0);
            const sends = { telegram, discord, weixin, feishu, lark };
            const selected = deliveryPlatform ?? 'telegram';
            expect(sends[selected]).toHaveBeenCalledExactlyOnceWith('123456789012345678', text);
            for (const [name, fn] of Object.entries(sends)) if (name !== selected) expect(fn).not.toHaveBeenCalled();
            expect(service.getJobRuns(job.id)[0]).toMatchObject({ result: text, error: '[Delivery Success]' });
            const request = JSON.parse(mocks.send.mock.calls[0][0]);
            expect(request.data.userMessage.parts[0].text).toContain(`${deliveryPlatform ?? 'telegram'} target`);
        }
    );
    it('never falls back to Telegram when the explicitly selected Discord callback is missing', async () => {
        const job = add();
        service.updateJob(job.id, { payload: { deliverTo: '123', deliveryPlatform: 'discord' } });
        const telegram = vi.fn(async () => {});
        service.setSendToTelegram(telegram);
        await vi.advanceTimersByTimeAsync(180_000);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(telegram).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)[0].error).toContain('[Delivery Failed] Discord');
    });
    it('names WeChat when a weixin target has no sender', async () => {
        const job = add();
        service.updateJob(job.id, { payload: { deliverTo: 'wxid_user', deliveryPlatform: 'weixin' } });
        const telegram = vi.fn(async () => {});
        service.setSendToTelegram(telegram);
        await vi.advanceTimersByTimeAsync(180_000);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(telegram).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)[0].error).toContain('[Delivery Failed] WeChat');
    });
    it('names Feishu when a feishu target has no sender', async () => {
        const job = add();
        service.updateJob(job.id, { payload: { deliverTo: 'oc_chat', deliveryPlatform: 'feishu' } });
        const telegram = vi.fn(async () => {});
        service.setSendToTelegram(telegram);
        await vi.advanceTimersByTimeAsync(180_000);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(telegram).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)[0].error).toContain('[Delivery Failed] Feishu');
    });
    it('records rejection from the selected adapter as delivery failure', async () => {
        const job = add();
        service.updateJob(job.id, { payload: { deliverTo: '123', deliveryPlatform: 'discord' } });
        service.setSendToDiscord(async () => {
            throw new Error('not acknowledged');
        });
        await vi.advanceTimersByTimeAsync(180_000);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(service.getJobRuns(job.id)[0].error).toBe('[Delivery Failed] not acknowledged');
    });
    it('rejects invalid platform creation/updates before changing the working job', () => {
        const payload: CronJobPayload = {};
        Reflect.set(payload, 'deliveryPlatform', 'unknown-channel');
        expect(() => service.addJob({ name: 'invalid', scheduleType: 'every', schedule: '5m', payload })).toThrow('deliveryPlatform');
        expect(service.listJobs()).toHaveLength(0);
        const job = add();
        expect(() => service.updateJob(job.id, { name: 'must not persist', payload })).toThrow('deliveryPlatform');
        expect(service.getJob(job.id)?.name).toBe('three-minute reminder');
        expect(service.getJob(job.id)?.payload.deliveryPlatform).toBeUndefined();
    });
    it('a late acknowledgement after stop cannot close a new run for the same job', async () => {
        const job = add();
        service.updateJob(job.id, { payload: { deliverTo: '123' } });
        let acknowledge!: () => void;
        service.setSendToTelegram(
            () =>
                new Promise(resolve => {
                    acknowledge = resolve;
                })
        );
        await vi.advanceTimersByTimeAsync(180_000);
        complete(job.id);
        const firstRun = service.getJobRuns(job.id)[0].id;
        service.stop();
        service['ws'] = { readyState: 1, send: mocks.send, close: vi.fn() } as unknown as NonNullable<(typeof service)['ws']>;
        service['stopped'] = false;
        await service.runJobNow(job.id);
        const secondRun = service.getJobRuns(job.id).find(run => run.id !== firstRun)!;
        acknowledge();
        await vi.advanceTimersByTimeAsync(0);
        expect(secondRun.completedAt).toBeNull();
        expect(service.getJobRuns(job.id).find(run => run.id === firstRun)?.error).toBe('Service stopped before completion was verified');
    });
    it('ignores unrelated turns and never falls back to an older reply for empty output', async () => {
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        service['handleWsMessage']({ type: 'generation_completed', data: { threadId: 'current-thread', source: 'app', assistantMessageId: 'old-reply' } });
        expect(service.getJobRuns(job.id)[0].completedAt).toBeNull();
        mocks.getMessage.mockReturnValueOnce({
            threadId: service['activeIsolatedGenerations'].get(job.id)!.threadId,
            message: { role: 'assistant', parts: [] },
        });
        const post = vi.fn(() => 'posted');
        service.setPostToThread(post);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        // A main job with no delivery target says so in its conversation (alma-releases#789).
        expect(service.getJobRuns(job.id)[0].error).toBe('Generation completed without a text result [Failure Notice Sent]');
        expect(post).toHaveBeenCalledWith(
            'current-thread',
            `⚠️ Scheduled task "${job.name}" failed: Generation completed without a text result`,
            expect.objectContaining({ type: 'routine', jobId: job.id })
        );
    });
    it('delivers a reminder whose final answer came through AttemptCompletion', async () => {
        // Discord (SSNQ): runs failed with "without a text result" and nothing reached the channel.
        const job = add('isolated');
        const sent = vi.fn(async () => {});
        service.updateJob(job.id, { payload: { deliverTo: '123' } });
        service.setSendToTelegram(sent);
        await vi.advanceTimersByTimeAsync(180_000);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        mocks.getMessage.mockReturnValueOnce({
            threadId: info.threadId,
            message: {
                role: 'assistant',
                parts: [{ type: 'tool-AttemptCompletion', state: 'output-available', input: { result: 'Stand up' }, output: { result: 'Stand up' } }],
            },
        });
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(sent).toHaveBeenCalledWith('123', 'Stand up');
        expect(service.getJobRuns(job.id)[0].error).toBe('[Delivery Success]');
    });
    it('a one-shot more than 24.86 days out waits for its due time instead of firing on creation or re-enable', async () => {
        // Node clamps timer delays above 2^31-1 ms to 1 ms; a 33-day reminder used to dispatch immediately.
        const job = add('main', '2026-10-15T16:04:27Z');
        await vi.advanceTimersByTimeAsync(3 * 60_000);
        expect(mocks.send).not.toHaveBeenCalled();
        expect(service.getJob(job.id)?.enabled).toBe(true);
        service.toggleJob(job.id, false);
        service.toggleJob(job.id, true);
        await vi.advanceTimersByTimeAsync(15_000);
        expect(mocks.send).not.toHaveBeenCalled();
        // Hop across the 2^31 ms boundary, still short of the due time.
        await vi.advanceTimersByTimeAsync(30 * 24 * 60 * 60 * 1000);
        expect(mocks.send).not.toHaveBeenCalled();
        await vi.advanceTimersByTimeAsync(3 * 24 * 60 * 60 * 1000);
        expect(mocks.send).toHaveBeenCalledTimes(1);
        expect(service.getJob(job.id)?.enabled).toBe(false);
    });
    it('normalizes a relative one-shot to its original absolute due time', () => {
        const job = add('main', '3m');
        expect(job.schedule).toBe('2026-09-12T16:07:27.000Z');
        vi.setSystemTime(new Date('2026-09-12T16:05:27Z'));
        service['loadAndScheduleAll']();
        expect(service.getJob(job.id)?.schedule).toBe(job.schedule);
    });
    it.each(['无需重复操作，三分钟已到。', '(no output)', '（无输出）'])('only the no-output sentinel suppresses delivery: %s', async text => {
        const job = add();
        service.updateJob(job.id, { payload: { ...job.payload, deliverTo: 'test-chat' } });
        const deliver = vi.fn(async () => {});
        service['sendToTelegram'] = deliver;
        await vi.advanceTimersByTimeAsync(180_000);
        mocks.getMessage.mockReturnValueOnce({
            threadId: service['activeIsolatedGenerations'].get(job.id)!.threadId,
            message: { role: 'assistant', parts: [{ type: 'text', text }] },
        });
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        const quiet = text !== '无需重复操作，三分钟已到。';
        expect(deliver).toHaveBeenCalledTimes(quiet ? 0 : 1);
        expect(service.getJobRuns(job.id)[0].error).toBe(quiet ? '[Delivery Skipped] Nothing to report' : '[Delivery Success]');
    });
    it.each(['discord', 'telegram', 'weixin', 'feishu', 'lark'] as const)(
        'omits multi-step tool narration from external %s delivery',
        async deliveryPlatform => {
            const job = add('isolated');
            service.updateJob(job.id, { payload: { deliverTo: 'target-1', deliveryPlatform } });
            const deliver = vi.fn(async () => {});
            const setters = {
                discord: () => service.setSendToDiscord(deliver),
                telegram: () => service.setSendToTelegram(deliver),
                weixin: () => service.setSendToWeixin(deliver),
                feishu: () => service.setSendToFeishu(deliver),
                lark: () => service.setSendToLark(deliver),
            };
            setters[deliveryPlatform]();
            await vi.advanceTimersByTimeAsync(180_000);
            const info = service['activeIsolatedGenerations'].get(job.id)!;
            mocks.getMessage.mockReturnValueOnce({
                threadId: info.threadId,
                message: {
                    role: 'assistant',
                    parts: [
                        { type: 'text', text: '我先查一下服务状态。' },
                        { type: 'tool-Bash', state: 'output-available', input: {}, output: 'ok' },
                        { type: 'text', text: '再核对一下最新日志。' },
                        { type: 'dynamic-tool', state: 'output-available', input: {}, output: 'clean' },
                        { type: 'text', text: '每日巡检结果：所有服务运行正常。' },
                    ] as never[],
                },
            });
            complete(job.id);
            await vi.advanceTimersByTimeAsync(0);
            expect(deliver).toHaveBeenCalledExactlyOnceWith('target-1', '每日巡检结果：所有服务运行正常。');
            expect(service.getJobRuns(job.id)[0]).toMatchObject({
                result: '每日巡检结果：所有服务运行正常。',
                error: '[Delivery Success]',
            });
        }
    );
    it('falls back to full text for external delivery when post-tool text is empty', async () => {
        const job = add('isolated');
        service.updateJob(job.id, { payload: { deliverTo: 'chan-1', deliveryPlatform: 'discord' } });
        const deliver = vi.fn(async () => {});
        service.setSendToDiscord(deliver);
        await vi.advanceTimersByTimeAsync(180_000);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        mocks.getMessage.mockReturnValueOnce({
            threadId: info.threadId,
            message: {
                role: 'assistant',
                parts: [
                    { type: 'text', text: '巡检完成，发现 1 条告警。' },
                    { type: 'tool-Bash', state: 'output-available', input: {}, output: 'logged' },
                    { type: 'text', text: '   ' },
                ] as never[],
            },
        });
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(deliver).toHaveBeenCalledExactlyOnceWith('chan-1', '巡检完成，发现 1 条告警。');
        expect(service.getJobRuns(job.id)[0]).toMatchObject({
            result: '巡检完成，发现 1 条告警。',
            error: '[Delivery Success]',
        });
    });
    it('skips external delivery when only intermediate narration precedes a quiet sentinel', async () => {
        const job = add('isolated');
        service.updateJob(job.id, { payload: { deliverTo: 'chan-1', deliveryPlatform: 'discord' } });
        const deliver = vi.fn(async () => {});
        service.setSendToDiscord(deliver);
        await vi.advanceTimersByTimeAsync(180_000);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        mocks.getMessage.mockReturnValueOnce({
            threadId: info.threadId,
            message: {
                role: 'assistant',
                parts: [
                    { type: 'text', text: '我先检查一下有没有新版本。' },
                    { type: 'tool-Bash', state: 'output-available', input: {}, output: 'none' },
                    { type: 'text', text: '(no output)' },
                ] as never[],
            },
        });
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(deliver).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)[0]).toMatchObject({
            result: '(no output)',
            error: '[Delivery Skipped] Nothing to report',
        });
    });
    it('runs a main-session routine out of sight and posts only its reply into the conversation', async () => {
        const post = vi.fn(() => 'posted-1');
        service.setPostToThread(post);
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        const sent = JSON.parse(mocks.send.mock.calls[0][0]).data;
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        expect(sent.threadId).toBe(info.threadId);
        expect(sent.threadId).not.toBe('current-thread');
        expect(info.deliverThreadId).toBe('current-thread');
        expect(sent.userMessage.parts[0].text).not.toContain('[System Event');
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(post).toHaveBeenCalledWith('current-thread', 'Reminder delivered', {
            type: 'routine',
            jobId: job.id,
            runId: info.runId,
            title: job.name,
            threadId: info.threadId,
        });
        expect(service.getJobRuns(job.id)[0]).toMatchObject({ result: 'Reminder delivered', error: '[Delivery Success]' });
    });
    it.each(['(no output)', 'HEARTBEAT_OK', '（无输出）', '(无输出)', '**(no output)**'])(
        'posts nothing when the routine has nothing to say (%s)',
        async text => {
            const post = vi.fn(() => 'posted-1');
            service.setPostToThread(post);
            const job = add();
            await vi.advanceTimersByTimeAsync(180_000);
            const info = service['activeIsolatedGenerations'].get(job.id)!;
            mocks.getMessage.mockReturnValueOnce({ threadId: info.threadId, message: { role: 'assistant', parts: [{ type: 'text', text }] } });
            complete(job.id);
            await vi.advanceTimersByTimeAsync(0);
            expect(post).not.toHaveBeenCalled();
            expect(service.getJobRuns(job.id)[0].error).toBe('[Delivery Skipped] Nothing to report');
        }
    );
    it.each([
        ['with its text', 'done', 'done'],
        ['with no text to say', '(no output)', ''],
    ])('posts the cards a main-session routine drew %s (Discord: ogremagi)', async (_label, said, body) => {
        const post = vi.fn(() => 'posted-1');
        service.setPostToThread(post);
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        const card = {
            type: 'tool-widgetRenderer',
            toolCallId: 'call-1',
            state: 'output-available',
            input: { title: 'test', description: 'd', html: '<div>hello</div>' },
            output: { rendered: true },
            callProviderMetadata: { openai: { itemId: 'fc_run_only' } },
        };
        const streaming = { type: 'tool-pieChart', toolCallId: 'call-2', state: 'input-streaming', input: {} };
        const readme = { type: 'tool-widgetReadme', toolCallId: 'call-0', state: 'output-available', input: {}, output: 'guide' };
        mocks.getMessage.mockReturnValueOnce({
            threadId: info.threadId,
            message: { role: 'assistant', parts: [readme, card, streaming, { type: 'text', text: said }] as never[] },
        });
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(post).toHaveBeenCalledTimes(1);
        const [threadId, text, , , cards] = post.mock.calls[0] as unknown as [string, string, unknown, unknown, unknown[]];
        expect(threadId).toBe('current-thread');
        expect(text).toBe(body);
        expect(cards).toEqual([
            { type: 'tool-widgetRenderer', toolCallId: 'call-1', state: 'output-available', input: card.input, output: { rendered: true } },
        ]);
        expect(service.getJobRuns(job.id)[0].error).toBe('[Delivery Success]');
    });
    it('posts nothing, and does not fail, when a main-session routine only used tools', async () => {
        const post = vi.fn(() => 'posted-1');
        service.setPostToThread(post);
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        const tool = { type: 'tool-Bash', state: 'output-available', input: {}, output: 'ok' };
        mocks.getMessage.mockReturnValueOnce({ threadId: info.threadId, message: { role: 'assistant', parts: [tool] as never[] } });
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(post).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)[0].error).toBe('[Delivery Skipped] Nothing to report');
    });
    it('posts only what the routine finally said, never its narration or a silent answer', async () => {
        const post = vi.fn(() => 'posted-1');
        service.setPostToThread(post);
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        const tool = { type: 'tool-Bash', state: 'output-available', input: {}, output: 'tabs' };
        mocks.getMessage.mockReturnValueOnce({
            threadId: info.threadId,
            message: { role: 'assistant', parts: [{ type: 'text', text: "I'll check the Slack tabs first." }, tool, { type: 'text', text: '(no output)' }] },
        });
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(post).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)[0].error).toBe('[Delivery Skipped] Nothing to report');
    });
    it('a routine reply drops the narration between its tool calls', async () => {
        const post = vi.fn(() => 'posted-1');
        service.setPostToThread(post);
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        const tool = { type: 'tool-Bash', state: 'output-available', input: {}, output: 'tabs' };
        mocks.getMessage.mockReturnValueOnce({
            threadId: info.threadId,
            message: { role: 'assistant', parts: [{ type: 'text', text: '我来看一下 Slack' }, tool, { type: 'text', text: 'Josh 在等你回那份 infra 计划。' }] },
        });
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(post).toHaveBeenCalledWith('current-thread', 'Josh 在等你回那份 infra 计划。', expect.anything());
    });
    it('a routine reply quotes the message that asked for it, in that conversation only', async () => {
        const post = vi.fn(() => 'posted-1');
        service.setPostToThread(post);
        const replyTo = { messageId: 'u1', threadId: 'current-thread', role: 'user' as const, excerpt: 'remind me in 3 minutes' };
        const job = add();
        service.updateJob(job.id, { payload: { ...job.payload, replyTo } });
        await vi.advanceTimersByTimeAsync(180_000);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(post).toHaveBeenCalledWith('current-thread', 'Reminder delivered', expect.anything(), replyTo);

        const other = vi.fn(() => 'posted-2');
        service.setPostToThread(other);
        const elsewhere = add();
        service.updateJob(elsewhere.id, { payload: { ...elsewhere.payload, replyTo: { ...replyTo, threadId: 'another-thread' } } });
        await vi.advanceTimersByTimeAsync(180_000);
        complete(elsewhere.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(other).toHaveBeenCalledWith('current-thread', 'Reminder delivered', expect.anything());
    });
    it('waits for a busy conversation before posting a routine reply', async () => {
        let busy = true;
        const post = vi.fn(() => (busy ? null : 'posted-1'));
        service.setPostToThread(post);
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(service.getJobRuns(job.id)[0].completedAt).toBeNull();
        busy = false;
        await vi.advanceTimersByTimeAsync(2000);
        expect(post).toHaveBeenCalledTimes(2);
        expect(service.getJobRuns(job.id)[0].error).toBe('[Delivery Success]');
    });
    it('runs a routine for a busy conversation in its side thread at once, without touching the user turn', async () => {
        mocks.busy = true;
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        expect(mocks.send).toHaveBeenCalledOnce();
        const sent = JSON.parse(mocks.send.mock.calls[0][0] as string);
        expect(sent.data.threadId).not.toBe('current-thread');
        expect(service.getJobRuns(job.id)[0].completedAt).toBeNull();
    });
    it('deleting a running reminder never aborts an unrelated user generation', async () => {
        mocks.busy = true;
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        service.removeJob(job.id);
        expect(mocks.send.mock.calls.map(c => JSON.parse(c[0] as string).data?.threadId)).not.toContain('current-thread');
        expect(service.getJobRuns(job.id)).toHaveLength(1);
        expect(service.getJobRuns(job.id)[0].error).toBe('Job removed while running');
    });
    it('runs simultaneous routines for the same conversation side by side, not one after another', async () => {
        const first = add();
        const second = add();
        await vi.advanceTimersByTimeAsync(180_000);
        expect(mocks.send).toHaveBeenCalledTimes(2);
        complete(first.id);
        complete(second.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(service.getJobRuns(first.id)[0].error).toBe('[Delivery Success]');
        expect(service.getJobRuns(second.id)[0].error).toBe('[Delivery Success]');
    });
    it('waits for an unavailable socket rather than consuming a reminder without dispatch', async () => {
        Object.defineProperty(service['ws'], 'readyState', { value: 0, configurable: true });
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        expect(mocks.send).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)[0].completedAt).toBeNull();
        Object.defineProperty(service['ws'], 'readyState', { value: 1, configurable: true });
        await vi.advanceTimersByTimeAsync(1000);
        expect(mocks.send).toHaveBeenCalledOnce();
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(service.getJobRuns(job.id)[0].result).toBe('Reminder delivered');
    });
    it('reconnects a socket left CLOSING with no close event instead of failing every run', async () => {
        // A server-side terminate mid-frame can leave the client CLOSING for
        // good: no 'close', so no scheduled reconnect (pseudoyu, 0.4.1024).
        const stuck = { readyState: 2, send: vi.fn(), close: vi.fn(), terminate: vi.fn() };
        service['ws'] = stuck as unknown as NonNullable<(typeof service)['ws']>;
        const connect = vi.spyOn(service as unknown as { connectWebSocket: () => void }, 'connectWebSocket').mockImplementation(() => {
            service['ws'] = { readyState: 1, send: mocks.send, close: vi.fn() } as unknown as NonNullable<(typeof service)['ws']>;
        });
        const job = add('isolated');
        await vi.advanceTimersByTimeAsync(180_000);
        expect(connect).toHaveBeenCalled();
        expect(mocks.send).toHaveBeenCalledOnce();
        expect(service.getJobRuns(job.id)[0].error ?? '').not.toContain('WebSocket not connected');
    });
    it('the watchdog revives a dead socket even when no run is due', () => {
        service['ws'] = { readyState: 3, send: vi.fn(), close: vi.fn(), terminate: vi.fn() } as unknown as NonNullable<(typeof service)['ws']>;
        const connect = vi.spyOn(service as unknown as { connectWebSocket: () => void }, 'connectWebSocket').mockImplementation(() => {});
        service['cleanupStuckGenerations']();
        expect(connect).toHaveBeenCalledOnce();
    });
    // pseudoyu (11-26): an update restart cut a routine off mid-run; the
    // thread's recovery turn finished it, but the run stayed failed with
    // "Backend restarted before completion was verified" and its reply was
    // never posted.
    function restart() {
        const restarted = new CronService(1);
        restarted['ws'] = { readyState: 1, send: mocks.send, close: vi.fn() } as unknown as NonNullable<(typeof restarted)['ws']>;
        const post = vi.fn(() => 'posted-after-restart');
        restarted.setPostToThread(post);
        restarted['loadFromFile']();
        return { restarted, post };
    }
    it('rejects assigning a routine to a bot when Node owns the scheduler', () => {
        const payload = { botId: 'designer' };
        expect(() => service.addJob({ name: 'check', scheduleType: 'every', schedule: '5m', payload })).toThrow(/Go scheduler/);
        const job = add();
        expect(() => service.updateJob(job.id, { name: 'changed', payload })).toThrow(/Go scheduler/);
        expect(service.listJobs()).toEqual([job]);
        expect(service.updateJob(job.id, { payload: { botId: 'alma' } })).toMatchObject({ id: job.id });
    });
    it('keeps a stored bot routine for Go without using the default chat on a tick or a manual run', async () => {
        const job = add();
        service.stop();
        const jobs = [...mocks.files.keys()].find(p => p.endsWith('jobs.json'))!;
        mocks.files.set(jobs, JSON.stringify([{ ...job, payload: { agentTurn: 'private', botId: 'designer' } }]));
        const { restarted, post } = restart();
        try {
            restarted.setObserver({ beforeRun: () => null, mainThreadId: () => 'personal', onRunStart: vi.fn(), onRunEnd: vi.fn() });
            restarted['loadAndScheduleAll']();
            await vi.advanceTimersByTimeAsync(180_000);
            expect(mocks.send).not.toHaveBeenCalled();
            expect(restarted.getJob(job.id)?.enabled).toBe(true);
            await expect(restarted.runJobNow(job.id)).rejects.toThrow(/Go scheduler/);
            restarted.toggleJob(job.id, false);
            expect(() => restarted.toggleJob(job.id, true)).toThrow(/Go scheduler/);
            expect(restarted.getJob(job.id)?.enabled).toBe(false);
            expect(post).not.toHaveBeenCalled();
            expect(mocks.createThread).not.toHaveBeenCalled();
            expect(restarted.updateJob(job.id, { executionMode: 'isolated', payload: { botId: '' } })?.payload.botId).toBe('');
            await restarted.runJobNow(job.id);
            expect(mocks.send).toHaveBeenCalledOnce();
        } finally {
            restarted.stop();
        }
    });
    function storedBotJob(extra: CronJobPayload = {}) {
        const job = add();
        const jobs = [...mocks.files.keys()].find(p => p.endsWith('jobs.json'))!;
        const payload = {
            botId: 'designer',
            agentTurn: 'Review',
            sourceThreadId: 'origin',
            threadId: 'bot-dm',
            deliverTo: 'old-channel',
            deliveryPlatform: 'discord',
            ...extra,
        };
        mocks.files.set(jobs, JSON.stringify([{ ...job, payload }]));
        return job;
    }
    it('does not send an inherited bot routine to the former channel after an owner-only edit', async () => {
        const { id } = storedBotJob();
        const send = vi.fn();
        service.setSendToDiscord(send);
        service.updateJob(id, { executionMode: 'isolated', payload: { botId: '' } });
        await service.runJobNow(id);
        complete(id);
        await vi.advanceTimersByTimeAsync(0);
        expect(send).not.toHaveBeenCalled();
        const payload = service.listJobs()[0].payload;
        expect(payload.sourceThreadId).toBe('origin');
        expect(payload.threadId).toBeUndefined();
        expect(payload.deliverTo).toBeUndefined();
        expect(payload.deliveryPlatform).toBeUndefined();
    });
    it('keeps the explicit destination when taking an inherited bot routine back to Alma', () => {
        const { id } = storedBotJob();
        const payload = { botId: 'alma', threadId: 'new-chat', deliverTo: 'new-channel', deliveryPlatform: 'feishu' as const };
        expect(service.updateJob(id, { payload })?.payload).toMatchObject(payload);
    });
    it('uses the default platform for a new address without inheriting the old bot platform', async () => {
        const { id } = storedBotJob();
        const send = vi.fn();
        service.setSendToTelegram(send);
        service.updateJob(id, { executionMode: 'isolated', payload: { botId: 'alma', deliverTo: 'new-chat' } });
        await service.runJobNow(id);
        complete(id);
        await vi.advanceTimersByTimeAsync(0);
        expect(send).toHaveBeenCalledWith('new-chat', 'Reminder delivered');
    });
    it.each(['botCheckIn', 'personalCheckIn', 'viaAgent'] as const)('refuses to reassign an inherited %s routine', flag => {
        const { id, name } = storedBotJob({ [flag]: true });
        expect(() => service.updateJob(id, { name: 'changed', payload: { botId: '', [flag]: false } })).toThrow(/check-in or personal agent/);
        expect(service.listJobs()[0]).toMatchObject({ name, payload: { botId: 'designer', [flag]: true, deliverTo: 'old-channel' } });
    });
    it.each(['main', 'isolated'] as const)('keeps the %s destination while connecting and running', async mode => {
        const job = add(mode);
        const send = vi.fn();
        service.setSendToDiscord(send);
        const patch = { name: 'changed', payload: { deliveryPlatform: 'discord' as const, deliverTo: 'channel' } };
        const run = service.runJobNow(job.id);
        expect(() => service.updateJob(job.id, patch)).toThrow(CronDestinationBusy);
        await service.runJobNow(job.id);
        await run;
        expect(mocks.send).toHaveBeenCalledOnce();
        expect(() => service.updateJob(job.id, patch)).toThrow(CronDestinationBusy);
        expect(() => service.updateJob(job.id, { payload: { threadId: 'another' } })).toThrow(CronDestinationBusy);
        expect(() => service.updateJob(job.id, { payload: { viaAgent: true } })).toThrow(CronDestinationBusy);
        expect(service.getJob(job.id)?.name).toBe(job.name);
        service.updateJob(job.id, { name: 'next', executionMode: mode, payload: { botId: 'alma', threadId: 'current-thread', deliverTo: '' } });
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(send).not.toHaveBeenCalled();
        expect(service.updateJob(job.id, patch)?.name).toBe('changed');
        await service.runJobNow(job.id);
        expect(() => service.updateJob(job.id, { payload: { deliveryPlatform: 'telegram' } })).toThrow(CronDestinationBusy);
        complete(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(send).toHaveBeenCalledWith('channel', 'Reminder delivered');
    });
    it.each(['main', 'isolated'] as const)('releases a failed %s dispatch and never sends a deleted one', async mode => {
        const job = add(mode);
        vi.spyOn(service as unknown as { ensureWebSocket: () => Promise<unknown> }, 'ensureWebSocket').mockRejectedValueOnce(new Error('offline'));
        await service.runJobNow(job.id);
        expect(service.getJobRuns(job.id)[0].error).toContain('offline');
        expect(service.updateJob(job.id, { payload: { threadId: 'next' } })?.payload.threadId).toBe('next');
        const run = service.runJobNow(job.id);
        service.removeJob(job.id);
        await run;
        expect(mocks.send).not.toHaveBeenCalled();
        expect(mocks.createThread).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)).toHaveLength(2);
        expect(service.getJobRuns(job.id).every(r => r.completedAt)).toBe(true);
    });
    it('follows a run cut off by a restart to its resumed turn, without re-firing a consumed one-shot', async () => {
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        const side = service['activeIsolatedGenerations'].get(job.id)!.threadId;
        const { restarted, post } = restart();
        expect(restarted.getJob(job.id)?.enabled).toBe(false);
        const [run] = restarted.getJobRuns(job.id);
        expect(run).toMatchObject({ completedAt: null, threadId: side, resumedAfterRestart: true });
        restarted['loadAndScheduleAll']();
        expect(mocks.send).toHaveBeenCalledOnce();
        // Another thread's recovery is not this run's.
        restarted['handleWsMessage']({
            type: 'generation_completed',
            data: { threadId: 'current-thread', source: 'recovery', assistantMessageId: 'reply:current-thread' },
        });
        expect(restarted.getJobRuns(job.id)[0].completedAt).toBeNull();
        restarted['handleWsMessage']({ type: 'generation_completed', data: { threadId: side, source: 'recovery', assistantMessageId: `reply:${side}` } });
        await vi.advanceTimersByTimeAsync(0);
        expect(post).toHaveBeenCalledWith('current-thread', 'Reminder delivered', expect.objectContaining({ jobId: job.id, runId: run.id, threadId: side }));
        const done = restarted.getJobRuns(job.id)[0];
        expect(done.completedAt).not.toBeNull();
        expect(done.result).toBe('Reminder delivered');
        expect(done.error ?? '').not.toContain('restarted');
        expect(restarted['activeIsolatedGenerations'].has(job.id)).toBe(false);
        restarted.stop();
    });
    it('fails a resumed run with the recovery turn error, without retrying', async () => {
        const job = add('isolated', '2026-09-12T16:05:27Z');
        await vi.advanceTimersByTimeAsync(60_000);
        const thread = service['activeIsolatedGenerations'].get(job.id)!.threadId;
        const { restarted } = restart();
        restarted['handleWsMessage']({ type: 'generation_error', data: { threadId: thread, source: 'recovery', error: 'provider down' } });
        await vi.advanceTimersByTimeAsync(30_000);
        const [run] = restarted.getJobRuns(job.id);
        expect(run.error).toBe('Resumed after a restart, then failed: provider down');
        expect(run.completedAt).not.toBeNull();
        expect(mocks.send).toHaveBeenCalledOnce();
        restarted.stop();
    });
    it('closes a cut-off run as restarted when no turn resumes it, or when its thread is gone', async () => {
        const kept = add();
        const gone = add('isolated', '2026-09-12T16:05:27Z');
        await vi.advanceTimersByTimeAsync(180_000);
        const side = service['activeIsolatedGenerations'].get(kept.id)!.threadId;
        mocks.goneThreads.add(service['activeIsolatedGenerations'].get(gone.id)!.threadId);
        const { restarted } = restart();
        expect(restarted.getJobRuns(gone.id)[0]).toMatchObject({ error: 'Backend restarted before completion was verified' });
        expect(restarted.getJobRuns(gone.id)[0].completedAt).not.toBeNull();
        expect(restarted.getJobRuns(kept.id)[0].completedAt).toBeNull();
        mocks.send.mockClear();
        await vi.advanceTimersByTimeAsync(ORPHANED_RUN_IDLE_MS);
        restarted['cleanupStuckGenerations']();
        await vi.advanceTimersByTimeAsync(0);
        const [run] = restarted.getJobRuns(kept.id);
        expect(run.error).toMatch(/^Backend restarted before completion was verified( \[Failure Notice Sent\])?$/);
        expect(run.completedAt).not.toBeNull();
        // The recovery turn carries no cron ids: the stop names only the run's own thread.
        expect(JSON.parse(mocks.send.mock.calls[0][0])).toEqual({ type: 'stop_generation', data: { threadId: side } });
        restarted.stop();
    });
    it('includes cancellation ownership when an active reminder is explicitly deleted', async () => {
        const job = add();
        await vi.advanceTimersByTimeAsync(180_000);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        service.removeJob(job.id);
        expect(JSON.parse(mocks.send.mock.calls[1][0]).data).toEqual({
            threadId: info.threadId,
            expectedCronGeneration: { cronRunId: info.runId, cronAttemptId: info.attemptId },
        });
    });
    it('retains a failed receipt when a past-due reminder has no target thread', async () => {
        const job = service.addJob({ name: 'invalid target', scheduleType: 'at', schedule: '2026-09-12T16:00:00Z', executionMode: 'main', payload: {} });
        await vi.advanceTimersByTimeAsync(0);
        expect(service.getJob(job.id)?.enabled).toBe(false);
        expect(service.getJobRuns(job.id)[0].error).toContain('No threadId');
        expect(service.getJobRuns(job.id)[0].completedAt).not.toBeNull();
    });
});

describe('run time limit selection', () => {
    it('uses the job limit, then the global setting, then 600 s; 0 means no limit', () => {
        expect(resolveTimeoutSeconds({}, null)).toBe(DEFAULT_CRON_TIMEOUT_SECONDS);
        expect(DEFAULT_CRON_TIMEOUT_SECONDS).toBe(600);
        expect(resolveTimeoutSeconds({}, { cron: { defaultTimeoutSeconds: 1800 } })).toBe(1800);
        expect(resolveTimeoutSeconds({ timeoutSeconds: 3600 }, { cron: { defaultTimeoutSeconds: 1800 } })).toBe(3600);
        expect(resolveTimeoutSeconds({ timeoutSeconds: 0 }, { cron: { defaultTimeoutSeconds: 1800 } })).toBe(0);
        expect(resolveTimeoutSeconds({ timeoutSeconds: null }, { cron: { defaultTimeoutSeconds: 0 } })).toBe(0);
    });
    it('never lets an invalid value disable the limit', () => {
        expect(resolveTimeoutSeconds({ timeoutSeconds: -5 }, null)).toBe(600);
        expect(resolveTimeoutSeconds({}, { cron: { defaultTimeoutSeconds: '30m' } })).toBe(600);
        expect(resolveTimeoutSeconds({}, { cron: { defaultTimeoutSeconds: 5 } })).toBe(600);
    });
    it('accepts 0 or 30 s..24 h, and null/undefined as "use the default"', () => {
        for (const ok of [0, 30, 600, 86_400, null, undefined]) expect(validateTimeoutSeconds(ok)).toBe(ok);
        for (const bad of [-1, 1, 29, 86_401, 90.5, '600', true]) expect(() => validateTimeoutSeconds(bad)).toThrow('timeoutSeconds');
    });
});

describe('stuck run detection', () => {
    const start = 1_000_000;
    const generating = () => true;
    const idle = () => false;
    it('times a run out at its limit even while it is streaming', () => {
        const info = { startedAt: start, lastActivityAt: start + 599_000 };
        expect(evaluateActiveGeneration(info, { now: start + 599_999, limitSeconds: 600, isThreadGenerating: generating })).toBeNull();
        expect(evaluateActiveGeneration(info, { now: start + 600_000, limitSeconds: 600, isThreadGenerating: generating })).toEqual({
            kind: 'timeout',
            limitSeconds: 600,
        });
    });
    it('without a limit, never ends a run that is still generating, however quiet', () => {
        const info = { startedAt: start, lastActivityAt: start };
        expect(evaluateActiveGeneration(info, { now: start + 48 * 3600_000, limitSeconds: 0, isThreadGenerating: generating })).toBeNull();
    });
    it('releases a run whose generation ended without its event, only after the idle grace', () => {
        const info = { startedAt: start, lastActivityAt: start + 60_000 };
        const at = (ms: number) => evaluateActiveGeneration(info, { now: start + 60_000 + ms, limitSeconds: 0, isThreadGenerating: idle });
        expect(at(ORPHANED_RUN_IDLE_MS - 1)).toBeNull();
        expect(at(ORPHANED_RUN_IDLE_MS)).toEqual({ kind: 'orphaned', idleMs: ORPHANED_RUN_IDLE_MS });
    });
    it('never ends a run that is settling its result', () => {
        const info = { startedAt: start, lastActivityAt: start, settling: true };
        expect(evaluateActiveGeneration(info, { now: start + 10 * 3600_000, limitSeconds: 600, isThreadGenerating: idle })).toBeNull();
    });
});

describe('cron run time limit and failure notices', () => {
    let service: CronService;
    let discord: ReturnType<typeof vi.fn<(channelId: string, text: string) => Promise<void>>>;
    beforeEach(() => {
        vi.useFakeTimers();
        vi.setSystemTime(new Date('2026-09-12T16:04:27Z'));
        mocks.files.clear();
        mocks.send.mockClear();
        mocks.nextThread = 0;
        mocks.busy = true; // the backend reports the run's thread as generating
        mocks.settings = '{"chat":{"defaultModel":"test:model"}}';
        service = new CronService(1);
        service['ws'] = { readyState: 1, send: mocks.send, close: vi.fn() } as unknown as NonNullable<(typeof service)['ws']>;
        discord = vi.fn(async (_channelId: string, _text: string) => {});
        service.setSendToDiscord(discord);
    });
    afterEach(() => {
        service.stop();
        mocks.busy = false;
        mocks.settings = '{"chat":{"defaultModel":"test:model"}}';
        vi.useRealTimers();
    });
    function addIsolated(payload: CronJobPayload = {}) {
        return service.addJob({
            name: 'long research',
            scheduleType: 'cron',
            schedule: '0 3 * * *',
            executionMode: 'isolated',
            payload: { agentTurn: 'Research', deliverTo: '42', deliveryPlatform: 'discord', ...payload },
        });
    }
    const sentTypes = () => mocks.send.mock.calls.map(([raw]) => JSON.parse(raw).type);
    async function tick(ms: number) {
        await vi.advanceTimersByTimeAsync(ms);
        service['cleanupStuckGenerations']();
        await vi.advanceTimersByTimeAsync(0);
    }

    it('stops a run at the default 600 s, records why, and tells the delivery channel', async () => {
        const job = addIsolated();
        await service.runJobNow(job.id);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        await tick(599_000);
        expect(service['activeIsolatedGenerations'].has(job.id)).toBe(true);
        expect(discord).not.toHaveBeenCalled();
        await tick(1000);
        expect(service['activeIsolatedGenerations'].has(job.id)).toBe(false);
        expect(sentTypes()).toEqual(['generate_response', 'stop_generation']);
        expect(JSON.parse(mocks.send.mock.calls[1][0]).data).toEqual({
            threadId: info.threadId,
            expectedCronGeneration: { cronRunId: info.runId, cronAttemptId: info.attemptId },
        });
        expect(discord).toHaveBeenCalledOnce();
        const [target, text] = discord.mock.calls[0];
        expect(target).toBe('42');
        expect(text).toContain('Scheduled task "long research" failed: Timed out after 10m');
        expect(text).toContain(`alma cron update ${job.id.slice(0, 8)} --timeout`);
        const [run] = service.getJobRuns(job.id);
        expect(run.id).toBe(info.runId);
        expect(run.completedAt).not.toBeNull();
        expect(run.result).toBeNull();
        expect(run.error).toMatch(/^Timed out after 10m \(time limit 10m;.*generation stopped \[Failure Notice Sent\]$/);
        expect(service.getJob(job.id)?.lastRunResult).toBe(run.error);
    });

    it('honors a per-job limit over the global default, and the global default over 600 s', async () => {
        mocks.settings = '{"chat":{"defaultModel":"test:model"},"cron":{"defaultTimeoutSeconds":1200}}';
        const own = addIsolated({ timeoutSeconds: 1800 });
        const global = addIsolated();
        await service.runJobNow(own.id);
        await service.runJobNow(global.id);
        await tick(1_199_000);
        expect(service['activeIsolatedGenerations'].size).toBe(2);
        await tick(1000);
        expect(service['activeIsolatedGenerations'].has(global.id)).toBe(false);
        expect(service.getJobRuns(global.id)[0].error).toContain('Timed out after 20m');
        await tick(599_000);
        expect(service['activeIsolatedGenerations'].has(own.id)).toBe(true);
        await tick(1000);
        expect(service.getJobRuns(own.id)[0].error).toContain('Timed out after 30m');
    });

    it('raising the limit extends a run already in progress; 0 never times out', async () => {
        const job = addIsolated();
        await service.runJobNow(job.id);
        await tick(300_000);
        service.updateJob(job.id, { payload: { timeoutSeconds: 0 } });
        await tick(5 * 3600_000);
        expect(service['activeIsolatedGenerations'].has(job.id)).toBe(true);
        expect(discord).not.toHaveBeenCalled();
        service.updateJob(job.id, { payload: { timeoutSeconds: null } });
        expect(service.getJob(job.id)?.payload).not.toHaveProperty('timeoutSeconds');
        await tick(0);
        expect(service.getJobRuns(job.id)[0].error).toContain('Timed out after 10m');
    });

    it('rejects an out-of-range limit before changing the job', () => {
        expect(() => addIsolated({ timeoutSeconds: 10 })).toThrow('timeoutSeconds');
        const job = addIsolated({ timeoutSeconds: 900 });
        expect(() => service.updateJob(job.id, { name: 'nope', payload: { timeoutSeconds: 100_000 } })).toThrow('timeoutSeconds');
        expect(service.getJob(job.id)?.payload.timeoutSeconds).toBe(900);
        expect(service.getJob(job.id)?.name).toBe('long research');
    });

    it('releases a run whose generation ended without a completion event, using stream activity to tell it from a quiet tool', async () => {
        const job = addIsolated({ timeoutSeconds: 0 });
        await service.runJobNow(job.id);
        const info = service['activeIsolatedGenerations'].get(job.id)!;
        await tick(4 * 60_000);
        service['handleWsMessage']({ type: 'message_delta', data: { threadId: info.threadId, messageId: 'm', deltas: [] } });
        mocks.busy = false; // the backend stopped generating; the end event was lost
        await tick(4 * 60_000);
        expect(service['activeIsolatedGenerations'].has(job.id)).toBe(true);
        await tick(60_000);
        expect(service['activeIsolatedGenerations'].has(job.id)).toBe(false);
        expect(service.getJobRuns(job.id)[0].error).toMatch(/^Generation ended without a completion event .*\[Failure Notice Sent\]$/);
        expect(discord.mock.calls[0][1]).toContain('failed: Its generation ended without producing a result.');
    });

    it('a new tick ends an over-limit run and starts fresh instead of skipping forever', async () => {
        const job = addIsolated();
        await service.runJobNow(job.id);
        await vi.advanceTimersByTimeAsync(300_000);
        await service.runJobNow(job.id);
        expect(sentTypes()).toEqual(['generate_response']);
        await vi.advanceTimersByTimeAsync(300_000);
        await service.runJobNow(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(sentTypes()).toEqual(['generate_response', 'stop_generation', 'generate_response']);
        const runs = service.getJobRuns(job.id);
        expect(runs).toHaveLength(2);
        expect(runs.find(r => r.completedAt)?.error).toContain('Timed out after 10m');
        expect(runs.find(r => !r.completedAt)).toBeDefined();
    });

    it('a generation that fails after its retries sends a failure notice', async () => {
        const job = addIsolated();
        await service.runJobNow(job.id);
        for (let attempt = 0; attempt <= 3; attempt++) {
            const info = service['activeIsolatedGenerations'].get(job.id)!;
            service['handleWsMessage']({
                type: 'generation_error',
                data: { threadId: info.threadId, error: 'rate limited', source: 'cron', cronRunId: info.runId, cronAttemptId: info.attemptId },
            });
            await vi.advanceTimersByTimeAsync(20_000);
        }
        expect(discord).toHaveBeenCalledOnce();
        expect(discord.mock.calls[0][1]).toBe('⚠️ Scheduled task "long research" failed: [Failed after 3 retries] rate limited');
        expect(service.getJobRuns(job.id)[0].error).toBe('[Failed after 3 retries] rate limited [Failure Notice Sent]');
    });

    it('a run that cannot start sends a failure notice; an unreachable channel is recorded, not thrown', async () => {
        mocks.settings = '{}';
        const job = addIsolated({ deliveryPlatform: 'telegram' });
        await service.runJobNow(job.id);
        await vi.advanceTimersByTimeAsync(0);
        expect(discord).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)[0].error).toBe('No model configured [Failure Notice Not Sent] Telegram bot not configured or active');
    });

    it('a job without a delivery target only records the failure', async () => {
        const job = addIsolated({ deliverTo: undefined });
        await service.runJobNow(job.id);
        await tick(600_000);
        expect(discord).not.toHaveBeenCalled();
        expect(service.getJobRuns(job.id)[0].error).toMatch(/^Timed out after 10m .*generation stopped$/);
    });

    it('suppresses in-thread failure notices for silent personalCheckIn routines', async () => {
        const posted: Array<{ threadId: string; text: string }> = [];
        service.setPostToThread((threadId, text) => {
            posted.push({ threadId, text });
            return 'msg-1';
        });
        const job = service.addJob({
            name: 'Check in',
            scheduleType: 'cron',
            schedule: '30 9,13,17,21 * * *',
            executionMode: 'main',
            payload: { systemEvent: 'Check in', threadId: 'personal-main', personalCheckIn: true },
        });
        service['failureNoticeInThread'](job, 'run-1', 'Timed out after 10m');
        expect(posted).toHaveLength(0);
    });
});

describe('cron timezone validation', () => {
    it('accepts IANA zones and an unset zone, refuses unknown ones', async () => {
        const { validateCronTimezone } = await import('./cronService');
        expect(() => validateCronTimezone(undefined)).not.toThrow();
        expect(() => validateCronTimezone('')).not.toThrow();
        expect(() => validateCronTimezone('Asia/Shanghai')).not.toThrow();
        expect(() => validateCronTimezone('America/New_York')).not.toThrow();
        expect(() => validateCronTimezone('Mars/Olympus_Mons')).toThrow(/Invalid timezone/);
        expect(() => validateCronTimezone(42)).toThrow(/Invalid timezone/);
    });
});

describe('deliverTarget', () => {
    it('drops the external target of a job run via the personal agent (Discord: Aice)', async () => {
        const { deliverTarget } = await import('./cronService');
        expect(deliverTarget({ deliverTo: '123' })).toBe('123');
        expect(deliverTarget({ deliverTo: '123', viaAgent: true })).toBeUndefined();
        expect(deliverTarget({})).toBeUndefined();
        expect(deliverTarget(undefined)).toBeUndefined();
    });
});

describe('cron reasoningEffort', () => {
    let service: CronService;
    beforeEach(() => {
        vi.useFakeTimers();
        vi.setSystemTime(new Date('2026-09-12T16:04:27Z'));
        mocks.files.clear();
        mocks.send.mockClear();
        mocks.nextThread = 0;
        mocks.busy = false;
        mocks.threadMetadata.clear();
        mocks.threadEffort.clear();
        mocks.workspaces.clear();
        mocks.createThread.mockClear();
        mocks.goneThreads.clear();
        mocks.settings = '{"chat":{"defaultModel":"test:model"}}';
        service = new CronService(1);
        service['ws'] = { readyState: 1, send: mocks.send, close: vi.fn() } as unknown as NonNullable<(typeof service)['ws']>;
        service.setPostToThread(() => 'posted');
    });
    afterEach(() => {
        service.stop();
        vi.useRealTimers();
    });

    it('validates, normalizes, persists, updates, and clears reasoningEffort', () => {
        expect(validateReasoningEffort(undefined)).toBeUndefined();
        expect(validateReasoningEffort(null)).toBeNull();
        expect(validateReasoningEffort('')).toBeNull();
        expect(validateReasoningEffort('  HIGH ')).toBe('high');
        expect(normalizeCronReasoningEffort('XHigh')).toBe('xhigh');
        expect(normalizeCronReasoningEffort('bogus')).toBeUndefined();
        expect(() => validateReasoningEffort('bogus')).toThrow(/reasoningEffort/);
        expect(() => validateReasoningEffort(123)).toThrow(/reasoningEffort/);

        expect(() =>
            service.addJob({
                name: 'bad',
                scheduleType: 'every',
                schedule: '5m',
                payload: { agentTurn: 'hi', reasoningEffort: 'bogus' as CronJobPayload['reasoningEffort'] },
            })
        ).toThrow(/reasoningEffort/);
        expect(service.listJobs()).toHaveLength(0);

        const job = service.addJob({
            name: 'deep',
            scheduleType: 'every',
            schedule: '5m',
            payload: { agentTurn: 'analyze', reasoningEffort: ' HIGH ' as CronJobPayload['reasoningEffort'] },
        });
        expect(job.payload.reasoningEffort).toBe('high');

        expect(() =>
            service.updateJob(job.id, {
                name: 'must not persist',
                payload: { reasoningEffort: 'invalid' as CronJobPayload['reasoningEffort'] },
            })
        ).toThrow(/reasoningEffort/);
        expect(service.getJob(job.id)?.name).toBe('deep');

        const updated = service.updateJob(job.id, { payload: { reasoningEffort: 'max' } });
        expect(updated?.payload.reasoningEffort).toBe('max');

        const clearedEmpty = service.updateJob(job.id, { payload: { reasoningEffort: '' as CronJobPayload['reasoningEffort'] } });
        expect('reasoningEffort' in (clearedEmpty?.payload ?? {})).toBe(false);

        service.updateJob(job.id, { payload: { reasoningEffort: 'ultra' } });
        const clearedNull = service.updateJob(job.id, { payload: { reasoningEffort: null } });
        expect('reasoningEffort' in (clearedNull?.payload ?? {})).toBe(false);
    });

    it('passes explicit reasoningEffort on isolated runs and falls back to project default when unset', async () => {
        const job = service.addJob({
            name: 'deep-isolated',
            scheduleType: 'every',
            schedule: '1h',
            executionMode: 'isolated',
            enabled: false,
            payload: { agentTurn: 'deep dive', reasoningEffort: 'high' },
        });
        await service.runJobNow(job.id);
        expect(mocks.createThread).toHaveBeenLastCalledWith('⏰ Cron: deep-isolated', 'test:model', 'workspace', undefined, undefined, 'high');
        const frame = JSON.parse(mocks.send.mock.calls.at(-1)?.[0] as string);
        expect(frame.data.reasoningEffort).toBe('high');

        mocks.workspaces.set('workspace', { id: 'workspace', isTemporary: false, projectConfig: JSON.stringify({ defaultReasoningEffort: 'xhigh' }) });
        const autoJob = service.addJob({
            name: 'auto-isolated',
            scheduleType: 'every',
            schedule: '1h',
            executionMode: 'isolated',
            enabled: false,
            payload: { agentTurn: 'regular check' },
        });
        await service.runJobNow(autoJob.id);
        expect(mocks.createThread).toHaveBeenLastCalledWith('⏰ Cron: auto-isolated', 'test:model', 'workspace', undefined, undefined, 'xhigh');
        const autoFrame = JSON.parse(mocks.send.mock.calls.at(-1)?.[0] as string);
        expect(autoFrame.data.reasoningEffort).toBeUndefined();
    });

    it('uses explicit reasoningEffort in main mode and inherits target thread effort when omitted', async () => {
        mocks.threadEffort.set('parent-thread', 'xhigh');

        const inheritJob = service.addJob({
            name: 'main-inherit',
            scheduleType: 'every',
            schedule: '1h',
            executionMode: 'main',
            enabled: false,
            payload: { threadId: 'parent-thread', systemEvent: 'check in' },
        });
        expect(prepareMainSession(inheritJob, 'parent-thread')?.reasoningEffort).toBe('xhigh');
        await service.runJobNow(inheritJob.id);
        expect(mocks.createThread).toHaveBeenLastCalledWith('⏰ Cron: main-inherit', 'test:model', 'workspace', undefined, undefined, 'xhigh');
        const inheritFrame = JSON.parse(mocks.send.mock.calls.at(-1)?.[0] as string);
        expect(inheritFrame.data.reasoningEffort).toBe('xhigh');

        const overrideJob = service.addJob({
            name: 'main-override',
            scheduleType: 'every',
            schedule: '1h',
            executionMode: 'main',
            enabled: false,
            payload: { threadId: 'parent-thread', systemEvent: 'quick ping', reasoningEffort: 'low' },
        });
        expect(prepareMainSession(overrideJob, 'parent-thread')?.reasoningEffort).toBe('low');
        await service.runJobNow(overrideJob.id);
        expect(mocks.createThread).toHaveBeenLastCalledWith('⏰ Cron: main-override', 'test:model', 'workspace', undefined, undefined, 'low');
        const overrideFrame = JSON.parse(mocks.send.mock.calls.at(-1)?.[0] as string);
        expect(overrideFrame.data.reasoningEffort).toBe('low');
        expect(mocks.threadEffort.get('parent-thread')).toBe('xhigh');
    });
});
