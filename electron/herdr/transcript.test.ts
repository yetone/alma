import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterEach, describe, expect, it } from 'vitest';
import {
    HERDR_IMAGE_PREFIX,
    HerdrImageStore,
    HerdrTranscript,
    claudeConfigDirOf,
    extractTodosFromItems,
    findClaudeSubagent,
    findPiSubagent,
    findClaudeTranscript,
    findCodexTranscript,
    gitBranchOf,
    jobIndexSettled,
    settleBackgroundSubagents,
    toolSummary,
    validSessionId,
    type HerdrChatItem,
    userItem,
} from './transcript';

const PIXEL = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';

const dirs: string[] = [];

function writeTranscript(...lines: string[]): { transcript: HerdrTranscript; imageDir: string; file: string } {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-transcript-'));
    dirs.push(dir);
    const file = path.join(dir, 's.jsonl');
    fs.writeFileSync(file, lines.join('\n') + '\n');
    const imageDir = path.join(dir, 'img');
    return { transcript: new HerdrTranscript(file, new HerdrImageStore(imageDir)), imageDir, file };
}

afterEach(() => {
    for (const dir of dirs.splice(0)) fs.rmSync(dir, { recursive: true, force: true });
});

describe('HerdrTranscript', () => {
    it('pairs tool calls with their results and stores images', () => {
        const { transcript, imageDir } = writeTranscript(
            `{"type":"user","uuid":"u0","isMeta":true,"message":{"role":"user","content":"<local-command-caveat>x</local-command-caveat>"}}`,
            `{"type":"user","uuid":"u1","message":{"role":"user","content":"fix the bug<system-reminder>hidden</system-reminder>"}}`,
            `{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hmm"}]}}`,
            `{"type":"assistant","uuid":"a2","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls -la","description":"List files"}}]}}`,
            `{"type":"attachment","uuid":"x"}`,
            `{"type":"user","uuid":"u2","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"a.txt"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"${PIXEL}"}}]}]}}`,
            `{"type":"assistant","uuid":"a3","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"sub agent"}]}}`,
            `{"type":"assistant","uuid":"a4","message":{"role":"assistant","content":[{"type":"text","text":"Done **ok**"}]}}`,
            `{"type":"user","uuid":"u3","message":{"role":"user","content":"<command-name>/model</command-name><command-args>opus</command-args>"}}`
        );
        const page = transcript.readBefore(-1, 100);
        expect(page.items.map(i => i.kind).join(',')).toBe('user,thinking,tool,assistant,notice');
        expect(page.items[0].text).toBe('fix the bug');
        const tool = page.items[2].tool!;
        expect(tool.done).toBe(true);
        expect(tool.result).toBe('a.txt');
        expect(tool.summary).toBe('List files');
        expect(tool.result_images).toHaveLength(1);
        const name = tool.result_images![0].url.slice(HERDR_IMAGE_PREFIX.length);
        expect(fs.existsSync(path.join(imageDir, name))).toBe(true);
        expect(page.items[4].text).toBe('/model opus');
        expect(page.start).toBe(0);
    });

    it('follows appends and re-emits a call when its result arrives', () => {
        const { transcript } = writeTranscript(
            `{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/x/y.go"}}]}}`
        );
        const tools = new Map<string, HerdrChatItem>();
        const first = transcript.readFrom(0, tools);
        expect(first.items).toHaveLength(1);
        expect(first.items[0].tool!.done).toBe(false);

        fs.appendFileSync(
            transcript.path,
            `{"type":"user","uuid":"u1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"package y"}]}}\n` +
                `{"type":"assistant","uuid":"a2","message":{"role":"assistant","content":[{"type":"text","text":"partial` // not finished yet
        );
        const second = transcript.readFrom(first.offset, tools);
        expect(second.items).toHaveLength(1);
        expect(second.items[0].id).toBe('a1');
        expect(second.items[0].tool!.done).toBe(true);
        expect(second.items[0].tool!.result).toBe('package y');
        // The item sent the first time is a copy, not changed after the fact.
        expect(first.items[0].tool!.done).toBe(false);

        fs.appendFileSync(transcript.path, `"}]}}\n`);
        const third = transcript.readFrom(second.offset, tools);
        expect(third.items).toHaveLength(1);
        expect(third.items[0].text).toBe('partial');
    });

    it('reads pages backwards from the end', () => {
        const lines = Array.from(
            { length: 30 },
            (_, i) =>
                `{"type":"assistant","uuid":"a${'x'.repeat(i)}","message":{"role":"assistant","content":[{"type":"text","text":"${'y'.repeat(200_000)}"}]}}`
        );
        const { transcript } = writeTranscript(...lines);
        const page = transcript.readBefore(-1, 5);
        expect(page.start).toBeGreaterThan(0);
        expect(page.items.length).toBeGreaterThanOrEqual(5);
        expect(page.items.length).toBeLessThan(30);
        const prev = transcript.readBefore(page.start, 100);
        expect(prev.start).toBe(0);
        expect(prev.items.length + page.items.length).toBe(30);
    });

    it('reads a small page for a one-item read, and grows past a long last line', () => {
        // The activity times read one item per pane; that used to carry 2 MB of history.
        const lines = Array.from(
            { length: 5000 },
            (_, i) => `{"type":"assistant","uuid":"a${i}","message":{"role":"assistant","content":[{"type":"text","text":"${'m'.repeat(400)}${i}"}]}}`
        );
        const { transcript } = writeTranscript(...lines);
        const page = transcript.readBefore(-1, 1);
        expect(page.items.at(-1)!.id).toBe('a4999');
        expect(page.end - page.start).toBeLessThanOrEqual(64 * 1024);
        fs.appendFileSync(
            transcript.path,
            `{"type":"assistant","uuid":"long","message":{"role":"assistant","content":[{"type":"text","text":"${'z'.repeat(300_000)}"}]}}\n`
        );
        expect(transcript.readBefore(-1, 1).items.at(-1)!.id).toBe('long');
    });

    it('reads everything after an offset the client already holds', () => {
        const lines = Array.from(
            { length: 100 },
            (_, i) => `{"type":"assistant","uuid":"a${i}","message":{"role":"assistant","content":[{"type":"text","text":"m${i}"}]}}`
        );
        const { transcript } = writeTranscript(
            `{"type":"assistant","uuid":"c0","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"/x"}}]}}`
        );
        const held = transcript.readBefore(-1, 60);
        // More than a page arrives while the client is away, with the result of its call.
        fs.appendFileSync(
            transcript.path,
            `{"type":"user","uuid":"r1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]}}\n` +
                lines.join('\n') +
                '\n{"type":"assistant","uuid":"tail","message":{"role":"assistant","content":[{"type":"text","text":"part'
        );
        const latest = transcript.readBefore(-1, 60);
        const page = transcript.readSince(held.end, 2000)!;
        expect(page.start).toBe(held.end);
        expect(page.end).toBe(latest.end);
        expect(page.items[0].id).toBe('c0');
        expect(page.items[0].tool!.done).toBe(true);
        expect(page.items.slice(1).map(i => i.id)).toEqual(lines.map((_, i) => `a${i}`));
        // Not a line start, past the end, or more than asked for: the caller falls back to the latest page.
        expect(transcript.readSince(held.end + 3, 2000)).toBeNull();
        expect(transcript.readSince(latest.end + 10_000, 2000)).toBeNull();
        expect(transcript.readSince(held.end, 50)).toBeNull();
        expect(transcript.readSince(latest.end, 2000)!.items).toHaveLength(0);
    });

    it('shows a message absorbed mid-turn as a queued user message', () => {
        const { transcript } = writeTranscript(
            `{"type":"user","uuid":"u1","message":{"role":"user","content":"build it"}}`,
            `{"type":"attachment","uuid":"q1","isSidechain":false,"timestamp":"2026-10-27T22:58:21.691Z","attachment":{"type":"queued_command","prompt":"use the gui<system-reminder>x</system-reminder>","commandMode":"prompt","origin":{"kind":"human"},"humanTurn":true}}`,
            `{"type":"attachment","uuid":"q2","attachment":{"type":"queued_command","prompt":"<task-notification>\\n<task-id>b1</task-id>\\n<summary>done</summary>\\n</task-notification>","commandMode":"task-notification","origin":{"kind":"task-notification"}}}`,
            `{"type":"attachment","uuid":"q3","attachment":{"type":"queued_command","prompt":"<task-notification>\\n<summary>done</summary>\\n</task-notification>","commandMode":"prompt"}}`,
            `{"type":"attachment","uuid":"q4","attachment":{"type":"queued_command","prompt":"report","origin":{"kind":"peer"}}}`,
            `{"type":"attachment","uuid":"q5","attachment":{"type":"queued_command","prompt":[{"type":"text","text":"[Image #1]"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"${PIXEL}"}}],"commandMode":"prompt","origin":{"kind":"human"}}}`
        );
        const items = transcript.readBefore(-1, 100).items;
        expect(items.map(i => i.id)).toEqual(['u1', 'q1', 'q5']);
        expect(items[0].queued).toBeUndefined();
        expect(items[1]).toEqual({ id: 'q1', kind: 'user', time: '2026-10-27T22:58:21.691Z', text: 'use the gui', queued: true });
        expect(items[2].queued).toBe(true);
        expect(items[2].images).toHaveLength(1);
    });

    it('replays queue operations to find the messages still waiting', () => {
        const op = (operation: string, timestamp: string, content?: string, reason?: string) =>
            JSON.stringify({ type: 'queue-operation', operation, timestamp, sessionId: 's', content, reason });
        const note = '<task-notification>\n<task-id>b1</task-id>\n</task-notification>';
        const { transcript } = writeTranscript(
            op('enqueue', 't1', note),
            op('enqueue', 't2', 'first'),
            op('enqueue', 't3', 'second'),
            op('enqueue', 't4', 'third'),
            op('enqueue', 't5', note),
            // The user's messages go before task notifications.
            op('dequeue', 't6'),
            op('remove', 't7', 'third', 'absorbed_mid_turn'),
            op('enqueue', 't8', 'fourth'),
            op('enqueue', 't9', '<agent-message from="a1">\nreport\n</agent-message>'),
            op('enqueue', 't10', '<pasted_content id="1">\nlog\n</pasted_content>'),
            op('compact', 't11'),
            op('remove', 't12', 'never queued', 'absorbed_mid_turn'),
            `{"type":"user","uuid":"u1","message":{"role":"user","content":"first"}}`
        );
        const queued = transcript.pendingQueue();
        expect(queued.map(q => q.text)).toEqual(['second', 'fourth', '<pasted_content id="1">\nlog\n</pasted_content>']);
        expect(new Set(queued.map(q => q.id)).size).toBe(3);
        expect(transcript.pendingQueue()).toEqual(queued);

        fs.appendFileSync(transcript.path, op('dequeue', 't13') + '\n' + op('dequeue', 't14') + '\n' + op('dequeue', 't15') + '\n');
        expect(transcript.pendingQueue()).toEqual([]);
    });

    it('shows a context compaction as a notice, not the summary the model reads', () => {
        const { transcript } = writeTranscript(
            `{"type":"user","uuid":"u1","message":{"role":"user","content":"hi"}}`,
            `{"type":"user","uuid":"c1","isCompactSummary":true,"isVisibleInTranscriptOnly":true,"message":{"role":"user","content":"This session is being continued from a previous conversation that ran out of context."}}`,
            `{"type":"user","uuid":"c2","isVisibleInTranscriptOnly":true,"message":{"role":"user","content":"internal"}}`,
            `{"type":"user","uuid":"u2","message":{"role":"user","content":"next"}}`
        );
        const items = transcript.readBefore(-1, 100).items;
        expect(items.map(i => `${i.kind}:${i.text}`)).toEqual(['user:hi', 'notice:Context compacted', 'user:next']);
    });

    it("shows Claude Code's recap of an idle session", () => {
        const { transcript } = writeTranscript(
            `{"type":"user","uuid":"u1","message":{"role":"user","content":"ship it"}}`,
            `{"type":"system","subtype":"turn_duration","uuid":"d1","durationMs":1000}`,
            `{"type":"system","subtype":"away_summary","uuid":"r1","content":"  Shipped 0.4.257; next I'll check the build. (disable recaps in /config) ","timestamp":"2026-10-30T10:00:00.000Z"}`,
            `{"type":"system","subtype":"away_summary","uuid":"r2","isSidechain":true,"content":"a subagent's"}`,
            `{"type":"user","uuid":"u2","message":{"role":"user","content":"thanks"}}`
        );
        const items = transcript.readBefore(-1, 100).items;
        expect(items.map(i => `${i.kind}:${i.text}`)).toEqual(['user:ship it', "recap:Shipped 0.4.257; next I'll check the build.", 'user:thanks']);
        expect(items[1].time).toBe('2026-10-30T10:00:00.000Z');
    });

    it("shows an agent-teams teammate's message as a teammate item, not raw XML", () => {
        const idle = JSON.stringify({
            type: 'idle_notification',
            from: 'audit-security',
            timestamp: '2026-11-01T05:04:29.775Z',
            idleReason: 'available',
            result: '审计完成，报告已回传 team-lead。\n\n- finding 1',
        });
        const record = (uuid: string, content: string) =>
            JSON.stringify({ type: 'user', uuid, timestamp: '2026-11-01T05:04:30.000Z', message: { role: 'user', content } });
        const { transcript } = writeTranscript(
            record('u1', `Another Claude session sent a message:\n<teammate-message teammate_id="audit-security" color="blue">\n${idle}\n</teammate-message>`),
            record(
                'u2',
                '<teammate-message teammate_id="researcher" color="green" summary="Found the cause">\nThe bug is in **parse()**.\n</teammate-message>\n\n' +
                    `<teammate-message teammate_id="tester" color="yellow">\n${JSON.stringify({ type: 'idle_notification', from: 'tester', idleReason: 'available' })}\n</teammate-message>`
            ),
            record('u3', 'please look at <teammate-message teammate_id="x">hi</teammate-message>')
        );
        const items = transcript.readBefore(-1, 100).items;
        expect(items.map(i => [i.id, i.kind, i.from, i.summary, i.text])).toEqual([
            ['u1', 'teammate', 'audit-security', undefined, '审计完成，报告已回传 team-lead。\n\n- finding 1'],
            ['u2', 'teammate', 'researcher', 'Found the cause', 'The bug is in **parse()**.'],
            ['u2:1', 'teammate', 'tester', undefined, 'idle notification'],
            // Typed by the user, so it stays theirs.
            ['u3', 'user', undefined, undefined, 'please look at <teammate-message teammate_id="x">hi</teammate-message>'],
        ]);
        expect(items[0].time).toBe('2026-11-01T05:04:30.000Z');
    });

    it('rejects session ids that could escape the projects folder', () => {
        expect(validSessionId('../../etc')).toBe(false);
        expect(validSessionId('2a184e99-29cd-41e0-9adf-62910c2de46b')).toBe(true);
        expect(findClaudeTranscript('../../etc/passwd', '/tmp')).toBeNull();
    });

    it('finds a transcript by the encoded cwd or by searching', () => {
        const home = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-home-'));
        dirs.push(home);
        const id = '2a184e99-29cd-41e0-9adf-62910c2de46b';
        const project = path.join(home, '.claude', 'projects', '-Users-me-my-app');
        fs.mkdirSync(project, { recursive: true });
        fs.writeFileSync(path.join(project, id + '.jsonl'), '');
        expect(findClaudeTranscript(id, '/Users/me/my_app', home)).toBe(path.join(project, id + '.jsonl'));
        expect(findClaudeTranscript(id, '/elsewhere', home)).toBe(path.join(project, id + '.jsonl'));
        expect(findClaudeTranscript('ffff', '/elsewhere', home)).toBeNull();
    });

    it("finds a transcript in a running Claude's config folder when it isn't under Alma's home", () => {
        const other = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-other-'));
        dirs.push(other);
        const id = '2a184e99-29cd-41e0-9adf-62910c2de46c';
        const project = path.join(other, '.claude', 'projects', '-data-home');
        fs.mkdirSync(project, { recursive: true });
        fs.writeFileSync(path.join(project, id + '.jsonl'), '');
        const home = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-home-'));
        dirs.push(home);
        expect(findClaudeTranscript(id, '/data/home', home)).toBeNull();
        const dir = claudeConfigDirOf(`TERM=xterm HOME=${other} PATH=/bin`);
        expect(dir).toBe(path.join(other, '.claude'));
        expect(findClaudeTranscript(id, '/data/home', home, [dir!])).toBe(path.join(project, id + '.jsonl'));
        expect(claudeConfigDirOf('HOME=/h CLAUDE_CONFIG_DIR=/cfg')).toBe('/cfg');
        expect(claudeConfigDirOf('PATH=/bin')).toBeNull();
    });
});

