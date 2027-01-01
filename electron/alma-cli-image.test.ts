import { execFile } from 'node:child_process';
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import { mkdir, mkdtemp, readFile, realpath, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import { afterEach, describe, expect, it } from 'vitest';

const execFileAsync = promisify(execFile);
const cliPath = path.resolve(process.cwd(), 'bin/alma');
const generatedPaths: string[] = [];

async function readJson(req: IncomingMessage): Promise<unknown> {
    const chunks: Buffer[] = [];
    for await (const chunk of req) chunks.push(Buffer.from(chunk));
    return JSON.parse(Buffer.concat(chunks).toString('utf8'));
}

function sendJson(res: ServerResponse, body: unknown): void {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(body));
}

afterEach(async () => {
    await Promise.all(generatedPaths.splice(0).map(file => rm(file, { force: true })));
});

describe('alma image CLI', () => {
    it('lists image models from every provider exposed by the app, marking the configured default', async () => {
        const seen: string[] = [];
        const server = createServer((req, res) => {
            seen.push(req.url || '');
            if (req.url === '/api/settings') {
                sendJson(res, { imageGen: { model: 'openrouter:microsoft/mai-image-2.6' } });
                return;
            }
            sendJson(res, {
                models: [
                    {
                        value: 'openrouter:microsoft/mai-image-2.6-flash',
                        label: 'microsoft/mai-image-2.6-flash · OpenRouter',
                        provider: 'OpenRouter',
                    },
                    {
                        value: 'openrouter:microsoft/mai-image-2.6',
                        label: 'microsoft/mai-image-2.6 · OpenRouter',
                        provider: 'OpenRouter',
                    },
                ],
                best: 'openrouter:microsoft/mai-image-2.6-flash',
                hasGoogle: false,
            });
        });
        await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));

        try {
            const address = server.address();
            if (!address || typeof address === 'string') throw new Error('Test server did not bind to TCP');
            const { stdout } = await execFileAsync(process.execPath, [cliPath, 'image', 'models'], {
                env: { ...process.env, ALMA_API_URL: `http://127.0.0.1:${address.port}` },
            });
            expect(seen).toEqual(['/api/image/models', '/api/settings']);
            expect(stdout).toContain('microsoft/mai-image-2.6-flash · OpenRouter');
            expect(stdout).toContain('openrouter:microsoft/mai-image-2.6-flash');
            // The `*` marks what runs when --model is omitted: the user's configured
            // default, NOT the server's auto pick (alma-releases#65).
            expect(stdout).toContain('* microsoft/mai-image-2.6 · OpenRouter');
            expect(stdout).toContain("* openrouter:microsoft/mai-image-2.6 — used when you omit --model (the user's configured default)");
            expect(stdout).not.toContain('* microsoft/mai-image-2.6-flash · OpenRouter');
        } finally {
            await new Promise<void>((resolve, reject) => server.close(error => (error ? reject(error) : resolve())));
        }
    });

    it('uses OpenRouter /images JSON input_references for a reference image', async () => {
        const tempDir = await mkdtemp(path.join(tmpdir(), 'alma-cli-image-'));
        const referencePath = path.join(tempDir, 'reference.jpg');
        await writeFile(referencePath, Buffer.from('reference-image'));
        let receivedBody: Record<string, unknown> | undefined;
        let receivedUrl = '';
        let receivedHeaders: IncomingMessage['headers'] | undefined;

        const server = createServer(async (req, res) => {
            if (req.url === '/api/settings') {
                sendJson(res, { imageGen: { aspectRatio: '16:9' } });
                return;
            }
            if (req.url === '/api/providers') {
                const address = server.address();
                if (!address || typeof address === 'string') throw new Error('Test server did not bind to TCP');
                sendJson(res, [
                    {
                        id: 'openrouter',
                        name: 'OpenRouter',
                        type: 'openrouter',
                        apiKey: 'test-key',
                        baseURL: `http://127.0.0.1:${address.port}/v1`,
                        customHeaders: JSON.stringify({ 'X-Test-Header': 'kept' }),
                        enabled: true,
                    },
                ]);
                return;
            }
            receivedUrl = req.url || '';
            receivedHeaders = req.headers;
            receivedBody = (await readJson(req)) as Record<string, unknown>;
            sendJson(res, { data: [{ b64_json: Buffer.from('generated-image').toString('base64'), media_type: 'image/webp' }] });
        });
        await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));

        try {
            const address = server.address();
            if (!address || typeof address === 'string') throw new Error('Test server did not bind to TCP');
            const { stdout } = await execFileAsync(
                process.execPath,
                [cliPath, 'image', 'generate', '--model', 'openrouter:microsoft/mai-image-2.6-flash', '--reference', referencePath, 'keep this face'],
                { env: { ...process.env, ALMA_API_URL: `http://127.0.0.1:${address.port}` } }
            );
            const outputPath = stdout.trim();
            generatedPaths.push(outputPath);

            expect(receivedUrl).toBe('/v1/images');
            expect(receivedHeaders?.authorization).toBe('Bearer test-key');
            expect(receivedHeaders?.['x-test-header']).toBe('kept');
            expect(receivedBody).toEqual({
                model: 'microsoft/mai-image-2.6-flash',
                prompt: 'keep this face',
                input_references: [
                    {
                        type: 'image_url',
                        image_url: { url: `data:image/jpeg;base64,${Buffer.from('reference-image').toString('base64')}` },
                    },
                ],
                aspect_ratio: '16:9',
            });
            expect(outputPath).toMatch(/\.webp$/);
            expect(await readFile(outputPath, 'utf8')).toBe('generated-image');
        } finally {
            await rm(tempDir, { recursive: true, force: true });
            await new Promise<void>((resolve, reject) => server.close(error => (error ? reject(error) : resolve())));
        }
    });

    // alma-releases#65: a skill run is a Bash call, so the only evidence that the
    // user asked for a different model lives in the conversation. Telling the
    // agent "don't pass --model" is not enforcement; these two pin the actual
    // collar, in both directions.
    function imageServerWithThread(userText: string, record: { model?: string }) {
        const server = createServer(async (req, res) => {
            const url = req.url || '';
            if (url === '/api/settings') {
                sendJson(res, { imageGen: { model: 'openrouter:microsoft/mai-image-2.6' } });
                return;
            }
            if (url.startsWith('/api/threads/')) {
                sendJson(res, [
                    { role: 'assistant', message: JSON.stringify({ role: 'assistant', parts: [{ type: 'text', text: 'sure' }] }) },
                    { role: 'user', message: JSON.stringify({ role: 'user', parts: [{ type: 'text', text: userText }] }) },
                ]);
                return;
            }
            if (url === '/api/providers') {
                const address = server.address();
                if (!address || typeof address === 'string') throw new Error('Test server did not bind to TCP');
                sendJson(res, [
                    {
                        id: 'openrouter',
                        name: 'OpenRouter',
                        type: 'openrouter',
                        apiKey: 'test-key',
                        baseURL: `http://127.0.0.1:${address.port}/v1`,
                        enabled: true,
                    },
                ]);
                return;
            }
            record.model = ((await readJson(req)) as { model?: string }).model;
            sendJson(res, { data: [{ b64_json: Buffer.from('generated-image').toString('base64'), media_type: 'image/webp' }] });
        });
        return server;
    }

    it('drops a --model the user never asked for and generates with the configured model', async () => {
        const record: { model?: string } = {};
        const server = imageServerWithThread('帮我画一只猫', record);
        await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));

        try {
            const address = server.address();
            if (!address || typeof address === 'string') throw new Error('Test server did not bind to TCP');
            const { stdout, stderr } = await execFileAsync(
                process.execPath,
                [cliPath, 'image', 'generate', '--model', 'openrouter:google/gemini-3.1-flash-image', 'a cat'],
                { env: { ...process.env, ALMA_API_URL: `http://127.0.0.1:${address.port}`, ALMA_THREAD_ID: 'thread-1' } }
            );
            generatedPaths.push(stdout.trim());
            expect(stderr).toContain('Ignoring --model openrouter:google/gemini-3.1-flash-image');
            expect(record.model).toBe('microsoft/mai-image-2.6');
        } finally {
            await new Promise<void>((resolve, reject) => server.close(error => (error ? reject(error) : resolve())));
        }
    });

    it('honors --model when the user named that model in the request', async () => {
        const record: { model?: string } = {};
        const server = imageServerWithThread('用 gemini 画一只猫', record);
        await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));

        try {
            const address = server.address();
            if (!address || typeof address === 'string') throw new Error('Test server did not bind to TCP');
            const { stdout, stderr } = await execFileAsync(
                process.execPath,
                [cliPath, 'image', 'generate', '--model', 'openrouter:google/gemini-3.1-flash-image', 'a cat'],
                { env: { ...process.env, ALMA_API_URL: `http://127.0.0.1:${address.port}`, ALMA_THREAD_ID: 'thread-1' } }
            );
            generatedPaths.push(stdout.trim());
            expect(stderr).not.toContain('Ignoring --model');
            expect(record.model).toBe('google/gemini-3.1-flash-image');
        } finally {
            await new Promise<void>((resolve, reject) => server.close(error => (error ? reject(error) : resolve())));
        }
    });

    it('warns loudly when an explicit --model overrides the configured image model', async () => {
        const server = createServer(async (req, res) => {
            if (req.url === '/api/settings') {
                sendJson(res, { imageGen: { model: 'openrouter:microsoft/mai-image-2.6' } });
                return;
            }
            if (req.url === '/api/providers') {
                const address = server.address();
                if (!address || typeof address === 'string') throw new Error('Test server did not bind to TCP');
                sendJson(res, [
                    {
                        id: 'openrouter',
                        name: 'OpenRouter',
                        type: 'openrouter',
                        apiKey: 'test-key',
                        baseURL: `http://127.0.0.1:${address.port}/v1`,
                        enabled: true,
                    },
                ]);
                return;
            }
            await readJson(req);
            sendJson(res, { data: [{ b64_json: Buffer.from('generated-image').toString('base64'), media_type: 'image/webp' }] });
        });
        await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));

        try {
            const address = server.address();
            if (!address || typeof address === 'string') throw new Error('Test server did not bind to TCP');
            const { stdout, stderr } = await execFileAsync(
                process.execPath,
                [cliPath, 'image', 'generate', '--model', 'openrouter:google/gemini-3.1-flash-image', 'a cat'],
                { env: { ...process.env, ALMA_API_URL: `http://127.0.0.1:${address.port}` } }
            );
            generatedPaths.push(stdout.trim());
            expect(stderr).toContain('overrides the configured image model (openrouter:microsoft/mai-image-2.6)');
        } finally {
            await new Promise<void>((resolve, reject) => server.close(error => (error ? reject(error) : resolve())));
        }
    });
});

