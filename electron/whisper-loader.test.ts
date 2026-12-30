import { EventEmitter } from 'node:events';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { describe, expect, it, vi } from 'vitest';
import {
    WHISPER_MODULE_LOAD_FAILED,
    buildTranscribeOptions,
    defaultWhisperThreads,
    getWhisperPlatformPackageName,
    getWhisperVariants,
    initWhisperWithFallback,
    isEnglishOnlyModel,
    resolveWhisperLanguage,
    resolveWhisperModelPath,
    type NativeWhisperBinding,
    type WhisperContext,
    type WhisperInitOptions,
} from './whisper-loader';
import { WhisperService, type WhisperWorkerLike } from './whisper-service';

function makeContext(tag: string, calls?: Array<{ tag: string; opts?: unknown }>): WhisperContext {
    return {
        transcribeData(_audio, opts) {
            calls?.push({ tag, opts });
            return {
                stop: async () => undefined,
                promise: Promise.resolve({ result: `ok:${tag}`, segments: [], isAborted: false }),
            };
        },
        release: async () => undefined,
    };
}

class FakeWorker extends EventEmitter implements WhisperWorkerLike {
    readonly sent: Array<Record<string, unknown>> = [];
    terminated = false;
    private readonly handler: (msg: Record<string, unknown>, worker: FakeWorker) => void;

    constructor(handler: (msg: Record<string, unknown>, worker: FakeWorker) => void) {
        super();
        this.handler = handler;
    }

    postMessage(value: unknown): void {
        const msg = value as Record<string, unknown>;
        this.sent.push(msg);
        queueMicrotask(() => this.handler(msg, this));
    }

    async terminate(): Promise<number> {
        this.terminated = true;
        return 0;
    }
}

describe('whisper option normalization', () => {
    it('detects English-only models accurately', () => {
        expect(isEnglishOnlyModel('base.en')).toBe(true);
        expect(isEnglishOnlyModel('/models/ggml-small.en.bin')).toBe(true);
        expect(isEnglishOnlyModel('C:\\models\\ggml-TINY.EN.BIN')).toBe(true);
        expect(isEnglishOnlyModel('small')).toBe(false);
        expect(isEnglishOnlyModel('/models/ggml-small.bin')).toBe(false);
        expect(isEnglishOnlyModel('/models/ggml-large-v3-turbo.bin')).toBe(false);
    });

    it('passes auto explicitly on multilingual models and en on English-only models', () => {
        expect(resolveWhisperLanguage('auto', '/models/ggml-small.bin')).toBe('auto');
        expect(resolveWhisperLanguage(undefined, '/models/ggml-small.bin')).toBe('auto');
        expect(resolveWhisperLanguage('   ', '/models/ggml-small.bin')).toBe('auto');
        expect(resolveWhisperLanguage(' zh ', '/models/ggml-small.bin')).toBe('zh');
        expect(resolveWhisperLanguage('auto', '/models/ggml-base.en.bin')).toBe('en');
        expect(resolveWhisperLanguage('zh', 'tiny.en')).toBe('en');
    });

    it('builds transcribe options with language last and omits empty prompts', () => {
        const opts = buildTranscribeOptions({ language: 'zh', maxThreads: 6, prompt: '  hello  ' }, '/models/ggml-small.bin');
        expect(opts).toEqual({ maxThreads: 6, prompt: 'hello', language: 'zh' });
        expect(Object.keys(opts)).toEqual(['maxThreads', 'prompt', 'language']);

        const autoOpts = buildTranscribeOptions({ language: 'auto', prompt: '   ' }, '/models/ggml-small.bin');
        expect(autoOpts).toEqual({ maxThreads: defaultWhisperThreads(), language: 'auto' });
        expect('prompt' in autoOpts).toBe(false);
        expect(Object.keys(autoOpts).at(-1)).toBe('language');
    });

    it('clamps default thread count safely', () => {
        expect(defaultWhisperThreads(1)).toBe(1);
        expect(defaultWhisperThreads(2)).toBe(1);
        expect(defaultWhisperThreads(6)).toBe(4);
        expect(defaultWhisperThreads(16)).toBe(8);
    });
});

