import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
    AgySessions,
    agyDataDirs,
    agyLiveSettings,
    agyLogConversation,
    agyLogPid,
    agyLogSettings,
    agyLookFromLogs,
    agyPaneOf,
    agyTime,
    findAgyTranscript,
    guessAgyConversations,
    parseAgyPs,
    parseLsofPresence,
    presenceConversation,
    type AgyLook,
} from './agy-session';
import { chatTurns } from './rewind';
import {
    HerdrImageStore,
    HerdrTranscript,
    agyModelIdOf,
    agyModelOf,
    agyPermissionMode,
    agyPointStep,
    agyTool,
    agyUserText,
    readAgySettings,
    withAgyLive,
    type HerdrChatItem,
} from './transcript';

const dirs: string[] = [];

function tmp(): string {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-agy-'));
    dirs.push(dir);
    return dir;
}

afterEach(() => {
    for (const dir of dirs.splice(0)) fs.rmSync(dir, { recursive: true, force: true });
});

const q = (s: string) => JSON.stringify(s);

function step(i: number, type: string, more: Record<string, unknown> = {}): string {
    return JSON.stringify({
        step_index: i,
        source: type === 'USER_INPUT' ? 'USER_EXPLICIT' : 'MODEL',
        type,
        status: 'DONE',
        created_at: '2026-11-12T01:00:00Z',
        ...more,
    });
}

const USER = step(0, 'USER_INPUT', {
    content:
        '<USER_REQUEST>\nlist the files\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nThe current local time is: 2026-11-12T10:00:00+09:00.\n</ADDITIONAL_METADATA>\n<USER_SETTINGS_CHANGE>\nThe user changed setting `Model Selection`.\n</USER_SETTINGS_CHANGE>',
});
const PLAN = step(1, 'PLANNER_RESPONSE', {
    thinking: 'Look at the folder first.\n\n',
    content: 'Listing the folder.',
    tool_calls: [
        {
            name: 'run_command',
            args: {
                CommandLine: q('ls -la'),
                Cwd: q('/w'),
                IsDaemon: 'false',
                WaitMsBeforeAsync: '5000',
                toolAction: q('Listing files'),
                toolSummary: q('List the folder'),
            },
        },
        { name: 'view_file', args: { AbsolutePath: q('/w/a.txt'), StartLine: '1', EndLine: '100', toolAction: q('Viewing a.txt') } },
    ],
});
const R1 = step(2, 'GENERIC', {
    content: 'Created At: 2026-11-12T10:00:01+09:00\nCompleted At: 2026-11-12T10:00:02+09:00\n\nThe command exited with code 0.\nOutput:\na.txt\n',
});
const R2 = step(3, 'GENERIC', { status: 'ERROR', content: 'file not found' });
const SYS = step(4, 'SYSTEM_MESSAGE', { source: 'SYSTEM', content: 'The following is a <SYSTEM_MESSAGE> not actually sent by the user.' });
const ERR = step(5, 'ERROR_MESSAGE', { source: 'SYSTEM', error: 'API error (attempt 1): request failed' });
const CKPT = step(6, 'CHECKPOINT', { source: 'SYSTEM', content: '# Resuming from a compaction\n\n...' });
const DONE = step(7, 'PLANNER_RESPONSE', { content: 'There is one file, a.txt.' });

function write(dir: string, ...lines: string[]): HerdrTranscript {
    const file = path.join(dir, 'transcript.jsonl');
    fs.writeFileSync(file, lines.map(l => l + '\n').join(''));
    return new HerdrTranscript(file, new HerdrImageStore(path.join(dir, 'img')), false, 'agy');
}

