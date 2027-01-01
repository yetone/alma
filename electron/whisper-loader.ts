import os from 'node:os';
import fs from 'node:fs';
import { createRequire } from 'node:module';

export type WhisperVariant = 'default' | 'vulkan';

export interface WhisperTranscribeOptions {
    language?: string;
    maxThreads?: number;
    prompt?: string;
    onProgress?: (progress: number) => void;
}

export interface WhisperContext {
    transcribeData(
        audioData: ArrayBuffer,
        options?: WhisperTranscribeOptions
    ): {
        stop: () => Promise<void>;
        promise: Promise<{
            result: string;
            segments: Array<{ text: string; t0: number; t1: number }>;
            isAborted: boolean;
        }>;
    };
    release(): Promise<void>;
}

export interface WhisperInitOptions {
    filePath: string;
    useGpu?: boolean;
}

export interface WhisperInitResult {
    context: WhisperContext;
    variant: WhisperVariant;
    useGpu: boolean;
}

export interface NativeWhisperBinding {
    WhisperContext: new (options: WhisperInitOptions) => WhisperContext | Promise<WhisperContext>;
}

export interface WhisperModuleExports {
    initWhisper?: (options: WhisperInitOptions, variant?: WhisperVariant) => Promise<WhisperContext>;
    default?: {
        initWhisper?: (options: WhisperInitOptions, variant?: WhisperVariant) => Promise<WhisperContext>;
    };
}

export interface WhisperLoaderDeps {
    platform?: NodeJS.Platform;
    arch?: string;
    env?: NodeJS.ProcessEnv;
    /**
     * Load a platform native addon directly (e.g. `@fugood/node-whisper-win32-x64-vulkan`),
     * bypassing `@fugood/whisper.node`'s unkeyed `moduleCache` so a Vulkan context init
     * failure can fall back cleanly to the CPU addon in the same process.
     * Returning `null` means the platform package is not installed.
     */
    loadPlatformBinding?: (packageName: string) => Promise<NativeWhisperBinding | null> | NativeWhisperBinding | null;
    /** Fallback wrapper module loader when direct platform bindings are unavailable. */
    importWhisperModule?: () => Promise<WhisperModuleExports>;
    logger?: Pick<Console, 'log' | 'warn'>;
}

/** Error prefix whisper-service.ts recognizes to fall back to loading on the main thread. */
export const WHISPER_MODULE_LOAD_FAILED = 'WHISPER_MODULE_LOAD_FAILED';

const WHISPER_PACKAGE_NAME = '@fugood/whisper.node';

function errorMessage(err: unknown): string {
    return err instanceof Error ? err.message : String(err);
}

/**
 * Default thread count for whisper.cpp: scales with CPU cores while leaving
 * headroom for the UI and server (matches desktop-native spThreads).
 */
export function defaultWhisperThreads(cpuCount = os.cpus().length): number {
    const count = Number.isFinite(cpuCount) && cpuCount > 0 ? cpuCount : 6;
    return Math.max(1, Math.min(count - 2, 8));
}

/** Reports whether the model ID or path is an English-only whisper model (e.g. ggml-base.en.bin). */
export function isEnglishOnlyModel(modelPathOrId?: string): boolean {
    if (!modelPathOrId) return false;
    return /\.en(?:\.bin)?$/i.test(modelPathOrId.trim());
}

/**
 * Normalize the Whisper language option for whisper.cpp.
 *
 * whisper_full_default_params() initializes `params.language = "en"`. In
 * `@fugood/whisper.node`, omitting `language` or passing `""` leaves
 * `params.language` at `"en"` instead of auto-detecting! Passing `"auto"` on
 * multilingual models triggers `whisper_lang_auto_detect_with_state`, while
 * English-only `.en` models stay on `"en"`.
 */
export function resolveWhisperLanguage(language?: string, modelPathOrId?: string): string {
    if (isEnglishOnlyModel(modelPathOrId)) {
        return 'en';
    }
    const trimmed = language?.trim();
    if (!trimmed || trimmed.toLowerCase() === 'auto') {
        return 'auto';
    }
    return trimmed;
}

/**
 * Build options for `WhisperContext.transcribeData`.
 *
 * Keeps `language` as the final property defensively (in case an older 1.0.x
 * binding is ever loaded) and omits empty prompts.
 */
