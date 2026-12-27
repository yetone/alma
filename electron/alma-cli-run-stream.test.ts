import { spawn } from 'node:child_process';
import { createServer, type Server } from 'node:http';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { WebSocketServer, type WebSocket } from 'ws';

const cliPath = path.resolve(process.cwd(), 'bin/alma');

let server: Server | undefined;
let wss: WebSocketServer | undefined;

afterEach(async () => {
    if (wss) {
        for (const client of wss.clients) client.terminate();
        await new Promise<void>(resolve => wss!.close(() => resolve()));
        wss = undefined;
    }
    if (server) {
        server.closeAllConnections?.();
        await new Promise<void>(resolve => server!.close(() => resolve()));
        server = undefined;
    }
});

async function fakeAlmaServer(onGenerate: (socket: WebSocket, threadId: string) => void): Promise<string> {
    server = createServer((req, res) => {
        res.setHeader('content-type', 'application/json');
        if (req.method === 'GET' && req.url === '/api/providers') {
            res.end(JSON.stringify([{ id: 'test', name: 'Test', type: 'custom', enabled: true }]));
        } else if (req.method === 'POST' && req.url === '/api/threads') {
            res.end(JSON.stringify({ id: 'thread-1' }));
        } else {
            res.end(JSON.stringify({}));
        }
    });

    wss = new WebSocketServer({ server, path: '/ws/threads' });
    wss.on('connection', socket => {
        socket.on('message', raw => {
            const msg = JSON.parse(raw.toString());
            if (msg.type !== 'generate_response') return;
            onGenerate(socket, msg.data.threadId);
        });
    });

    await new Promise<void>(resolve => server!.listen(0, '127.0.0.1', resolve));
    const address = server.address();
    if (!address || typeof address === 'string') throw new Error('no port');
    return `http://127.0.0.1:${address.port}`;
}

function send(socket: WebSocket, msg: unknown) {
    socket.send(JSON.stringify(msg));
}

function runCli(baseUrl: string, extraArgs: string[] = []): Promise<{ code: number | null; stdout: string; stderr: string }> {
    return new Promise((resolve, reject) => {
        const child = spawn(process.execPath, [cliPath, 'run', '-m', 'test:model', ...extraArgs, 'hi'], {
            env: { ...process.env, ALMA_API_URL: baseUrl },
            stdio: ['ignore', 'pipe', 'pipe'],
        });
        let stdout = '';
        let stderr = '';
        const timer = setTimeout(() => {
            child.kill();
            reject(new Error('alma run timed out'));
        }, 15_000);
        child.stdout.on('data', d => (stdout += d));
        child.stderr.on('data', d => (stderr += d));
        child.on('error', err => {
            clearTimeout(timer);
            reject(err);
        });
        child.on('close', code => {
            clearTimeout(timer);
            resolve({ code, stdout, stderr });
        });
    });
}