describe('whisper platform variant selection', () => {
    it('prefers Vulkan then CPU on Windows, default on macOS and Linux', () => {
        expect(getWhisperVariants('win32', {})).toEqual(['vulkan', 'default']);
        expect(getWhisperVariants('darwin', {})).toEqual(['default']);
        expect(getWhisperVariants('linux', {})).toEqual(['default']);
    });

    it('respects CPU force and explicit variant overrides', () => {
        expect(getWhisperVariants('win32', { ALMA_WHISPER_CPU: '1' })).toEqual(['default']);
        expect(getWhisperVariants('win32', { ALMA_WHISPER_NO_GPU: '1' })).toEqual(['default']);
        expect(getWhisperVariants('win32', { ALMA_WHISPER_VARIANT: 'default' })).toEqual(['default']);
        expect(getWhisperVariants('win32', { ALMA_WHISPER_VARIANT: 'cpu' })).toEqual(['default']);
        expect(getWhisperVariants('linux', { ALMA_WHISPER_VARIANT: 'vulkan' })).toEqual(['vulkan', 'default']);
    });

    it('formats platform package names accurately', () => {
        expect(getWhisperPlatformPackageName('vulkan', 'win32', 'x64')).toBe('@fugood/node-whisper-win32-x64-vulkan');
        expect(getWhisperPlatformPackageName('default', 'win32', 'x64')).toBe('@fugood/node-whisper-win32-x64');
        expect(getWhisperPlatformPackageName('vulkan', 'win32', 'arm64')).toBe('@fugood/node-whisper-win32-arm64-vulkan');
        expect(getWhisperPlatformPackageName('default', 'darwin', 'arm64')).toBe('@fugood/node-whisper-darwin-arm64');
    });
});

describe('initWhisperWithFallback', () => {
    const silentLogger = { log: vi.fn(), warn: vi.fn() };

    it('uses Vulkan GPU on Windows when available', async () => {
        const initCalls: Array<{ pkg: string; opts: WhisperInitOptions }> = [];
        const result = await initWhisperWithFallback(
            { filePath: '/models/ggml-small.bin', useGpu: true },
            {
                platform: 'win32',
                arch: 'x64',
                env: {},
                logger: silentLogger,
                loadPlatformBinding: pkg => {
                    if (pkg === '@fugood/node-whisper-win32-x64-vulkan') {
                        return {
                            WhisperContext: class {
                                constructor(opts: WhisperInitOptions) {
                                    initCalls.push({ pkg, opts });
                                    return makeContext('vulkan');
                                }
                            } as unknown as NativeWhisperBinding['WhisperContext'],
                        };
                    }
                    throw new Error(`unexpected package ${pkg}`);
                },
            }
        );

        expect(result.variant).toBe('vulkan');
        expect(result.useGpu).toBe(true);
        expect(initCalls).toEqual([{ pkg: '@fugood/node-whisper-win32-x64-vulkan', opts: { filePath: '/models/ggml-small.bin', useGpu: true } }]);
    });

    it('falls back to Windows CPU binding when vulkan-1.dll is missing (dlopen error)', async () => {
        const initCalls: Array<{ pkg: string; opts: WhisperInitOptions }> = [];
        const result = await initWhisperWithFallback(
            { filePath: '/models/ggml-small.bin', useGpu: true },
            {
                platform: 'win32',
                arch: 'x64',
                env: {},
                logger: silentLogger,
                loadPlatformBinding: pkg => {
                    if (pkg === '@fugood/node-whisper-win32-x64-vulkan') {
                        throw new Error('The specified module could not be found. (vulkan-1.dll)');
                    }
                    if (pkg === '@fugood/node-whisper-win32-x64') {
                        return {
                            WhisperContext: class {
                                constructor(opts: WhisperInitOptions) {
                                    initCalls.push({ pkg, opts });
                                    return makeContext('cpu');
                                }
                            } as unknown as NativeWhisperBinding['WhisperContext'],
                        };
                    }
                    return null;
                },
            }
        );

        expect(result.variant).toBe('default');
        expect(result.useGpu).toBe(false);
        expect(initCalls).toEqual([{ pkg: '@fugood/node-whisper-win32-x64', opts: { filePath: '/models/ggml-small.bin', useGpu: false } }]);
    });

    it('falls back to the separate CPU binding when Vulkan loads but WhisperContext init throws', async () => {
        const initCalls: Array<{ pkg: string; opts: WhisperInitOptions }> = [];
        const result = await initWhisperWithFallback(
            { filePath: '/models/ggml-small.bin', useGpu: true },
            {
                platform: 'win32',
                arch: 'x64',
                env: {},
                logger: silentLogger,
                loadPlatformBinding: pkg => {
                    if (pkg === '@fugood/node-whisper-win32-x64-vulkan') {
                        return {
                            WhisperContext: class {
                                constructor(opts: WhisperInitOptions) {
                                    initCalls.push({ pkg, opts });
                                    throw new Error('Failed to initialize whisper context (vkCreateDevice failed)');
                                }
                            } as unknown as NativeWhisperBinding['WhisperContext'],
                        };
                    }
                    if (pkg === '@fugood/node-whisper-win32-x64') {
                        return {
                            WhisperContext: class {
                                constructor(opts: WhisperInitOptions) {
                                    initCalls.push({ pkg, opts });
                                    return makeContext('cpu');
                                }
                            } as unknown as NativeWhisperBinding['WhisperContext'],
                        };
                    }
                    return null;
                },
            }
        );

        expect(result.variant).toBe('default');
        expect(result.useGpu).toBe(false);
        expect(initCalls).toEqual([
            { pkg: '@fugood/node-whisper-win32-x64-vulkan', opts: { filePath: '/models/ggml-small.bin', useGpu: true } },
            { pkg: '@fugood/node-whisper-win32-x64', opts: { filePath: '/models/ggml-small.bin', useGpu: false } },
        ]);
    });

    it('skips Vulkan completely on Windows when ALMA_WHISPER_CPU=1', async () => {
        const requested: string[] = [];
        const result = await initWhisperWithFallback(
            { filePath: '/models/ggml-small.bin', useGpu: true },
            {
                platform: 'win32',
                arch: 'x64',
                env: { ALMA_WHISPER_CPU: '1' },
                logger: silentLogger,
                loadPlatformBinding: pkg => {
                    requested.push(pkg);
                    return {
                        WhisperContext: class {
                            constructor() {
                                return makeContext('cpu');
                            }
                        } as unknown as NativeWhisperBinding['WhisperContext'],
                    };
                },
            }
        );

        expect(requested).toEqual(['@fugood/node-whisper-win32-x64']);
        expect(result.variant).toBe('default');
        expect(result.useGpu).toBe(false);
    });

    it('retries with CPU when macOS Metal init fails on default binding', async () => {
        const useGpuAttempts: boolean[] = [];
        const result = await initWhisperWithFallback(
            { filePath: '/models/ggml-small.bin', useGpu: true },
            {
                platform: 'darwin',
                arch: 'arm64',
                env: {},
                logger: silentLogger,
                loadPlatformBinding: () => ({
                    WhisperContext: class {
                        constructor(opts: WhisperInitOptions) {
                            useGpuAttempts.push(Boolean(opts.useGpu));
                            if (opts.useGpu) throw new Error('Metal unavailable');
                            return makeContext('darwin-cpu');
                        }
                    } as unknown as NativeWhisperBinding['WhisperContext'],
                }),
            }
        );

        expect(useGpuAttempts).toEqual([true, false]);
        expect(result.variant).toBe('default');
        expect(result.useGpu).toBe(false);
    });

    it('throws WHISPER_MODULE_LOAD_FAILED when neither platform bindings nor wrapper can be loaded', async () => {
        await expect(
            initWhisperWithFallback(
                { filePath: '/models/ggml-small.bin', useGpu: true },
                {
                    platform: 'linux',
                    arch: 'x64',
                    env: {},
                    logger: silentLogger,
                    loadPlatformBinding: () => null,
                    importWhisperModule: async () => {
                        throw new Error("Cannot find package '@fugood/whisper.node'");
                    },
                }
            )
        ).rejects.toThrow(WHISPER_MODULE_LOAD_FAILED);
    });
});

