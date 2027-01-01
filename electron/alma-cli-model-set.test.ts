import { execFile } from 'node:child_process';
import { createServer } from 'node:http';
import path from 'node:path';
import { promisify } from 'node:util';
import { afterAll, beforeAll, beforeEach, describe, expect, it } from 'vitest';

const catalog = [
    { providerId: 'local', id: 'qwen:8b' },
    { providerId: 'plugin:example:cloud', id: 'org/Model' },
];
let models: unknown;
const writes: unknown[] = [];
const server = createServer(async (req, res) => {
    res.setHeader('Content-Type', 'application/json');
    if (req.url === '/api/models') return res.end(JSON.stringify(models));
    if (req.url !== '/api/settings') return res.writeHead(404).end();
    if (req.method === 'PUT') {
        let body = '';
        for await (const chunk of req) body += chunk;
        writes.push(JSON.parse(body));
    }
    res.end(JSON.stringify({ chat: { defaultModel: 'local:qwen:8b', temperature: 0.5 } }));
});

function setModel(model: string) {
    const { port } = server.address() as { port: number };
    return promisify(execFile)(process.execPath, [path.resolve('bin/alma'), 'model', 'set', model], {
        env: { ...process.env, ALMA_API_URL: `http://127.0.0.1:${port}` },
    });
}

describe('alma model set', () => {
    beforeAll(() => new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve)));
    afterAll(() => new Promise<void>(resolve => server.close(() => resolve())));
    beforeEach(() => {
        models = { data: catalog };
        writes.length = 0;
    });

    it.each(['local:missing', 'local:org/Model', 'plugin:example:cloud:org/model', 'qwen:8b'])('rejects %s without changing settings', async model => {
        await expect(setModel(model)).rejects.toMatchObject({ code: 1, stderr: expect.stringContaining('alma models') });
        expect(writes).toEqual([]);
    });

    it('leaves the default alone when there are no enabled models', async () => {
        models = { data: [] };
        await expect(setModel('local:qwen:8b')).rejects.toMatchObject({ code: 1 });
        expect(writes).toEqual([]);
    });

    it('does not save an unverified model when the server returns no list', async () => {
        models = {};
        await expect(setModel('local:qwen:8b')).rejects.toMatchObject({ code: 1, stderr: expect.stringContaining('Could not read') });
        expect(writes).toEqual([]);
    });

    it('preserves colons in provider and model IDs and keeps unrelated settings', async () => {
        await setModel('plugin:example:cloud:org/Model');
        await setModel('local:qwen:8b');
        expect(writes).toEqual([
            { chat: { defaultModel: 'plugin:example:cloud:org/Model', temperature: 0.5 } },
            { chat: { defaultModel: 'local:qwen:8b', temperature: 0.5 } },
        ]);
    });

    it('also accepts a bare list of qualified IDs', async () => {
        models = ['local:qwen:8b', { provider: 'other', id: 'chat' }];
        await setModel('local:qwen:8b');
        await setModel('other:chat');
        expect(writes).toHaveLength(2);
    });
});