describe('findClaudeSubagent', () => {
    it('finds the subagent a tool call started and reads its sidechain lines', () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-subagent-'));
        dirs.push(dir);
        const session = path.join(dir, 's.jsonl');
        fs.writeFileSync(session, '');
        const sub = path.join(dir, 's', 'subagents');
        fs.mkdirSync(sub, { recursive: true });
        fs.writeFileSync(path.join(sub, 'agent-a1.meta.json'), '{"agentType":"Explore","description":"Find it","toolUseId":"toolu_1","finished":true}');
        fs.writeFileSync(
            path.join(sub, 'agent-a1.jsonl'),
            [
                `{"type":"user","uuid":"u1","isSidechain":true,"message":{"role":"user","content":"look for x"}}`,
                `{"type":"assistant","uuid":"a1","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"found x"}]}}`,
            ].join('\n') + '\n'
        );
        expect(findClaudeSubagent(session, 'toolu_2')).toBeNull();
        expect(findClaudeSubagent(session, '../x')).toBeNull();
        const agent = findClaudeSubagent(session, 'toolu_1')!;
        expect(agent).toMatchObject({ agentType: 'Explore', description: 'Find it', finished: true });
        const items = new HerdrTranscript(agent.file, null, true).readBefore(-1, 10).items;
        expect(items.map(i => i.kind).join(',')).toBe('user,assistant');
        expect(new HerdrTranscript(agent.file, null).readBefore(-1, 10).items).toHaveLength(0);
    });
});

