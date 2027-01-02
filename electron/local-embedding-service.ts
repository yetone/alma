import { app } from './headless/electron-shim';
import path from 'node:path';
import fs from 'node:fs';
import os from 'node:os';
import { performance } from 'node:perf_hooks';
import { fileURLToPath } from 'node:url';
import { Worker } from 'node:worker_threads';
import { isPathWithin } from './pathContainment';

/**
 * Metadata for a curated local embedding model.
 */
export interface LocalModelInfo {
    id: string;
    name: string;
    huggingfaceId: string;
    dimensions: number;
    sizeLabel: string;
    description: string;
}

/**
 * Curated list of local embedding models available for download.
 * All models are ONNX-exported and tested with @huggingface/transformers.
 */
export const AVAILABLE_LOCAL_MODELS: LocalModelInfo[] = [
    {
        id: 'all-MiniLM-L6-v2',
        name: 'MiniLM L6 v2',
        huggingfaceId: 'Xenova/all-MiniLM-L6-v2',
        dimensions: 384,
        sizeLabel: '~23 MB',
        description: 'Fast and lightweight. Good for general use.',
    },
    {
        id: 'bge-small-en-v1.5',
        name: 'BGE Small EN v1.5',
        huggingfaceId: 'Xenova/bge-small-en-v1.5',
        dimensions: 384,
        sizeLabel: '~33 MB',
        description: 'High quality English embeddings.',
    },
    {
        id: 'multilingual-e5-small',
        name: 'Multilingual E5 Small',
        huggingfaceId: 'Xenova/multilingual-e5-small',
        dimensions: 384,
        sizeLabel: '~118 MB',
        description: 'Multilingual support (100+ languages).',
    },
    {
        id: 'paraphrase-multilingual-MiniLM-L12-v2',
        name: 'Paraphrase Multilingual MiniLM',
        huggingfaceId: 'Xenova/paraphrase-multilingual-MiniLM-L12-v2',
        dimensions: 384,
        sizeLabel: '~118 MB',
        description: 'Good multilingual semantic similarity.',
    },
];

export interface DownloadProgress {
    status: 'idle' | 'downloading' | 'loading' | 'ready' | 'error';
    modelId: string | null;
    progress: number;
    file?: string;
    error?: string;
    /** Total bytes loaded across all files */
    loadedBytes?: number;
    /** Total bytes expected across all files */
    totalBytes?: number;
    /** Current download speed in bytes per second */
    speed?: number;
}

type ProgressListener = (progress: DownloadProgress) => void;

interface ProgressInfo {
    status?: string;
    file?: string;
    loaded?: number;
    total?: number;
}

/** Where pipelines run: a worker_thread, or (fallback) the main thread. */
interface EmbeddingBackend {
    load(hfId: string, cacheDir: string, onProgress: (info: ProgressInfo) => void): Promise<void>;
    embed(hfId: string, text: string): Promise<Float32Array>;
    unload(hfId: string): Promise<void>;
    /** Called when nothing is resident, so the backend can release what it holds. */
    idle(): void;
}

/** Error prefix embedding.worker.ts uses when @huggingface/transformers cannot load there. */
const MODULE_LOAD_FAILED = 'EMBEDDING_MODULE_LOAD_FAILED';

/**
 * Whether a model load failed because the embedding runtime itself
 * (@huggingface/transformers, onnxruntime-node, sharp) is missing or does not
 * load in this build, as opposed to the model failing to download.
 */