describe('agy transcripts', () => {
    it('reads the user, the model, its tools and their results', () => {
        const t = write(tmp(), USER, PLAN, R1, R2, SYS, ERR, CKPT, DONE);
        const items = t.readBefore(-1, 100).items;
        expect(items.map(i => [i.kind, i.text ?? i.tool?.name])).toEqual([
            ['user', 'list the files'],
            ['thinking', 'Look at the folder first.'],
            ['assistant', 'Listing the folder.'],
            ['tool', 'Bash'],
            ['tool', 'Read'],
            ['notice', 'API error (attempt 1): request failed'],
            ['notice', 'Context compacted'],
            ['assistant', 'There is one file, a.txt.'],
        ]);
        const bash = items[3].tool!;
        expect(bash.input).toMatchObject({ command: 'ls -la', description: 'List the folder', cwd: '/w' });
        expect(bash.summary).toBe('Listing files');
        expect(bash.result).toBe('The command exited with code 0.\nOutput:\na.txt');
        expect(bash.done).toBe(true);
        expect(bash.is_error).toBeUndefined();
        const read = items[4].tool!;
        expect(read.input).toMatchObject({ file_path: '/w/a.txt', offset: 1, limit: 100 });
        expect(read.is_error).toBe(true);
        expect(read.done).toBe(true);
        expect(new Set(items.map(i => i.id)).size).toBe(items.length);
    });

    it('attaches a result that arrives in a later read to its call', () => {
        const dir = tmp();
        const t = write(dir, USER, PLAN);
        const tools = new Map<string, HerdrChatItem>();
        const first = t.readFrom(0, tools);
        expect(first.items.filter(i => i.kind === 'tool').every(i => !i.tool!.done)).toBe(true);
        fs.appendFileSync(t.path, R1 + '\n');
        const second = t.readFrom(first.offset, tools);
        expect(second.items).toHaveLength(1);
        expect(second.items[0].tool).toMatchObject({ name: 'Bash', done: true });
        expect(second.items[0].id).toBe(first.items.find(i => i.tool?.name === 'Bash')!.id);
        fs.appendFileSync(t.path, R2 + '\n' + DONE + '\n');
        const third = t.readFrom(second.offset, tools);
        expect(third.items.map(i => i.tool?.name ?? i.kind)).toEqual(['Read', 'assistant']);
        expect(third.items[0].tool!.done).toBe(true);
    });

    it('gives a call left waiting by the next response no later result', () => {
        const t = write(tmp(), USER, PLAN, DONE, step(8, 'GENERIC', { content: 'late' }));
        const items = t.readBefore(-1, 100).items;
        expect(items.filter(i => i.tool).every(i => !i.tool!.done)).toBe(true);
    });

    describe('a question agy asks (X: @deyun_ma)', () => {
        // As agy 1.x writes it: the questions are one JSON text, the answers "A<n>: …".
        const questions = [
            { is_multi_select: false, options: ['(Recommended) 保留 2 位小数', '保留 4 位小数'], question: '计算结果希望保留多少精度？' },
            { is_multi_select: false, options: ['纯文本', 'JSON'], question: '结果希望使用哪种输出格式？' },
        ];
        const ask = step(1, 'PLANNER_RESPONSE', { thinking: 'Ask first.', tool_calls: [{ name: 'ask_question', args: { questions: JSON.stringify(questions) } }] });
        const answer = (a1: string, a2: string) =>
            step(2, 'GENERIC', {
                content: `Created At: 2026-12-03T21:15:07+08:00\nCompleted At: 2026-12-03T21:15:07+08:00\nCreated At: 2026-12-03T21:15:07+08:00\nCompleted At: 2026-12-03T21:15:07+08:00\nA1: ${a1}\nA2: ${a2}`,
            });

        it('is a question the clients draw, waiting until it is answered', () => {
            const t = write(tmp(), USER, ask);
            const call = t.readBefore(-1, 100).items.find(i => i.tool)!.tool!;
            expect(call.name).toBe('ask_user_question');
            expect(call.done).toBe(false);
            expect(call.input).toEqual({
                questions: [
                    { question: '计算结果希望保留多少精度？', options: [{ label: '(Recommended) 保留 2 位小数' }, { label: '保留 4 位小数' }], multiSelect: false },
                    { question: '结果希望使用哪种输出格式？', options: [{ label: '纯文本' }, { label: 'JSON' }], multiSelect: false },
                ],
            });
        });

        it("reads its answers in Claude Code's words, a skipped one left out", () => {
            const both = write(tmp(), USER, ask, answer('精度要 6 位小数', 'JSON')).readBefore(-1, 100).items.find(i => i.tool)!.tool!;
            expect(both.done).toBe(true);
            expect(both.result).toBe(
                'Your questions have been answered: "计算结果希望保留多少精度？"="精度要 6 位小数", "结果希望使用哪种输出格式？"="JSON". You can now continue with these answers in mind.'
            );
            const one = write(tmp(), USER, ask, answer('User Skipped', 'JSON')).readBefore(-1, 100).items.find(i => i.tool)!.tool!;
            expect(one.result).toBe('Your questions have been answered: "结果希望使用哪种输出格式？"="JSON". You can now continue with these answers in mind.');
            const none = write(tmp(), USER, ask, answer('User Skipped', 'User Skipped')).readBefore(-1, 100).items.find(i => i.tool)!.tool!;
            expect(none.result).toBe('The user did not answer the questions.');
        });
    });

    describe('a step agy cut short in its compact transcript (Discord: xiaochoupi)', () => {
        const report = '# 财务报告\n\n' + Array.from({ length: 40 }, (_, i) => `| 项目 ${i} | ${i * 100} | ${i}% |`).join('\n');
        const cutReport = report.slice(0, 200) + '\n<truncated 9000 bytes>';
        const longPlan = (content: string, truncated = false) =>
            step(1, 'PLANNER_RESPONSE', { content, ...(truncated ? { truncated_fields: ['content'] } : {}) });
        const longResult = (content: string, truncated = false) => step(3, 'GENERIC', { content, ...(truncated ? { truncated_fields: ['content'] } : {}) });
        const call = step(2, 'PLANNER_RESPONSE', { tool_calls: [{ name: 'run_command', args: { CommandLine: q('cat big'), toolAction: q('Reading') } }] });
        const writeFull = (dir: string, ...lines: string[]) =>
            fs.writeFileSync(path.join(dir, 'transcript_full.jsonl'), lines.map(l => l + '\n').join(''));

        it('reads the step whole from transcript_full.jsonl', () => {
            const dir = tmp();
            const t = write(dir, USER, longPlan(cutReport, true), call, longResult('head\n<truncated 5 bytes>', true));
            writeFull(dir, USER, longPlan(report), call, longResult('head and the rest'));
            const items = t.readBefore(-1, 100).items;
            expect(items.find(i => i.kind === 'assistant')!.text).toBe(report.trim());
            expect(items.find(i => i.kind === 'tool')!.tool!.result).toBe('head and the rest');
        });

        it('keeps the compact text when there is no whole copy', () => {
            const t = write(tmp(), USER, longPlan(cutReport, true));
            expect(t.readBefore(-1, 100).items.find(i => i.kind === 'assistant')!.text).toBe(cutReport);
        });

        it('takes the whole copy of the step on the branch, after a rewind redid it', () => {
            const dir = tmp();
            const old = step(1, 'PLANNER_RESPONSE', { content: 'old answer', created_at: '2026-11-12T00:59:00Z' });
            const t = write(dir, USER, longPlan(cutReport, true));
            writeFull(dir, USER, old, longPlan(report));
            expect(t.readBefore(-1, 100).items.find(i => i.kind === 'assistant')!.text).toBe(report.trim());
        });

        it('holds the live stream back until the whole copy is written', () => {
            const dir = tmp();
            const t = write(dir, USER);
            writeFull(dir, USER);
            const tools = new Map<string, HerdrChatItem>();
            const first = t.readFrom(0, tools);
            fs.appendFileSync(t.path, longPlan(cutReport, true) + '\n');
            const held = t.readFrom(first.offset, tools);
            expect(held).toEqual({ items: [], offset: first.offset });
            fs.appendFileSync(path.join(dir, 'transcript_full.jsonl'), longPlan(report) + '\n');
            const next = t.readFrom(held.offset, tools);
            expect(next.items.map(i => i.text)).toEqual([report.trim()]);
        });
    });

    describe('a rewound conversation (Discord: OLIVERRRR)', () => {
        const user = (i: number, text: string) => step(i, 'USER_INPUT', { content: `<USER_REQUEST>\n${text}\n</USER_REQUEST>` });
        const plan = (i: number, text: string, calls = 0) =>
            step(i, 'PLANNER_RESPONSE', {
                content: text,
                tool_calls: Array.from({ length: calls }, () => ({ name: 'run_command', args: { CommandLine: q('ls'), toolAction: q('Listing') } })),
            });
        const result = (i: number) => step(i, 'GENERIC', { content: 'out' });
        // Steps 0–12 of the first branch: three turns, the last with a tool call.
        const first = [
            user(0, 'one'),
            plan(1, 'answer one'),
            user(2, 'two'),
            plan(3, 'answer two', 1),
            result(4),
            plan(5, 'done two'),
            user(6, 'three'),
            plan(7, 'answer three'),
            user(8, 'four'),
            plan(9, 'answer four'),
            user(10, 'five'),
            plan(11, 'answer five', 1),
            result(12),
        ];
        const texts = (items: HerdrChatItem[]) => items.map(i => i.text ?? i.tool?.name);

        it('drops the steps a later line started again from', () => {
            const t = write(tmp(), ...first, user(2, 'two again'), plan(3, 'answer two again'));
            const items = t.readBefore(-1, 100).items;
            expect(texts(items)).toEqual(['one', 'answer one', 'two again', 'answer two again']);
            expect(new Set(items.map(i => i.id)).size).toBe(items.length);
        });

        it('leaves the abandoned steps out of an older page too', () => {
            const t = write(tmp(), ...first, user(2, 'two again'), plan(3, 'answer two again'));
            const all = fs.readFileSync(t.path, 'utf8');
            const rewindAt = all.indexOf('two again');
            const lineStart = all.lastIndexOf('\n', rewindAt) + 1;
            // The page that ends where the new branch begins.
            expect(texts(t.readBefore(lineStart, 100).items)).toEqual(['one', 'answer one']);
        });

        it('is another branch for a client that holds the old one, live or resuming', () => {
            const dir = tmp();
            const t = write(dir, ...first);
            const tools = new Map<string, HerdrChatItem>();
            const read = t.readFrom(0, tools);
            expect(t.agyBranch()).toBe('');
            fs.appendFileSync(t.path, `${user(2, 'two again')}\n`);
            expect(t.agyRewindAfter(read.offset)).toBe(true);
            expect(t.agyBranch()).not.toBe('');
            // A client resuming from before the rewind can't merge it: it starts over.
            expect(t.readSince(read.offset, 2000)).toBeNull();
            // New steps after the rewind arrive on their own.
            const after = t.readFrom(read.offset, tools);
            expect(texts(after.items)).toEqual(['two again']);
            const branch = t.agyBranch();
            fs.appendFileSync(t.path, `${plan(3, 'answer two again')}\n`);
            expect(t.agyBranch()).toBe(branch);
            expect(t.readSince(after.offset, 2000)?.items.map(i => i.text)).toEqual(['answer two again']);
        });

        it("hides what agy's index says was rewound before the transcript shows it", () => {
            const t = write(tmp(), ...first);
            // Seen at 13 steps while following, then 6: rewound to before the third turn.
            expect(t.agyIndexed({ count: 13, at: 0 })).toBe(false);
            expect(t.agyIndexed({ count: 6, at: 0 }, 13)).toBe(true);
            expect(t.agyIndexed({ count: 6, at: 0 }, 6)).toBe(false);
            expect(texts(t.readBefore(-1, 100).items)).toEqual(['one', 'answer one', 'two', 'answer two', 'Bash', 'done two']);
            const branch = t.agyBranch();
            expect(branch).not.toBe('');
            // The next turn is written from step 6: the file's own rewind takes over.
            fs.appendFileSync(t.path, `${user(6, 'three again')}\n`);
            t.agyIndexed({ count: 7, at: 0 }, 6);
            expect(texts(t.readBefore(-1, 100).items)).toEqual(['one', 'answer one', 'two', 'answer two', 'Bash', 'done two', 'three again']);
        });

        it('takes an index row written after the transcript as a rewind, and never a lagging or empty one', () => {
            const t = write(tmp(), ...first);
            const mtime = fs.statSync(t.path).mtimeMs;
            // agy writes the transcript first and its index after: a count behind it with an older row is lag.
            expect(t.agyIndexed({ count: 8, at: mtime - 5_000 })).toBe(false);
            // A conversation agy never indexed says 0 steps.
            expect(t.agyIndexed({ count: 0, at: mtime + 5_000 })).toBe(false);
            expect(t.readBefore(-1, 100).items).toHaveLength(13);
            expect(t.agyIndexed({ count: 8, at: mtime + 5_000 })).toBe(true);
            expect(texts(t.readBefore(-1, 100).items).at(-1)).toBe('answer three');
        });

        it("keeps the rail's messages to the branch, read again after a rewind in the file or the index", () => {
            const t = write(tmp(), ...first);
            const said = () => chatTurns(t).map(m => m.text);
            expect(said()).toEqual(['one', 'two', 'three', 'four', 'five']);
            fs.appendFileSync(t.path, `${user(13, 'six')}\n`);
            expect(said()).toEqual(['one', 'two', 'three', 'four', 'five', 'six']);
            fs.appendFileSync(t.path, `${user(2, 'two again')}\n`);
            expect(said()).toEqual(['one', 'two again']);
            fs.appendFileSync(t.path, `${plan(3, 'answer two again')}\n${user(4, 'three again')}\n`);
            expect(said()).toEqual(['one', 'two again', 'three again']);
            // agy's index says it went back to step 4 before the file does.
            expect(t.agyIndexed({ count: 4, at: 0 }, 5)).toBe(true);
            expect(said()).toEqual(['one', 'two again']);
        });

        it('records an explicit rewind to step 0 and refuses to let a stale index raise the ceiling', () => {
            expect(agyPointStep('agy:0')).toBe(0);
            expect(agyPointStep('agy:12')).toBe(12);
            expect(agyPointStep('agy:2:0')).toBeNull();
            expect(agyPointStep('u1')).toBeNull();

            const t = write(tmp(), ...first);
            const mtime = fs.statSync(t.path).mtimeMs;
            const end = fs.statSync(t.path).size;

            expect(t.agyRewoundTo(0)).toBe(true);
            expect(t.agyRewoundTo(0)).toBe(false);
            expect(t.agyBranch()).toBe('c0');
            expect(t.agyHasCeiling()).toBe(true);
            expect(t.readBefore(-1, 100).items).toEqual([]);
            expect(t.readSince(end, 2000)).toBeNull();
            expect(chatTurns(t)).toEqual([]);

            // A stale index row from before the rewind to step 0 must not raise the ceiling back up.
            expect(t.agyIndexed({ count: 6, at: mtime + 5_000 })).toBe(false);
            expect(t.agyBranch()).toBe('c0');
            expect(t.readBefore(-1, 100).items).toEqual([]);

            // Appending a new turn from step 0 clears the ceiling and starts the new branch.
            fs.appendFileSync(t.path, `${user(0, 'fresh start')}\n`);
            expect(texts(t.readBefore(-1, 100).items)).toEqual(['fresh start']);
            expect(chatTurns(t).map(m => m.text)).toEqual(['fresh start']);
        });
    });

    describe('a weeks-long session (X: @Orz_C)', () => {
        // agy's lines are short: a 60-item page sized for Claude Code's held ~10x that.
        const lines: string[] = [];
        for (let i = 0; lines.length < 3000; ) {
            lines.push(step(i++, 'USER_INPUT', { content: `<USER_REQUEST>\nloop ${i}\n</USER_REQUEST>` }));
            lines.push(step(i++, 'PLANNER_RESPONSE', { content: `reply ${i}`, tool_calls: [{ name: 'run_command', args: { CommandLine: q('ls') } }] }));
            lines.push(step(i++, 'GENERIC', { content: 'out' }));
            lines.push(step(i++, 'PLANNER_RESPONSE', { content: `done ${i}` }));
        }

        it('reads a page about as long as asked, the rest a page further back', () => {
            const t = write(tmp(), ...lines);
            const all = t.readBefore(-1, Number.MAX_SAFE_INTEGER).items;
            const page = t.readBefore(-1, 60);
            expect(page.items.length).toBeGreaterThanOrEqual(60);
            expect(page.items.length).toBeLessThan(120);
            expect(page.items.map(i => i.id)).toEqual(all.slice(-page.items.length).map(i => i.id));
            // The cursor is a line start, and the page before ends there.
            expect(fs.readFileSync(t.path).subarray(page.start - 1, page.start).toString()).toBe('\n');
            const older = t.readBefore(page.start, 60);
            expect(older.end).toBe(page.start);
            expect([...older.items, ...page.items].map(i => i.id)).toEqual(all.slice(-(older.items.length + page.items.length)).map(i => i.id));
        });

        it('lists the messages sent without parsing the file again for each', () => {
            const t = write(tmp(), ...lines);
            expect(chatTurns(t)).toHaveLength(750);
            const parse = vi.spyOn(t, 'parse');
            fs.appendFileSync(t.path, `${step(3000, 'USER_INPUT', { content: '<USER_REQUEST>\nand one more\n</USER_REQUEST>' })}\n`);
            const turns = chatTurns(t);
            expect(turns).toHaveLength(751);
            expect(turns.at(-1)?.text).toBe('and one more');
            expect(parse.mock.calls.every(([buf]) => buf.length < 200)).toBe(true);
        });
    });

    it('takes the user text out of what agy wraps it in', () => {
        expect(agyUserText('<USER_REQUEST>\nhi there\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nx\n</ADDITIONAL_METADATA>')).toBe('hi there');
        // Cut short in the middle, the closing tag gone.
        expect(agyUserText('<USER_REQUEST>\nlong text\n<truncated 300 bytes>')).toBe('long text\n<truncated 300 bytes>');
        expect(agyUserText('plain')).toBe('plain');
    });

    it('maps agy tools onto Claude Code tools', () => {
        expect(agyTool('write_to_file', { TargetFile: q('/w/b'), CodeContent: q('x'), Overwrite: 'true' })).toEqual({
            name: 'Write',
            input: { file_path: '/w/b', content: 'x' },
        });
        expect(agyTool('replace_file_content', { TargetFile: q('/w/b'), TargetContent: q('a'), ReplacementContent: q('b') }).input).toEqual({
            file_path: '/w/b',
            old_string: 'a',
            new_string: 'b',
        });
        // agy 2 names the file Path on read_file, write_file and edit_file.
        expect(agyTool('read_file', { Path: q('/w/SKILL.md'), StartLine: '1', EndLine: '100' })).toEqual({
            name: 'Read',
            input: { file_path: '/w/SKILL.md', offset: 1, limit: 100 },
        });
        expect(agyTool('write_file', { Path: q('/w/n.txt'), Content: q('hi'), Overwrite: 'true' })).toEqual({
            name: 'Write',
            input: { file_path: '/w/n.txt', content: 'hi' },
        });
        expect(agyTool('edit_file', { Path: q('/w/a.go'), Target: q('a'), Replacement: q('b') })).toEqual({
            name: 'Edit',
            input: { file_path: '/w/a.go', old_string: 'a', new_string: 'b' },
        });
        expect(agyTool('edit_file', { Path: q('/w/a.go'), Edits: JSON.stringify([{ Target: 'a', Replacement: 'b' }]) })).toEqual({
            name: 'MultiEdit',
            input: { file_path: '/w/a.go', edits: [{ old_string: 'a', new_string: 'b' }] },
        });
        expect(agyTool('search_web', { query: q('herdr') })).toEqual({ name: 'WebSearch', input: { query: 'herdr' } });
        expect(agyTool('manage_task', { Action: q('kill'), TaskId: q('c/task-64'), toolAction: q('Stopping') })).toEqual({ name: 'TaskStop', input: { task_id: 'c/task-64' } });
        expect(agyTool('manage_task', { Action: q('list') })).toEqual({ name: 'manage_task', input: { action: 'list' } });
        expect(agyTool('send_message', { Recipient: q('a7'), Message: q('done') })).toEqual({ name: 'SendMessage', input: { to: 'a7', message: 'done' } });
        expect(agyTool('call_mcp_tool', { ServerName: q('magpie'), ToolName: q('magpie-browser__browser'), Arguments: '{"action":"tabs"}' })).toEqual({
            name: 'mcp__magpie__magpie-browser__browser',
            input: { action: 'tabs' },
        });
        expect(agyTool('mcp_magpie_magpie-memory__memory_search', { query: q('x') }).name).toBe('mcp__magpie__magpie-memory__memory_search');
        // A value agy cut short is no JSON: a string without its quotes.
        expect(agyTool('run_command', { CommandLine: '"echo hello\n<truncated 9 bytes>' }).input.command).toBe('echo hello\n<truncated 9 bytes>');
    });
});

