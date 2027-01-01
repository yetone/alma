import * as fs from 'node:fs';
import * as http from 'node:http';
import * as os from 'node:os';
import * as path from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

// The real file lives in ~/.config/alma; the tests point the folder somewhere
// disposable (modelPresetsPath is the only thing that reads the shim).
const home = vi.hoisted(() => ({ dir: '' }));
vi.mock('./headless/electron-shim', () => ({
    app: { getPath: () => home.dir },
}));

import {
    activateModelPreset,
    apiModelPresets,
    MODEL_PRESETS_THREAD,
    modelPresetsPath,
    ModelPresetsError,
    readModelPresets,
    saveModelPresets,
    validateModelPresets,
    type ModelPresetsApi,
    type ModelPresetsFile,
} from './model-presets';

let dir = '';

beforeEach(() => {
    dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-model-presets-'));
    home.dir = dir;
});

afterEach(() => {
    fs.rmSync(dir, { recursive: true, force: true });
});

const file = () => path.join(dir, 'model-presets.json');

const twoSchemes = (): ModelPresetsFile => ({
    active: 'gpt',
    presets: [
        {
            id: 'gpt',
            name: 'GPT 主档',
            models: { designer: 'p:gpt-6.3-astra', planner: 'p:gpt-6.3-astra', alma: 'p:gpt-6.3-astra', thread: 'p:gpt-6.3-astra' },
        },
        { id: 'backup', name: 'Go 备份', models: { designer: 'opencode-go:glm-5.4', thread: 'opencode-go:glm-5.4' } },
    ],
});

describe('modelPresetsPath', () => {
    it('is ~/.config/alma/model-presets.json, beside mcp.json', () => {
        expect(modelPresetsPath()).toBe(path.join(dir, '.config', 'alma', 'model-presets.json'));
    });
});

describe('readModelPresets', () => {
    it('is an empty file, not an error, when the file is not there', () => {
        expect(readModelPresets(file())).toEqual({ active: null, presets: [] });
    });

    it('reads what saveModelPresets wrote', () => {
        saveModelPresets(twoSchemes(), file());
        expect(readModelPresets(file())).toEqual(twoSchemes());
    });

    it('ignores a file that is not presets at all', () => {
        fs.writeFileSync(file(), 'not json');
        expect(readModelPresets(file())).toEqual({ active: null, presets: [] });
    });
});

describe('validateModelPresets', () => {
    it('wants presets to be an array', () => {
        expect(() => validateModelPresets({ presets: 'gpt' })).toThrow(ModelPresetsError);
        expect(() => validateModelPresets({ presets: {} })).toThrow(/presets must be an array/);
        expect(validateModelPresets({ presets: [] })).toEqual({ active: null, presets: [] });
    });

    it('wants every preset to have its own id', () => {
        expect(() => validateModelPresets({ presets: [{ name: 'No id' }] })).toThrow(/id is required/);
        expect(() => validateModelPresets({ presets: [{ id: 'a' }, { id: 'a' }] })).toThrow(/duplicate preset id: a/);
    });

    it('names a preset after its id when it has no name, and keeps only string models', () => {
        const out = validateModelPresets({
            presets: [{ id: ' backup ', models: { thread: ' p:m ', designer: 3, '': 'x', planner: '  ' } }],
        });
        expect(out.presets).toEqual([{ id: 'backup', name: 'backup', models: { thread: 'p:m' } }]);
    });

    it('drops an active scheme that is not one of the presets', () => {
        expect(validateModelPresets({ active: 'gone', presets: [{ id: 'a' }] }).active).toBeNull();
        expect(validateModelPresets({ active: 'a', presets: [{ id: 'a' }] }).active).toBe('a');
    });
});

/** A fake server: records what the activation asked of it. */
function fakeApi(over: Partial<ModelPresetsApi> = {}) {
    const calls: { settings: Record<string, unknown>[]; bots: [string, string][]; threads: [string, string][] } = {
        settings: [],
        bots: [],
        threads: [],
    };
    const api: ModelPresetsApi = {
        async getSettings() {
            return {
                chat: { defaultModel: 'p:m' },
                agents: {
                    enabled: true,
                    profiles: [
                        { id: 'designer', name: 'Designer', model: 'old:d' },
                        { id: 'planner', name: 'Planner', model: 'old:p' },
                    ],
                },
            };
        },
        async putSettings(patch) {
            calls.settings.push(patch);
        },
        async putBotModel(id, model) {
            calls.bots.push([id, model]);
        },
        async putThreadModel(threadId, model) {
            calls.threads.push([threadId, model]);
        },
        ...over,
    };
    return { api, calls };
}