describe('findPiSubagent', () => {
    it("finds a pi-subagents run's own session, by its record or by its header and prompt", () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-pi-subagent-'));
        dirs.push(dir);
        const session = path.join(dir, 'main.jsonl');
        const child = (file: string, prompt: string) => {
            fs.mkdirSync(path.dirname(file), { recursive: true });
            fs.writeFileSync(
                file,
                [
                    JSON.stringify({ type: 'session', version: 3, id: path.basename(file), cwd: dir, parentSession: session }),
                    JSON.stringify({ type: 'message', id: 'm1', parentId: null, message: { role: 'user', content: [{ type: 'text', text: prompt }], timestamp: 1 } }),
                    JSON.stringify({ type: 'message', id: 'm2', parentId: 'm1', message: { role: 'assistant', content: [{ type: 'text', text: 'found it' }], timestamp: 2 } }),
                ].join('\n') + '\n'
            );
        };
        const bg = path.join(dir, 'S1', 'bg.jsonl');
        const fg = path.join(dir, 'S1', 'fg.jsonl');
        child(bg, 'look for x');
        child(fg, 'scan y');
        const call = (id: string, args: object) => JSON.stringify({ type: 'message', id: 'a' + id, message: { role: 'assistant', content: [{ type: 'toolCall', id, name: 'Agent', arguments: args }] } });
        const record = (status: string) =>
            JSON.stringify({ type: 'custom', customType: 'subagents:record', data: { id: 'ag1', type: 'Explore', description: 'Dig', status, startedAt: 1, sessionFile: bg } });
        const lines = [
            JSON.stringify({ type: 'session', version: 3, id: 'S1', cwd: dir }),
            call('call_bg', { description: 'Dig', prompt: 'look for x', subagent_type: 'Explore', run_in_background: true }),
            JSON.stringify({ type: 'message', id: 'r1', message: { role: 'toolResult', toolCallId: 'call_bg', toolName: 'Agent', content: [{ type: 'text', text: 'Agent started in background.' }], details: { agentId: 'ag1', status: 'background' } } }),
            record('running'),
            call('call_fg', { description: 'Scan', prompt: 'scan y', subagent_type: 'general-purpose' }),
        ];
        fs.writeFileSync(session, lines.join('\n') + '\n');
        expect(findPiSubagent(session, 'call_none')).toBeNull();
        expect(findPiSubagent(session, 'call_bg')).toEqual({ file: bg, agentType: 'Explore', description: 'Dig', finished: false });
        expect(findPiSubagent(session, 'call_fg')).toEqual({ file: fg, agentType: 'general-purpose', description: 'Scan', finished: false });
        fs.appendFileSync(session, record('completed') + '\n');
        expect(findPiSubagent(session, 'call_bg')?.finished).toBe(true);
        const items = new HerdrTranscript(bg, null, false, 'pi').readBefore(-1, 10).items;
        expect(items.map(i => i.kind).join(',')).toBe('user,assistant');
    });
});

describe('background subagents', () => {
    it('keeps a background Agent call running until its meta file says it finished', () => {
        const { transcript } = writeTranscript(
            `{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_bg","name":"Agent","input":{"description":"Dig","prompt":"p","run_in_background":true}}]}}`,
            `{"type":"user","uuid":"u1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_bg","content":[{"type":"text","text":"Async agent launched successfully."}]}]},"toolUseResult":{"isAsync":true,"status":"async_launched"}}`,
            `{"type":"assistant","uuid":"a2","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_fg","name":"Agent","input":{"description":"Look","prompt":"p"}}]}}`,
            `{"type":"user","uuid":"u2","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fg","content":[{"type":"text","text":"found it"}]}]}}`
        );
        const items = transcript.readBefore(-1, 10).items;
        const bg = items.find(i => i.tool?.id === 'toolu_bg')!;
        expect(bg.tool).toMatchObject({ background: true, done: false });
        expect(bg.tool!.result).toBeUndefined();
        expect(items.find(i => i.tool?.id === 'toolu_fg')!.tool).toMatchObject({ done: true, result: 'found it' });

        const sub = path.join(transcript.path.replace(/\.jsonl$/, ''), 'subagents');
        fs.mkdirSync(sub, { recursive: true });
        fs.writeFileSync(path.join(sub, 'agent-x.meta.json'), '{"toolUseId":"toolu_bg","requestShape":"background"}');
        fs.writeFileSync(path.join(sub, 'agent-x.jsonl'), '');
        expect(settleBackgroundSubagents(transcript.path, items)).toEqual([]);
        expect(bg.tool!.done).toBe(false);

        fs.writeFileSync(path.join(sub, 'agent-x.meta.json'), '{"toolUseId":"toolu_bg","requestShape":"background","finished":true}');
        expect(settleBackgroundSubagents(transcript.path, items).map(i => i.tool!.id)).toEqual(['toolu_bg']);
        expect(bg.tool!.done).toBe(true);
    });

    it('does not prematurely settle a freshly launched background subagent before its meta/jsonl files appear', () => {
        const now = Date.parse('2026-12-15T01:00:10.000Z');
        const fresh = new Date(now - 2_000).toISOString();
        const old = new Date(now - 60_000).toISOString();
        const { transcript } = writeTranscript(
            `{"type":"assistant","uuid":"a1","timestamp":"${fresh}","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_new","name":"Agent","input":{"description":"Fresh","prompt":"p","run_in_background":true}}]}}`,
            `{"type":"user","uuid":"u1","timestamp":"${fresh}","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_new","content":"Async agent launched"}]},"toolUseResult":{"status":"async_launched"}}`,
            `{"type":"assistant","uuid":"a2","timestamp":"${old}","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_old","name":"Agent","input":{"description":"Old","prompt":"p","run_in_background":true}}]}}`,
            `{"type":"user","uuid":"u2","timestamp":"${old}","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_old","content":"Async agent launched"}]},"toolUseResult":{"isAsync":true}}`
        );
        const items = transcript.readBefore(-1, 10).items;
        const freshItem = items.find(i => i.tool?.id === 'toolu_new')!;
        const oldItem = items.find(i => i.tool?.id === 'toolu_old')!;
        expect(freshItem.tool).toMatchObject({ background: true, done: false });
        expect(oldItem.tool).toMatchObject({ background: true, done: false });

        // Within launch grace and before meta/jsonl exist, fresh stays running while old settles.
        expect(settleBackgroundSubagents(transcript.path, items, now).map(i => i.tool!.id)).toEqual(['toolu_old']);
        expect(freshItem.tool!.done).toBe(false);
        expect(oldItem.tool!.done).toBe(true);

        // Meta created without jsonl yet: still stays running within grace.
        const sub = path.join(transcript.path.replace(/\.jsonl$/, ''), 'subagents');
        fs.mkdirSync(sub, { recursive: true });
        fs.writeFileSync(path.join(sub, 'agent-new.meta.json'), '{"toolUseId":"toolu_new"}');
        expect(settleBackgroundSubagents(transcript.path, items, now)).toEqual([]);
        expect(freshItem.tool!.done).toBe(false);

        // Once meta explicitly says finished: true, settles immediately.
        fs.writeFileSync(path.join(sub, 'agent-new.meta.json'), '{"toolUseId":"toolu_new","finished":true}');
        expect(settleBackgroundSubagents(transcript.path, items, now).map(i => i.tool!.id)).toEqual(['toolu_new']);
        expect(freshItem.tool!.done).toBe(true);
    });
});

