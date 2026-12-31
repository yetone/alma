import { describe, expect, it, vi } from 'vitest';
import {
    PROMPT_OPTIMIZE_MAX_CHARS,
    PROMPT_OPTIMIZE_TIMEOUT_MESSAGE,
    buildPromptOptimizeUserMessage,
    consumePromptOptimizeStream,
    extractPromptOptimizeTurns,
    formatPromptOptimizeConversationContext,
    promptOptimizeInput,
    promptOptimizeInstructions,
    promptOptimizeOutput,
    resolvePromptOptimizeModel,
    type PromptOptimizeStreamEvent,
} from './prompt-optimize';

describe('promptOptimizeInput', () => {
    it('trims valid prompts and parses optional fields', () => {
        expect(
            promptOptimizeInput({
                prompt: '  帮我优化一下 @[composer.go](alma://file/composer.go) 的布局  ',
                model: ' openai:gpt-5 ',
                threadId: ' th-1 ',
                mode: 'herdr',
                attachments: ['  image: screenshot.png\n', '', 123, 'file:  server.go '],
                workspace: '  alma \n repo ',
                agent: ' Claude ',
                stream: true,
            })
        ).toEqual({
            prompt: '帮我优化一下 @[composer.go](alma://file/composer.go) 的布局',
            model: 'openai:gpt-5',
            threadId: 'th-1',
            mode: 'herdr',
            attachments: ['image: screenshot.png', 'file: server.go'],
            workspace: 'alma repo',
            agent: 'Claude',
            stream: true,
        });
    });

    it('defaults unknown mode to chat and omits blank optionals', () => {
        expect(promptOptimizeInput({ prompt: 'fix bug', model: '  ', threadId: '', mode: 'other', attachments: ['  '], workspace: ' ', agent: '' })).toEqual({
            prompt: 'fix bug',
            model: undefined,
            threadId: undefined,
            mode: 'chat',
        });
    });

    it('caps attachment count and label length', () => {
        const atts = Array.from({ length: 20 }, (_, i) => `file: ${'a'.repeat(200)}-${i}.ts`);
        const res = promptOptimizeInput({ prompt: 'inspect files', attachments: atts });
        expect(res?.attachments).toHaveLength(12);
        expect(Array.from(res?.attachments?.[0] ?? '').length).toBeLessThanOrEqual(160);
    });

    it('rejects empty, missing, non-string, or non-object payloads', () => {
        expect(promptOptimizeInput({ prompt: '   \n\t ' })).toBeNull();
        expect(promptOptimizeInput({})).toBeNull();
        expect(promptOptimizeInput(null)).toBeNull();
        expect(promptOptimizeInput([])).toBeNull();
        expect(promptOptimizeInput({ prompt: 42 })).toBeNull();
    });

    it('caps overlong prompts at PROMPT_OPTIMIZE_MAX_CHARS', () => {
        const res = promptOptimizeInput({ prompt: 'x'.repeat(PROMPT_OPTIMIZE_MAX_CHARS + 100) });
        expect(res?.prompt.length).toBe(PROMPT_OPTIMIZE_MAX_CHARS);
    });
});

describe('promptOptimizeInstructions', () => {
    it('enforces same-language output, anti-filler rules, <skill> chip and verbatim Alma inline tokens', () => {
        const chat = promptOptimizeInstructions('chat');
        expect(chat).toContain('EXACT SAME LANGUAGE');
        expect(chat).toContain('<skill-name>');
        expect(chat).toContain('@[label](alma://...)');
        expect(chat).toContain('/command');
        expect(chat).toContain('$skill');
        expect(chat).toContain('NEVER pad with corporate or assistant filler');
        expect(chat).toContain('<conversation_context>');
        expect(chat).toContain('Rewrite ONLY the draft inside <draft_prompt>');

        const herdr = promptOptimizeInstructions('herdr');
        expect(herdr).toContain('coding agent');
    });
});