export function buildTranscribeOptions(
    options: { language?: string; maxThreads?: number; prompt?: string } = {},
    modelPathOrId?: string
): { maxThreads: number; prompt?: string; language: string } {
    const maxThreads =
        typeof options.maxThreads === 'number' && Number.isFinite(options.maxThreads) && options.maxThreads >= 1
            ? Math.floor(options.maxThreads)
            : defaultWhisperThreads();
    const out: { maxThreads: number; prompt?: string; language: string } = {
        maxThreads,
        language: 'auto',
    };
    delete (out as { language?: string }).language;
    const prompt = options.prompt?.trim();
    if (prompt) {
        out.prompt = prompt;
    }
    out.language = resolveWhisperLanguage(options.language, modelPathOrId);
    return out;
}

export function isCpuForced(env: NodeJS.ProcessEnv = process.env): boolean {
    return env.ALMA_WHISPER_CPU === '1' || env.ALMA_WHISPER_NO_GPU === '1';
}

export function getWhisperPlatformPackageName(variant: WhisperVariant, platform: NodeJS.Platform = process.platform, arch: string = process.arch): string {
    const suffix = variant !== 'default' ? `-${variant}` : '';
    return `@fugood/node-whisper-${platform}-${arch}${suffix}`;
}

/**
 * Ordered list of whisper.node native variants to attempt on the given host.
 *
 * - Windows: try `-vulkan` first for GPU acceleration across Intel Arc/Xe, AMD,
 *   and NVIDIA GPUs, then fall back to the default CPU package.
 * - macOS: default package already ships Metal GPU support.
 * - Linux: default package ships the multi-threaded AVX2 CPU build with
 *   `select.js` fallback to generic x86-64.
 */
export function getWhisperVariants(platform: NodeJS.Platform = process.platform, env: NodeJS.ProcessEnv = process.env): WhisperVariant[] {
    if (isCpuForced(env)) {
        return ['default'];
    }
    const override = env.ALMA_WHISPER_VARIANT?.trim().toLowerCase();
    if (override === 'default' || override === 'cpu') {
        return ['default'];
    }
    if (override === 'vulkan') {
        return ['vulkan', 'default'];
    }
    if (platform === 'win32') {
        return ['vulkan', 'default'];
    }
    return ['default'];
}

function defaultLoadPlatformBinding(packageName: string): NativeWhisperBinding | null {
    const baseReq = createRequire(import.meta.url);
    let whisperEntry: string;
    try {
        whisperEntry = baseReq.resolve(WHISPER_PACKAGE_NAME);
    } catch {
        return null;
    }
    const whisperReq = createRequire(whisperEntry);
    let pkgPath: string;
    try {
        pkgPath = whisperReq.resolve(packageName);
    } catch {
        return null;
    }
    const loaded = whisperReq(pkgPath) as NativeWhisperBinding & { default?: NativeWhisperBinding };
    return loaded?.WhisperContext ? loaded : (loaded?.default ?? null);
}

/**
 * Resolve a Whisper model's real path, expanding Windows junctions and
 * symlinks so the native backends never see a non-ASCII or unresolved link
 * path. A path that cannot be resolved is returned as given.
 */
export function resolveWhisperModelPath(filePath: string): string {
    try {
        return fs.realpathSync.native(filePath);
    } catch {
        return filePath;
    }
}

async function defaultImportWhisperModule(): Promise<WhisperModuleExports> {
    return (await import('@fugood/whisper.node')) as unknown as WhisperModuleExports;
}

/**
 * Initialize a WhisperContext with GPU-first selection and safe automatic CPU
 * fallback.
 *
 * On Windows, attempts `@fugood/node-whisper-win32-<arch>-vulkan` first. If
 * `vulkan-1.dll` is absent (dlopen failure), the package is not installed, or
 * Vulkan context creation throws, cleanly falls back to the CPU binding
 * (`@fugood/node-whisper-win32-<arch>`) with `useGpu: false` without getting
 * stuck on `@fugood/whisper.node`'s unkeyed `moduleCache`.
 */