describe('alma run streaming frames', () => {
    it('keeps opening text from message_added before text_append deltas and ignores user/other-thread rows', async () => {
        const baseUrl = await fakeAlmaServer((socket, threadId) => {
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--u1`,
                    threadId,
                    message: { id: 'u1', role: 'user', parts: [{ type: 'text', text: 'hi' }] },
                },
            });
            send(socket, {
                type: 'message_added',
                data: {
                    id: 'other-thread--a1',
                    threadId: 'other-thread',
                    message: { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: 'Wrong thread' }] },
                },
            });
            // Real server wire shape: payload.id is storageId (`${threadId}--${uiId}`) while message.id is `uiId`.
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--a1`,
                    threadId,
                    message: { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: 'Short ', state: 'streaming' }] },
                },
            });
            send(socket, {
                type: 'message_delta',
                data: {
                    threadId,
                    messageId: `${threadId}--a1`,
                    deltas: [{ type: 'text_append', partIndex: 0, partType: 'text', text: 'answer.' }],
                },
            });
            send(socket, { type: 'thread_generating', data: { id: threadId, isGenerating: false } });
        });

        const { code, stdout } = await runCli(baseUrl);
        expect(code).toBe(0);
        expect(stdout).toBe('Short answer.');
    });

    it('prints a single-chunk reply carried only in message_added (including output_text)', async () => {
        const baseUrl = await fakeAlmaServer((socket, threadId) => {
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--a1`,
                    threadId,
                    message: { id: 'a1', role: 'assistant', parts: [{ type: 'output_text', text: 'Done' }] },
                },
            });
            send(socket, { type: 'thread_generating', data: { id: threadId, isGenerating: false } });
        });

        const { code, stdout } = await runCli(baseUrl);
        expect(code).toBe(0);
        expect(stdout).toBe('Done');
    });

    it('prints opening text from part_add after reasoning and tool parts and deduplicates re-announced tools in -v', async () => {
        const baseUrl = await fakeAlmaServer((socket, threadId) => {
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--a1`,
                    threadId,
                    message: {
                        id: 'a1',
                        role: 'assistant',
                        parts: [{ type: 'reasoning', text: 'Checking', state: 'streaming' }],
                    },
                },
            });
            send(socket, {
                type: 'message_delta',
                data: {
                    threadId,
                    messageId: `${threadId}--a1`,
                    deltas: [
                        { type: 'text_append', partIndex: 0, partType: 'reasoning', text: ' files' },
                        { type: 'text_done', partIndex: 0, partType: 'reasoning' },
                        { type: 'part_add', partIndex: 1, part: { type: 'tool-Read', toolCallId: 'tc1' } },
                        { type: 'tool_output_set', partIndex: 1, state: 'output-available', output: { ok: true } },
                        { type: 'part_add', partIndex: 2, part: { type: 'text', text: 'Found: ', state: 'streaming' } },
                        { type: 'text_append', partIndex: 2, partType: 'text', text: '2 items' },
                    ],
                },
            });
            // Re-announced message_added must not duplicate reasoning, tool header, or text.
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--a1`,
                    threadId,
                    message: {
                        id: 'a1',
                        role: 'assistant',
                        parts: [
                            { type: 'reasoning', text: 'Checking files', state: 'done' },
                            { type: 'tool-Read', toolCallId: 'tc1' },
                            { type: 'text', text: 'Found: 2 items', state: 'done' },
                        ],
                    },
                },
            });
            send(socket, { type: 'thread_generating', data: { id: threadId, isGenerating: false } });
        });

        const { code, stdout, stderr } = await runCli(baseUrl, ['-v']);
        expect(code).toBe(0);
        expect(stdout).toBe('Found: 2 items');
        expect(stderr).toContain('Checking files');
        expect(stderr.match(/▸ Read/g)).toHaveLength(1);
    });

    it('announces an initial tool part from message_added once even if message_added repeats', async () => {
        const baseUrl = await fakeAlmaServer((socket, threadId) => {
            const row = {
                id: `${threadId}--a1`,
                threadId,
                message: {
                    id: 'a1',
                    role: 'assistant',
                    parts: [{ type: 'tool-Read', toolCallId: 'tc1' }],
                },
            };
            send(socket, { type: 'message_added', data: row });
            send(socket, {
                type: 'message_delta',
                data: {
                    threadId,
                    messageId: `${threadId}--a1`,
                    deltas: [
                        { type: 'tool_output_set', partIndex: 0, state: 'output-available', output: { ok: true } },
                        { type: 'part_add', partIndex: 1, part: { type: 'text', text: 'OK' } },
                    ],
                },
            });
            send(socket, { type: 'message_added', data: row });
            send(socket, { type: 'thread_generating', data: { id: threadId, isGenerating: false } });
        });

        const { code, stdout, stderr } = await runCli(baseUrl, ['-v']);
        expect(code).toBe(0);
        expect(stdout).toBe('OK');
        expect(stderr.match(/▸ Read/g)).toHaveLength(1);
    });

    it('skips compaction indicators, nested subagent deltas, and re-announced message_added duplicates across multiple messages', async () => {
        const baseUrl = await fakeAlmaServer((socket, threadId) => {
            // Live compaction indicator row must never leak into stdout.
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--compact`,
                    threadId,
                    metadata: { isCompactionIndicator: true },
                    message: {
                        id: 'compact',
                        role: 'assistant',
                        parts: [{ type: 'text', text: '---\n\n🗜️ **Context Compacted**\n\n' }],
                    },
                },
            });
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--a1`,
                    threadId,
                    message: { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: 'Hello ', state: 'streaming' }] },
                },
            });
            send(socket, {
                type: 'message_delta',
                data: {
                    threadId,
                    messageId: `${threadId}--a1`,
                    deltas: [
                        { type: 'text_append', partIndex: 0, partType: 'text', text: 'world' },
                        { type: 'part_add', partIndex: 1, part: { type: 'text', text: 'Nested', parentToolCallId: 'tc_sub' } },
                        { type: 'text_append', partIndex: 1, partType: 'text', text: ' more' },
                        {
                            type: 'tool_output_set',
                            partIndex: 2,
                            parentToolCallId: 'tc_sub',
                            state: 'output-available',
                            output: { result: 'Subagent result' },
                        },
                    ],
                },
            });
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--sub1`,
                    threadId,
                    parentToolCallId: 'tc_sub',
                    message: { id: 'sub1', role: 'assistant', parts: [{ type: 'text', text: 'Subagent row' }] },
                },
            });
            // Re-announced and continued message_added for the same storage id.
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--a1`,
                    threadId,
                    message: { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: 'Hello world' }] },
                },
            });
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--a1`,
                    threadId,
                    message: { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: 'Hello world!' }] },
                },
            });
            // A second assistant message in the same run is tracked independently.
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--a2`,
                    threadId,
                    message: { id: 'a2', role: 'assistant', parts: [{ type: 'text', text: ' Next.' }] },
                },
            });
            send(socket, { type: 'thread_generating', data: { id: threadId, isGenerating: false } });
        });

        const { code, stdout, stderr } = await runCli(baseUrl, ['-v']);
        expect(code).toBe(0);
        expect(stdout).toBe('Hello world! Next.');
        expect(stderr).toBe('');
    });

    it('handles <think> tags spanning message_added and text_append with --no-stream --raw without stray stderr output', async () => {
        const baseUrl = await fakeAlmaServer((socket, threadId) => {
            send(socket, {
                type: 'message_added',
                data: {
                    id: `${threadId}--a1`,
                    threadId,
                    message: { id: 'a1', role: 'assistant', parts: [{ type: 'text', text: '<think>\nplan' }] },
                },
            });
            send(socket, {
                type: 'message_delta',
                data: {
                    threadId,
                    messageId: `${threadId}--a1`,
                    deltas: [{ type: 'text_append', partIndex: 0, partType: 'text', text: ' done</think>\n**Final** answer' }],
                },
            });
            send(socket, { type: 'thread_generating', data: { id: threadId, isGenerating: false } });
        });

        const { code, stdout, stderr } = await runCli(baseUrl, ['--no-stream', '--raw']);
        expect(code).toBe(0);
        expect(stdout).toBe('Final answer\n');
        expect(stderr).toBe('');
    });
});