describe('WhisperService worker recovery and option passing', () => {
    it('recovers onto CPU when the worker crashes during GPU init', async () => {
        const initRequests: Array<{ useGpu: unknown; filePath: unknown }> = [];
        let workerIndex = 0;

        const svc = new WhisperService({
            modelsDir: '/models',
            fileExists: () => true,
            spawnWorker: () => {
                const idx = workerIndex++;
                return new FakeWorker((msg, w) => {
                    if (msg.type === 'init') {
                        initRequests.push({ useGpu: msg.useGpu, filePath: msg.filePath });
                        if (idx === 0) {
                            w.emit('exit', 139);
                            return;
                        }
                        w.emit('message', { id: msg.id, ok: true, value: { variant: 'default', useGpu: false } });
                    } else if (msg.type === 'transcribe') {
                        w.emit('message', { id: msg.id, ok: true, value: { result: `lang=${msg.language}`, isAborted: false } });
                    } else if (msg.type === 'release') {
                        w.emit('message', { id: msg.id, ok: true, value: null });
                    }
                });
            },
        });

        await svc.initialize('small', 'auto');
        expect(initRequests).toEqual([
            { useGpu: true, filePath: '/models/ggml-small.bin' },
            { useGpu: false, filePath: '/models/ggml-small.bin' },
        ]);

        const text = await svc.transcribe(new Float32Array(1600), 16000);
        expect(text).toBe('lang=auto');
        await svc.dispose();
    });

    it('recovers onto CPU when the worker crashes during GPU transcription', async () => {
        const initGpuFlags: unknown[] = [];
        let workerIndex = 0;

        const svc = new WhisperService({
            modelsDir: '/models',
            fileExists: () => true,
            spawnWorker: () => {
                const idx = workerIndex++;
                return new FakeWorker((msg, w) => {
                    if (msg.type === 'init') {
                        initGpuFlags.push(msg.useGpu);
                        w.emit('message', { id: msg.id, ok: true, value: { variant: msg.useGpu ? 'vulkan' : 'default', useGpu: msg.useGpu } });
                    } else if (msg.type === 'transcribe') {
                        if (idx === 0) {
                            w.emit('exit', 139);
                            return;
                        }
                        w.emit('message', { id: msg.id, ok: true, value: { result: `recovered:${msg.language}`, isAborted: false } });
                    } else if (msg.type === 'release') {
                        w.emit('message', { id: msg.id, ok: true, value: null });
                    }
                });
            },
        });

        await svc.initialize('small', 'zh');
        const text = await svc.transcribe(new Float32Array(1600), 16000);
        expect(initGpuFlags).toEqual([true, false]);
        expect(text).toBe('recovered:zh');
        await svc.dispose();
    });

    it('falls back to main-thread init when the worker reports WHISPER_MODULE_LOAD_FAILED', async () => {
        const calls: Array<{ tag: string; opts?: unknown }> = [];
        const initLocal = vi.fn(async () => ({
            context: makeContext('main-thread', calls),
            variant: 'default' as const,
            useGpu: false,
        }));

        const svc = new WhisperService({
            modelsDir: '/models',
            fileExists: () => true,
            spawnWorker: () =>
                new FakeWorker((msg, w) => {
                    w.emit('message', { id: msg.id, ok: false, error: `${WHISPER_MODULE_LOAD_FAILED}: missing` });
                }),
            initLocal,
        });

        await svc.initialize('base.en', 'auto');
        const text = await svc.transcribe(new Float32Array(1600), 16000);
        expect(initLocal).toHaveBeenCalledWith({ filePath: '/models/ggml-base.en.bin', useGpu: true });
        expect(text).toBe('ok:main-thread');
        expect((calls[0]?.opts as { language?: string })?.language).toBe('en');
        await svc.dispose();
    });
});

