import { describe, expect, it } from 'vitest';
import { buildToday, enrichToday, firstLine, gist, parseTodayRange, readFailure, todayMessageOf } from './today';
import type { Approval, BackgroundRun } from './personalAgent';

const now = new Date('2026-11-25T12:00:00.000Z');

describe('personal today', () => {
    it('takes a summary line off markdown, clipped at the end', () => {
        expect(firstLine('## Morning brief\n\n- **3 PRs** need review')).toBe('Morning brief');
        expect(firstLine('\n\n---\n> [Report](https://x.y) is ready: see `out.pdf`\nmore')).toBe('Report is ready: see out.pdf');
        expect(firstLine('| a | b |\n|---|---|')).toBe('a | b');
        expect(firstLine('```\n```')).toBe('');
        expect(firstLine('abcdefghij', 5)).toBe('abcd…');
    });

    it('writes a run as one clean line, not a slice of what it said first', () => {
        const cases: [string, string][] = [
            ['有条新的：Tutti 昨天...不对，今天 09:50 发来合同修改意见，需要你周五前回复。', 'Tutti 今天 09:50 发来合同修改意见，需要你周五前回复。'],
            ['今天最值得知道的几条：\n\n1. **OpenAI** 发布了新的推理模型\n2. 其它', 'OpenAI 发布了新的推理模型'],
            ['有两件事需要你看一下：\n- 报销单被退回\n- 周会改期', '报销单被退回'],
            ['今天收件箱里有 3 件值得留意的事：', '今天收件箱里有 3 件值得留意的事'],
            ['Heads up: the deploy finished...', 'the deploy finished'],
            ['The call is at 9pm, no wait, 10pm tonight', 'The call is at 10pm tonight'],
            ['Three PRs wait for review; the sync moved to 11:00.', 'Three PRs wait for review; the sync moved to 11:00.'],
            ['好的', '好的'],
        ];
        for (const [input, want] of cases) expect(gist(input)).toBe(want);
        expect(gist('# 邮件重要事项巡检\n有条新的：报销单被退回', '邮件重要事项巡检')).toBe('报销单被退回');
    });

    it('reads what kind of failure an error was', () => {
        expect(readFailure('[Failed after 3 retries] Failed after 3 attempts. Last error: AI_APICallError: Too Many Requests')).toEqual({
            kind: 'rateLimit',
            retries: 3,
            reason: 'Too Many Requests',
        });
        expect(readFailure('[Failed after 2 retries] AI_RetryError: Failed after 3 attempts. Last error: AI_APICallError: Overloaded')).toEqual({
            kind: 'overloaded',
            retries: 2,
            reason: 'Overloaded',
        });
        expect(readFailure('Failed after 3 attempts. Last error: fetch failed')).toEqual({ kind: 'network', retries: 3, reason: 'fetch failed' });
        expect(readFailure('wrangler: Authentication error [code: 10000] — the API token expired\nstack').kind).toBe('auth');
        expect(readFailure('429 You exceeded your current quota').kind).toBe('quota');
        expect(readFailure('邮箱没有授权，读不到收件箱')).toEqual({ kind: '', retries: 0, reason: '邮箱没有授权，读不到收件箱' });
    });

    it('reads a day in the client zone', () => {
        const at = new Date('2026-11-25T03:00:00.000Z');
        const today = parseTodayRange(undefined, 1, 480, at)!;
        expect([today.from.toISOString(), today.to.toISOString()]).toEqual(['2026-11-24T16:00:00.000Z', '2026-11-25T16:00:00.000Z']);
        const earlier = parseTodayRange('2026-11-23', 7, 480, at)!;
        expect([earlier.from.toISOString(), earlier.to.toISOString()]).toEqual(['2026-11-16T16:00:00.000Z', '2026-11-23T16:00:00.000Z']);
        expect(parseTodayRange('nope', 1, 0, at)).toBeNull();
    });

    it('sorts runs into attention, output and quiet', () => {
        const run = (r: Partial<BackgroundRun>): BackgroundRun => ({ kind: 'routine', source: 'cron', costUsd: 0, title: r.id!, ...r }) as BackgroundRun;
        const runs = [
            run({ id: 'old', status: 'done', startedAt: '2026-11-24T08:00:00.000Z', completedAt: '2026-11-24T08:01:00.000Z', summary: 'old news' }),
            run({
                id: 'brief',
                status: 'done',
                startedAt: '2026-11-25T08:00:00.000Z',
                completedAt: '2026-11-25T08:02:00.000Z',
                summary: '## Brief\nThree PRs',
                reportMessageId: 'm1',
            }),
            run({ id: 'hb', status: 'done', startedAt: '2026-11-25T09:00:00.000Z', completedAt: '2026-11-25T09:00:10.000Z', summary: 'HEARTBEAT_OK' }),
            run({
                id: 'fail',
                kind: 'dispatch',
                status: 'failed',
                startedAt: '2026-11-25T10:10:00.000Z',
                completedAt: '2026-11-25T10:20:00.000Z',
                error: 'wrangler: 401\nstack',
            }),
            run({ id: 'wait', kind: 'dispatch', title: 'Pay invoice', status: 'waiting', startedAt: '2026-11-25T10:30:00.000Z' }),
            run({ id: 'live', status: 'running', startedAt: '2026-11-25T11:50:00.000Z' }),
        ];
        const aps = [
            {
                id: 'a1',
                runId: 'wait',
                threadId: 't9',
                category: 'spend',
                action: 'pay',
                summary: 'Pay $40',
                status: 'pending',
                createdAt: '2026-11-25T10:31:00.000Z',
                messageId: 'm9',
            },
        ] as Approval[];
        const rg = parseTodayRange(undefined, 1, 0, now)!;
        const res = buildToday(runs, aps, rg);
        expect(res.attention.map(r => r.id)).toEqual(['approval:a1', 'fail']);
        expect(res.attention[0]).toMatchObject({ title: 'Pay invoice', summary: 'Pay $40', messageId: 'm9' });
        expect(res.attention[1]).toMatchObject({ summary: 'wrangler: 401', failure: 'auth' });
        // its heading only repeats the title ('brief'): the line after it is the summary
        expect(res.items.map(r => [r.id, r.summary])).toEqual([['brief', 'Three PRs']]);
        expect(res.quiet.map(r => r.id)).toEqual(['hb']);
        expect(res.running).toBe(1);
        const y = buildToday(runs, aps, parseTodayRange('2026-11-24', 1, 0, now)!);
        expect([y.attention.length, y.items.map(r => r.id), y.running]).toEqual([0, ['old'], 0]);
    });

    it('points rows at the main conversation and its files', () => {
        const m = (id: string, role: string, text: string, files: unknown[], at: string) =>
            todayMessageOf({
                id,
                createdAt: at,
                message: JSON.stringify({ role, parts: text ? [{ type: 'text', text }] : [] }),
                metadata: { endResources: files },
            });
        const msgs = [
            m('r1', 'assistant', 'Brief: three PRs', [], '2026-11-25T08:01:30.000Z'),
            m('m1', 'assistant', 'Clips done', [], '2026-11-25T11:30:01.000Z'),
            m('f1', 'assistant', '', [{ type: 'file', path: '/x/01.mp4', title: '01.mp4' }], '2026-11-25T11:30:02.000Z'),
            m('m2', 'assistant', 'Pushed', [{ path: '/x/03.mp4' }], '2026-11-25T11:31:00.000Z'),
        ];
        const rg = parseTodayRange(undefined, 1, 0, now)!;
        const res = buildToday(
            [
                {
                    id: 'brief',
                    kind: 'routine',
                    title: 'Brief',
                    status: 'done',
                    threadId: 'main',
                    source: 'cron',
                    costUsd: 0,
                    startedAt: '2026-11-25T08:00:00.000Z',
                    completedAt: '2026-11-25T08:01:20.000Z',
                    summary: 'Brief: three PRs',
                },
                {
                    id: 'h',
                    kind: 'dispatch',
                    title: 'herdr',
                    status: 'done',
                    source: 'x',
                    costUsd: 0,
                    startedAt: '2026-11-25T11:00:00.000Z',
                    completedAt: '2026-11-25T11:30:00.000Z',
                    summary: 'Clips done',
                    reportMessageId: 'm1',
                },
            ],
            [],
            rg
        );
        enrichToday(msgs, 'main', res);
        expect(res.items[0]).toMatchObject({ id: 'h', threadId: 'main', files: [{ path: '/x/01.mp4', title: '01.mp4' }] });
        expect(res.items[1]).toMatchObject({ id: 'brief', messageId: 'r1', threadId: 'main' });
        expect(res.items[1].files).toBeUndefined();
    });

    it('resolves rows from a previous main conversation without overwriting matched rows (GitHub: #1245)', () => {
        const m = (id: string, role: string, text: string, files: unknown[], at: string) =>
            todayMessageOf({
                id,
                createdAt: at,
                message: JSON.stringify({ role, parts: text ? [{ type: 'text', text }] : [] }),
                metadata: { endResources: files },
            });
        const rg = parseTodayRange(undefined, 1, 0, now)!;
        const res = buildToday(
            [
                {
                    id: 'old-brief',
                    kind: 'routine',
                    title: 'Brief',
                    status: 'done',
                    threadId: 'old-main',
                    source: 'cron',
                    costUsd: 0,
                    startedAt: '2026-11-25T08:00:00.000Z',
                    completedAt: '2026-11-25T08:01:20.000Z',
                    summary: 'Old brief',
                },
                {
                    id: 'old-dispatch',
                    kind: 'dispatch',
                    title: 'Old task',
                    status: 'done',
                    threadId: 'w-old',
                    source: 'x',
                    costUsd: 0,
                    startedAt: '2026-11-25T09:00:00.000Z',
                    completedAt: '2026-11-25T09:05:00.000Z',
                    summary: 'Old done',
                    reportMessageId: 'm-old',
                },
                {
                    id: 'new-dispatch',
                    kind: 'dispatch',
                    title: 'New task',
                    status: 'done',
                    threadId: 'w-new',
                    source: 'x',
                    costUsd: 0,
                    startedAt: '2026-11-25T11:00:00.000Z',
                    completedAt: '2026-11-25T11:05:00.000Z',
                    summary: 'New done',
                    reportMessageId: 'm-new',
                },
            ],
            [],
            rg
        );
        enrichToday([m('m-new', 'assistant', 'New done', [], '2026-11-25T11:05:01.000Z')], 'new-main', res);
        enrichToday(
            [
                m('r-old', 'assistant', 'Old brief', [], '2026-11-25T08:01:30.000Z'),
                m('m-old', 'assistant', 'Old done', [{ path: '/x/old.pdf', title: 'old.pdf' }], '2026-11-25T09:05:01.000Z'),
            ],
            'old-main',
            res
        );
        const byId = Object.fromEntries(res.items.map(r => [r.id, r]));
        expect(byId['new-dispatch']).toMatchObject({ threadId: 'new-main' });
        expect(byId['old-dispatch']).toMatchObject({ threadId: 'old-main', files: [{ path: '/x/old.pdf', title: 'old.pdf' }] });
        expect(byId['old-brief']).toMatchObject({ threadId: 'old-main', messageId: 'r-old' });
    });
});