describe('agy sessions', () => {
    const id = '7b4b53b1-0bb4-4391-b86e-680cea68e587';

    it('reads the conversation from a presence lock', () => {
        expect(presenceConversation(`/Users/u/.gemini/antigravity-cli/presence/${id}.lock`)).toBe(id);
        expect(presenceConversation('/Users/u/.gemini/antigravity-cli/presence')).toBeNull();
        expect(presenceConversation('/Users/u/.gemini/antigravity-cli/presence/nope.lock')).toBeNull();
    });

    it('names the pane from the environment', () => {
        expect(agyPaneOf('agy TERM=xterm HERDR_PANE_ID=w1-p2 HOME=/u')).toBe('w1-p2');
        expect(agyPaneOf('agy HC_TERMINAL_ID=t42 HOME=/u')).toBe('hc:t42');
        expect(agyPaneOf('agy HOME=/u')).toBeNull();
        expect(parseAgyPs(' 31679 agy HERDR_PANE_ID=p1\n 400 agy HOME=/u\n')).toEqual(new Map([['31679', 'p1']]));
    });

    it('takes the lock written last when a process holds several', () => {
        const other = '11111111-2222-3333-4444-555555555555';
        const lsof = `p31679\nf3\nn/dev/null\nn/u/.gemini/antigravity-cli/presence/${id}.lock\nn/u/.gemini/antigravity-cli/presence/${other}.lock\np500\nn/x\n`;
        const at = (f: string) => (f.includes(other) ? 2 : 1);
        expect(parseLsofPresence(lsof, at)).toEqual(new Map([['31679', other]]));
    });

    it('finds the transcript once agy has written one', () => {
        const home = tmp();
        expect(findAgyTranscript(id, home)).toBeNull();
        const dir = path.join(home, '.gemini', 'antigravity-cli', 'brain', id, '.system_generated', 'logs');
        fs.mkdirSync(dir, { recursive: true });
        fs.writeFileSync(path.join(dir, 'transcript.jsonl'), '');
        expect(findAgyTranscript(id, home)).toBe(path.join(dir, 'transcript.jsonl'));
        expect(findAgyTranscript('../etc', home)).toBeNull();
    });

    it('reads a lock in any app data folder, on any platform', () => {
        expect(presenceConversation(`/Users/u/.gemini/antigravity/presence/${id}.lock`)).toBe(id);
        expect(presenceConversation(`C:\\Users\\u\\.gemini\\antigravity-cli\\presence\\${id.toUpperCase()}.lock`)).toBe(id);
    });

    it('finds the transcript in whichever app data folder agy keeps it', () => {
        const home = tmp();
        const dir = path.join(home, '.gemini', 'antigravity', 'brain', id, '.system_generated', 'logs');
        fs.mkdirSync(dir, { recursive: true });
        fs.writeFileSync(path.join(dir, 'transcript.jsonl'), '');
        expect(agyDataDirs(home, {})).toContain(path.join(home, '.gemini', 'antigravity'));
        expect(findAgyTranscript(id, home)).toBe(path.join(dir, 'transcript.jsonl'));
        const custom = tmp();
        expect(agyDataDirs(home, { ANTIGRAVITY_APP_DATA_DIR: custom })[0]).toBe(custom);
    });

    it('reads agy timestamps', () => {
        expect(agyTime('2026-11-17 09:19:47.570789+00:00')).toBe(Date.parse('2026-11-17T09:19:47.570Z'));
        expect(agyTime('2026-11-17T09:19:47Z')).toBe(Date.parse('2026-11-17T09:19:47Z'));
        expect(agyTime('nope')).toBeNaN();
    });

    it('guesses a pane no process names from its folder', () => {
        const a = tmp();
        const b = tmp();
        const other = '11111111-2222-3333-4444-555555555555';
        const old = '22222222-2222-3333-4444-555555555555';
        const recent = [
            { id, workspaces: [a], at: 2_000_000 },
            { id: other, workspaces: [a], at: 1_500_000 },
            { id: old, workspaces: [b], at: 100 },
        ];
        const none = () => new Set<string>();
        // The newest in its folder, since the pane started agy.
        expect(guessAgyConversations([{ id: 'p1', cwd: a, since: 1_000_000 }], recent, none)).toEqual(new Map([['p1', id]]));
        // Not one another pane has.
        expect(guessAgyConversations([{ id: 'p1', cwd: a, since: 1_000_000 }], recent, () => new Set([id]))).toEqual(new Map([['p1', other]]));
        // Not one from before the pane ran agy.
        expect(guessAgyConversations([{ id: 'p2', cwd: b, since: 1_000_000 }], recent, none)).toEqual(new Map());
        // Two panes in one folder can't be told apart.
        expect(
            guessAgyConversations(
                [
                    { id: 'p1', cwd: a, since: 0 },
                    { id: 'p3', cwd: a, since: 0 },
                ],
                recent,
                none
            )
        ).toEqual(new Map());
    });

    const look = (conversations: [string, string][], panes: string[] = conversations.map(([p]) => p)): AgyLook => ({
        conversations: new Map(conversations),
        panes: new Set(panes),
    });

    it('looks while agy panes exist and says when a pane moves', async () => {
        let answer = look([['p1', id]]);
        let changes = 0;
        const s = new AgySessions(
            () => changes++,
            async () => answer,
            5,
            () => []
        );
        s.panes([{ id: 'p1' }]);
        await new Promise(r => setTimeout(r, 2));
        expect(s.get('p1')).toEqual({ id, sure: true });
        expect(changes).toBe(1);
        answer = look([['p1', 'other']]);
        await new Promise(r => setTimeout(r, 30));
        expect(s.get('p1')?.id).toBe('other');
        expect(changes).toBe(2);
        s.panes([]);
        expect(s.get('p1')).toBeUndefined();
        expect(changes).toBe(3);
    });

    it('keeps one look and one timer when a change calls panes back at once', async () => {
        let looks = 0;
        let inFlight = 0;
        let most = 0;
        let n = 0;
        const s: AgySessions = new AgySessions(
            // The hub redecorates the snapshot, which hands the agy panes back.
            () => s.panes([{ id: 'p1' }]),
            async () => {
                looks++;
                most = Math.max(most, ++inFlight);
                await new Promise(r => setTimeout(r, 1));
                inFlight--;
                return look([['p1', `c${n++}`]]);
            },
            5,
            () => []
        );
        s.panes([{ id: 'p1' }]);
        await new Promise(r => setTimeout(r, 120));
        s.panes([]);
        expect(most).toBe(1);
        // A chain that split on each change would have made thousands by now.
        expect(looks).toBeLessThan(40);
        expect(looks).toBeGreaterThan(3);
    });

    it("falls back to the folder for a pane whose process wasn't found, and leaves a found one alone", async () => {
        const a = tmp();
        const other = '11111111-2222-3333-4444-555555555555';
        const now = 1_000;
        const s = new AgySessions(
            () => {},
            // p2's agy is running but has no conversation yet; p1's process is unreadable (Windows).
            async () => look([], ['p2']),
            1_000,
            () => [
                { id, workspaces: [a], at: 5_000 },
                { id: other, workspaces: [a], at: 4_000 },
            ],
            () => now
        );
        s.panes([
            { id: 'p1', cwd: a },
            { id: 'p2', cwd: tmp() },
            { id: 'p3', cwd: tmp(), session: other },
        ]);
        await new Promise(r => setTimeout(r, 5));
        expect(s.get('p1')).toEqual({ id, sure: false });
        expect(s.get('p2')).toBeUndefined();
        s.panes([]);
    });
});