describe('agentSettings', () => {
    const reply = (model: string, sidechain = false) =>
        JSON.stringify({ type: 'assistant', isSidechain: sidechain, message: { model, content: [{ type: 'text', text: 'ok' }] } });
    const stdout = (text: string) =>
        JSON.stringify({ type: 'user', message: { role: 'user', content: `<local-command-stdout>${text}</local-command-stdout>` } });

    it('is the latest reply, and the latest /effort', () => {
        const { transcript } = writeTranscript(
            stdout('Set effort level to High: deeper reasoning'),
            reply('claude-sonnet-5-5'),
            reply('claude-opus-5-5'),
            reply('claude-haiku-5-5', true)
        );
        expect(transcript.agentSettings()).toMatchObject({ model: 'claude-opus-5-5', effort: 'high' });
    });

    it('is the effort the latest reply ran on, unless an /effort came after it', () => {
        const ran = (effort: string) => JSON.stringify({ type: 'assistant', effort, message: { model: 'claude-opus-5-5', content: [] } });
        expect(writeTranscript(ran('high'), ran('medium')).transcript.agentSettings().effort).toBe('medium');
        expect(writeTranscript(ran('medium'), stdout('Set effort level to Max')).transcript.agentSettings().effort).toBe('max');
    });

    it('takes a /model made since the last reply', () => {
        const { transcript } = writeTranscript(
            reply('claude-opus-5-5'),
            stdout('Set model to `Fable 5.1` and saved as your default for new sessions'),
            reply('<synthetic>')
        );
        expect(transcript.agentSettings()).toMatchObject({ model: 'Fable 5.1', effort: null });
    });

    it("reads an older Claude Code's /model, which had no backticks", () => {
        const { transcript } = writeTranscript(reply('claude-opus-5-5'), stdout('Set model to opus (claude-opus-4-6)'));
        expect(transcript.agentSettings().model).toBe('opus');
    });

    it('is nothing for a session that has not answered', () => {
        const { transcript } = writeTranscript(JSON.stringify({ type: 'user', message: { role: 'user', content: 'Set model to `Opus` please' } }));
        expect(transcript.agentSettings()).toEqual({
            model: null,
            effort: null,
            cwd: null,
            gitBranch: null,
            permissionMode: null,
            contextTokens: null,
        });
    });

    const turn = (extra: Record<string, unknown>, usage?: Record<string, unknown>) =>
        JSON.stringify({
            type: 'assistant',
            isSidechain: false,
            cwd: '/Users/me/src/app',
            gitBranch: 'main',
            effort: 'medium',
            ...extra,
            message: { model: 'claude-opus-5-5', content: [{ type: 'text', text: 'ok' }], ...(usage ? { usage } : {}) },
        });

    it('reads the folder, branch, permission mode and context the session is at', () => {
        const { transcript } = writeTranscript(
            JSON.stringify({ type: 'permission-mode', permissionMode: 'default', sessionId: 's' }),
            turn({ cwd: '/Users/me/old', gitBranch: 'old' }, { input_tokens: 5, cache_read_input_tokens: 10, cache_creation_input_tokens: 0 }),
            JSON.stringify({ type: 'permission-mode', permissionMode: 'plan', sessionId: 's' }),
            turn({}, { input_tokens: 2, cache_read_input_tokens: 134849, cache_creation_input_tokens: 429, output_tokens: 132 }),
            // A subagent's line says nothing about the session's own state.
            turn({ isSidechain: true, cwd: '/elsewhere', gitBranch: 'side' }, { input_tokens: 9 })
        );
        expect(transcript.agentSettings()).toEqual({
            model: 'claude-opus-5-5',
            effort: 'medium',
            cwd: '/Users/me/src/app',
            gitBranch: 'main',
            permissionMode: 'plan',
            contextTokens: 135280,
        });
    });

    it('takes the permission mode a user record carries when it is newer', () => {
        const { transcript } = writeTranscript(
            JSON.stringify({ type: 'permission-mode', permissionMode: 'plan', sessionId: 's' }),
            JSON.stringify({ type: 'user', permissionMode: 'bypassPermissions', cwd: '/w', message: { role: 'user', content: 'hi' } }),
            turn({})
        );
        expect(transcript.agentSettings().permissionMode).toBe('bypassPermissions');
    });

    it('has no branch outside a repository, and no context size after a compaction not yet answered', () => {
        const { transcript } = writeTranscript(
            turn({ gitBranch: '' }, { input_tokens: 100, cache_read_input_tokens: 50_000 }),
            JSON.stringify({ type: 'system', subtype: 'compact_boundary', cwd: '/Users/me/src/app', gitBranch: '' })
        );
        const settings = transcript.agentSettings();
        expect(settings.gitBranch).toBeNull();
        expect(settings.cwd).toBe('/Users/me/src/app');
        expect(settings.contextTokens).toBeNull();
        expect(settings.model).toBe('claude-opus-5-5');
    });

    it('does not count a synthetic reply as the context size', () => {
        const synthetic = JSON.stringify({ type: 'assistant', message: { model: '<synthetic>', content: [], usage: { input_tokens: 0 } } });
        const { transcript } = writeTranscript(turn({}, { input_tokens: 10, cache_read_input_tokens: 990 }), synthetic);
        expect(transcript.agentSettings().contextTokens).toBe(1000);
    });

    it('says nothing for a pi or Codex session', () => {
        const { transcript } = writeTranscript(turn({}, { input_tokens: 10 }));
        const codex = new HerdrTranscript(transcript.path, null, false, 'codex');
        expect(codex.agentSettings()).toMatchObject({ model: null, cwd: null, contextTokens: null });
    });
});

