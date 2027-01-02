import { describe, expect, it, vi } from 'vitest';
import type { ModelMessage } from 'ai';
import { isCleanBase64, providerToolName, sanitizeModelMessages } from './modelMessageSanitizer';

const CLEAN = `iVBORw0KGgo${'A'.repeat(400)}==`;
// What a redaction pass left behind in the wedged thread: a marker written into
// the middle of the payload, ellipsis and brackets and all.
const CORRUPTED = `${CLEAN.slice(0, 100)}…[redacted 144 chars]${CLEAN.slice(100)}`;

const toolMessage = (block: unknown): ModelMessage =>
    ({
        role: 'tool',
        content: [
            {
                type: 'tool-result',
                toolCallId: 'call-1',
                toolName: 'Read',
                output: { type: 'content', value: [{ type: 'text', text: 'Read image.png' }, block] },
            },
        ],
    }) as ModelMessage;

type ToolResultValue = Array<{ type: string; text?: string; data?: unknown }>;
const firstBlockPair = (messages: ModelMessage[]): ToolResultValue =>
    (messages[0] as unknown as { content: Array<{ output: { value: ToolResultValue } }> }).content[0].output.value;

describe('sanitizeModelMessages', () => {
    it('leaves a clean thread untouched, same array instance', () => {
        const messages = [toolMessage({ type: 'image-data', data: CLEAN, mediaType: 'image/png' })];
        const result = sanitizeModelMessages(messages);
        expect(result.messages).toBe(messages);
        expect(result.stats.dropped).toEqual([]);
    });

    it('degrades a corrupted image-data payload to a text note', () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        const messages = [toolMessage({ type: 'image-data', data: CORRUPTED, mediaType: 'image/png' })];
        const result = sanitizeModelMessages(messages);

        expect(result.messages).not.toBe(messages);
        const value = firstBlockPair(result.messages);
        expect(value[0]).toEqual({ type: 'text', text: 'Read image.png' });
        expect(value[1].type).toBe('text');
        expect(value[1].text).toContain('not valid base64');
        // The coordinate matches what the provider itself would have reported.
        expect(result.stats.dropped).toEqual(['messages.0.content.0.tool_result.content.1.image.source.base64']);
        // The original is not mutated.
        expect(firstBlockPair(messages)[1].data).toBe(CORRUPTED);
        expect(warn).toHaveBeenCalled();
        warn.mockRestore();
    });

    it('handles the tagged FileData shape screenshots use', () => {
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        const messages = [toolMessage({ type: 'file', data: { type: 'data', data: CORRUPTED }, mediaType: 'image/jpeg' })];
        const result = sanitizeModelMessages(messages);
        expect(firstBlockPair(result.messages)[1].type).toBe('text');
        expect(result.stats.dropped).toHaveLength(1);
        vi.restoreAllMocks();
    });

    it('ignores url and reference payloads, which carry no base64 to corrupt', () => {
        const messages = [toolMessage({ type: 'file', data: { type: 'url', url: 'https://example.com/a.png' }, mediaType: 'image/png' })];
        expect(sanitizeModelMessages(messages).messages).toBe(messages);
    });

    it('accepts wrapped base64 — newlines are legal, not corruption', () => {
        const wrapped = CLEAN.replace(/(.{76})/g, '$1\n');
        const messages = [toolMessage({ type: 'image-data', data: wrapped, mediaType: 'image/png' })];
        expect(sanitizeModelMessages(messages).messages).toBe(messages);
    });

    it('leaves non-tool messages and non-content outputs alone', () => {
        const messages = [
            { role: 'user', content: [{ type: 'text', text: 'hi' }] },
            { role: 'tool', content: [{ type: 'tool-result', toolCallId: 'c', toolName: 'Bash', output: { type: 'text', value: 'ok…' } }] },
        ] as ModelMessage[];
        expect(sanitizeModelMessages(messages).messages).toBe(messages);
    });

    it('reports every corrupted payload across the conversation', () => {
        vi.spyOn(console, 'warn').mockImplementation(() => {});
        const messages = [
            toolMessage({ type: 'image-data', data: CLEAN, mediaType: 'image/png' }),
            toolMessage({ type: 'image-data', data: CORRUPTED, mediaType: 'image/png' }),
            toolMessage({ type: 'file-data', data: CORRUPTED, mediaType: 'application/pdf' }),
        ];
        const { stats } = sanitizeModelMessages(messages);
        expect(stats.dropped).toEqual([
            'messages.1.content.0.tool_result.content.1.image.source.base64',
            'messages.2.content.0.tool_result.content.1.file.source.base64',
        ]);
        vi.restoreAllMocks();
    });
});

describe('isCleanBase64', () => {
    it('rejects exactly the characters the provider rejects', () => {
        expect(isCleanBase64(CLEAN)).toBe(true);
        expect(isCleanBase64(CORRUPTED)).toBe(false);
        expect(isCleanBase64('abc\ndef')).toBe(true);
        expect(isCleanBase64('abc中def')).toBe(false);
    });
});