describe("agy's own log, where its process can't be asked (Windows; Discord: sukkk)", () => {
    const A = '0a1b2c3d-0000-4000-8000-000000000001';
    const B = '0a1b2c3d-0000-4000-8000-000000000002';
    const C = '0a1b2c3d-0000-4000-8000-000000000003';
    const head = (pid: number) => `I1126 19:45:39.700000       1 server.go:2581] Starting language server process with pid ${pid}\r\n`;
    const streaming = (id: string) => `I1126 19:45:39.716999     252 conversation_manager.go:1282] Streaming conversation ${id}\r\n`;
    const write = (root: string, name: string, text: string, born = Date.now()) => {
        fs.mkdirSync(path.join(root, 'log'), { recursive: true });
        const file = path.join(root, 'log', name);
        fs.writeFileSync(file, text);
        fs.utimesSync(file, born / 1000, born / 1000);
        return file;
    };

    it('reads the pid from the first line, and the last conversation it went into', () => {
        expect(agyLogPid(head(20864))).toBe(20864);
        expect(agyLogPid('I1126 something else\n')).toBeNull();
        const text = head(1) + 'I1126 common.go:496] Resuming conversation ' + A + '\n' + streaming(A) + streaming(B.toUpperCase());
        expect(agyLogConversation(text)).toBe(B);
        expect(agyLogConversation(head(1))).toBeNull();
    });

    it("names each pane's conversation by the log of a process in it, and follows /new and a resume", () => {
        const root = tmp();
        const file = write(root, 'cli-20261126_194539.log', head(802) + streaming(A));
        write(root, 'cli-20261126_194000.log', head(902) + streaming(C));
        write(root, 'cli-20261126_193000.log', head(5555) + streaming(B));
        const panes = new Map([
            ['hc:t1', [{ pid: 800, start: 0 }, { pid: 802, start: 0 }]],
            ['hc:t2', [{ pid: 900, start: 0 }, { pid: 902, start: 0 }]],
        ]);
        let look = agyLookFromLogs(panes, [root]);
        expect(look.conversations).toEqual(new Map([['hc:t1', A], ['hc:t2', C]]));
        expect(look.panes).toEqual(new Set(['hc:t1', 'hc:t2']));
        // `/new`, then a resume of the first: read on from where it was left.
        fs.appendFileSync(file, 'I1126 a line\r\n' + streaming(B));
        expect(agyLookFromLogs(panes, [root]).conversations.get('hc:t1')).toBe(B);
        fs.appendFileSync(file, streaming(A).slice(0, 40));
        expect(agyLookFromLogs(panes, [root]).conversations.get('hc:t1')).toBe(B);
        fs.appendFileSync(file, streaming(A).slice(40));
        look = agyLookFromLogs(panes, [root]);
        expect(look.conversations.get('hc:t1')).toBe(A);
    });

    it("keeps a pane whose agy has no conversation yet from a guess, and skips an older process's log with the same pid", () => {
        const root = tmp();
        const start = Date.now() - 1_000;
        write(root, 'cli-20261120_080000.log', head(700) + streaming(A), start - 3 * 86_400_000);
        write(root, 'cli-20261126_194539.log', head(700), start + 200);
        const look = agyLookFromLogs(new Map([['hc:t1', [{ pid: 700, start }]]]), [root]);
        expect(look.panes).toEqual(new Set(['hc:t1']));
        expect(look.conversations.size).toBe(0);
        // Only the old one: not this process's.
        const old = tmp();
        write(old, 'cli-20261120_080000.log', head(700) + streaming(A), start - 3 * 86_400_000);
        expect(agyLookFromLogs(new Map([['hc:t1', [{ pid: 700, start }]]]), [old]).panes.size).toBe(0);
    });

    it('takes the newest log of the pane, when agy was started again in it', () => {
        const root = tmp();
        const now = Date.now();
        write(root, 'cli-a.log', head(802) + streaming(A), now - 60_000);
        write(root, 'cli-b.log', head(803) + streaming(B), now - 1_000);
        const look = agyLookFromLogs(new Map([['hc:t1', [{ pid: 802, start: 0 }, { pid: 803, start: 0 }]]]), [root]);
        expect(look.conversations.get('hc:t1')).toBe(B);
    });

    it("lets AgySessions take the log's answer as sure, over a session hc shows", async () => {
        const root = tmp();
        write(root, 'cli-1.log', head(802) + streaming(A));
        let changes = 0;
        const s = new AgySessions(
            () => changes++,
            async () => agyLookFromLogs(new Map([['hc:t1', [{ pid: 802, start: 0 }]]]), [root]),
            60_000,
            () => []
        );
        s.panes([{ id: 'hc:t1', cwd: 'C:\\work', session: B }]);
        await vi.waitFor(() => expect(s.get('hc:t1')).toEqual({ id: A, sure: true }));
        expect(changes).toBe(1);
        s.panes([]);
    });
});

