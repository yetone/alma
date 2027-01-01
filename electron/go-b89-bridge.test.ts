import type { AddressInfo } from 'node:net';
import express from 'express';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';

import { registerB89GoBridge, type B89Deps } from './go-b89-bridge';

describe('tts speech runtime ops in go mode (B89)', () => {
    let base = '';
    let server: import('node:http').Server;
    const calls: string[] = [];
    let installing: string | null = null;

    const deps: B89Deps = {
        resourcesPath: () => '/res',
        appPath: () => '/app',
        sherpaAvailable: async () => true,
        activeEngine: () => null,
        running: id => id === 'cosyvoice2',
        installState: id => (id === installing ? { phase: 'downloading' } : null),
        synthesize: async (text, context, cloudFailed) => {
            if (text === 'boom') throw new Error('worker died');
            if (cloudFailed !== undefined) return `on-device:${text} after ${cloudFailed}`;
            return context ? `b64:${text}|${context}` : `b64:${text}`;
        },
        textToSpeech: async (text, cloudFailed) => {
            if (cloudFailed !== undefined) throw new Error(cloudFailed);
            if (text === 'cloud') throw new Error('Deepgram: HTTP 400 INVALID_MODEL: no such model');
            return text === 'none' ? null : Buffer.from(`wav:${text}`);
        },
        prewarm: text => {
            if (text === 'bad') throw new Error('x');
            calls.push(`prewarm ${text}`);
        },
        ensureModel: async lang => {
            calls.push(`ensure ${lang}`);
            if (lang === 'en') throw new Error('download failed');
        },
        cancelModel: lang => calls.push(`cancel-model ${lang}`),
        install: async id => {
            calls.push(`install ${id}`);
            throw new Error('reported elsewhere');
        },
        cancelInstall: id => calls.push(`cancel ${id}`),
        stopEngine: id => calls.push(`stop ${id}`),
    };

    beforeAll(async () => {
        const app = express();
        app.use(express.json());
        registerB89GoBridge(app, req => req.headers['x-alma-go-secret'] === 's3cret', deps);
        server = await new Promise(resolve => {
            const s = app.listen(0, '127.0.0.1', () => resolve(s));
        });
        base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    });
    afterAll(() => server.close());

    const post = (body: unknown, secret = 's3cret') =>
        fetch(`${base}/__alma_go/tts`, {
            method: 'POST',
            headers: { 'content-type': 'application/json', 'x-alma-go-secret': secret },
            body: JSON.stringify(body),
        });
    const json = async (body: unknown) => {
        const r = await post(body);
        expect(r.status).toBe(200);
        return r.json();
    };

    it('refuses a caller without the secret, an unknown op and bad args', async () => {
        expect((await post({ op: 'paths' }, 'nope')).status).toBe(403);
        expect((await post({ op: 'shell' })).status).toBe(400);
        expect((await post({ op: 'synthesize', text: 1 })).status).toBe(400);
        expect((await post({ op: 'install', engine: 'sherpa' })).status).toBe(400);
        expect((await post({ op: 'release' })).status).toBe(400);
    });

    it('answers paths and the runtime state', async () => {
        expect(await json({ op: 'paths' })).toEqual({ resources: '/res', appPath: '/app', sherpa: true });
        installing = 'cosyvoice3';
        expect(await json({ op: 'runtime' })).toEqual({
            active: null,
            running: { cosyvoice2: true, cosyvoice3: false, qwen3: false },
            installing: { cosyvoice2: null, cosyvoice3: { phase: 'downloading' }, qwen3: null },
        });
        installing = null;
    });

    it('synthesizes, generates and prewarms, turning throws into answers', async () => {
        expect(await json({ op: 'synthesize', text: 'hi' })).toEqual({ audio: 'b64:hi' });
        // The whole message, for a speaking style matched to it.
        expect(await json({ op: 'synthesize', text: 'hi', context: 'hi there' })).toEqual({ audio: 'b64:hi|hi there' });
        expect(await json({ op: 'synthesize', text: 'hi', context: 5 })).toEqual({ audio: 'b64:hi' });
        expect(await json({ op: 'synthesize', text: 'boom' })).toEqual({ error: 'worker died' });
        expect(await json({ op: 'generate', text: 'hi' })).toEqual({ audio: Buffer.from('wav:hi').toString('base64') });
        expect(await json({ op: 'generate', text: 'none' })).toEqual({ audio: null });
        expect(await json({ op: 'generate', text: 'cloud' })).toEqual({ error: 'Deepgram: HTTP 400 INVALID_MODEL: no such model' });
        expect(await json({ op: 'prewarm', text: 'hi' })).toEqual({ ok: true });
        expect(await json({ op: 'prewarm', text: 'bad' })).toEqual({ ok: false });
    });

    it('passes on the Go cloud voice failure (G196)', async () => {
        expect(await json({ op: 'synthesize', text: 'hi', cloudFailed: 'Murf: HTTP 401' })).toEqual({ audio: 'on-device:hi after Murf: HTTP 401' });
        expect(await json({ op: 'synthesize', text: 'hi', cloudFailed: 7 })).toEqual({ audio: 'b64:hi' });
        expect(await json({ op: 'generate', text: 'hi', cloudFailed: 'Doubao: no audio in the response' })).toEqual({ error: 'Doubao: no audio in the response' });
    });

    it('ensures a model by language', async () => {
        calls.length = 0;
        expect(await json({ op: 'ensure-model', lang: 'fr' })).toEqual({ ok: true });
        expect(await json({ op: 'ensure-model', lang: 'en' })).toEqual({ error: 'download failed' });
        expect(calls).toEqual(['ensure zh', 'ensure en']);
    });

    it('cancels a sherpa model download by language', async () => {
        calls.length = 0;
        expect(await json({ op: 'cancel-model', lang: 'en' })).toEqual({ ok: true });
        expect(await json({ op: 'cancel-model', lang: 'fr' })).toEqual({ ok: true });
        expect(calls).toEqual(['cancel-model en', 'cancel-model zh']);
    });

    it('installs in the background, cancels, and releases an engine', async () => {
        calls.length = 0;
        expect(await json({ op: 'install', engine: 'cosyvoice3' })).toEqual({ ok: true });
        expect(await json({ op: 'cancel', engine: 'qwen3' })).toEqual({ ok: true });
        installing = 'cosyvoice3';
        expect(await json({ op: 'release', engine: 'cosyvoice2' })).toEqual({ installing: true });
        installing = null;
        expect(await json({ op: 'release', engine: 'cosyvoice2' })).toEqual({ installing: false });
        expect(calls).toEqual(['install cosyvoice3', 'cancel qwen3', 'stop cosyvoice2', 'cancel cosyvoice2', 'stop cosyvoice2', 'cancel cosyvoice2']);
    });
});