describe('task notifications', () => {
    it('opens to the command a background job ran and the end of its output', () => {
        const out = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-task-')), 'b1x.output');
        dirs.push(path.dirname(out));
        fs.writeFileSync(out, 'building\n\x1b[32mok\x1b[0m\n');
        const note = `<task-notification>\n<task-id>b1x</task-id>\n<output-file>${out}</output-file>\n<status>completed</status>\n<summary>Background command "Build it" completed (exit code 0)</summary>\n</task-notification>`;
        const { transcript } = writeTranscript(
            JSON.stringify({
                type: 'assistant',
                uuid: 'a1',
                message: {
                    role: 'assistant',
                    content: [{ type: 'tool_use', id: 'tu1', name: 'Bash', input: { command: 'make all', run_in_background: true } }],
                },
            }),
            JSON.stringify({
                type: 'user',
                uuid: 'u1',
                message: {
                    role: 'user',
                    content: [
                        { type: 'tool_result', tool_use_id: 'tu1', content: 'Command running in background with ID: b1x. Output is being written to: x' },
                    ],
                },
            }),
            JSON.stringify({ type: 'user', uuid: 'u2', message: { role: 'user', content: note } })
        );
        const item = transcript.readBefore(-1, 100).items.find(i => i.id === 'u2');
        expect(item?.text).toBe('Background command "Build it" completed (exit code 0)');
        expect(item?.tool?.input).toEqual({ command: 'make all' });
        expect(item?.tool?.result).toBe('building\nok');
    });

    it('opens a subagent to its prompt and final report, not its raw JSONL transcript', () => {
        const out = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-task-')), 'a9.output');
        dirs.push(path.dirname(out));
        fs.writeFileSync(out, JSON.stringify({ type: 'attachment', attachment: { type: 'hook_success' } }) + '\n');
        const note = `<task-notification>\n<task-id>a9</task-id>\n<tool-use-id>tu9</tool-use-id>\n<output-file>${out}</output-file>\n<status>completed</status>\n<summary>Agent "Align widths" finished</summary>\n<result>Pushed a2472887 &amp; done.</result>\n</task-notification>`;
        const { transcript } = writeTranscript(
            JSON.stringify({
                type: 'assistant',
                uuid: 'a1',
                timestamp: '2026-11-02T10:00:00.000Z',
                message: {
                    role: 'assistant',
                    content: [
                        {
                            type: 'tool_use',
                            id: 'tu9',
                            name: 'Agent',
                            input: { description: 'Align widths', prompt: 'Make them match', run_in_background: true },
                        },
                    ],
                },
            }),
            JSON.stringify({
                type: 'user',
                uuid: 'u1',
                message: { role: 'user', content: [{ type: 'tool_result', tool_use_id: 'tu9', content: 'Async agent launched' }] },
            }),
            JSON.stringify({ type: 'user', uuid: 'u2', timestamp: '2026-11-02T10:04:32.000Z', message: { role: 'user', content: note } })
        );
        const item = transcript.readBefore(-1, 100).items.find(i => i.id === 'u2');
        expect(item?.tool?.name).toBe('Agent');
        expect(item?.tool?.input).toEqual({ description: 'Align widths', prompt: 'Make them match' });
        expect(item?.tool?.result).toBe('Pushed a2472887 & done.');
        expect(item?.tool?.started_at).toBe('2026-11-02T10:00:00.000Z');
    });

    it("reads a subagent's last words from its JSONL output when the notice has none", () => {
        const out = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-task-')), 'a8.output');
        dirs.push(path.dirname(out));
        fs.writeFileSync(
            out,
            [
                JSON.stringify({ type: 'assistant', message: { content: [{ type: 'text', text: 'working' }] } }),
                JSON.stringify({ type: 'assistant', message: { content: [{ type: 'text', text: 'All done.' }] } }),
                JSON.stringify({ type: 'attachment', attachment: { type: 'hook_success' } }),
            ].join('\n') + '\n'
        );
        const note = `<task-notification>\n<task-id>a8</task-id>\n<output-file>${out}</output-file>\n<summary>Agent "x" finished</summary>\n</task-notification>`;
        const { transcript } = writeTranscript(JSON.stringify({ type: 'user', uuid: 'u2', message: { role: 'user', content: note } }));
        expect(transcript.readBefore(-1, 100).items.find(i => i.id === 'u2')?.tool?.result).toBe('All done.');
    });

    // Claude Code names a background Agent's job only as `agentId: …` in its
    // launch result, and a Bash moved to the background on its timeout as
    // `(ID: …)`: neither notice carries a tool-use-id.
    it.each([
        ['a background Agent', 'a25d145a046cd5bba', 'Agent', { description: 'Port it', prompt: 'Do the port' }, 'Async agent launched successfully.\nagentId: a25d145a046cd5bba (internal ID)'],
        ['a Bash moved to the background', 'bekaavpwu', 'Bash', { command: 'make test' }, 'Command did not complete within its 120s timeout and was moved to the background (ID: bekaavpwu). Output is being written to: x'],
    ])('finds the call that started %s', (_, id, name, input, launched) => {
        const note = `<task-notification>\n<task-id>${id}</task-id>\n<status>completed</status>\n<summary>done</summary>\n<result>ok</result>\n</task-notification>`;
        const { transcript } = writeTranscript(
            JSON.stringify({ type: 'assistant', uuid: 'a1', message: { role: 'assistant', content: [{ type: 'tool_use', id: 'tu5', name, input }] } }),
            JSON.stringify({ type: 'user', uuid: 'u1', message: { role: 'user', content: [{ type: 'tool_result', tool_use_id: 'tu5', content: launched }] } }),
            JSON.stringify({ type: 'user', uuid: 'u2', message: { role: 'user', content: note } })
        );
        const item = transcript.readBefore(-1, 100).items.find(i => i.id === 'u2');
        expect(item?.tool?.name).toBe(name);
        expect(item?.tool?.input).toEqual(input);
    });

    it('looks for a job back from its notice, not from the end of the file', () => {
        const note = `<task-notification>\n<task-id>b7</task-id>\n<summary>done</summary>\n<result>ok</result>\n</task-notification>`;
        // A launch written after the notice never started the job it names.
        const { transcript } = writeTranscript(
            JSON.stringify({ type: 'user', uuid: 'n1', message: { role: 'user', content: note } }),
            JSON.stringify({ type: 'assistant', message: { role: 'assistant', content: [{ type: 'tool_use', id: 'tu1', name: 'Bash', input: { command: 'later' } }] } }),
            JSON.stringify({ type: 'user', message: { role: 'user', content: [{ type: 'tool_result', tool_use_id: 'tu1', content: 'Command running in background with ID: b7.' }] } })
        );
        const item = transcript.readBefore(-1, 100).items.find(i => i.id === 'n1');
        expect(item?.tool?.result).toBe('ok');
        expect(item?.tool?.input).toBeUndefined();
    });

    it("finds a job's call in a long session once the session has been read, never blocking on it", async () => {
        const note = `<task-notification>\n<task-id>b9</task-id>\n<summary>done</summary>\n<result>ok</result>\n</task-notification>`;
        const filler = Array.from({ length: 2400 }, (_, i) =>
            JSON.stringify({ type: 'assistant', message: { role: 'assistant', content: [{ type: 'text', text: `${i}`.padEnd(4000, '.') }] } })
        );
        const { transcript, file } = writeTranscript(
            JSON.stringify({ type: 'assistant', message: { role: 'assistant', content: [{ type: 'tool_use', id: 'tu9', name: 'Bash', input: { command: 'make all' } }] } }),
            JSON.stringify({ type: 'user', message: { role: 'user', content: [{ type: 'tool_result', tool_use_id: 'tu9', content: 'Command running in background with ID: b9.' }] } }),
            ...filler,
            JSON.stringify({ type: 'user', uuid: 'n9', message: { role: 'user', content: note } })
        );
        const first = transcript.readBefore(-1, 20).items.find(i => i.id === 'n9');
        expect(first?.tool?.result).toBe('ok');
        expect(first?.tool?.input).toBeUndefined();
        await jobIndexSettled(file);
        expect(transcript.readBefore(-1, 20).items.find(i => i.id === 'n9')?.tool?.input).toEqual({ command: 'make all' });
    });

    it('shows the summary unescaped', () => {
        const raw =
            '<task-notification>\n<task-id>b1</task-id>\n<summary>Background command "a 2&gt;&amp;1 &amp;&amp; echo &lt;ok&gt;" completed (exit code 0)</summary>\n</task-notification>';
        expect(userItem('n1', undefined, raw, [])?.text).toBe('Background command "a 2>&1 && echo <ok>" completed (exit code 0)');
    });
});

describe("Claude Code 2.1's local commands (Discord: lazyeo)", () => {
    // Shaped like Claude Code 2.1.x: the command and what it printed are two
    // `system` records of subtype `local_command`, with no `message`.
    const local = (uuid: string, content: string) =>
        JSON.stringify({
            parentUuid: null,
            isSidechain: false,
            type: 'system',
            subtype: 'local_command',
            content,
            level: 'info',
            timestamp: '2026-10-30T09:00:00.000Z',
            uuid,
            isMeta: false,
            sessionId: 'sess-local-commands',
        });
    const command = (uuid: string, name: string, args = '') =>
        local(uuid, `<command-name>/${name}</command-name>\n<command-message>${name}</command-message>\n<command-args>${args}</command-args>`);
    const stdout = (uuid: string, text: string) => local(uuid, `<local-command-stdout>${text}</local-command-stdout>`);

    it('shows the command as sent and what it printed', () => {
        const { transcript } = writeTranscript(
            `{"type":"user","uuid":"u1","message":{"role":"user","content":"hello"}}`,
            command('c1', 'skills'),
            stdout('o1', 'Skills\n  review · Review a change\n  deploy · Ship it'),
            `{"type":"assistant","uuid":"a1","message":{"role":"assistant","content":[{"type":"text","text":"hi"}]}}`
        );
        const items = transcript.readBefore(-1, 100).items;
        expect(items.map(i => [i.kind, i.command ?? null, i.text])).toEqual([
            ['user', null, 'hello'],
            ['notice', 'input', '/skills'],
            ['notice', 'output', 'Skills\n  review · Review a change\n  deploy · Ship it'],
            ['assistant', null, 'hi'],
        ]);
        expect(items[1].id).toBe('c1');
        expect(items[1].time).toBe('2026-10-30T09:00:00.000Z');
    });

    it('takes the colours out of output and drops output that is empty', () => {
        const { transcript } = writeTranscript(
            command('c1', 'context'),
            stdout(
                'o1',
                '\u001b[1mContext Usage\u001b[22m\n\u001b[38;2;136;136;136m⛁ ⛀ \u001b[39m 12k/200k tokens\u001b]8;;https://x\u0007link\u001b]8;;\u0007'
            ),
            command('c2', 'clear'),
            stdout('o2', ''),
            command('c3', 'model', 'opus')
        );
        const items = transcript.readBefore(-1, 100).items;
        expect(items.map(i => [i.command, i.text])).toEqual([
            ['input', '/context'],
            ['output', 'Context Usage\n⛁ ⛀  12k/200k tokenslink'],
            ['input', '/clear'],
            ['input', '/model opus'],
        ]);
    });

    it('reads a /model set by a system record', () => {
        const reply = JSON.stringify({ type: 'assistant', message: { model: 'claude-opus-5-5', content: [] } });
        expect(writeTranscript(reply, command('c1', 'model'), stdout('o1', 'Set model to `Fable 5.1`')).transcript.agentSettings().model).toBe('Fable 5.1');
        expect(writeTranscript(reply, stdout('o1', 'Kept model as `Opus 5.5`')).transcript.agentSettings().model).toBe('Opus 5.5');
    });

    it('shows what Claude Code says about an unknown slash command (Discord: oreoft)', () => {
        const info = (uuid: string, level: string, content: string) =>
            JSON.stringify({ type: 'system', subtype: 'informational', uuid, level, content, isMeta: false });
        const items = writeTranscript(
            info('i1', 'warning', 'Unknown command: /chat-sse'),
            info('i2', 'warning', 'Args from unknown skill: 接口做的很差'),
            info('i3', 'info', 'Something routine')
        ).transcript.readBefore(-1, 100).items;
        expect(items.map(i => [i.kind, i.text])).toEqual([
            ['notice', 'Unknown command: /chat-sse'],
            ['notice', 'Args from unknown skill: 接口做的很差'],
        ]);
    });

    it('still reads the user records older Claude Code wrote', () => {
        const items = writeTranscript(
            `{"type":"user","uuid":"u1","message":{"role":"user","content":"<command-name>/cost</command-name>\\n<command-args></command-args>"}}`,
            `{"type":"user","uuid":"u2","message":{"role":"user","content":"<local-command-stdout>Total cost: $0.12</local-command-stdout>"}}`
        ).transcript.readBefore(-1, 100).items;
        expect(items.map(i => [i.kind, i.command, i.text])).toEqual([
            ['notice', 'input', '/cost'],
            ['notice', 'output', 'Total cost: $0.12'],
        ]);
    });
});