// The composer's model, effort and mode for an agy chat, as its status
// line has them ("auto · Gemini 4 Neon · high"; X: @liukaybee).
describe("agy's model, effort and mode", () => {
    const ID = '7d1c3b52-6a0e-4c4f-9a51-2f3e8d9b0a11';
    const label = (l: string) => `I1211 17:02:00.166652     573 model_config_manager.go:379] Propagating selected model override to backend: label="${l}"\n`;
    const mode = (m: string) => `I1211 17:02:21.759275       1 manager.go:2051] SetCycleMode called: ${m}\n`;
    const head = (pid: number) => `I1211 17:01:57.256875      82 server.go:3345] Starting language server process with pid ${pid}\n`;
    const streaming = (id: string) => `I1211 17:02:49.981293    1309 conversation_manager.go:1788] Streaming conversation ${id}\n`;
    const changed = (to: string, from = 'None') =>
        `<USER_REQUEST>\nhi\n</USER_REQUEST>\n<USER_SETTINGS_CHANGE>\nThe user changed setting \`Model Selection\` from ${from} to ${to}. No need to comment on this change if the user doesn't ask about it.\n</USER_SETTINGS_CHANGE>`;

    it('splits a model name or ID into the model and its level', () => {
        expect(agyModelOf('Gemini 4 Neon (High)')).toEqual({ model: 'Gemini 4 Neon', effort: 'high' });
        expect(agyModelOf(' Gemini 4 Hydrogen (XHigh) ')).toEqual({ model: 'Gemini 4 Hydrogen', effort: 'xhigh' });
        expect(agyModelOf('Orchestrator (Neon)')).toEqual({ model: 'Orchestrator (Neon)', effort: null });
        expect(agyModelOf('Claude Sonnet 4.6 (Thinking)')).toEqual({ model: 'Claude Sonnet 4.6 (Thinking)', effort: null });
        expect(agyModelIdOf('gemini-4-neon-high')).toEqual({ model: 'gemini-4-neon', effort: 'high' });
        expect(agyModelIdOf('gemini-pro-orchestrator-neon')).toEqual({ model: 'gemini-pro-orchestrator-neon', effort: null });
    });

    it("names the mode as Claude Code's permission modes do", () => {
        expect(agyPermissionMode('')).toBe('default');
        expect(agyPermissionMode('accept-edits')).toBe('acceptEdits');
        expect(agyPermissionMode('auto')).toBe('auto');
        expect(agyPermissionMode('plan')).toBe('plan');
    });

    it("reads the latest turn's model, level and context from the transcript", () => {
        const buf = (lines: string[]) => Buffer.from(lines.join('\n') + '\n');
        const plain = buf([
            step(0, 'USER_INPUT', { content: changed('Gemini 3.8 Flash (High)') }),
            step(1, 'PLANNER_RESPONSE', { model: 'gemini-3-8-flash-high', input_tokens: 1000, cache_read_tokens: 0, content: 'ok' }),
            step(2, 'USER_INPUT', { content: changed('Claude Opus 5.5 (Medium)', 'Gemini 3.8 Flash (High)') }),
            step(3, 'PLANNER_RESPONSE', { model: 'claude-opus-5-5-medium', input_tokens: 2501, cache_read_tokens: 15393, content: 'Done.' }),
        ]);
        expect(readAgySettings(plain)).toMatchObject({ model: 'Claude Opus 5.5', effort: 'medium', contextTokens: 17894, permissionMode: null });
        // A reply on another model than the change named: its ID says.
        const other = buf([
            step(0, 'USER_INPUT', { content: changed('Gemini 4 Neon (High)') }),
            step(1, 'PLANNER_RESPONSE', { model: 'gemini-4-hydrogen-low', input_tokens: 1200, cache_read_tokens: 34, content: 'ok' }),
        ]);
        expect(readAgySettings(other)).toMatchObject({ model: 'gemini-4-hydrogen', effort: 'low', contextTokens: 1234 });
        // Before the first reply, the change alone.
        expect(readAgySettings(buf([step(0, 'USER_INPUT', { content: changed('Gemini 4 Neon (Medium)') })]))).toMatchObject({ model: 'Gemini 4 Neon', effort: 'medium', contextTokens: null });
        expect(readAgySettings(Buffer.alloc(0))).toMatchObject({ model: null, effort: null });
    });

    it('lays the log over the transcript', () => {
        const base = readAgySettings(Buffer.from(step(1, 'PLANNER_RESPONSE', { model: 'gemini-4-neon-high', input_tokens: 10 }) + '\n'));
        expect(withAgyLive({ ...base }, null)).toEqual(base);
        expect(withAgyLive({ ...base }, { label: 'Gemini 4 Hydrogen (Low)', mode: 'accept-edits' })).toMatchObject({
            model: 'Gemini 4 Hydrogen',
            effort: 'low',
            permissionMode: 'acceptEdits',
            contextTokens: 10,
        });
        expect(withAgyLive({ ...base }, { label: null, mode: '' })).toMatchObject({ model: 'gemini-4-neon', effort: 'high', permissionMode: 'default' });
    });

    it('reads the last model and mode a log set', () => {
        expect(agyLogSettings(label('Gemini 4 Neon (High)') + mode('auto') + mode('plan') + label('Gemini 4 Hydrogen (Low)'))).toEqual({ label: 'Gemini 4 Hydrogen (Low)', mode: 'plan' });
        expect(agyLogSettings(mode(''))).toEqual({ label: null, mode: '' });
        expect(agyLogSettings('nothing\n')).toEqual({ label: null, mode: null });
    });

    it("takes the newest log in the conversation, and the chat's settings follow /model, /effort and Shift+Tab", () => {
        const root = tmp();
        const logs = path.join(root, 'brain', ID, '.system_generated', 'logs');
        fs.mkdirSync(logs, { recursive: true });
        const file = path.join(logs, 'transcript.jsonl');
        fs.writeFileSync(file, step(0, 'USER_INPUT', { content: changed('Gemini 4 Neon (High)') }) + '\n' + step(1, 'PLANNER_RESPONSE', { model: 'gemini-4-neon-high', input_tokens: 500 }) + '\n');
        const t = new HerdrTranscript(file, new HerdrImageStore(tmp()), false, 'agy');
        // No log: the transcript alone, and no mode.
        expect(t.agentSettings()).toMatchObject({ model: 'Gemini 4 Neon', effort: 'high', permissionMode: null, contextTokens: 500 });
        fs.mkdirSync(path.join(root, 'log'));
        fs.writeFileSync(path.join(root, 'log', 'cli-20261210_090000.log'), head(1) + label('Claude Opus 5.5 (Low)') + streaming(ID) + mode('plan'));
        const live = path.join(root, 'log', 'cli-20261211_170157.log');
        fs.writeFileSync(live, head(2) + label('Gemini 4 Neon (High)') + mode('auto') + streaming(ID));
        // A newer process in no conversation (`agy models`) is not this chat's.
        fs.writeFileSync(path.join(root, 'log', 'cli-20261211_171716.log'), head(3) + label('Orchestrator (Neon)') + mode('plan'));
        expect(t.agentSettings()).toMatchObject({ model: 'Gemini 4 Neon', effort: 'high', permissionMode: 'auto' });
        fs.appendFileSync(live, label('Gemini 4 Hydrogen (Low)') + mode('plan'));
        expect(t.agentSettings()).toMatchObject({ model: 'Gemini 4 Hydrogen', effort: 'low', permissionMode: 'plan', contextTokens: 500 });
        fs.appendFileSync(live, mode(''));
        expect(t.agentSettings().permissionMode).toBe('default');
        // The process went into another conversation: the older one that is in this one says.
        fs.appendFileSync(live, streaming('0a1b2c3d-0000-4000-8000-000000000009'));
        expect(agyLiveSettings(file)).toEqual({ label: 'Claude Opus 5.5 (Low)', mode: 'plan' });
    });
});