describe('sanitizeModelMessages — hollow assistant messages', () => {
    it('drops an assistant message that would go upstream with neither content nor tool calls', () => {
        const messages = [
            { role: 'user', content: 'q1' },
            { role: 'assistant', content: [{ type: 'reasoning', text: 'thinking' }] },
            { role: 'user', content: 'q2' },
            { role: 'assistant', content: [{ type: 'text', text: 'answer' }] },
        ] as ModelMessage[];
        const result = sanitizeModelMessages(messages);
        expect(result.messages.map(m => m.role)).toEqual(['user', 'user', 'assistant']);
    });
});

describe('sanitizeModelMessages — interrupted tool calls (#83)', () => {
    it('gives a tool call stopped mid-arguments an empty input instead of none', () => {
        const messages = [
            { role: 'user', content: 'run it' },
            {
                role: 'assistant',
                content: [{ type: 'tool-call', toolCallId: 'call_1', toolName: 'Bash', input: undefined }],
            },
            {
                role: 'tool',
                content: [{ type: 'tool-result', toolCallId: 'call_1', toolName: 'Bash', output: { type: 'error-text', value: 'Generation stopped' } }],
            },
        ] as unknown as ModelMessage[];
        const { messages: out } = sanitizeModelMessages(messages);
        const call = (out[1].content as Array<{ input?: unknown }>)[0];
        expect(call.input).toEqual({});
        // The stored history is not mutated.
        expect((messages[1].content as Array<{ input?: unknown }>)[0].input).toBeUndefined();
    });

    it('leaves calls with input alone, same array instance', () => {
        const messages = [
            { role: 'assistant', content: [{ type: 'tool-call', toolCallId: 'c', toolName: 'Bash', input: { command: 'ls' } }] },
        ] as unknown as ModelMessage[];
        expect(sanitizeModelMessages(messages).messages).toBe(messages);
    });
});

// Discord: zxg — agnes-2.5-flash wrote tool arguments that weren't a JSON
// object; replayed raw, every later request got HTTP 400 "Assistant tool
// call ….arguments must be a JSON object".
describe('sanitizeModelMessages — tool call input that is not an object', () => {
    const call = (input: unknown) =>
        [{ role: 'assistant', content: [{ type: 'tool-call', toolCallId: 'c', toolName: 'Bash', input }] }] as unknown as ModelMessage[];
    const inputOf = (m: ModelMessage[]) => (m[0].content as Array<{ input?: unknown }>)[0].input;

    it('reads a string holding an object as that object', () => {
        expect(inputOf(sanitizeModelMessages(call('{"command":"ls"}')).messages)).toEqual({ command: 'ls' });
    });

    it('gives raw text, a cut-off object, an array or a number an empty object', () => {
        for (const bad of ['ls -la', '{"command":"l', '[1,2]', '"ls"', [1, 2], 3, true]) {
            expect(inputOf(sanitizeModelMessages(call(bad)).messages)).toEqual({});
        }
    });
});

describe('sanitizeModelMessages — tool names a provider rejects (Discord: JohnWangggg)', () => {
    it('renames an ACP title used as the tool name, on the call and its result', () => {
        const name = 'git status && git diff --stat';
        const messages = [
            { role: 'user', content: 'hi' },
            { role: 'assistant', content: [{ type: 'tool-call', toolCallId: 'c1', toolName: name, input: {} }] },
            { role: 'tool', content: [{ type: 'tool-result', toolCallId: 'c1', toolName: name, output: { type: 'text', value: 'ok' } }] },
        ] as ModelMessage[];
        const out = sanitizeModelMessages(messages).messages;
        expect((out[1].content as any)[0].toolName).toBe('git_status_git_diff_--stat');
        expect((out[2].content as any)[0].toolName).toBe('git_status_git_diff_--stat');
    });

    it('leaves valid names and the array alone', () => {
        const messages = [
            { role: 'user', content: 'hi' },
            { role: 'assistant', content: [{ type: 'tool-call', toolCallId: 'c1', toolName: 'Bash', input: {} }] },
        ] as ModelMessage[];
        expect(sanitizeModelMessages(messages).messages).toBe(messages);
    });

    it('caps at 64 characters and never returns an empty name', () => {
        expect(providerToolName('读取文件')).toBe('tool');
        expect(providerToolName('a'.repeat(80))).toHaveLength(64);
        expect(providerToolName('Read /x/y.ts')).toBe('Read_x_y_ts');
        expect(providerToolName('mcp__srv__tool-1')).toBe('mcp__srv__tool-1');
    });
});