describe('findCodexTranscript (Discord: wyang1991)', () => {
    const ID = '01a17d4b-d881-7a32-9c4e-1f2a3b4c5d6e';
    const NEW = '01a17d4d-0000-7a32-9c4e-1f2a3b4c5d6e';
    function home(files: Array<[string, number]>): string {
        const h = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-codex-home-'));
        dirs.push(h);
        for (const [rel, mtime] of files) {
            const file = path.join(h, '.codex', 'sessions', rel);
            fs.mkdirSync(path.dirname(file), { recursive: true });
            fs.writeFileSync(file, '{}\n');
            fs.utimesSync(file, mtime / 1000, mtime / 1000);
        }
        return h;
    }

    it('follows a session resumed after an interrupt into its continuation file', () => {
        const h = home([
            [`2026/10/27/rollout-2026-10-27T20-18-05-${ID}.jsonl`, Date.parse('2026-10-27T20:30:00Z')],
            [`2026/10/27/rollout-2026-10-27T20-20-20-${ID}_${NEW}.jsonl`, Date.parse('2026-11-06T17:42:00Z')],
        ]);
        expect(findCodexTranscript(ID, h)).toMatch(new RegExp(`${ID}_${NEW}\\.jsonl$`));
        expect(findCodexTranscript(NEW, h)).toMatch(new RegExp(`${ID}_${NEW}\\.jsonl$`));
    });

    it('takes the file written last, not the one whose name sorts last', () => {
        const h = home([
            [`2026/11/01/rollout-2026-11-01T10-00-00-${ID}_${NEW}.jsonl`, Date.parse('2026-11-06T10:00:00Z')],
            [`2026/10/27/rollout-2026-10-27T20-18-05-${ID}.jsonl`, Date.parse('2026-10-27T20:30:00Z')],
        ]);
        expect(findCodexTranscript(ID, h)).toMatch(/2026\/11\/01\//);
    });

    it('still finds a plain rollout and nothing for an unknown id', () => {
        const h = home([[`2026/10/27/rollout-2026-10-27T20-18-05-${ID}.jsonl`, Date.parse('2026-10-27T20:30:00Z')]]);
        expect(findCodexTranscript(ID, h)).toMatch(new RegExp(`${ID}\\.jsonl$`));
        expect(findCodexTranscript(NEW, h)).toBeNull();
    });
});

describe('pi and Codex session info', () => {
    it('reads the branch from the folder the session works in', () => {
        const root = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-git-'));
        fs.mkdirSync(path.join(root, 'repo', '.git'), { recursive: true });
        fs.writeFileSync(path.join(root, 'repo', '.git', 'HEAD'), 'ref: refs/heads/feat/x\n');
        fs.mkdirSync(path.join(root, 'repo', 'src', 'deep'), { recursive: true });
        expect(gitBranchOf(path.join(root, 'repo', 'src', 'deep'))).toBe('feat/x');
        // A worktree: ".git" names the real git dir.
        fs.mkdirSync(path.join(root, 'wtgit'));
        fs.writeFileSync(path.join(root, 'wtgit', 'HEAD'), 'ref: refs/heads/wt-branch\n');
        fs.mkdirSync(path.join(root, 'wt'));
        fs.writeFileSync(path.join(root, 'wt', '.git'), 'gitdir: ../wtgit\n');
        expect(gitBranchOf(path.join(root, 'wt'))).toBe('wt-branch');
        // Detached.
        fs.writeFileSync(path.join(root, 'repo', '.git', 'HEAD'), '0123456789abcdef0123456789abcdef01234567\n');
        expect(gitBranchOf(path.join(root, 'repo'))).toBeNull();
        fs.rmSync(root, { recursive: true, force: true });
    });

    it('a pi pane shows its model, thinking level, folder, branch and context', () => {
        const root = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-pi-'));
        const repo = path.join(root, 'proj');
        fs.mkdirSync(path.join(repo, '.git'), { recursive: true });
        fs.writeFileSync(path.join(repo, '.git', 'HEAD'), 'ref: refs/heads/main\n');
        const file = path.join(root, 's.jsonl');
        const lines = [
            { type: 'session', version: 3, id: 's', timestamp: 't', cwd: repo },
            { type: 'model_change', id: 'm', parentId: null, timestamp: 't', provider: 'magpie', modelId: 'agy-cli/gemini-4-neon' },
            { type: 'thinking_level_change', id: 'l', parentId: 'm', timestamp: 't', thinkingLevel: 'xhigh' },
            {
                type: 'message',
                id: 'a',
                parentId: 'l',
                timestamp: 't',
                message: { role: 'assistant', content: [], model: 'agy-cli/gemini-4-neon', usage: { input: 15272, cacheRead: 300, cacheWrite: 0 } },
            },
        ];
        fs.writeFileSync(file, lines.map(l => JSON.stringify(l)).join('\n') + '\n');
        expect(new HerdrTranscript(file, null, false, 'pi').agentSettings()).toEqual({
            model: 'agy-cli/gemini-4-neon',
            effort: 'xhigh',
            cwd: repo,
            gitBranch: 'main',
            permissionMode: null,
            contextTokens: 15572,
        });
        // The header lies beyond a short tail: the folder still comes from it.
        expect(new HerdrTranscript(file, null, false, 'pi').agentSettings(200).cwd).toBe(repo);
        // So does the thinking level the session started on: omp writes it
        // once, at the top, and a long session's tail misses it (Discord:
        // SayaGoodBye).
        const reply = JSON.stringify(lines[3]);
        fs.writeFileSync(file, [...lines.slice(0, 3).map(l => JSON.stringify(l)), ...Array(40).fill(reply)].join('\n') + '\n');
        expect(new HerdrTranscript(file, null, false, 'pi').agentSettings(reply.length * 3).effort).toBe('xhigh');
        fs.rmSync(root, { recursive: true, force: true });
    });
});

describe('toolSummary', () => {
    it("heads omp's eval with its title, and a call with nothing else with omp's intent", () => {
        expect(toolSummary('eval', { code: "import fs from 'node:fs';", language: 'js', title: 'Accurate reachability graph' })).toBe('Accurate reachability graph');
        expect(toolSummary('todo', { ops: [], i: 'Marking the build done' })).toBe('Marking the build done');
        expect(toolSummary('Bash', { command: 'ls', i: 'Listing' })).toBe('ls');
    });
});

describe('pi ask tool normalization', () => {
    it('normalizes omp HTML form, booldeck, legacy questions, answers, timeout, cancel, and live calls', () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-pi-ask-'));
        dirs.push(dir);
        const file = path.join(dir, 's.jsonl');
        const formHtml = `<form>
  <p>Context paragraph</p>
  <fieldset>
    <legend>发版基线</legend>
    <label><input type="radio" name="s" value="main" checked> 基于 main</label>
    <label><input type="radio" name="s" value="local"> 仅本地</label>
  </fieldset>
  <fieldset>
    <legend>模块</legend>
    <label><input type="checkbox" name="m" value="a"> A</label>
    <label><input type="checkbox" name="m" value="b"> B</label>
  </fieldset>
</form>`;
        const deckHtml = `<form><booldeck yes="Fix" no="Skip"><card name="bug"><p>Fix N+1?</p></card></booldeck></form>`;
        const lines = [
            JSON.stringify({
                type: 'message',
                id: 'a1',
                timestamp: '2026-12-16T10:00:00Z',
                message: {
                    role: 'assistant',
                    timestamp: 1765879200000,
                    stopReason: 'toolUse',
                    content: [{ type: 'toolCall', id: 'c1', name: 'ask', arguments: { html: formHtml } }],
                },
            }),
            JSON.stringify({
                type: 'message',
                id: 'r1',
                timestamp: '2026-12-16T10:00:05Z',
                message: {
                    role: 'toolResult',
                    toolCallId: 'c1',
                    toolName: 'ask',
                    isError: false,
                    content: [{ type: 'text', text: 'User answers:\n{"s":"main","m":["a","b"]}' }],
                    details: {
                        answers: [
                            { name: 's', question: '发版基线', answer: '基于 main' },
                            { name: 'm', question: '模块', answer: 'A, B' },
                        ],
                    },
                },
            }),
            JSON.stringify({
                type: 'message',
                id: 'a2',
                timestamp: '2026-12-16T10:00:10Z',
                message: {
                    role: 'assistant',
                    timestamp: 1765879210000,
                    stopReason: 'toolUse',
                    content: [{ type: 'toolCall', id: 'c2', name: 'ask', arguments: { html: deckHtml } }],
                },
            }),
            JSON.stringify({
                type: 'message',
                id: 'r2',
                timestamp: '2026-12-16T10:00:15Z',
                message: {
                    role: 'toolResult',
                    toolCallId: 'c2',
                    toolName: 'ask',
                    isError: false,
                    content: [{ type: 'text', text: 'User answers:\n{"bug": true}\n\nOption notes:\n- Fix N+1?: Fix [bug=true] — asap' }],
                },
            }),
            JSON.stringify({
                type: 'message',
                id: 'a3',
                timestamp: '2026-12-16T10:00:20Z',
                message: {
                    role: 'assistant',
                    timestamp: 1765879220000,
                    stopReason: 'toolUse',
                    content: [
                        {
                            type: 'toolCall',
                            id: 'c3',
                            name: 'ask',
                            arguments: {
                                questions: [{ id: 'q1', question: 'Pick one?', header: 'Choice', options: [{ label: 'Alpha', description: 'Fast' }, 'Beta'], multi: true }],
                            },
                        },
                    ],
                },
            }),
            JSON.stringify({
                type: 'message',
                id: 'r3',
                timestamp: '2026-12-16T10:00:25Z',
                message: {
                    role: 'toolResult',
                    toolCallId: 'c3',
                    toolName: 'ask',
                    isError: false,
                    content: [{ type: 'text', text: 'The ask timed out before the user answered its required fields; no answer was given.' }],
                    details: { answers: [], timedOut: true },
                },
            }),
            JSON.stringify({
                type: 'message',
                id: 'a4',
                timestamp: '2026-12-16T10:00:30Z',
                message: {
                    role: 'assistant',
                    timestamp: 1765879230000,
                    stopReason: 'toolUse',
                    content: [{ type: 'toolCall', id: 'c4', name: 'ask', arguments: { html: '<form><label>Confirm <input name="ok"></label></form>' } }],
                },
            }),
            JSON.stringify({
                type: 'message',
                id: 'r4',
                timestamp: '2026-12-16T10:00:35Z',
                message: {
                    role: 'toolResult',
                    toolCallId: 'c4',
                    toolName: 'ask',
                    isError: true,
                    content: [{ type: 'text', text: 'Ask input was cancelled' }],
                    details: {},
                },
            }),
        ];
        fs.writeFileSync(file, lines.join('\n') + '\n');
        const tr = new HerdrTranscript(file, null, false, 'pi');
        const page = tr.readBefore(-1, 50);
        expect(page.items).toHaveLength(4);
        expect(page.items[0].tool?.name).toBe('ask_user_question');
        expect(page.items[0].tool?.input).toEqual({
            questions: [
                { question: '发版基线', options: [{ label: '基于 main' }, { label: '仅本地' }], multiSelect: false },
                { question: '模块', options: [{ label: 'A' }, { label: 'B' }], multiSelect: true },
            ],
        });
        expect(page.items[0].tool?.result).toBe('Your questions have been answered: "发版基线"="基于 main", "模块"="A, B". You can now continue with these answers in mind.');
        expect(page.items[1].tool?.name).toBe('ask_user_question');
        expect(page.items[1].tool?.input).toEqual({
            questions: [{ question: 'Fix N+1?', options: [{ label: 'Fix' }, { label: 'Skip' }], multiSelect: false }],
        });
        expect(page.items[1].tool?.result).toBe('Your questions have been answered: "Fix N+1?"="Fix". You can now continue with these answers in mind.');
        expect(page.items[2].tool?.input).toEqual({
            questions: [{ question: 'Pick one?', header: 'Choice', options: [{ label: 'Alpha', description: 'Fast' }, { label: 'Beta' }], multiSelect: true }],
        });
        expect(page.items[2].tool?.result).toBe('The user did not answer the questions.');
        expect(page.items[3].tool?.result).toBe('Ask input was cancelled');
        expect(page.items[3].tool?.is_error).toBe(true);

        const live = tr.parsePiLive({
            timestamp: 1765879240000,
            role: 'assistant',
            content: [{ type: 'toolCall', id: 'c5', name: 'ask', arguments: { html: '<form><fieldset><legend>Deploy?</legend><label><input type="radio" name="d" value="yes"> Ship it</label></fieldset></form>' } }],
        } as never);
        expect(live).toHaveLength(1);
        expect(live[0].streaming).toBe(true);
        expect(live[0].tool?.name).toBe('ask_user_question');
        expect(live[0].tool?.input).toEqual({
            questions: [{ question: 'Deploy?', options: [{ label: 'Ship it' }], multiSelect: false }],
        });
    });
});