describe('activateModelPreset', () => {
    it('sets each sub-agent profile, each bot and the chat, and remembers the scheme', async () => {
        saveModelPresets(twoSchemes(), file());
        const { api, calls } = fakeApi();
        const out = await activateModelPreset('gpt', 'thread-1', api, file());

        expect(out.active).toBe('gpt');
        expect(out.applied.profiles).toEqual(['designer', 'planner']);
        expect(out.applied.bots).toEqual(['alma']);
        expect(out.applied.thread).toBe('thread-1');
        expect(out.applied.skipped).toEqual([]);

        // PUT /api/settings: the profiles it named, over the rest of agents.
        expect(calls.settings).toHaveLength(1);
        const agents = calls.settings[0].agents as { enabled: boolean; profiles: { id: string; model: string }[] };
        expect(agents.enabled).toBe(true);
        expect(agents.profiles.map(p => [p.id, p.model])).toEqual([
            ['designer', 'p:gpt-6.3-astra'],
            ['planner', 'p:gpt-6.3-astra'],
        ]);
        // The bot, through PUT /api/bots/:id; the chat, through PUT /api/threads/:id.
        expect(calls.bots).toEqual([['alma', 'p:gpt-6.3-astra']]);
        expect(calls.threads).toEqual([['thread-1', 'p:gpt-6.3-astra']]);

        // `active` is written back to the file.
        expect(readModelPresets(file()).active).toBe('gpt');
        expect(readModelPresets(file()).presets).toHaveLength(2);
    });

    it('switches to the other scheme and leaves the chat alone without a threadId', async () => {
        saveModelPresets({ ...twoSchemes(), active: 'gpt' }, file());
        const { api, calls } = fakeApi();
        const out = await activateModelPreset('backup', '', api, file());
        expect(out.active).toBe('backup');
        expect(out.applied.profiles).toEqual(['designer']);
        expect(out.applied.bots).toEqual([]);
        expect(out.applied.thread).toBe('');
        expect(calls.threads).toEqual([]);
        expect(readModelPresets(file()).active).toBe('backup');
    });

    it('skips what is not there instead of failing the whole scheme', async () => {
        saveModelPresets(twoSchemes(), file());
        const { api, calls } = fakeApi({
            async putBotModel(id) {
                throw new ModelPresetsError(`Bot not found: ${id}`, 404);
            },
            async putThreadModel() {
                throw new ModelPresetsError('Thread not found', 404);
            },
        });
        const out = await activateModelPreset('gpt', 'gone', api, file());
        expect(out.active).toBe('gpt');
        expect(out.applied.profiles).toEqual(['designer', 'planner']);
        expect(out.applied.bots).toEqual([]);
        expect(out.applied.thread).toBe('');
        expect(out.applied.skipped).toEqual([
            { key: 'alma', reason: 'Bot not found: alma' },
            { key: MODEL_PRESETS_THREAD, reason: 'Thread not found' },
        ]);
        expect(calls.settings).toHaveLength(1); // the profiles still applied
        expect(readModelPresets(file()).active).toBe('gpt');
    });

    it('still remembers the scheme when the settings are unreadable', async () => {
        saveModelPresets(twoSchemes(), file());
        const { api, calls } = fakeApi({
            async getSettings() {
                throw new ModelPresetsError('settings exploded', 500);
            },
        });
        const out = await activateModelPreset('gpt', '', api, file());
        expect(out.active).toBe('gpt');
        expect(out.applied.profiles).toEqual([]);
        expect(out.applied.skipped).toContainEqual({ key: 'settings', reason: 'settings exploded' });
        expect(calls.settings).toEqual([]);
        expect(readModelPresets(file()).active).toBe('gpt');
    });

    it('404s an unknown scheme and changes nothing', async () => {
        saveModelPresets(twoSchemes(), file());
        const { api, calls } = fakeApi();
        await expect(activateModelPreset('nope', 'thread-1', api, file())).rejects.toMatchObject({ status: 404 });
        expect(calls).toEqual({ settings: [], bots: [], threads: [] });
        expect(readModelPresets(file()).active).toBe('gpt');
    });
});

describe('apiModelPresets', () => {
    it('writes through the same routes a hand edit does', async () => {
        const seen: { method: string; url: string; body: unknown }[] = [];
        const srv = http.createServer((req, res) => {
            let raw = '';
            req.on('data', c => (raw += c));
            req.on('end', () => {
                seen.push({ method: req.method ?? '', url: req.url ?? '', body: raw ? JSON.parse(raw) : undefined });
                res.setHeader('Content-Type', 'application/json');
                if (req.method === 'GET' && req.url === '/api/settings') {
                    res.end(JSON.stringify({ agents: { profiles: [{ id: 'designer' }] } }));
                    return;
                }
                if (req.url === '/api/bots/missing') {
                    res.statusCode = 404;
                    res.end(JSON.stringify({ error: 'Bot not found' }));
                    return;
                }
                res.end('{}');
            });
        });
        await new Promise<void>(r => srv.listen(0, '127.0.0.1', r));
        const port = (srv.address() as { port: number }).port;
        try {
            saveModelPresets({ active: null, presets: [{ id: 'gpt', name: 'GPT 主档', models: { designer: 'p:m', missing: 'p:m', thread: 'p:t' } }] }, file());
            const out = await activateModelPreset('gpt', 'chat 1', apiModelPresets(`http://127.0.0.1:${port}`), file());
            expect(out.applied.profiles).toEqual(['designer']);
            expect(out.applied.skipped).toEqual([{ key: 'missing', reason: 'Bot not found' }]);
            expect(seen).toEqual([
                { method: 'GET', url: '/api/settings', body: undefined },
                { method: 'PUT', url: '/api/settings', body: { agents: { profiles: [{ id: 'designer', model: 'p:m' }] } } },
                { method: 'PUT', url: '/api/bots/missing', body: { model: 'p:m' } },
                { method: 'PUT', url: '/api/threads/chat%201', body: { model: 'p:t', skipUpdatedAt: true } },
            ]);
        } finally {
            await new Promise<void>(r => srv.close(() => r()));
        }
    });
});