// A model reached through a directory link (a junction on Windows), as the
// whisper_models folder is when it is linked to an English path under a
// Chinese user name (GitHub: 534376585-cong).
function makeLinkedModel(): { dir: string; linkedModel: string; realModel: string } {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-whisper-link-'));
    const target = path.join(dir, 'models');
    fs.mkdirSync(target);
    const realModel = path.join(target, 'ggml-small.bin');
    fs.writeFileSync(realModel, '');
    const link = path.join(dir, 'linked');
    fs.symlinkSync(target, link, process.platform === 'win32' ? 'junction' : 'dir');
    return { dir, linkedModel: path.join(link, 'ggml-small.bin'), realModel: fs.realpathSync.native(realModel) };
}

describe('resolveWhisperModelPath', () => {
    it('returns a missing path as given', () => {
        const missing = path.join(os.tmpdir(), 'alma-no-such-whisper-model', 'ggml-small.bin');
        expect(resolveWhisperModelPath(missing)).toBe(missing);
    });

    it("expands a linked folder to the model file's real path", () => {
        const { dir, linkedModel, realModel } = makeLinkedModel();
        try {
            expect(resolveWhisperModelPath(linkedModel)).toBe(realModel);
        } finally {
            fs.rmSync(dir, { recursive: true, force: true });
        }
    });
});

describe('initWhisperWithFallback model path', () => {
    it('hands the Vulkan backend the real path of a linked model', async () => {
        const { dir, linkedModel, realModel } = makeLinkedModel();
        const initCalls: WhisperInitOptions[] = [];
        try {
            const result = await initWhisperWithFallback(
                { filePath: linkedModel, useGpu: true },
                {
                    platform: 'win32',
                    arch: 'x64',
                    env: {},
                    logger: { log: vi.fn(), warn: vi.fn() },
                    loadPlatformBinding: () => ({
                        WhisperContext: class {
                            constructor(opts: WhisperInitOptions) {
                                initCalls.push(opts);
                                return makeContext('vulkan');
                            }
                        } as unknown as NativeWhisperBinding['WhisperContext'],
                    }),
                }
            );
            expect(result.variant).toBe('vulkan');
            expect(initCalls).toEqual([{ filePath: realModel, useGpu: true }]);
        } finally {
            fs.rmSync(dir, { recursive: true, force: true });
        }
    });
});