describe('agy readSince ceiling', () => {
    it('returns null when an index-only rewind ceiling is active on the file', () => {
        const root = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-agy-since-'));
        const file = path.join(root, 'transcript.jsonl');
        const body =
            JSON.stringify({ step_index: 0, type: 'user', content: 'one' }) +
            '\n' +
            JSON.stringify({ step_index: 1, type: 'assistant', content: 'two' }) +
            '\n' +
            JSON.stringify({ step_index: 2, type: 'user', content: 'three' }) +
            '\n';
        fs.writeFileSync(file, body);
        const st = fs.statSync(file);
        const tr = new HerdrTranscript(file, null, false, 'agy');
        try {
            const before = tr.readSince(st.size, 2000);
            expect(before).toEqual({ items: [], start: st.size, end: st.size });
            expect(tr.agyIndexed({ count: 1, at: st.mtimeMs + 10_000 })).toBe(true);
            expect(tr.readSince(st.size, 2000)).toBeNull();
        } finally {
            fs.rmSync(root, { recursive: true, force: true });
        }
    });
});

describe('latestTodos and extractTodosFromItems', () => {
    it('finds Claude TodoWrite beyond the latest page and ignores sidechain updates', () => {
        const root = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-todos-claude-'));
        const file = path.join(root, 'claude.jsonl');
        const pad = 'x'.repeat(1600);
        const lines = [
            JSON.stringify({ type: 'assistant', uuid: 'a1', message: { role: 'assistant', content: [{ type: 'tool_use', id: 't1', name: 'TodoWrite', input: { todos: [{ content: 'Old', status: 'pending' }] } }] } }),
            JSON.stringify({
                type: 'assistant',
                uuid: 'a2',
                message: {
                    role: 'assistant',
                    content: [{ type: 'tool_use', id: 't2', name: 'TodoWrite', input: { todos: [{ content: 'Step 1', status: 'completed' }, { content: 'Step 2', status: 'in_progress', activeForm: 'Working on step 2' }] } }],
                },
            }),
            JSON.stringify({ type: 'assistant', isSidechain: true, uuid: 's1', message: { role: 'assistant', content: [{ type: 'tool_use', id: 'ts1', name: 'TodoWrite', input: { todos: [{ content: 'Subagent', status: 'in_progress' }] } }] } }),
            ...Array.from({ length: 80 }, (_, i) => JSON.stringify({ type: 'assistant', uuid: `p${i}`, message: { role: 'assistant', content: [{ type: 'text', text: pad }] } })),
        ];
        fs.writeFileSync(file, lines.join('\n') + '\n');
        try {
            const tr = new HerdrTranscript(file, null, false, 'claude');
            const page = tr.readBefore(-1, 5);
            expect(page.start).toBeGreaterThan(0);
            expect(extractTodosFromItems(page.items)).toBeNull();
            expect(tr.latestTodos()).toEqual([
                { content: 'Step 1', status: 'completed' },
                { content: 'Step 2', status: 'in_progress', activeForm: 'Working on step 2' },
            ]);
        } finally {
            fs.rmSync(root, { recursive: true, force: true });
        }
    });

    it('supports Codex update_plan, Agy update_steps with rewind, and skips in-flight empty calls', () => {
        const root = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-todos-multi-'));
        try {
            const codexFile = path.join(root, 'codex.jsonl');
            fs.writeFileSync(
                codexFile,
                JSON.stringify({
                    timestamp: '2026-10-29T00:00:17Z',
                    type: 'response_item',
                    payload: { type: 'function_call', id: 'f1', name: 'update_plan', arguments: JSON.stringify({ plan: [{ step: 'Inspect', status: 'completed' }, { step: 'Build', status: 'in_progress' }] }), call_id: 'c1' },
                }) + '\n',
            );
            expect(new HerdrTranscript(codexFile, null, false, 'codex').latestTodos()).toEqual([
                { content: 'Inspect', status: 'completed' },
                { content: 'Build', status: 'in_progress' },
            ]);

            const agyFile = path.join(root, 'agy.jsonl');
            fs.writeFileSync(
                agyFile,
                [
                    JSON.stringify({ step_index: 0, type: 'USER_INPUT', created_at: '2026-12-01T00:00:00Z', content: 'hi' }),
                    JSON.stringify({ step_index: 1, type: 'PLANNER_RESPONSE', created_at: '2026-12-01T00:00:01Z', tool_calls: [{ name: 'update_steps', args: { steps: [{ title: 'Plan', status: 'done' }, { title: 'Ship', status: 'in_progress' }] } }] }),
                    JSON.stringify({ step_index: 2, type: 'PLANNER_RESPONSE', created_at: '2026-12-01T00:00:02Z', tool_calls: [{ name: 'update_steps', args: { steps: [{ title: 'Abandoned', status: 'pending' }] } }] }),
                    JSON.stringify({ step_index: 2, type: 'USER_INPUT', created_at: '2026-12-01T00:00:03Z', content: 'rewind' }),
                ].join('\n') + '\n',
            );
            expect(new HerdrTranscript(agyFile, null, false, 'agy').latestTodos()).toEqual([
                { content: 'Plan', status: 'completed' },
                { content: 'Ship', status: 'in_progress' },
            ]);

            expect(
                extractTodosFromItems([
                    { id: '1', kind: 'tool', tool: { id: 'c1', name: 'TodoWrite', input: { todos: [{ content: 'Keep', status: 'in_progress' }] }, done: true } },
                    { id: '2', kind: 'tool', tool: { id: 'c2', name: 'TodoWrite', input: { todos: [] }, done: false } },
                ]),
            ).toEqual([{ content: 'Keep', status: 'in_progress' }]);
        } finally {
            fs.rmSync(root, { recursive: true, force: true });
        }
    });
});

