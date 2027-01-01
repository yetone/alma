import { describe, expect, it } from 'vitest';
import { streamText, tool, zodSchema } from 'ai';
import { MockLanguageModelV3 } from 'ai/test';
import { z } from 'zod';

import { healToolInput, resolveToolName, getToolInputJsonSchema, repairToolCall } from './toolCallRepair';
import { grepTool } from './grep';
import { globTool } from './glob';
import { readTool } from './read';
import { webFetchTool } from './webFetch';

const schemaOf = (tool: unknown) => getToolInputJsonSchema(tool);

describe('healToolInput', () => {
    it('coerces stringified numbers for Grep head_limit/offset', () => {
        const { input, changed } = healToolInput(schemaOf(grepTool), { pattern: 'foo', head_limit: '50', offset: '10' }, 'Grep');
        expect(changed).toBe(true);
        expect(input).toMatchObject({ pattern: 'foo', head_limit: 50, offset: 10 });
    });

    it('renames Glob glob_pattern/target_directory and coerces limit', () => {
        const { input, changed } = healToolInput(schemaOf(globTool), { glob_pattern: '**/*.ts', target_directory: 'src', limit: '5' }, 'Glob');
        expect(changed).toBe(true);
        expect(input).toMatchObject({ pattern: '**/*.ts', path: 'src', limit: 5 });
        expect(input).not.toHaveProperty('glob_pattern');
        expect(input).not.toHaveProperty('target_directory');
    });

    it('renames Read path -> file_path and coerces offset/limit', () => {
        const { input, changed } = healToolInput(schemaOf(readTool), { path: '/tmp/a.ts', offset: '5', limit: '100' }, 'Read');
        expect(changed).toBe(true);
        expect(input).toMatchObject({ file_path: '/tmp/a.ts', offset: 5, limit: 100 });
        expect(input).not.toHaveProperty('path');
    });

    it('fills missing required WebFetch prompt with a safe fallback', () => {
        const { input, changed, notes } = healToolInput(schemaOf(webFetchTool), { url: 'https://example.com' }, 'WebFetch');
        expect(changed).toBe(true);
        expect(typeof input.prompt).toBe('string');
        expect((input.prompt as string).length).toBeGreaterThan(0);
        expect(notes.some(n => n.includes('prompt'))).toBe(true);
    });

    it('does not rename keys that are already valid schema properties', () => {
        // Grep has a real `path` param — it must NOT be aliased to file_path.
        const { input, changed } = healToolInput(schemaOf(grepTool), { pattern: 'foo', path: 'src' }, 'Grep');
        expect(changed).toBe(false);
        expect(input).toMatchObject({ pattern: 'foo', path: 'src' });
    });

    it('does not overwrite an existing value when renaming', () => {
        const { input } = healToolInput(schemaOf(readTool), { file_path: '/real.ts', path: '/wrong.ts' }, 'Read');
        expect(input.file_path).toBe('/real.ts');
    });

    it('matches camelCase key variants against snake_case schema properties', () => {
        const { input, changed } = healToolInput(schemaOf(readTool), { filePath: '/tmp/a.ts' }, 'Read');
        expect(changed).toBe(true);
        expect(input).toMatchObject({ file_path: '/tmp/a.ts' });
    });

    it('accepts stringified JSON input (streamText repair path)', () => {
        const { input, changed } = healToolInput(schemaOf(readTool), '{"path": "/tmp/a.ts", "limit": "20"}', 'Read');
        expect(changed).toBe(true);
        expect(input).toMatchObject({ file_path: '/tmp/a.ts', limit: 20 });
    });

    it('coerces string booleans and fixes enum casing', () => {
        const schema = getToolInputJsonSchema({
            inputSchema: zodSchema(
                z.object({
                    flag: z.boolean().optional(),
                    mode: z.enum(['content', 'count']).optional(),
                })
            ),
        });
        const { input, changed } = healToolInput(schema, { flag: 'true', mode: 'Content' });
        expect(changed).toBe(true);
        expect(input).toMatchObject({ flag: true, mode: 'content' });
    });

    it('coerces a number into a declared boolean field (0 -> false, non-zero -> true)', () => {
        // Models copy a millisecond value or a 0/1 flag into run_in_background.
        const bashSchema = {
            type: 'object',
            properties: {
                command: { type: 'string' },
                description: { type: 'string' },
                timeout_ms: { type: 'integer', minimum: 1000, maximum: 600000 },
                run_in_background: { type: 'boolean' },
            },
            required: ['command', 'description'],
        };
        const zero = healToolInput(bashSchema, { command: 'ls', description: 'list', run_in_background: 0 }, 'Bash');
        expect(zero.changed).toBe(true);
        expect(zero.input.run_in_background).toBe(false);

        const millis = healToolInput(
            bashSchema,
            { command: 'ls', description: 'list', timeout_ms: 60000, run_in_background: 80000 },
            'Bash'
        );
        expect(millis.changed).toBe(true);
        expect(millis.input.run_in_background).toBe(true);
        expect(millis.input.timeout_ms).toBe(60000);

        // A real boolean is left alone.
        const alreadyBool = healToolInput(bashSchema, { command: 'ls', description: 'list', run_in_background: true }, 'Bash');
        expect(alreadyBool.changed).toBe(false);
        expect(alreadyBool.input.run_in_background).toBe(true);
    });

    it('clamps out-of-range numbers to the declared minimum / maximum', () => {
        const bashSchema = {
            type: 'object',
            properties: {
                command: { type: 'string' },
                description: { type: 'string' },
                timeout_ms: { type: 'integer', minimum: 1000, maximum: 600000 },
            },
            required: ['command', 'description'],
        };
        const over = healToolInput(bashSchema, { command: 'ls', description: 'list', timeout_ms: 900000 }, 'Bash');
        expect(over.changed).toBe(true);
        expect(over.input.timeout_ms).toBe(600000);

        const under = healToolInput(bashSchema, { command: 'ls', description: 'list', timeout_ms: 50 }, 'Bash');
        expect(under.changed).toBe(true);
        expect(under.input.timeout_ms).toBe(1000);

        // Clamping also applies after a string is parsed as a number.
        const fromString = healToolInput(bashSchema, { command: 'ls', description: 'list', timeout_ms: '900000' }, 'Bash');
        expect(fromString.changed).toBe(true);
        expect(fromString.input.timeout_ms).toBe(600000);

        // In range stays untouched.
        const inRange = healToolInput(bashSchema, { command: 'ls', description: 'list', timeout_ms: 30000 }, 'Bash');
        expect(inRange.changed).toBe(false);
        expect(inRange.input.timeout_ms).toBe(30000);
    });

    it('leaves non-numeric strings alone for numeric params', () => {
        const { input, changed } = healToolInput(schemaOf(grepTool), { pattern: 'foo', head_limit: 'lots' }, 'Grep');
        expect(changed).toBe(false);
        expect(input.head_limit).toBe('lots');
    });

    it('recovers empty string input as an empty object', () => {
        const { input, changed } = healToolInput(schemaOf(grepTool), '', 'Grep');
        expect(changed).toBe(true);
        expect(input).toEqual({});
    });

    it('returns unchanged input when there is nothing to heal', () => {
        const { changed } = healToolInput(schemaOf(readTool), { file_path: '/tmp/a.ts', offset: 1 }, 'Read');
        expect(changed).toBe(false);
    });
});