export function isEmbeddingRuntimeError(err: unknown): boolean {
    const code = (err as { code?: unknown } | null)?.code;
    if (code === 'ERR_MODULE_NOT_FOUND' || code === 'MODULE_NOT_FOUND') return true;
    const message = err instanceof Error ? err.message : String(err);
    return (
        message.startsWith(MODULE_LOAD_FAILED) ||
        /Cannot find (?:package|module) ['"]?(?:@huggingface\/transformers|onnxruntime-node|onnxruntime-common|sharp)\b/.test(message) ||
        /Could not load the "sharp" module|onnxruntime_binding\.node/.test(message)
    );
}

/** Error code of a model load refused because this OS cannot run the runtime. */
export const EMBEDDING_UNSUPPORTED_OS = 'EMBEDDING_UNSUPPORTED_OS';

/**
 * Why local embedding models cannot run on this machine, or null when they
 * can. onnxruntime-node's macOS binaries need macOS 13.3 (Darwin 22.4),
 * and Alma also runs on macOS 12: loading the binding there would fail with
 * an opaque dyld error, so the load is refused with this instead.
 */
export function localEmbeddingUnsupportedReason(release: string = os.release()): string | null {
    if (process.platform !== 'darwin') return null;
    const [major, minor] = release.split('.').map(n => Number.parseInt(n, 10));
    if (!Number.isFinite(major)) return null;
    if (major < 22 || (major === 22 && (minor ?? 0) < 4)) {
        return 'Local embedding models need macOS 13.3 or later.';
    }
    return null;
}

class WorkerBackend implements EmbeddingBackend {
    private worker: Worker | null = null;
    private nextId = 1;
    private pending = new Map<number, { resolve: (value: unknown) => void; reject: (error: Error) => void; onProgress?: (info: ProgressInfo) => void }>();

    private ensureWorker(): Worker {
        if (this.worker) return this.worker;
        // Emitted next to the main bundle (electron.vite.config.ts); the main
        // bundle is ESM, so resolve from import.meta.url.
        const workerPath = path.join(path.dirname(fileURLToPath(import.meta.url)), 'embedding.worker.js');
        const worker = new Worker(workerPath);
        worker.on('message', (msg: { type: 'progress' | 'result'; id: number; ok?: boolean; value?: unknown; error?: string; info?: ProgressInfo }) => {
            const entry = this.pending.get(msg.id);
            if (!entry) return;
            if (msg.type === 'progress') {
                if (msg.info) entry.onProgress?.(msg.info);
                return;
            }
            this.pending.delete(msg.id);
            if (msg.ok) entry.resolve(msg.value);
            else entry.reject(new Error(msg.error || 'embedding worker request failed'));
        });
        const failAll = (error: Error) => {
            if (this.worker === worker) this.worker = null;
            for (const [, entry] of this.pending) entry.reject(error);
            this.pending.clear();
        };
        worker.on('error', err => failAll(err instanceof Error ? err : new Error(String(err))));
        worker.on('exit', () => failAll(new Error('embedding worker exited')));
        // An idle worker must never keep the app from quitting.
        worker.unref();
        this.worker = worker;
        return worker;
    }

    private request<T>(message: Record<string, unknown>, onProgress?: (info: ProgressInfo) => void): Promise<T> {
        const worker = this.ensureWorker();
        const id = this.nextId++;
        return new Promise<T>((resolve, reject) => {
            this.pending.set(id, { resolve: value => resolve(value as T), reject, onProgress });
            worker.postMessage({ ...message, id });
        });
    }

    async load(hfId: string, cacheDir: string, onProgress: (info: ProgressInfo) => void): Promise<void> {
        // The worker's fetch doesn't share this thread's proxy routing (network.ts).
        const network = await import('./network').then(m => m.workerNetworkFor('https://huggingface.co/')).catch(() => undefined);
        return this.request<void>({ type: 'load', hfId, cacheDir, network }, onProgress);
    }

    embed(hfId: string, text: string): Promise<Float32Array> {
        return this.request<Float32Array>({ type: 'embed', hfId, text });
    }

    unload(hfId: string): Promise<void> {
        if (!this.worker) return Promise.resolve();
        return this.request<void>({ type: 'unload', hfId });
    }

    idle(): void {
        // Ending the worker returns the whole ONNX runtime and the tokenizer
        // heap to the OS. Not on Linux: there sharp's libvips (loaded by
        // transformers) must stay mapped until the process exits.
        if (process.platform === 'linux' || !this.worker || this.pending.size > 0) return;
        const worker = this.worker;
        this.worker = null;
        void worker.terminate().catch(() => {});
    }
}

class InProcessBackend implements EmbeddingBackend {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    private extractors = new Map<string, any>();

    async load(hfId: string, cacheDir: string, onProgress: (info: ProgressInfo) => void): Promise<void> {
        if (this.extractors.has(hfId)) return;
        // Dynamic import to avoid loading the heavy library at app startup
        const { pipeline, env } = await import('@huggingface/transformers');
        env.cacheDir = cacheDir;
        const extractor = await pipeline('feature-extraction', hfId, {
            // The 8-bit weights the list's sizes are for, as the worker loads (embedding.worker.ts).
            dtype: 'q8',
            // eslint-disable-next-line @typescript-eslint/no-explicit-any
            progress_callback: (info: any) => onProgress(info ?? {}),
        });
        this.extractors.set(hfId, extractor);
    }

    async embed(hfId: string, text: string): Promise<Float32Array> {
        const extractor = this.extractors.get(hfId);
        if (!extractor) throw new Error(`Embedding model not loaded: ${hfId}`);
        const output = await extractor(text, { pooling: 'mean', normalize: true });
        return output.data as Float32Array;
    }

    async unload(hfId: string): Promise<void> {
        const extractor = this.extractors.get(hfId);
        this.extractors.delete(hfId);
        await extractor?.dispose?.();
    }

    idle(): void {}
}

/** Memory (RAM available, MB) a model load needs: fp32 weights plus the ONNX session came to ~1 GiB. */
export const LOCAL_EMBEDDING_MIN_FREE_MB = 1200;

/**
 * Why a local model must not load now, or null. On Linux a load with too
 * little memory left is killed by the kernel's OOM killer, which takes the
 * whole server (and every thread it was running) with it: an alma-server on
 * a 1.7 GiB ECS without swap was killed three times in a row (Discord:
 * Lifesign). There the load fails with this instead, and the caller degrades.
 */
export function localEmbeddingMemoryShortfall(freeBytes: number = os.freemem(), platform: string = process.platform): string | null {
    if (platform !== 'linux') return null;
    const freeMb = Math.floor(freeBytes / (1024 * 1024));
    if (freeMb >= LOCAL_EMBEDDING_MIN_FREE_MB) return null;
    return `Not enough memory to load a local embedding model (${freeMb} MB available, ${LOCAL_EMBEDDING_MIN_FREE_MB} MB needed). Use a remote embedding provider instead.`;
}

/**
 * Service for managing and running local embedding models.
 * Uses @huggingface/transformers for downloading, caching, and inference,
 * inside a worker_thread (main-thread fallback if the worker cannot load it).
 */
export class LocalEmbeddingService {
    // Resident models keyed by HF id → last use, LRU-ordered (Map iteration
    // order). At most MAX_LOADED_MODELS stay loaded, so two subsystems using
    // different models (the activity embedder's multilingual-e5-small, the
    // memory service's configured model) do not rebuild a pipeline on every
    // alternation; evictions dispose the ONNX session explicitly.
    private resident = new Map<string, number>();
    private static readonly MAX_LOADED_MODELS = 2;
    // A resident model costs ~0.5–1 GB (weights are external memory). The
    // activity embedder uses it for a few seconds every few minutes, so keeping
    // it loaded forever pinned main-process rss at ~1.9–2.7 GB.
    private static readonly IDLE_UNLOAD_MS = 3 * 60_000;
    private idleTimer: NodeJS.Timeout | null = null;
    private backend: EmbeddingBackend;
    private lastUsedHfId: string | null = null;
    private cacheDir = '';
    private downloadProgress: DownloadProgress = { status: 'idle', modelId: null, progress: 0 };
    private listeners = new Set<ProgressListener>();
    private loadingPromises = new Map<string, Promise<void>>();

    /** `inProcess` skips the worker (tests, or callers already off the main thread). */
    constructor(options: { inProcess?: boolean } = {}) {
        this.backend = options.inProcess ? new InProcessBackend() : new WorkerBackend();
    }

    initialize(): void {
        this.cacheDir = path.join(app.getPath('userData'), 'embedding-models');
        fs.mkdirSync(this.cacheDir, { recursive: true });
        console.log(`[LocalEmbedding] Cache directory: ${this.cacheDir}`);
    }

    getCacheDir(): string {
        return this.cacheDir;
    }

    getProgress(): DownloadProgress {
        return { ...this.downloadProgress };
    }

    onProgress(listener: ProgressListener): () => void {
        this.listeners.add(listener);
        return () => this.listeners.delete(listener);
    }

    private updateProgress(update: Partial<DownloadProgress>): void {
        this.downloadProgress = { ...this.downloadProgress, ...update };
        for (const listener of this.listeners) {
            listener(this.downloadProgress);
        }
    }

    /**
     * Resolve a model ID (short or HuggingFace) to its info from the curated list.
     */
    resolveModel(idOrHfId: string): LocalModelInfo | undefined {
        return AVAILABLE_LOCAL_MODELS.find(m => m.id === idOrHfId || m.huggingfaceId === idOrHfId);
    }

    private touch(hfId: string): void {
        this.resident.delete(hfId);
        this.resident.set(hfId, Date.now());
        this.lastUsedHfId = hfId;
        this.scheduleIdleSweep();
    }

    private scheduleIdleSweep(delayMs = LocalEmbeddingService.IDLE_UNLOAD_MS): void {
        if (this.idleTimer) return;
        this.idleTimer = setTimeout(() => {
            this.idleTimer = null;
            void this.unloadIdleModels();
        }, delayMs);
        this.idleTimer.unref?.();
    }

    private async unloadIdleModels(): Promise<void> {
        const cutoff = Date.now() - LocalEmbeddingService.IDLE_UNLOAD_MS;
        for (const [hfId, lastUsedAt] of [...this.resident]) {
            if (lastUsedAt > cutoff || this.loadingPromises.has(hfId)) continue;
            await this.unloadResident(hfId, 'idle');
        }
        // Next sweep when the least recently used model expires, not a full
        // window later (that let a model stay loaded for up to twice the window).
        if (this.resident.size > 0)
            this.scheduleIdleSweep(Math.max(1_000, Math.min(...this.resident.values()) + LocalEmbeddingService.IDLE_UNLOAD_MS - Date.now()));
        // Progress stays 'ready': the model is still downloaded, and the next
        // use reloads it from disk without a download.
        else if (this.loadingPromises.size === 0) this.backend.idle();
    }

    private async unloadResident(hfId: string, why: string): Promise<void> {
        this.resident.delete(hfId);
        if (this.lastUsedHfId === hfId) this.lastUsedHfId = null;
        try {
            await this.backend.unload(hfId);
            console.log(`[LocalEmbedding] Unloaded model (${why}): ${hfId}`);
        } catch (err) {
            console.warn(`[LocalEmbedding] Failed to unload model ${hfId}:`, err);
        }
    }

    /**
     * Load a model into memory. Downloads if not cached.
     */
    async loadModel(modelIdOrHfId: string): Promise<void> {
        const info = this.resolveModel(modelIdOrHfId);
        const hfId = info?.huggingfaceId ?? modelIdOrHfId;

        const unsupported = localEmbeddingUnsupportedReason();
        if (unsupported) {
            throw Object.assign(new Error(unsupported), { code: EMBEDDING_UNSUPPORTED_OS });
        }

        // Already loaded — refresh LRU position.
        if (this.resident.has(hfId)) {
            this.touch(hfId);
            return;
        }

        // Deduplicate concurrent loads PER MODEL (one shared slot let two
        // different models load concurrently, doubling peak memory).
        let loading = this.loadingPromises.get(hfId);
        if (!loading) {
            loading = this._doLoadModel(hfId).finally(() => this.loadingPromises.delete(hfId));
            this.loadingPromises.set(hfId, loading);
        }
        await loading;
    }

    private async evictOverflow(): Promise<void> {
        while (this.resident.size > LocalEmbeddingService.MAX_LOADED_MODELS) {
            const oldestKey = this.resident.keys().next().value as string | undefined;
            if (!oldestKey) break;
            await this.unloadResident(oldestKey, 'evicted');
        }
    }

    private async loadWithFallback(hfId: string, onProgress: (info: ProgressInfo) => void): Promise<void> {
        const shortfall = localEmbeddingMemoryShortfall();
        if (shortfall) throw new Error(shortfall);
        try {
            await this.backend.load(hfId, this.cacheDir, onProgress);
        } catch (err) {
            const message = err instanceof Error ? err.message : String(err);
            const workerUnusable =
                this.backend instanceof WorkerBackend && (message.startsWith(MODULE_LOAD_FAILED) || /worker (exited|failed)|Cannot find module/i.test(message));
            if (!workerUnusable) throw err;
            console.warn(`[LocalEmbedding] Worker unavailable (${message}); loading models on the main thread`);
            this.backend = new InProcessBackend();
            this.resident.clear();
            await this.backend.load(hfId, this.cacheDir, onProgress);
        }
    }

    private async _doLoadModel(hfId: string): Promise<void> {
        this.updateProgress({ status: 'downloading', modelId: hfId, progress: 0, error: undefined });

        try {
            // Track per-file progress to compute overall progress and speed
            const fileLoaded = new Map<string, number>();
            const fileTotal = new Map<string, number>();
            const downloadStartTime = performance.now();
            let lastSpeedBytes = 0;
            let lastSpeedTime = downloadStartTime;
            let currentSpeed = 0;

            await this.loadWithFallback(hfId, info => {
                if (info.status === 'progress' && info.file) {
                    fileLoaded.set(info.file, info.loaded ?? 0);
                    fileTotal.set(info.file, info.total ?? 0);

                    const totalLoaded = [...fileLoaded.values()].reduce((a, b) => a + b, 0);
                    const totalSize = [...fileTotal.values()].reduce((a, b) => a + b, 0);
                    const pct = totalSize > 0 ? (totalLoaded / totalSize) * 100 : 0;

                    // Compute speed (update every 500ms to avoid flicker)
                    const now = performance.now();
                    if (now - lastSpeedTime >= 500) {
                        const deltaBytes = totalLoaded - lastSpeedBytes;
                        const deltaSec = (now - lastSpeedTime) / 1000;
                        if (deltaSec > 0) currentSpeed = deltaBytes / deltaSec;
                        lastSpeedBytes = totalLoaded;
                        lastSpeedTime = now;
                    }

                    this.updateProgress({
                        status: 'downloading',
                        progress: Math.round(pct),
                        file: info.file,
                        loadedBytes: totalLoaded,
                        totalBytes: totalSize,
                        speed: Math.round(currentSpeed),
                    });
                } else if (info.status === 'done') {
                    this.updateProgress({ status: 'loading', progress: 100, speed: undefined });
                }
            });

            this.touch(hfId);
            await this.evictOverflow();
            this.updateProgress({ status: 'ready', modelId: hfId, progress: 100 });
            console.log(`[LocalEmbedding] Model loaded: ${hfId} (${this.resident.size} resident)`);
        } catch (err: unknown) {
            const message = err instanceof Error ? err.message : String(err);
            this.updateProgress({ status: 'error', error: message });
            console.error(`[LocalEmbedding] Failed to load model ${hfId}:`, err);
            throw err;
        }
    }

    /**
     * Generate an embedding for the given text using the currently-loaded (or specified) model.
     * Automatically loads the model if needed.
     */
    async generateEmbedding(text: string, modelIdOrHfId?: string): Promise<number[]> {
        const info = modelIdOrHfId ? this.resolveModel(modelIdOrHfId) : null;
        const hfId = info?.huggingfaceId ?? modelIdOrHfId ?? AVAILABLE_LOCAL_MODELS[0].huggingfaceId;

        // Always route through loadModel: it refreshes the LRU position on a
        // cache hit (skipping it made hits invisible to eviction ordering).
        await this.loadModel(hfId);
        const data = await this.backend.embed(hfId, text);
        this.touch(hfId);
        return Array.from(data);
    }

    /**
     * Check if a model has been downloaded to the local cache.
     */
    isModelDownloaded(modelIdOrHfId: string): boolean {
        const info = this.resolveModel(modelIdOrHfId);
        const hfId = info?.huggingfaceId ?? modelIdOrHfId;

        // @huggingface/transformers caches models in directories named like "Xenova/all-MiniLM-L6-v2"
        // Try both directory naming conventions
        const directDir = path.join(this.cacheDir, hfId);
        const dashedDir = path.join(this.cacheDir, `models--${hfId.replace('/', '--')}`);

        return fs.existsSync(directDir) || fs.existsSync(dashedDir);
    }

    /**
     * Delete a downloaded model from the cache. Only models on the curated
     * list can be deleted: the id becomes a directory under the cache, and a
     * raw id (`..`, `a/../../x`) would otherwise reach a recursive rm outside
     * it. Returns false for an unknown id.
     */
    deleteModel(modelIdOrHfId: string): boolean {
        const info = this.resolveModel(modelIdOrHfId);
        if (!info || !this.cacheDir) return false;
        const hfId = info.huggingfaceId;

        this.releaseForDelete(hfId);

        const directDir = path.join(this.cacheDir, hfId);
        const dashedDir = path.join(this.cacheDir, `models--${hfId.replace('/', '--')}`);

        for (const dir of [directDir, dashedDir]) {
            if (!isPathWithin(this.cacheDir, dir) || path.resolve(dir) === path.resolve(this.cacheDir)) continue;
            if (fs.existsSync(dir)) {
                fs.rmSync(dir, { recursive: true, force: true });
                console.log(`[LocalEmbedding] Deleted model cache: ${dir}`);
            }
        }
        return true;
    }

    /**
     * Unload a model whose cache is about to be deleted (deleteModel, and the
     * Go server's delete, which removes the directories itself).
     */
    releaseForDelete(hfId: string): void {
        if (this.resident.has(hfId)) {
            void this.unloadResident(hfId, 'deleted');
            this.updateProgress({ status: 'idle', modelId: null, progress: 0 });
        }
    }

    /**
     * Start loading a model in the background and send its progress to
     * broadcast until it is ready or fails (POST /api/local-embeddings/download).
     */
    startDownload(modelId: string, broadcast: (progress: DownloadProgress) => void): void {
        this.loadModel(modelId).catch(err => {
            console.error(`[LocalEmbedding] Background download failed for ${modelId}:`, err);
        });
        const unsubscribe = this.onProgress(progress => {
            broadcast(progress);
            if (progress.status === 'ready' || progress.status === 'error') {
                unsubscribe();
            }
        });
    }

    /**
     * Return the curated model list with download status.
     */
    getAvailableModels(): (LocalModelInfo & { downloaded: boolean })[] {
        return AVAILABLE_LOCAL_MODELS.map(m => ({
            ...m,
            downloaded: this.isModelDownloaded(m.id),
        }));
    }

    getLoadedModelId(): string | null {
        return this.lastUsedHfId;
    }

    isReady(): boolean {
        return this.resident.size > 0;
    }

    /** The most recently used model that is still resident, if any. */
    residentModelId(): string | null {
        let latest: string | null = null;
        for (const id of this.resident.keys()) latest = id;
        return latest;
    }

    /**
     * Embed with a model only while it is resident. Never loads or downloads
     * a model (Crystal's passive semantic scan).
     */
    async generateResidentEmbedding(text: string, hfId: string): Promise<number[]> {
        if (!this.resident.has(hfId)) throw new Error('Local embedding model is not loaded');
        this.touch(hfId);
        const data = await this.backend.embed(hfId, text);
        if (this.resident.has(hfId)) this.touch(hfId);
        return Array.from(data);
    }
}

export const localEmbeddingService = new LocalEmbeddingService();
