import { execFile } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import JSZip from 'jszip';
import { describe, expect, it } from 'vitest';

const execFileAsync = promisify(execFile);
const cliPath = path.resolve('bin/alma');

async function withExport(respond: (res: http.ServerResponse) => void, check: (dir: string, run: () => Promise<string>) => Promise<void>) {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-export-'));
    const server = http.createServer((req, res) => {
        if (req.method === 'GET' && req.url === '/api/data/export') return respond(res);
        res.writeHead(404).end();
    });
    await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
    try {
        const addr = server.address();
        if (!addr || typeof addr === 'string') throw new Error('no port');
        await check(dir, async () => {
            const { stdout } = await execFileAsync(process.execPath, [cliPath, 'export'], {
                cwd: dir,
                env: { ...process.env, ALMA_API_URL: 'http://127.0.0.1:' + addr.port },
            });
            return stdout;
        });
    } finally {
        server.close();
        fs.rmSync(dir, { recursive: true, force: true });
    }
}

describe('alma export', () => {
    it('preserves ZIP bytes from a streamed backup', async () => {
        const zip = new JSZip();
        zip.file('threads.json', JSON.stringify([{ title: '你好' }]));
        zip.file('attachments/image.bin', Buffer.from([0, 255, 128, 254]));
        const bytes = await zip.generateAsync({ type: 'nodebuffer', compression: 'DEFLATE' });
        await withExport(
            res => {
                res.writeHead(200, { 'Content-Type': 'application/zip' });
                res.write(bytes.subarray(0, 31));
                res.end(bytes.subarray(31));
            },
            async (dir, run) => {
                const stdout = await run();
                const [name] = fs.readdirSync(dir);
                const saved = fs.readFileSync(path.join(dir, name));
                expect(saved.equals(bytes)).toBe(true);
                expect(name).toMatch(/^alma-export-\d{4}-\d{2}-\d{2}\.zip$/);
                expect(stdout).toContain(name);
                await JSZip.loadAsync(saved, { checkCRC32: true });
            }
        );
    });

    it('keeps the JSON extension for older servers', async () => {
        const data = JSON.stringify({ threads: [] });
        await withExport(
            res => res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' }).end(data),
            async (dir, run) => {
                await run();
                const [name] = fs.readdirSync(dir);
                expect(name).toMatch(/\.json$/);
                expect(fs.readFileSync(path.join(dir, name), 'utf8')).toBe(data);
            }
        );
    });

    it('leaves the previous backup intact if the download is interrupted', async () => {
        await withExport(
            res => res.writeHead(200, { 'Content-Type': 'application/zip', 'Content-Length': 128, Connection: 'close' }).end('partial'),
            async (dir, run) => {
                const name = 'alma-export-' + new Date().toISOString().slice(0, 10) + '.zip';
                fs.writeFileSync(path.join(dir, name), 'previous');
                await expect(run()).rejects.toThrow();
                expect(fs.readdirSync(dir)).toEqual([name]);
                expect(fs.readFileSync(path.join(dir, name), 'utf8')).toBe('previous');
            }
        );
    });
});