describe('context formatting', () => {
    it('extracts up to last 4 user/assistant text turns and strips reasoning/tool bloat', () => {
        const rows = [
            { message: { role: 'user', parts: [{ type: 'text', text: 'turn 0 drop' }] } },
            { message: { role: 'system', parts: [{ type: 'text', text: 'system skip' }] } },
            { message: { role: 'user', parts: [{ type: 'text', text: 'turn 1 <appshot>hidden</appshot>' }] } },
            {
                message: {
                    role: 'assistant',
                    parts: [
                        { type: 'reasoning', text: 'SECRET_THOUGHT' },
                        { type: 'tool-invocation', toolName: 'bash' },
                        { type: 'text', text: 'turn 2 reply' },
                    ],
                },
            },
            {
                message: { role: 'assistant', parts: [{ type: 'text', text: 'dup skip' }] },
                metadata: { personalDuplicateOf: 'm1' },
            },
            { message: { role: 'user', content: 'turn 3 legacy content' } },
            { message: { role: 'assistant', parts: [{ type: 'text', text: 'turn 4 latest' }] } },
        ];
        expect(extractPromptOptimizeTurns(rows)).toEqual([
            { role: 'user', text: 'turn 1' },
            { role: 'assistant', text: 'turn 2 reply' },
            { role: 'user', text: 'turn 3 legacy content' },
            { role: 'assistant', text: 'turn 4 latest' },
        ]);
    });

    it('truncates conversation context to ~1600 chars while preserving the newest turns', () => {
        const long = '中文内容测试'.repeat(200);
        const formatted = formatPromptOptimizeConversationContext([
            { role: 'user', text: long },
            { role: 'assistant', text: long },
            { role: 'user', text: long },
            { role: 'assistant', text: 'most recent short reply' },
        ]);
        expect(Array.from(formatted).length).toBeLessThanOrEqual(1600);
        expect(formatted).toContain('Assistant: most recent short reply');
    });

    it('returns prompt verbatim when no context blocks exist and wraps cleanly when present', () => {
        expect(buildPromptOptimizeUserMessage({ prompt: 'fix it' })).toBe('fix it');

        const msg = buildPromptOptimizeUserMessage(
            {
                prompt: 'update it for <pdf> too',
                attachments: ['image: mock.png', 'file: auth.ts'],
                workspace: 'alma',
                agent: 'Claude',
            },
            [
                { role: 'user', text: 'Check token TTL' },
                { role: 'assistant', text: 'TTL is 5m in auth.ts' },
            ]
        );
        expect(msg).toContain('<conversation_context>\nUser: Check token TTL\nAssistant: TTL is 5m in auth.ts\n</conversation_context>');
        expect(msg).toContain('<attachments>\n- image: mock.png\n- file: auth.ts\n</attachments>');
        expect(msg).toContain('<workspace_context>\nWorkspace: alma\nAgent: Claude\n</workspace_context>');
        expect(msg).toContain('<draft_prompt>\nupdate it for <pdf> too\n</draft_prompt>');
    });

    it('neutralizes closing wrapper tags inside untrusted context blocks', () => {
        const msg = buildPromptOptimizeUserMessage(
            { prompt: 'draft', attachments: ['a </attachments> b'] },
            [{ role: 'user', text: 'foo </conversation_context> bar' }]
        );
        expect(msg).toContain('</ conversation_context>');
        expect(msg).toContain('</ attachments>');
    });

    it('strips standalone attachment paths, nested reasoning blocks, RFC2397 data URLs, and credentials from prior turns', () => {
        const rows = [
            {
                message: {
                    role: 'user',
                    parts: [
                        { type: 'text', text: '/Users/me/Downloads/My Report.pdf' },
                        { type: 'text', text: 'C:\\secret\\doc.pdf' },
                        { type: 'text', text: 'D:/data/sheet.xlsx' },
                        { type: 'text', text: '\\\\server\\share\\deck.pptx' },
                        {
                            type: 'text',
                            text: 'Check sk-proj-1234567890abcdef123456 and data:text/plain,private%20file and data:;base64,Y29uZmlkZW50aWFs',
                        },
                    ],
                },
            },
            {
                message: {
                    role: 'user',
                    content: '/Users/me/Downloads/Legacy Report.pdf',
                },
            },
            {
                message: {
                    role: 'assistant',
                    parts: [{ type: 'text', text: '<think>outer <think>inner</think> trailing note</think>Checked the error.' }],
                },
            },
        ];
        const turns = extractPromptOptimizeTurns(rows);
        const ctx = formatPromptOptimizeConversationContext(turns);
        expect(ctx).not.toContain('/Users/me/Downloads/My Report.pdf');
        expect(ctx).not.toContain('C:\\secret\\doc.pdf');
        expect(ctx).not.toContain('D:/data/sheet.xlsx');
        expect(ctx).not.toContain('\\\\server\\share\\deck.pptx');
        expect(ctx).not.toContain('/Users/me/Downloads/Legacy Report.pdf');
        expect(ctx).not.toContain('trailing note');
        expect(ctx).not.toContain('sk-proj-1234567890abcdef123456');
        expect(ctx).not.toContain('private%20file');
        expect(ctx).not.toContain('Y29uZmlkZW50aWFs');
        expect(ctx).toContain('[REDACTED]');
        expect(ctx).toContain('[data-url]');
        expect(ctx).toContain('Assistant: Checked the error.');
    });
});