describe('sanitizeModelMessages — tool call IDs a provider rejects (#789)', () => {
    it('remaps invalid ACP tool call IDs consistently across calls, approvals and results', () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        const guardianId = 'guardian_assessment:123e4567-e89b-12d3-a456-426614174000';
        const agyId = 'agy-subagent-550e8400~1';
        const messages = [
            { role: 'user', content: 'hi' },
            {
                role: 'assistant',
                content: [
                    { type: 'tool-call', toolCallId: guardianId, toolName: 'Guardian_Review', input: {} },
                    { type: 'tool-approval-request', approvalId: 'appr-1', toolCallId: guardianId },
                    { type: 'tool-call', toolCallId: agyId, toolName: 'Task', input: {}, providerExecuted: true },
                    { type: 'tool-result', toolCallId: agyId, toolName: 'Task', output: { type: 'text', value: 'done' } },
                ],
            },
            {
                role: 'tool',
                content: [{ type: 'tool-result', toolCallId: guardianId, toolName: 'Guardian_Review', output: { type: 'text', value: 'allow' } }],
            },
        ] as unknown as ModelMessage[];

        const out = sanitizeModelMessages(messages).messages;
        const aParts = out[1].content as Array<{ toolCallId: string }>;
        const tParts = out[2].content as Array<{ toolCallId: string }>;
        const wantGuardian = 'guardian_assessment_123e4567-e89b-12d3-a456-426614174000';
        const wantAgy = 'agy-subagent-550e8400_1';

        expect(aParts[0].toolCallId).toBe(wantGuardian);
        expect(aParts[1].toolCallId).toBe(wantGuardian);
        expect(tParts[0].toolCallId).toBe(wantGuardian);
        expect(aParts[2].toolCallId).toBe(wantAgy);
        expect(aParts[3].toolCallId).toBe(wantAgy);
        // Original input is not mutated.
        expect((messages[1].content as Array<{ toolCallId: string }>)[0].toolCallId).toBe(guardianId);
        expect(warn).toHaveBeenCalled();
        warn.mockRestore();
    });

    it('leaves valid IDs and the array instance alone', () => {
        const longValid = `call_${'a'.repeat(70)}`;
        const messages = [
            { role: 'user', content: 'hi' },
            { role: 'assistant', content: [{ type: 'tool-call', toolCallId: longValid, toolName: 'Bash', input: {} }] },
            { role: 'tool', content: [{ type: 'tool-result', toolCallId: longValid, toolName: 'Bash', output: { type: 'text', value: 'ok' } }] },
        ] as ModelMessage[];
        expect(sanitizeModelMessages(messages).messages).toBe(messages);
    });

    it('avoids collisions between distinct invalid IDs, existing valid IDs, and empty/non-ASCII IDs', () => {
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => {});
        const messages = [
            {
                role: 'assistant',
                content: [
                    { type: 'tool-call', toolCallId: 'call:1', toolName: 'Bash', input: {} },
                    { type: 'tool-call', toolCallId: 'call/1', toolName: 'Bash', input: {} },
                    { type: 'tool-call', toolCallId: ':::', toolName: 'Bash', input: {} },
                    { type: 'tool-call', toolCallId: '工具', toolName: 'Bash', input: {} },
                    { type: 'tool-call', toolCallId: '', toolName: 'Bash', input: {} },
                    // Existing valid ID appearing later must stay untouched and not collide with remapped 'call:1'.
                    { type: 'tool-call', toolCallId: 'call_1', toolName: 'Bash', input: {} },
                ],
            },
            {
                role: 'tool',
                content: [
                    { type: 'tool-result', toolCallId: 'call:1', toolName: 'Bash', output: { type: 'text', value: 'r1' } },
                    { type: 'tool-result', toolCallId: 'call/1', toolName: 'Bash', output: { type: 'text', value: 'r2' } },
                    { type: 'tool-result', toolCallId: ':::', toolName: 'Bash', output: { type: 'text', value: 'r3' } },
                    { type: 'tool-result', toolCallId: '工具', toolName: 'Bash', output: { type: 'text', value: 'r4' } },
                    { type: 'tool-result', toolCallId: '', toolName: 'Bash', output: { type: 'text', value: 'r5' } },
                    { type: 'tool-result', toolCallId: 'call_1', toolName: 'Bash', output: { type: 'text', value: 'r6' } },
                ],
            },
        ] as unknown as ModelMessage[];

        const out = sanitizeModelMessages(messages).messages;
        const callIds = (out[0].content as Array<{ toolCallId: string }>).map(p => p.toolCallId);
        const resultIds = (out[1].content as Array<{ toolCallId: string }>).map(p => p.toolCallId);

        expect(callIds).toEqual(['call_1_2', 'call_1_3', 'call', 'call_2', 'call_3', 'call_1']);
        expect(resultIds).toEqual(callIds);
        for (const id of callIds) {
            expect(id).toMatch(/^[a-zA-Z0-9_-]+$/);
        }
        expect(new Set(callIds).size).toBe(callIds.length);
        warn.mockRestore();
    });
});
