import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { createServer, type Server } from 'node:http';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { promises as fs } from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const run = promisify(execFile);

describe('alma send widget', () => {
    let server: Server;
    let dir: string;
    let htmlFile: string;
    let emptyFile: string;
    let txtFile: string;
    let bigFile: string;
    let base: string;
    let responseStatus = 200;
    let responseBody: Record<string, unknown> = { ok: true, messageId: 'w1' };
    const requests: { url: string; body: unknown }[] = [];

    beforeAll(async () => {
        dir = await fs.mkdtemp(path.join(os.tmpdir(), 'alma-widget-cli-'));
        htmlFile = path.join(dir, 'status-card.html');
        emptyFile = path.join(dir, 'empty.html');
        txtFile = path.join(dir, 'note.txt');
        bigFile = path.join(dir, 'big.html');
        await fs.writeFile(htmlFile, '<div>Hello Widget</div>', 'utf8');
        await fs.writeFile(emptyFile, '   \n', 'utf8');
        await fs.writeFile(txtFile, 'not html', 'utf8');
        await fs.writeFile(bigFile, 'x'.repeat(1024 * 1024 + 1), 'utf8');
        server = createServer(async (req, res) => {
            const chunks: Buffer[] = [];
            for await (const chunk of req) chunks.push(Buffer.from(chunk));
            requests.push({ url: req.url!, body: JSON.parse(Buffer.concat(chunks).toString()) });
            res.writeHead(responseStatus, { 'Content-Type': 'application/json' });
            res.end(JSON.stringify(responseStatus === 200 ? responseBody : { error: 'Widget turn is no longer active' }));
        });
        await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
        base = `http://127.0.0.1:${(server.address() as { port: number }).port}`;
    });

    afterAll(async () => {
        await new Promise<void>(resolve => server.close(() => resolve()));
        await fs.rm(dir, { recursive: true, force: true });
    });

    const cli = (args: string[], env: Record<string, string> = {}) =>
        run(process.execPath, [path.resolve('bin/alma'), 'send', 'widget', ...args], {
            env: {
                ...process.env,
                ALMA_API_URL: base,
                ALMA_CHAT_ID: '',
                ALMA_THREAD_ID: '',
                ALMA_MESSAGE_ID: '',
                ALMA_TOOL_CALL_ID: '',
                ALMA_TURN_FILE: '',
                HERDR_ENV: '',
                HERDR_PANE_ID: '',
                HC_TERMINAL_ID: '',
                ...env,
            },
        });

    it('posts to /api/threads/:id/widget with explicit --thread and title without leaking foreign turn ids', async () => {
        requests.length = 0;
        const { stdout } = await cli(['--thread', 't1', htmlFile, 'Service Status'], {
            ALMA_THREAD_ID: 'other-thread',
            ALMA_MESSAGE_ID: 'other-msg',
            ALMA_TOOL_CALL_ID: 'other-tool',
        });
        expect(requests).toEqual([{ url: '/api/threads/t1/widget', body: { title: 'Service Status', html: '<div>Hello Widget</div>' } }]);
        expect(stdout).toContain('Sent widget to thread t1');
        expect(stdout).toContain('w1');
    });

    it('defaults to ALMA_THREAD_ID, derives title from filename, and forwards live turn ids', async () => {
        requests.length = 0;
        responseBody = { ok: true, messageId: 'env-thread--m1', injected: true };
        try {
            const { stdout } = await cli([htmlFile], {
                ALMA_THREAD_ID: 'env-thread',
                ALMA_CHAT_ID: 'external-chat',
                ALMA_MESSAGE_ID: 'env-thread--m1',
                ALMA_TOOL_CALL_ID: 'call_bash_1',
            });
            expect(requests).toEqual([
                {
                    url: '/api/threads/env-thread/widget',
                    body: {
                        title: 'status-card',
                        html: '<div>Hello Widget</div>',
                        messageId: 'env-thread--m1',
                        toolCallId: 'call_bash_1',
                    },
                },
            ]);
            expect(stdout).toContain('inline in message env-thread--m1');
        } finally {
            responseBody = { ok: true, messageId: 'w1' };
        }
    });

    it('keeps Herdr pane behavior when no thread target is given', async () => {
        requests.length = 0;
        const { stdout } = await cli([htmlFile, 'Herdr Card'], { HERDR_ENV: '1' });
        expect(requests).toHaveLength(0);
        expect(stdout).toContain(`Sent ${htmlFile} to the user: their Alma chat draws it as a live widget.`);
    });

    it('rejects missing target, explicit --chat, non-html, empty, and oversized files', async () => {
        requests.length = 0;
        await expect(cli([htmlFile])).rejects.toMatchObject({ code: 1 });
        await expect(cli(['--chat', 'c1', htmlFile])).rejects.toMatchObject({ code: 1 });
        await expect(cli(['--thread', 't1', txtFile])).rejects.toMatchObject({ code: 1 });
        await expect(cli(['--thread', 't1', emptyFile])).rejects.toMatchObject({ code: 1 });
        await expect(cli(['--thread', 't1', bigFile])).rejects.toMatchObject({ code: 1 });
        expect(requests).toHaveLength(0);
    });

    it('exits non-zero on server 409', async () => {
        responseStatus = 409;
        try {
            await expect(cli(['--thread', 't1', htmlFile, 'Busy Card'])).rejects.toMatchObject({ code: 1 });
        } finally {
            responseStatus = 200;
        }
    });
});