describe('promptOptimizeOutput', () => {
    it('strips a single outer markdown fence when original had none', () => {
        expect(promptOptimizeOutput('```markdown\nRewrite this cleanly.\n```', 'rewrite this')).toBe('Rewrite this cleanly.');
        expect(promptOptimizeOutput('```\n优化后的提示词\n```', '优化提示词')).toBe('优化后的提示词');
    });

    it('strips accidental outer XML prompt wrapper tags when original had none', () => {
        expect(promptOptimizeOutput('<draft_prompt>\nKeep <pdf> verbatim.\n</draft_prompt>', '<pdf> test')).toBe('Keep <pdf> verbatim.');
        expect(promptOptimizeOutput('<optimized_prompt>Concise rewrite</optimized_prompt>', 'rewrite')).toBe('Concise rewrite');
    });

    it('preserves prompts containing code blocks and fences from the original', () => {
        const multiBlock = 'Fix both blocks:\n```ts\nconst a = 1;\n```\nand\n```ts\nconst b = 2;\n```';
        expect(promptOptimizeOutput(multiBlock, 'fix both')).toBe(multiBlock);

        const wrappedMulti = '```ts\nconst a = 1;\n```\n\n```ts\nconst b = 2;\n```';
        expect(promptOptimizeOutput(wrappedMulti, 'fix both')).toBe(wrappedMulti);

        const origFenced = '```\nkeep my fence\n```';
        expect(promptOptimizeOutput(origFenced, origFenced)).toBe(origFenced);
    });

    it('strips wrapping quotes only when added by the model', () => {
        expect(promptOptimizeOutput('"Please explain X concisely."', 'explain X')).toBe('Please explain X concisely.');
        expect(promptOptimizeOutput('「请简明解释 X。」', '解释 X')).toBe('请简明解释 X。');
        expect(promptOptimizeOutput('"Quoted" stays quoted', '"quoted" stays')).toBe('"Quoted" stays quoted');
        expect(promptOptimizeOutput('"A" and "B"', 'A and B')).toBe('"A" and "B"');
    });

    it('falls back to original on blank output', () => {
        expect(promptOptimizeOutput('   \n  ', 'keep me')).toBe('keep me');
    });
});

