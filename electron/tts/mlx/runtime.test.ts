import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { EventEmitter } from 'events';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const state = vi.hoisted(() => ({ settings: {} as Record<string, unknown>, workers: [] as unknown[], installing: null as string | null, installed: true }));

vi.mock('../../database-sqlite', () => ({ databaseService: { getSettings: () => state.settings } }));
vi.mock('../../services/storedSettings', () => ({ parseStoredSettings: (s: unknown) => s }));
vi.mock('./resources', async () => {
    const p = await import('path');
    return { mlxResourceDir: () => p.join(__dirname) };
});
vi.mock('./install', () => ({
    installEngine: vi.fn(async () => {}),
    installState: (id: string) => (state.installing === id ? { phase: 'download', downloaded: 1, total: 2 } : null),
    proxyEnvFromSettings: () => ({}),
}));
vi.mock('./engines', async importOriginal => {
    const actual = await importOriginal<typeof import('./engines')>();
    return {
        ...actual,
        preferredEngine: (s: unknown) => actual.preferredEngine(s, 'darwin', 'arm64'),
        engineInstalled: () => state.installed,
        engineModelDir: (id: string) => `/models/${id}`,
        venvPython: () => '/venv/bin/python3',
    };
});
vi.mock('./worker-client', () => {
    class FakeWorker {
        running = false;
        launches: { command: string; args: string[] }[] = [];
        stop = vi.fn(() => {
            this.running = false;
        });
        constructor(private opts: { launch: () => { command: string; args: string[] } }) {
            state.workers.push(this);
        }
        async start() {
            this.launches.push(this.opts.launch());
            this.running = true;
        }
        async synth() {
            if (!this.running) await this.start();
            return { sampleRate: 24000, samples: new Float32Array(10).fill(0.1) };
        }
    }
    return { MlxWorkerClient: FakeWorker };
});

import { configuredEngine, createSpeechRuntime } from './runtime';

type Fake = { running: boolean; launches: { args: string[] }[]; stop: ReturnType<typeof vi.fn> };
const sherpa = vi.fn(async () => ({ sampleRate: 24000, samples: new Float32Array(5) }));

describe('speech runtime: reference voice and ALMA_TTS_ENGINE', () => {
    let dir: string;
    const savedEnv = process.env.ALMA_TTS_ENGINE;
    beforeEach(() => {
        dir = fs.mkdtempSync(path.join(os.tmpdir(), 'mlx-rt-'));
        state.settings = { tts: { engine: 'cosyvoice2' } };
        state.workers.length = 0;
        state.installing = null;
        state.installed = true;
        delete process.env.ALMA_TTS_ENGINE;
    });
    afterEach(() => {
        fs.rmSync(dir, { recursive: true, force: true });
        if (savedEnv === undefined) delete process.env.ALMA_TTS_ENGINE;
        else process.env.ALMA_TTS_ENGINE = savedEnv;
    });

    const argOf = (args: string[], flag: string) => (args.includes(flag) ? args[args.indexOf(flag) + 1] : undefined);

    it('starts CosyVoice with the bundled clip and its transcript by default', async () => {
        const rt = createSpeechRuntime(sherpa, new EventEmitter());
        const r = await rt.synthesize('你好。');
        expect(r.engine).toBe('cosyvoice2');
        const args = (state.workers[0] as Fake).launches[0].args;
        expect(argOf(args, '--ref-audio')).toBe(path.join(__dirname, 'voices', 'zh-female.wav'));
        expect(argOf(args, '--ref-text')).toBeTruthy();
    });

    it('a custom clip without transcript launches cross-lingual, and changing it restarts the worker', async () => {
        const clip = path.join(dir, 'custom-abc.wav');
        fs.writeFileSync(clip, 'RIFF');
        state.settings = { tts: { engine: 'cosyvoice2', cosyvoice: { refAudioPath: clip } } };
        const rt = createSpeechRuntime(sherpa, new EventEmitter());
        await rt.synthesize('你好。');
        const w = state.workers[0] as Fake;
        expect(argOf(w.launches[0].args, '--ref-audio')).toBe(clip);
        expect(w.launches[0].args).not.toContain('--ref-text');

        // Same voice → the loaded worker keeps going.
        await rt.synthesize('再来一句。');
        expect(w.stop).not.toHaveBeenCalled();

        // Transcript added → zero-shot needs a fresh worker.
        state.settings = { tts: { engine: 'cosyvoice2', cosyvoice: { refAudioPath: clip, refText: '你好' } } };
        await rt.synthesize('第三句。');
        expect(w.stop).toHaveBeenCalled();
        expect(argOf(w.launches[1].args, '--ref-text')).toBe('你好');

        // Reset to default → back to the bundled clip.
        state.settings = { tts: { engine: 'cosyvoice2' } };
        await rt.synthesize('第四句。');
        expect(argOf(w.launches[2].args, '--ref-audio')).toBe(path.join(__dirname, 'voices', 'zh-female.wav'));
    });

    it('reports a configured engine install in progress so callers can avoid a sherpa download', () => {
        state.installed = false;
        state.installing = 'cosyvoice2';
        const rt = createSpeechRuntime(sherpa, new EventEmitter());
        expect(rt.installing()).toBe(true);
        expect(rt.autoInstall()).toBe(true);
        state.installing = null;
        expect(rt.installing()).toBe(false);
    });

    it('ALMA_TTS_ENGINE overrides the setting', async () => {
        expect(configuredEngine()).toBe('cosyvoice2');
        process.env.ALMA_TTS_ENGINE = 'sherpa';
        expect(configuredEngine()).toBe('sherpa');
        const rt = createSpeechRuntime(sherpa, new EventEmitter());
        expect((await rt.synthesize('你好。')).engine).toBe('sherpa');
        expect(state.workers).toHaveLength(0);

        state.settings = { tts: { engine: 'sherpa' } };
        process.env.ALMA_TTS_ENGINE = 'auto';
        expect(configuredEngine()).toBe('cosyvoice2');
    });
});