describe("agy's transcript_full.jsonl truncation recovery", () => {
    it('replaces mid-message <truncated N bytes> even without truncated_fields, across content, thinking, tool calls, and results', () => {
        const dir = tmp();
        const file = path.join(dir, 'transcript.jsonl');
        const fullFile = path.join(dir, 'transcript_full.jsonl');
        const fullContent = `const hrt_abstime spoolup_us = _spool\n${'middle line of code\n'.repeat(150)}透 (fall through) 执行下一个 case"**`;
        const fullThinking = `first thought\n${'reasoning '.repeat(200)}final thought`;
        const fullToolResult = `Created At: 2026-12-15T10:00:00Z\nCompleted At: 2026-12-15T10:00:01Z\n\nline1\n${'output\n'.repeat(200)}TAIL_END`;

        fs.writeFileSync(
            file,
            [
                step(0, 'USER_INPUT', { created_at: '2026-12-15T10:00:00Z', content: '<USER_REQUEST>\nexplain\n</USER_REQUEST>' }),
                JSON.stringify({
                    step_index: 1,
                    source: 'MODEL',
                    type: 'PLANNER_RESPONSE',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:01Z',
                    thinking: 'first thought\n<truncated 1800 bytes>\nfinal thought',
                    content: 'const hrt_abstime spoolup_us = _spool\n\n<truncated 2740 bytes>\n透 (fall through) 执行下一个 case"**',
                    tool_calls: [{ name: 'run_command', args: { CommandLine: '"echo <truncated 900 bytes>"' } }],
                }),
                JSON.stringify({
                    step_index: 2,
                    source: 'MODEL',
                    type: 'GENERIC',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:02Z',
                    content: 'Created At: 2026-12-15T10:00:00Z\nCompleted At: 2026-12-15T10:00:01Z\n\nline1\n<truncated 1400 bytes>\nTAIL_END',
                }),
            ].join('\n') + '\n'
        );
        fs.writeFileSync(
            fullFile,
            [
                step(0, 'USER_INPUT', { created_at: '2026-12-15T10:00:00Z', content: '<USER_REQUEST>\nexplain\n</USER_REQUEST>' }),
                JSON.stringify({
                    step_index: 1,
                    source: 'MODEL',
                    type: 'PLANNER_RESPONSE',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:01Z',
                    thinking: fullThinking,
                    content: fullContent,
                    tool_calls: [{ name: 'run_command', args: { CommandLine: '"echo full_command_value"' } }],
                }),
                JSON.stringify({
                    step_index: 2,
                    source: 'MODEL',
                    type: 'GENERIC',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:02Z',
                    content: fullToolResult,
                }),
            ].join('\n') + '\n'
        );

        const items = new HerdrTranscript(file, new HerdrImageStore(tmp()), false, 'agy').readBefore(-1, 50).items;
        expect(items.find(i => i.id === 'agy:1')?.text).toBe(fullContent);
        expect(items.find(i => i.id === 'agy:1:thinking')?.text).toContain('final thought');
        expect(items.find(i => i.id === 'agy:1:thinking')?.text).not.toContain('<truncated');
        const tool = items.find(i => i.id === 'agy:1:0')?.tool;
        expect(tool?.input).toEqual({ command: 'echo full_command_value' });
        expect(tool?.result).toContain('TAIL_END');
        expect(tool?.result).not.toContain('<truncated');
    });

    it('handles CRLF endings and metadata keys appearing past byte 512', () => {
        const dir = tmp();
        const file = path.join(dir, 'transcript.jsonl');
        const fullFile = path.join(dir, 'transcript_full.jsonl');
        const fullContent = `HEAD_${'x'.repeat(900)}_TAIL`;
        fs.writeFileSync(
            file,
            '{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-15T10:00:01Z","content":"HEAD_<truncated 800 bytes>_TAIL","truncated_fields":["content"]}\r\n'
        );
        fs.writeFileSync(
            fullFile,
            `{"content":${JSON.stringify(fullContent)},"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-15T10:00:01Z"}\r\n`
        );
        const items = new HerdrTranscript(file, new HerdrImageStore(tmp()), false, 'agy').readBefore(-1, 20).items;
        expect(items[0]?.text).toBe(fullContent);
    });

    it('falls back to (step_index, type) on timestamp format skew while rejecting stale pre-rewind steps', () => {
        const dir = tmp();
        const file = path.join(dir, 'transcript.jsonl');
        const fullFile = path.join(dir, 'transcript_full.jsonl');
        const fullMatch = `prefix-ok\n${'body '.repeat(100)}end`;
        fs.writeFileSync(
            file,
            [
                JSON.stringify({
                    step_index: 1,
                    source: 'MODEL',
                    type: 'PLANNER_RESPONSE',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:01.123Z',
                    content: 'prefix-ok\n<truncated 500 bytes>',
                    truncated_fields: ['content'],
                }),
                JSON.stringify({
                    step_index: 2,
                    source: 'MODEL',
                    type: 'PLANNER_RESPONSE',
                    status: 'DONE',
                    created_at: '2026-12-15T10:05:00Z',
                    content: 'new-branch\n<truncated 400 bytes>',
                    truncated_fields: ['content'],
                }),
            ].join('\n') + '\n'
        );
        fs.writeFileSync(
            fullFile,
            [
                JSON.stringify({
                    step_index: 1,
                    source: 'MODEL',
                    type: 'PLANNER_RESPONSE',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:01Z',
                    content: fullMatch,
                }),
                JSON.stringify({
                    step_index: 2,
                    source: 'MODEL',
                    type: 'PLANNER_RESPONSE',
                    status: 'DONE',
                    created_at: '2026-12-15T09:00:00Z',
                    content: 'stale-pre-rewind-branch full text',
                }),
            ].join('\n') + '\n'
        );
        const items = new HerdrTranscript(file, new HerdrImageStore(tmp()), false, 'agy').readBefore(-1, 20).items;
        expect(items[0]?.text).toBe(fullMatch);
        expect(items[1]?.text).toBe('new-branch\n<truncated 400 bytes>');
    });

    it('upgrades truncated steps in place once transcript_full.jsonl arrives late', () => {
        const dir = tmp();
        const file = path.join(dir, 'transcript.jsonl');
        const fullFile = path.join(dir, 'transcript_full.jsonl');
        const fullAnswer = `alpha\n${'more text '.repeat(100)}omega`;
        fs.writeFileSync(
            file,
            [
                JSON.stringify({
                    step_index: 1,
                    source: 'MODEL',
                    type: 'PLANNER_RESPONSE',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:01Z',
                    content: 'alpha\n<truncated 900 bytes>\nomega',
                    tool_calls: [{ name: 'run_command', args: { CommandLine: '"ls"' } }],
                }),
                JSON.stringify({
                    step_index: 2,
                    source: 'MODEL',
                    type: 'GENERIC',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:02Z',
                    content: 'Created At: 2026-12-15T10:00:02Z\n\n<truncated 500 bytes>',
                }),
            ].join('\n') + '\n'
        );
        const t = new HerdrTranscript(file, new HerdrImageStore(tmp()), false, 'agy');
        const tools = new Map<string, HerdrChatItem>();
        const initial = t.readFrom(0, tools);
        expect(initial.items[0]?.text).toContain('<truncated');
        const pending = t.agyPendingIn(0, initial.offset);
        expect(pending).toHaveLength(2);
        expect(t.agyUpgradePending(pending, tools).upgraded).toHaveLength(0);

        fs.writeFileSync(
            fullFile,
            [
                JSON.stringify({
                    step_index: 1,
                    source: 'MODEL',
                    type: 'PLANNER_RESPONSE',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:01Z',
                    content: fullAnswer,
                    tool_calls: [{ name: 'run_command', args: { CommandLine: '"ls"' } }],
                }),
                JSON.stringify({
                    step_index: 2,
                    source: 'MODEL',
                    type: 'GENERIC',
                    status: 'DONE',
                    created_at: '2026-12-15T10:00:02Z',
                    content: 'Created At: 2026-12-15T10:00:02Z\n\nfull-tool-stdout-value',
                }),
            ].join('\n') + '\n'
        );
        const { upgraded, remaining } = t.agyUpgradePending(pending, tools);
        expect(remaining).toHaveLength(0);
        expect(upgraded.find(i => i.id === 'agy:1')?.text).toBe(fullAnswer);
        const toolItem = [...upgraded].reverse().find(i => i.id === 'agy:1:0');
        expect(toolItem?.tool?.done).toBe(true);
        expect(toolItem?.tool?.result).toBe('full-tool-stdout-value');
    });
});