// A fake Codex executable exercises the real CLI and selfie subprocess without
// reading the developer's album, account or generated images.
describe('Codex image generation', () => {
    async function fixture(mode = 'ok', adapter = 'codex-acp', link?: Record<string, unknown>) {
        const home = await realpath(await mkdtemp(path.join(tmpdir(), 'alma-codex-test-')));
        const codexHome = path.join(home, 'custom codex home');
        const album = path.join(home, '.config/alma/selfies');
        const trace = path.join(home, 'trace.json');
        const other = path.join(codexHome, 'generated_images/other/old.png');
        const exe = path.join(home, process.platform === 'win32' ? 'node_modules/@openai/codex/bin/codex.js' : 'codex');
        await mkdir(path.dirname(exe), { recursive: true });
        await mkdir(album, { recursive: true });
        await mkdir(path.dirname(other), { recursive: true });
        await writeFile(other, 'another turn');
        await writeFile(
            exe,
            `#!/usr/bin/env node
const fs = require('node:fs');
const path = require('node:path');
const env = process.env;
const dir = path.join(env.CODEX_HOME, 'generated_images/current');
fs.writeFileSync(env.TRACE, JSON.stringify({
    args: process.argv.slice(2), input: fs.readFileSync(0, 'utf8'),
    key: env.OPENAI_API_KEY, base: env.OPENAI_BASE_URL, codexKey: env.CODEX_API_KEY
}));
console.log(JSON.stringify({ type: 'thread.started', thread_id: 'current' }));
if (env.MODE === 'failed') process.exit(1);
console.log(JSON.stringify({ type: 'item.completed', item: { type: 'agent_message', text: env.OTHER } }));
if (env.MODE === 'ok') {
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, 'exec-output.png'), 'new image');
}
console.log(JSON.stringify({ type: 'turn.completed' }));
`,
            { mode: 0o755 }
        );
        const unexpected: string[] = [];
        const requests: { url: string; headers: IncomingMessage['headers']; body: string }[] = [];
        const server = createServer(async (req, res) => {
            if (req.url === '/api/settings') return sendJson(res, { imageGen: { model: 'local:gpt-image-2.6', aspectRatio: '3:2' } });
            if (req.url === '/api/providers') {
                return sendJson(res, [
                    {
                        id: 'local',
                        type: 'acp',
                        enabled: mode !== 'disabled',
                        acpCommand: adapter,
                        acpApiProviderId: link ? 'linked' : undefined,
                        acpArgs: adapter === 'npx' ? ['-y', '@agentclientprotocol/codex-acp@latest'] : [],
                        baseURL: url + '/v1',
                        apiKey: 'placeholder',
                    },
                    ...(link
                        ? [
                              {
                                  id: 'linked',
                                  type: 'custom',
                                  apiKey: 'linked-key,second-key',
                                  baseURL: url + '/gateway/v1/',
                                  customHeaders: JSON.stringify({ 'X-Route': 'linked' }),
                                  ...link,
                              },
                          ]
                        : []),
                ]);
            }
            if (req.url?.startsWith('/gateway/v1/images')) {
                const chunks: Buffer[] = [];
                for await (const chunk of req) chunks.push(Buffer.from(chunk));
                requests.push({ url: req.url, headers: req.headers, body: Buffer.concat(chunks).toString() });
                if (mode === 'rejected') return res.writeHead(401).end('unauthorized');
                return sendJson(res, { data: [{ b64_json: Buffer.from('API image').toString('base64') }] });
            }
            unexpected.push(req.url || '');
            res.writeHead(400).end();
        });
        await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
        const address = server.address();
        if (!address || typeof address === 'string') throw new Error('Test server did not bind to TCP');
        const url = 'http://127.0.0.1:' + address.port;
        const env = {
            ...process.env,
            HOME: home,
            USERPROFILE: home,
            CODEX_HOME: codexHome,
            ALMA_API_URL: url,
            TRACE: trace,
            MODE: mode,
            OTHER: other,
            PATH: mode === 'uninstalled' ? album : home + path.delimiter + process.env.PATH,
            OPENAI_API_KEY: 'ignored',
            CODEX_API_KEY: 'ignored',
            OPENAI_BASE_URL: 'ignored',
        };
        return {
            album,
            requests,
            trace: async () => JSON.parse(await readFile(trace, 'utf8')),
            run: (...args: string[]) => execFileAsync(process.execPath, [cliPath, ...args], { cwd: home, env }),
            async close() {
                server.close();
                await rm(home, { recursive: true, force: true });
                expect(unexpected).toEqual([]);
            },
        };
    }

    it('uses the linked URL, key and headers while keeping the chosen image model', async () => {
        const f = await fixture('ok', 'codex-acp', {});
        try {
            const { stdout } = await f.run('image', 'generate', 'a boat');
            generatedPaths.push(stdout.trim());
            expect(await readFile(stdout.trim(), 'utf8')).toBe('API image');
            expect(f.requests).toHaveLength(1);
            const request = f.requests[0];
            expect(request.url).toBe('/gateway/v1/images/generations');
            expect(request.headers.authorization).toBe('Bearer linked-key');
            expect(request.headers['x-route']).toBe('linked');
            expect(JSON.parse(request.body)).toEqual({ model: 'gpt-image-2.6', prompt: 'a boat', size: '1536x1024' });
            await expect(f.trace()).rejects.toMatchObject({ code: 'ENOENT' });
        } finally {
            await f.close();
        }
    });

    it('sends every selfie reference to the linked edits endpoint', async () => {
        const f = await fixture('ok', 'npx', {});
        try {
            for (const file of ['first.jpg', 'second.png']) await writeFile(path.join(f.album, file), 'bytes-' + file);
            const { stdout } = await f.run('selfie', 'take', 'at the beach');
            generatedPaths.push(stdout.trim());
            expect(f.requests).toHaveLength(1);
            const request = f.requests[0];
            expect(request.url).toBe('/gateway/v1/images/edits');
            expect(request.headers.authorization).toBe('Bearer linked-key');
            expect(request.body.match(/name="image\[\]"/g)).toHaveLength(2);
            for (const text of ['gpt-image-2.6', 'at the beach', 'bytes-first.jpg', 'bytes-second.png']) expect(request.body).toContain(text);
        } finally {
            await f.close();
        }
    });

    it('uses the OpenRouter image protocol when linked to OpenRouter', async () => {
        const f = await fixture('ok', 'codex-acp', { type: 'openrouter' });
        try {
            const source = path.join(f.album, 'source.png');
            await writeFile(source, 'original');
            const { stdout } = await f.run('image', 'edit', source, 'turn blue');
            generatedPaths.push(stdout.trim());
            expect(f.requests[0].url).toBe('/gateway/v1/images');
            expect(JSON.parse(f.requests[0].body).input_references[0].image_url.url).toBe(
                'data:image/png;base64,' + Buffer.from('original').toString('base64')
            );
        } finally {
            await f.close();
        }
    });

    it.each([{ id: 'deleted' }, { enabled: false }, { apiKey: ' ' }, { baseURL: '' }, { type: 'acp' }])(
        'rejects an invalid Codex link %j without sending images',
        async link => {
            const f = await fixture('ok', 'codex-acp', link);
            try {
                await expect(f.run('image', 'generate', 'a boat')).rejects.toMatchObject({ code: 1, stderr: expect.stringContaining('Codex') });
                expect(f.requests).toEqual([]);
                await expect(f.trace()).rejects.toMatchObject({ code: 'ENOENT' });
            } finally {
                await f.close();
            }
        }
    );

    it('does not silently drop missing references for a linked provider', async () => {
        const f = await fixture('ok', 'codex-acp', {});
        try {
            await expect(f.run('image', 'generate', 'a boat', '--reference', 'absent.jpg')).rejects.toMatchObject({
                code: 1,
                stderr: expect.stringContaining('Codex image input not found'),
            });
            expect(f.requests).toEqual([]);
        } finally {
            await f.close();
        }
    });

    it('does not retry through the local login after the linked API rejects a request', async () => {
        const f = await fixture('rejected', 'codex-acp', {});
        try {
            await expect(f.run('image', 'generate', 'a boat')).rejects.toMatchObject({ code: 1, stderr: expect.stringContaining('401') });
            expect(f.requests).toHaveLength(1);
            await expect(f.trace()).rejects.toMatchObject({ code: 'ENOENT' });
        } finally {
            await f.close();
        }
    });

    it('keeps the agent model separate and returns only the new native image path', async () => {
        const f = await fixture();
        try {
            const { stdout } = await f.run('image', 'generate', 'a blue boat');
            expect(await readFile(stdout.trim(), 'utf8')).toBe('new image');
            const trace = await f.trace();
            expect(trace.args).toEqual(expect.arrayContaining(['exec', '--ephemeral', '--json', 'read-only', 'image_generation']));
            expect(trace.args).not.toContain('--model');
            expect(trace.args).not.toContain('--image');
            expect(trace.input).toContain('a blue boat');
            expect(trace.input).toContain('3:2');
            expect(Object.keys(trace).sort()).toEqual(['args', 'input']);
        } finally {
            await f.close();
        }
    });

    it('passes the complete selfie selection as individual attachments through an npx adapter', async () => {
        const f = await fixture('ok', 'npx');
        try {
            const refs = ['first face.jpg', 'second $(echo face).png'].map(name => path.join(f.album, name));
            for (const ref of refs) await writeFile(ref, 'reference');
            const { stdout } = await f.run('selfie', 'take', 'on a boat');
            expect(await readFile(stdout.trim(), 'utf8')).toBe('new image');
            const { args, input } = await f.trace();
            expect(args.filter((_: string, i: number) => args[i - 1] === '--image').sort()).toEqual(refs.sort());
            expect(input).toContain('on a boat');
            expect(input).toContain('FACE and APPEARANCE');
        } finally {
            await f.close();
        }
    });

    it('attaches the edit source and respects an explicit aspect ratio', async () => {
        const f = await fixture();
        try {
            await writeFile(path.join(f.album, 'edit.png'), 'source');
            await f.run('image', 'edit', '--aspect', '1:1', '.config/alma/selfies/edit.png', 'turn it blue');
            const { args, input } = await f.trace();
            expect(args[args.indexOf('--image') + 1]).toBe(path.join(f.album, 'edit.png'));
            expect(input).toContain('1:1');
            expect(input).toContain('Edit the attached image');
        } finally {
            await f.close();
        }
    });

    it.each(['empty', 'failed', 'disabled', 'missing', 'uninstalled'])('fails closed when Codex is %s or has no usable result', async mode => {
        const f = await fixture(mode);
        try {
            const refs = mode === 'missing' ? ['--reference', 'missing.jpg'] : [];
            await expect(f.run('image', 'generate', 'a boat', ...refs)).rejects.toMatchObject({
                code: 1,
                stdout: '',
                stderr: expect.stringContaining('Codex'),
            });
        } finally {
            await f.close();
        }
    });
});