export async function initWhisperWithFallback(options: WhisperInitOptions, deps: WhisperLoaderDeps = {}): Promise<WhisperInitResult> {
    // whisper.cpp's Windows Vulkan backend opens the model by its ANSI path
    // and fails on a non-ASCII one, such as a Chinese user name, or an
    // unresolved junction to an English folder (GitHub: 534376585-cong).
    // Resolve the real path first so every backend opens the file it names.
    options = { ...options, filePath: resolveWhisperModelPath(options.filePath) };
    const platform = deps.platform ?? process.platform;
    const arch = deps.arch ?? process.arch;
    const env = deps.env ?? process.env;
    const loadPlatformBinding = deps.loadPlatformBinding ?? defaultLoadPlatformBinding;
    const importWhisperModule = deps.importWhisperModule ?? defaultImportWhisperModule;
    const logger = deps.logger ?? console;

    const wantGpu = options.useGpu !== false && !isCpuForced(env);
    const variants: WhisperVariant[] = wantGpu ? getWhisperVariants(platform, env) : ['default'];

    let triedNonDefault = false;

    // 1. Try GPU accelerator variants first (e.g. 'vulkan' on Windows).
    for (const variant of variants) {
        if (variant === 'default') continue;
        triedNonDefault = true;
        const pkgName = getWhisperPlatformPackageName(variant, platform, arch);
        let binding: NativeWhisperBinding | null = null;
        try {
            binding = await loadPlatformBinding(pkgName);
        } catch (err) {
            logger.warn(`[Whisper] Failed to load ${pkgName} (${errorMessage(err)}), falling back to CPU`);
            continue;
        }
        if (!binding?.WhisperContext) {
            logger.log(`[Whisper] ${pkgName} not installed, falling back to default backend`);
            continue;
        }
        try {
            const context = await new binding.WhisperContext({ filePath: options.filePath, useGpu: true });
            logger.log(`[Whisper] Initialized with variant=${variant} useGpu=true`);
            return { context, variant, useGpu: true };
        } catch (err) {
            logger.warn(`[Whisper] Failed to initialize ${pkgName} context (${errorMessage(err)}), falling back to CPU`);
        }
    }

    // 2. Try default platform binding directly (avoids whisper.node's moduleCache).
    // On Windows after Vulkan fallback, the default binding is CPU-only so skip GPU probing.
    const defaultUseGpu = wantGpu && !(platform === 'win32' && triedNonDefault);
    const defaultPkgName = getWhisperPlatformPackageName('default', platform, arch);
    let defaultBinding: NativeWhisperBinding | null = null;
    let defaultLoadError: unknown = null;
    try {
        defaultBinding = await loadPlatformBinding(defaultPkgName);
    } catch (err) {
        defaultLoadError = err;
    }

    if (defaultBinding?.WhisperContext) {
        try {
            const context = await new defaultBinding.WhisperContext({
                filePath: options.filePath,
                useGpu: defaultUseGpu,
            });
            logger.log(`[Whisper] Initialized with variant=default useGpu=${defaultUseGpu}`);
            return { context, variant: 'default', useGpu: defaultUseGpu };
        } catch (err) {
            if (!defaultUseGpu) throw err;
            logger.warn(`[Whisper] GPU init failed on default backend (${errorMessage(err)}), retrying with CPU`);
            const context = await new defaultBinding.WhisperContext({
                filePath: options.filePath,
                useGpu: false,
            });
            logger.log('[Whisper] Initialized with variant=default useGpu=false');
            return { context, variant: 'default', useGpu: false };
        }
    }

    // 3. Fallback to @fugood/whisper.node wrapper (local builds, custom installs, or mocks).
    let whisperModule: WhisperModuleExports;
    try {
        whisperModule = await importWhisperModule();
    } catch (err) {
        const reason = defaultLoadError ? `${errorMessage(defaultLoadError)}; ${errorMessage(err)}` : errorMessage(err);
        throw new Error(`${WHISPER_MODULE_LOAD_FAILED}: ${reason}`);
    }

    const initWhisper = whisperModule.initWhisper || whisperModule.default?.initWhisper;
    if (!initWhisper) {
        throw new Error(`${WHISPER_MODULE_LOAD_FAILED}: initWhisper function not found in whisper module`);
    }

    // If direct platform binding threw a dlopen error and we fell through, wrap load errors consistently.
    if (defaultLoadError) {
        try {
            const context = await initWhisper({ filePath: options.filePath, useGpu: defaultUseGpu }, 'default');
            return { context, variant: 'default', useGpu: defaultUseGpu };
        } catch (err) {
            throw new Error(`${WHISPER_MODULE_LOAD_FAILED}: ${errorMessage(defaultLoadError)}; ${errorMessage(err)}`);
        }
    }

    const firstVariant: WhisperVariant = wantGpu && variants[0] === 'vulkan' ? 'vulkan' : 'default';
    try {
        const context = await initWhisper({ filePath: options.filePath, useGpu: wantGpu }, firstVariant);
        return { context, variant: firstVariant, useGpu: wantGpu };
    } catch (err) {
        if (!wantGpu) throw err;
        logger.warn(`[Whisper] Init failed for variant=${firstVariant} (${errorMessage(err)}), retrying on CPU`);
        const context = await initWhisper({ filePath: options.filePath, useGpu: false }, 'default');
        return { context, variant: 'default', useGpu: false };
    }
}