describe('latestTurnStart', () => {
    it('finds the turn start before the loaded tail page across Claude, Codex, Pi, and Agy (respecting queued items and rewinds)', () => {
        const root = fs.mkdtempSync(path.join(os.tmpdir(), 'herdr-turnstart-'));
        const pad = 'x'.repeat(1600);
        try {
            const claudeFile = path.join(root, 'claude.jsonl');
            fs.writeFileSync(
                claudeFile,
                [
                    JSON.stringify({ type: 'user', uuid: 'u1', timestamp: '2026-11-12T01:00:00.000Z', message: { role: 'user', content: 'long task' } }),
                    ...Array.from({ length: 80 }, (_, i) =>
                        JSON.stringify({ type: 'assistant', uuid: `a${i}`, timestamp: '2026-11-12T01:01:00.000Z', message: { role: 'assistant', content: [{ type: 'text', text: pad }] } }),
                    ),
                    JSON.stringify({ type: 'attachment', uuid: 'q1', timestamp: '2026-11-12T01:15:00.000Z', attachment: { type: 'queued_command', prompt: 'later' } }),
                ].join('\n') + '\n',
            );
            const claudeTr = new HerdrTranscript(claudeFile, null, false, 'claude');
            const claudePage = claudeTr.readBefore(-1, 5);
            expect(claudePage.start).toBeGreaterThan(0);
            expect(claudePage.items.some(i => i.kind === 'user' && !i.queued)).toBe(false);
            expect(claudeTr.latestTurnStart(claudePage)).toBe('2026-11-12T01:00:00.000Z');

            const codexFile = path.join(root, 'codex.jsonl');
            fs.writeFileSync(
                codexFile,
                [
                    JSON.stringify({ timestamp: '2026-11-12T02:00:00.000Z', type: 'response_item', payload: { type: 'message', role: 'user', content: [{ type: 'input_text', text: 'go' }] } }),
                    ...Array.from({ length: 80 }, () =>
                        JSON.stringify({ timestamp: '2026-11-12T02:01:00.000Z', type: 'response_item', payload: { type: 'message', role: 'assistant', content: [{ type: 'output_text', text: pad }] } }),
                    ),
                ].join('\n') + '\n',
            );
            const codexTr = new HerdrTranscript(codexFile, null, false, 'codex');
            const codexPage = codexTr.readBefore(-1, 5);
            expect(codexPage.start).toBeGreaterThan(0);
            expect(codexTr.latestTurnStart(codexPage)).toBe('2026-11-12T02:00:00.000Z');

            const piFile = path.join(root, 'pi.jsonl');
            fs.writeFileSync(
                piFile,
                [
                    JSON.stringify({ type: 'session', id: 's1', cwd: '/work', timestamp: '2026-11-12T03:00:00.000Z' }),
                    JSON.stringify({ type: 'message', id: 'u1', timestamp: '2026-11-12T03:00:05.000Z', message: { role: 'user', content: [{ type: 'text', text: 'check' }] } }),
                    ...Array.from({ length: 80 }, (_, i) =>
                        JSON.stringify({ type: 'message', id: `a${i}`, timestamp: '2026-11-12T03:01:00.000Z', message: { role: 'assistant', content: [{ type: 'text', text: pad }] } }),
                    ),
                ].join('\n') + '\n',
            );
            const piTr = new HerdrTranscript(piFile, null, false, 'pi');
            const piPage = piTr.readBefore(-1, 5);
            expect(piPage.start).toBeGreaterThan(0);
            expect(piTr.latestTurnStart(piPage)).toBe('2026-11-12T03:00:05.000Z');

            const agyFile = path.join(root, 'agy.jsonl');
            fs.writeFileSync(
                agyFile,
                [
                    JSON.stringify({ step_index: 0, type: 'USER_INPUT', created_at: '2026-11-12T04:00:00Z', content: '<USER_REQUEST>\ninitial\n</USER_REQUEST>' }),
                    JSON.stringify({ step_index: 1, type: 'PLANNER_RESPONSE', created_at: '2026-11-12T04:00:01Z', content: 'step 1' }),
                    JSON.stringify({ step_index: 2, type: 'USER_INPUT', created_at: '2026-11-12T04:05:00Z', content: '<USER_REQUEST>\nabandoned\n</USER_REQUEST>' }),
                    ...Array.from({ length: 80 }, (_, i) =>
                        JSON.stringify({ step_index: i + 1, type: 'PLANNER_RESPONSE', created_at: '2026-11-12T04:10:00Z', content: pad }),
                    ),
                ].join('\n') + '\n',
            );
            const agyTr = new HerdrTranscript(agyFile, null, false, 'agy');
            const agyPage = agyTr.readBefore(-1, 5);
            expect(agyPage.start).toBeGreaterThan(0);
            expect(agyTr.latestTurnStart(agyPage)).toBe('2026-11-12T04:00:00Z');
        } finally {
            fs.rmSync(root, { recursive: true, force: true });
        }
    });
});
