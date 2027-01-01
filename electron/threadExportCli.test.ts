import { execFile } from 'node:child_process';
import { createServer } from 'node:http';
import { resolve } from 'node:path';
import { promisify } from 'node:util';
import { expect, it } from 'vitest';

it('counts whole Unicode code points at the full Markdown tool output limit', async () => {
    const kept = '字'.repeat(7999) + '🌏';
    const parts = [kept, kept + '完成🎉'].map((output, i) => ({
        type: 'dynamic-tool',
        toolName: 'Read',
        toolCallId: String(i),
        state: 'output-available',
        input: { file_path: `log-${i}.txt` },
        output,
    }));
    const server = createServer((_req, res) => {
        res.setHeader('Content-Type', 'application/json');
        res.end(JSON.stringify({ messages: [{ message: { role: 'assistant', parts } }] }));
    });
    await new Promise<void>(done => server.listen(0, '127.0.0.1', done));
    try {
        const { port } = server.address() as { port: number };
        const { stdout } = await promisify(execFile)(process.execPath, [resolve('bin/alma'), 'thread', 'export', 'test-thread', '--format', 'full'], {
            env: { ...process.env, ALMA_API_URL: `http://127.0.0.1:${port}`, ALMA_TURN_FILE: '' },
        });
        expect(stdout).toContain(kept + '\n```');
        expect(stdout).toContain(kept + '\n… (3 more characters)\n```');
    } finally {
        await new Promise<void>(done => server.close(() => done()));
    }
});