describe('resolveToolName', () => {
    const available = ['Read', 'Write', 'Grep', 'Glob', 'WebFetch', 'Bash'];

    it('resolves case/separator variants', () => {
        expect(resolveToolName('grep', available)).toBe('Grep');
        expect(resolveToolName('web_fetch', available)).toBe('WebFetch');
        expect(resolveToolName('webfetch', available)).toBe('WebFetch');
    });

    it('resolves namespaced names Gemini sometimes sends', () => {
        expect(resolveToolName('default_api:Read', available)).toBe('Read');
        expect(resolveToolName('functions.web_fetch', available)).toBe('WebFetch');
        expect(resolveToolName('default_api:Nope', available)).toBeNull();
    });

    it('resolves curated aliases', () => {
        expect(resolveToolName('read_file', available)).toBe('Read');
        expect(resolveToolName('fetch', available)).toBe('WebFetch');
        expect(resolveToolName('shell', available)).toBe('Bash');
    });

    it('returns null for unknown names', () => {
        expect(resolveToolName('LaunchMissiles', available)).toBeNull();
    });
});

describe('repairToolCall', () => {
    const tools = { Read: readTool, Grep: grepTool } as never;
    const inputSchema = async ({ toolName }: { toolName: string }) => {
        const tool = (tools as Record<string, unknown>)[toolName];
        return schemaOf(tool) as never;
    };
    const invalidInputError = { name: 'AI_InvalidToolInputError' } as never;

    it('repairs wrong param names and string numbers', async () => {
        const repaired = await repairToolCall({
            instructions: undefined,
            system: undefined,
            messages: [],
            toolCall: {
                type: 'tool-call',
                toolCallId: 'call_1',
                toolName: 'Read',
                input: JSON.stringify({ path: '/tmp/a.ts', offset: '5' }),
            },
            tools,
            inputSchema,
            error: invalidInputError,
        });
        expect(repaired).not.toBeNull();
        expect(JSON.parse(repaired!.input)).toMatchObject({ file_path: '/tmp/a.ts', offset: 5 });
    });

    it('returns null when nothing is repairable', async () => {
        const repaired = await repairToolCall({
            instructions: undefined,
            system: undefined,
            messages: [],
            toolCall: {
                type: 'tool-call',
                toolCallId: 'call_2',
                toolName: 'Grep',
                input: JSON.stringify({ head_limit: 'lots' }),
            },
            tools,
            inputSchema,
            error: invalidInputError,
        });
        expect(repaired).toBeNull();
    });

    it('heals a malformed tool call end-to-end through streamText', async () => {
        const received: unknown[] = [];
        const fakeRead = tool({
            description: 'fake read',
            inputSchema: zodSchema(
                z.object({
                    file_path: z.string(),
                    limit: z.number().int().optional(),
                })
            ),
            execute: async input => {
                received.push(input);
                return 'ok';
            },
        });

        const model = new MockLanguageModelV3({
            doStream: async () => ({
                stream: new ReadableStream({
                    start(controller) {
                        controller.enqueue({ type: 'stream-start', warnings: [] });
                        controller.enqueue({
                            type: 'tool-call',
                            toolCallId: 'call_e2e',
                            toolName: 'Read',
                            // wrong key name + stringified number, as composer-2.5-fast emits
                            input: JSON.stringify({ path: '/tmp/a.ts', limit: '20' }),
                        });
                        controller.enqueue({
                            type: 'finish',
                            finishReason: { unified: 'tool-calls', raw: 'tool-calls' },
                            usage: {
                                inputTokens: { total: 1, noCache: 1, cacheRead: undefined, cacheWrite: undefined },
                                outputTokens: { total: 1, text: 1, reasoning: undefined },
                            },
                        });
                        controller.close();
                    },
                }),
            }),
        });

        const result = streamText({
            model,
            prompt: 'read the file',
            tools: { Read: fakeRead },
            repairToolCall,
        });
        await result.consumeStream();

        expect(received).toEqual([{ file_path: '/tmp/a.ts', limit: 20 }]);
    });

    it('heals DeepSeek/Qwen relaxed JSON, Edit aliases, null optionals, and Bash/Task description fallbacks', () => {
        const editSchema = {
            type: 'object',
            properties: {
                file_path: { type: 'string' },
                old_string: { type: 'string' },
                new_string: { type: 'string' },
                replace_all: { type: 'boolean' },
            },
            required: ['file_path', 'old_string'],
        };
        const bashSchema = {
            type: 'object',
            properties: {
                command: { type: 'string' },
                description: { type: 'string' },
                timeout_ms: { type: 'integer' },
                run_in_background: { type: 'boolean' },
            },
            required: ['command', 'description'],
        };
        const taskSchema = {
            type: 'object',
            properties: {
                description: { type: 'string', minLength: 3, maxLength: 80 },
                prompt: { type: 'string' },
            },
            required: ['description', 'prompt'],
        };

        // Edit aliases + trailing comma + single quotes + unquoted keys
        const edit = healToolInput(editSchema, "{path: '/tmp/a.ts', old_str: 'foo', new_str: 'bar', all: 'true',}", 'Edit');
        expect(edit.changed).toBe(true);
        expect(edit.input).toEqual({ file_path: '/tmp/a.ts', old_string: 'foo', new_string: 'bar', replace_all: true });

        // Extra trailing brace + missing Bash description
        const bash1 = healToolInput(bashSchema, '{"cmd": "git status && git diff --stat"}}', 'Bash');
        expect(bash1.changed).toBe(true);
        expect(bash1.input).toEqual({ command: 'git status && git diff --stat', description: 'git status && git diff --stat' });

        // Blank Bash description + null optional timeout
        const bash2 = healToolInput(bashSchema, '{"command": "npm test", "description": "  ", "timeout": null}', 'Bash');
        expect(bash2.changed).toBe(true);
        expect(bash2.input).toEqual({ command: 'npm test', description: 'npm test' });
        expect('timeout' in bash2.input).toBe(false);

        // The limit's old name: seconds under 1000 (a script's call is not validated after this).
        const bash3 = healToolInput(bashSchema, '{"command": "npm test", "description": "d", "timeout": "60"}', 'Bash');
        expect(bash3.input).toEqual({ command: 'npm test', description: 'd', timeout_ms: 60_000 });

        // Missing single closing brace + fenced JSON + double-encoded JSON
        const missingBrace = healToolInput(schemaOf(readTool), '{"file_path": "/tmp/a.ts", "offset": 2', 'Read');
        expect(missingBrace.changed).toBe(true);
        expect(missingBrace.input).toEqual({ file_path: '/tmp/a.ts', offset: 2 });

        const fenced = healToolInput(schemaOf(readTool), '```json\n{"file_path": "/tmp/a.ts"}\n```', 'Read');
        expect(fenced.changed).toBe(true);
        expect(fenced.input).toEqual({ file_path: '/tmp/a.ts' });

        const doubleEncoded = healToolInput(schemaOf(readTool), JSON.stringify('{"file_path":"/tmp/a.ts","limit":null}'), 'Read');
        expect(doubleEncoded.changed).toBe(true);
        expect(doubleEncoded.input).toEqual({ file_path: '/tmp/a.ts' });

        // Literal newline inside quoted string
        const multiline = healToolInput(editSchema, '{"file_path":"/tmp/a.ts","old_string":"line1\nline2","new_string":"line1\nline3"}', 'Edit');
        expect(multiline.changed).toBe(true);
        expect(multiline.input).toEqual({ file_path: '/tmp/a.ts', old_string: 'line1\nline2', new_string: 'line1\nline3' });

        // Prototype-sensitive keys rejected during relaxed parse
        const proto = healToolInput(schemaOf(readTool), "{file_path: '/tmp/a.ts', '__proto__': {x: 1}}", 'Read');
        expect(proto.changed).toBe(false);

        // Task missing description & overly long description clamped to 80 runes
        const taskMissing = healToolInput(taskSchema, { prompt: 'Investigate flaky auth test\nCheck race in token cache.' }, 'Task');
        expect(taskMissing.changed).toBe(true);
        expect(taskMissing.input.description).toBe('Investigate flaky auth test');

        const longDesc = 'x'.repeat(95);
        const taskLong = healToolInput(taskSchema, { description: longDesc, prompt: 'do work' }, 'Task');
        expect(taskLong.changed).toBe(true);
        expect((taskLong.input.description as string).length).toBe(80);

        // Empty Bash call without command stays untouched (does not fabricate description)
        const bashEmpty = healToolInput(bashSchema, {}, 'Bash');
        expect(bashEmpty.changed).toBe(false);

        // Invalid JSON backslash escapes inside regexes & Windows paths are preserved literally
        const grepSchema = {
            type: 'object',
            properties: { pattern: { type: 'string' } },
            required: ['pattern'],
        };
        const regexRes = healToolInput(grepSchema, String.raw`{"pattern": "\d+\s+"}`, 'Grep');
        expect(regexRes.changed).toBe(true);
        expect(regexRes.input).toEqual({ pattern: String.raw`\d+\s+` });

        const parensRes = healToolInput(grepSchema, String.raw`{"pattern": "foo\(bar\)"}`, 'Grep');
        expect(parensRes.changed).toBe(true);
        expect(parensRes.input).toEqual({ pattern: String.raw`foo\(bar\)` });

        const winPath = healToolInput(schemaOf(readTool), String.raw`{"file_path": "C:\Users\alice\app.ts"}`, 'Read');
        expect(winPath.changed).toBe(true);
        expect(winPath.input).toEqual({ file_path: String.raw`C:\Users\alice\app.ts` });

        // Accidental `id` on Task must NOT be renamed to `agent_id`
        const taskWithAgentId = {
            type: 'object',
            properties: {
                description: { type: 'string' },
                prompt: { type: 'string' },
                agent_id: { type: 'string' },
            },
            required: ['description', 'prompt'],
        };
        const taskId = healToolInput(taskWithAgentId, { description: 'run', prompt: 'go', id: '123' }, 'Task');
        expect(taskId.input.agent_id).toBeUndefined();
        expect(taskId.input.id).toBe('123');

        // Tool name aliases
        expect(resolveToolName('str_replace', ['Edit', 'Read'])).toBe('Edit');
        expect(resolveToolName('view_file', ['Edit', 'Read'])).toBe('Read');
        expect(resolveToolName('execute_command', ['Bash'])).toBe('Bash');
    });
});