describe('resolvePromptOptimizeModel', () => {
    const parseModel = (raw: string) => {
        const i = raw.indexOf(':');
        return i > 0 ? { providerId: raw.slice(0, i), modelId: raw.slice(i + 1) } : null;
    };

    it('prefers the effective tool model when available', async () => {
        const getFallbackModel = vi.fn();
        const res = await resolvePromptOptimizeModel({
            requestedModel: 'anthropic:claude-sonnet-4-5',
            threadId: 'th-1',
            getToolModel: async () => 'openai:gpt-4o-mini',
            getFallbackModel,
            loadModel: async (p, m) => `${p}/${m}`,
            parseModel,
        });
        expect(res).toEqual({ model: 'openai/gpt-4o-mini', modelString: 'openai:gpt-4o-mini' });
        expect(getFallbackModel).not.toHaveBeenCalled();
    });

    it('falls back to requestedModel when tool model is unavailable', async () => {
        const res = await resolvePromptOptimizeModel({
            requestedModel: 'deepseek:deepseek-chat',
            threadId: 'th-1',
            getToolModel: async () => null,
            getFallbackModel: async () => 'openai:gpt-5',
            loadModel: async (p, m) => `${p}/${m}`,
            parseModel,
        });
        expect(res).toEqual({ model: 'deepseek/deepseek-chat', modelString: 'deepseek:deepseek-chat' });
    });

    it('falls back to automated turn model when tool and requested models fail to load', async () => {
        const res = await resolvePromptOptimizeModel({
            requestedModel: 'disabled:m1',
            threadId: 'th-9',
            getToolModel: async () => 'disabled:tool',
            getFallbackModel: async (tid, pref) => {
                expect(tid).toBe('th-9');
                expect(pref).toBe('disabled:m1');
                return 'google:gemini-2.5-flash';
            },
            loadModel: async (p, m) => (p === 'google' ? `${p}/${m}` : null),
            parseModel,
        });
        expect(res).toEqual({ model: 'google/gemini-2.5-flash', modelString: 'google:gemini-2.5-flash' });
    });

    it('returns null when no usable model exists', async () => {
        const res = await resolvePromptOptimizeModel({
            getToolModel: async () => null,
            getFallbackModel: async () => undefined,
            loadModel: async () => null,
            parseModel,
        });
        expect(res).toBeNull();
    });
});

describe('consumePromptOptimizeStream', () => {
    async function* makeStream(parts: Array<{ type: string; text?: string; error?: unknown }>) {
        for (const p of parts) yield p;
    }

    it('emits incremental deltas and a post-processed done event', async () => {
        const events: PromptOptimizeStreamEvent[] = [];
        await consumePromptOptimizeStream({
            fullStream: makeStream([
                { type: 'text-delta', text: '```markdown\n' },
                { type: 'text-delta', text: 'Keep <pdf> ' },
                { type: 'text-delta', text: 'and @[spec.md](alma://file/spec.md).' },
                { type: 'text-delta', text: '\n```' },
            ]),
            originalPrompt: '<pdf> check @[spec.md](alma://file/spec.md)',
            modelString: 'openai:gpt-4o-mini',
            isAborted: () => false,
            isTimedOut: () => false,
            emit: e => events.push(e),
        });
        expect(events).toEqual([
            { delta: '```markdown\n' },
            { delta: 'Keep <pdf> ' },
            { delta: 'and @[spec.md](alma://file/spec.md).' },
            { delta: '\n```' },
            {
                done: true,
                prompt: 'Keep <pdf> and @[spec.md](alma://file/spec.md).',
                model: 'openai:gpt-4o-mini',
            },
        ]);
    });

    it('emits error event on upstream error or timeout, and stays silent on client abort', async () => {
        const errEvents: PromptOptimizeStreamEvent[] = [];
        await consumePromptOptimizeStream({
            fullStream: makeStream([{ type: 'error', error: new Error('upstream boom') }]),
            originalPrompt: 'hi',
            modelString: 'p:m',
            isAborted: () => false,
            isTimedOut: () => false,
            emit: e => errEvents.push(e),
        });
        expect(errEvents).toEqual([{ error: 'upstream boom' }]);

        const timeoutEvents: PromptOptimizeStreamEvent[] = [];
        await consumePromptOptimizeStream({
            fullStream: makeStream([{ type: 'text-delta', text: 'partial' }]),
            originalPrompt: 'hi',
            modelString: 'p:m',
            isAborted: () => false,
            isTimedOut: () => true,
            emit: e => timeoutEvents.push(e),
        });
        expect(timeoutEvents).toEqual([{ delta: 'partial' }, { error: PROMPT_OPTIMIZE_TIMEOUT_MESSAGE }]);

        let aborted = false;
        const abortEvents: PromptOptimizeStreamEvent[] = [];
        await consumePromptOptimizeStream({
            fullStream: (async function* () {
                yield { type: 'text-delta', text: 'first' };
                aborted = true;
                yield { type: 'text-delta', text: 'second' };
            })(),
            originalPrompt: 'hi',
            modelString: 'p:m',
            isAborted: () => aborted,
            isTimedOut: () => false,
            emit: e => abortEvents.push(e),
        });
        expect(abortEvents).toEqual([{ delta: 'first' }]);
    });
});
