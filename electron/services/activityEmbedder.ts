/**
 * Activity Embedder
 *
 * Backfills embeddings for OCR frames so we can do semantic search across
 * activity sessions. Uses the local (@huggingface/transformers) embedding
 * service so we don't pay per-frame API fees.
 */

import { localEmbeddingService, AVAILABLE_LOCAL_MODELS } from '../local-embedding-service';
import type { ActivityStore, ActivityOcrFrameRow } from './activityStore';
import { pickRelevant, RELEVANCE_READ, RELEVANCE_SAMPLE } from './activityRelevance';

export interface EmbedderConfig {
    checkIntervalMs: number;
    batchSize: number;
    maxPerRun: number;
    modelId: string;
}

export const DEFAULT_EMBEDDER_CONFIG: EmbedderConfig = {
    checkIntervalMs: 5 * 60_000,
    batchSize: 4,
    maxPerRun: 32,
    // Default to multilingual model so Chinese / Japanese OCR is covered.
    modelId: 'multilingual-e5-small',
};

/** Re-check interval when a run is deferred because the user is actively using the app. */
const BUSY_RETRY_MS = 30_000;

// Contract tests: a pass every few ms, and a deterministic stand-in for the
// local model (nothing downloaded or loaded).
const testIntervalMs = () => Number(process.env.ALMA_TEST_ACTIVITY_EMBED_INTERVAL_MS) || 0;
const fakeModel = () => process.env.ALMA_TEST_LOCAL_EMBEDDING === 'fake';
function fakeEmbedding(text: string): number[] {
    const v: number[] = new Array(16).fill(0);
    const s = text.toLowerCase();
    for (let i = 0; i < s.length; i++) v[s.charCodeAt(i) % 16] += 1;
    const n = Math.sqrt(v.reduce((a, x) => a + x * x, 0)) || 1;
    return v.map(x => x / n);
}
const embed = (text: string, modelId: string): Promise<number[]> =>
    fakeModel() ? Promise.resolve(fakeEmbedding(text)) : localEmbeddingService.generateEmbedding(text, modelId);

interface NormalizedOcrIndex {
    dim: number;
    count: number;
    maxCreatedAt: number;
    revision: number;
    size: number;
    ids: string[];
    createdAt: Float64Array;
    /** Row-major L2-normalized vectors: length === size * dim. */
    vectors: Float32Array;
}

const OCR_SEARCH_MAX_CANDIDATES = 5000;

export class ActivityEmbedder {
    private timer: NodeJS.Timeout | null = null;
    private stopped = true;
    private running = false;
    private loaded = false;
    private vecIndex: NormalizedOcrIndex | null = null;

    constructor(
        private readonly store: ActivityStore,
        private readonly config: EmbedderConfig = DEFAULT_EMBEDDER_CONFIG,
        /** Optional: returns true while the user is actively interacting, so we
         *  defer model load + inference to keep the UI smooth. */
        private readonly isUserActive?: () => boolean
    ) {}

    start(): void {
        if (this.timer) return;
        // G24: the Go server keeps the schedule and runs a pass here only
        // when this process is up anyway (embed-pass), or before a search
        // (drain).
        if (process.env.ALMA_GO_ACTIVITY_RECORDER === '1') return;
        this.stopped = false;
        // First pass after a longer warmup so we do not load a local model while
        // the app is still opening or while the recorder is compiling helpers.
        this.scheduleNext(testIntervalMs() || Math.max(this.config.checkIntervalMs, 5 * 60_000));
    }

    /** G24: passes until no frame is left to embed (or a pass embeds none). */
    async drain(): Promise<{ embedded: number }> {
        let embedded = 0;
        for (;;) {
            while (this.running) await new Promise(r => setTimeout(r, 50));
            const pass = await this.runOnce();
            embedded += pass.embedded;
            if (pass.embedded === 0) return { embedded };
        }
    }

    stop(): void {
        this.stopped = true;
        this.vecIndex = null;
        if (this.timer) {
            clearTimeout(this.timer);
            this.timer = null;
        }
    }

    isModelLoaded(): boolean {
        // The service unloads idle models, so ask it rather than trusting the flag.
        return this.loaded && (fakeModel() || localEmbeddingService.isReady());
    }

    getModelInfo() {
        return AVAILABLE_LOCAL_MODELS.find(m => m.id === this.config.modelId) ?? null;
    }

    async runOnce(): Promise<{ embedded: number }> {
        if (this.running) return { embedded: 0 };
        this.running = true;
        let embedded = 0;
        try {
            const pending = this.store.listOcrPendingEmbedding(this.config.maxPerRun);
            if (pending.length === 0) return { embedded: 0 };
            await this.ensureModel();

            for (let i = 0; i < pending.length; i += this.config.batchSize) {
                const batch = pending.slice(i, i + this.config.batchSize);
                for (const frame of batch) {
                    try {
                        const vec = await embed(frame.text, this.config.modelId);
                        if (!vec || vec.length === 0) continue;
                        this.store.updateOcrEmbedding(frame.id, new Float32Array(vec), this.config.modelId);
                        embedded++;
                    } catch (err) {
                        // If a single frame fails, log and continue — often a transient tokenizer issue
                        console.error('[ActivityEmbedder] frame embedding failed:', frame.id, err);
                    }
                }
                // Yield between batches so local embedding backfill never owns
                // the main process for an extended stretch.
                await new Promise(r => setTimeout(r, 250));
            }
            if (embedded) {
                this.vecIndex = null;
                console.log(`[ActivityEmbedder] embedded=${embedded} frames (model=${this.config.modelId})`);
            }
        } finally {
            this.running = false;
        }
        return { embedded };
    }

    private scheduleNext(delayMs: number): void {
        this.timer = setTimeout(async () => {
            this.timer = null;
            if (this.stopped) return;
            // Defer while the user is actively interacting — embedding backfill
            // (esp. the first model load) must not compete with active use.
            if (this.isUserActive?.()) {
                this.scheduleNext(BUSY_RETRY_MS);
                return;
            }
            try {
                await this.runOnce();
            } catch (err) {
                console.error('[ActivityEmbedder] periodic error:', err);
            } finally {
                if (!this.stopped) this.scheduleNext(testIntervalMs() || this.config.checkIntervalMs);
            }
        }, delayMs);
    }

    private async ensureModel(): Promise<void> {
        // Always ask the service: it may have unloaded the model while idle,
        // and a resident model makes this a cheap LRU touch.
        try {
            if (fakeModel()) {
                this.loaded = true;
                return;
            }
            await localEmbeddingService.loadModel(this.config.modelId);
            this.loaded = true;
        } catch (err) {
            console.error('[ActivityEmbedder] model load failed:', err);
            throw err;
        }
    }

    private getNormalizedIndex(dim: number): NormalizedOcrIndex | null {
        if (process.env.ALMA_NO_OCR_EMBED_CACHE === '1') return null;
        if (typeof this.store.getOcrEmbeddingWatermark !== 'function') return null;
        const wm = this.store.getOcrEmbeddingWatermark();
        const cur = this.vecIndex;
        if (cur && cur.dim === dim && cur.count === wm.count && cur.maxCreatedAt === wm.maxCreatedAt && cur.revision === wm.revision) {
            return cur;
        }
        const candidates = this.store.listOcrEmbeddingsForSearch(OCR_SEARCH_MAX_CANDIDATES, null);
        let size = 0;
        for (let i = 0; i < candidates.length; i++) {
            if (candidates[i].embedding.length === dim) size++;
        }
        const ids = new Array<string>(size);
        const createdAt = new Float64Array(size);
        const vectors = new Float32Array(size * dim);
        let row = 0;
        for (let i = 0; i < candidates.length; i++) {
            const c = candidates[i];
            const src = c.embedding;
            if (src.length !== dim) continue;
            let nb = 0;
            for (let j = 0; j < dim; j++) nb += src[j] * src[j];
            const mag = Math.sqrt(nb);
            const off = row * dim;
            if (mag > 0 && Number.isFinite(mag)) {
                const inv = 1 / mag;
                for (let j = 0; j < dim; j++) vectors[off + j] = src[j] * inv;
            }
            ids[row] = c.id;
            createdAt[row] = c.createdAt;
            row++;
        }
        const next: NormalizedOcrIndex = {
            dim,
            count: wm.count,
            maxCreatedAt: wm.maxCreatedAt,
            revision: wm.revision,
            size,
            ids,
            createdAt,
            vectors,
        };
        this.vecIndex = next;
        return next;
    }

    async search(query: string, limit: number, sinceMs: number | null = null): Promise<Array<{ frame: ActivityOcrFrameRow; score: number }>> {
        return this.scan(query, Math.min(Math.max(limit, 1), 100), sinceMs);
    }

    /** The frames since sinceMs that the message is about, best first. */
    async searchAbout(message: string, sinceMs: number): Promise<Array<{ frame: ActivityOcrFrameRow; score: number }>> {
        const seen = { ids: [] as string[], scores: [] as number[] };
        const best = await this.scan(message, RELEVANCE_READ, sinceMs, seen);
        const picked = pickRelevant(
            message,
            best.map(m => ({ ...m, text: m.frame.text ?? '' })),
            seen.scores,
            () => {
                const step = Math.max(1, Math.ceil(seen.ids.length / RELEVANCE_SAMPLE));
                const ids = seen.ids.filter((_, i) => i % step === 0);
                return [...this.store.getOcrFramesByIds(ids).values()].map(f => f.text ?? '');
            }
        );
        return picked.map(({ frame, score }) => ({ frame, score }));
    }

    private async scan(
        query: string,
        topK: number,
        sinceMs: number | null,
        seen?: { ids: string[]; scores: number[] }
    ): Promise<Array<{ frame: ActivityOcrFrameRow; score: number }>> {
        if (!query.trim()) return [];
        await this.ensureModel();
        const queryVec = await embed(query, this.config.modelId);
        const dim = queryVec.length;
        const q = new Float32Array(dim);
        let qNorm = 0;
        for (let i = 0; i < dim; i++) {
            const v = queryVec[i];
            q[i] = v;
            qNorm += v * v;
        }
        const qMag = Math.sqrt(qNorm);
        if (qMag === 0 || !Number.isFinite(qMag)) return [];

        const topIds = new Array<string>(topK);
        const topScores = new Float64Array(topK);
        let kept = 0;
        const pushTop = (id: string, s: number) => {
            if (!Number.isFinite(s)) return;
            if (seen) {
                seen.ids.push(id);
                seen.scores.push(s);
            }
            if (kept === topK && s <= topScores[topK - 1]) return;
            let pos = kept < topK ? kept++ : topK - 1;
            while (pos > 0 && s > topScores[pos - 1]) {
                topScores[pos] = topScores[pos - 1];
                topIds[pos] = topIds[pos - 1];
                pos--;
            }
            topScores[pos] = s;
            topIds[pos] = id;
        };

        const idx = this.getNormalizedIndex(dim);
        if (idx) {
            const invQ = 1 / qMag;
            for (let i = 0; i < dim; i++) q[i] *= invQ;
            const vecs = idx.vectors;
            const ts = idx.createdAt;
            const ids = idx.ids;
            const d4 = dim & ~3;
            for (let r = 0; r < idx.size; r++) {
                // Index rows are sorted by created_at DESC: stop as soon as we cross sinceMs.
                if (sinceMs != null && ts[r] < sinceMs) break;
                const off = r * dim;
                let s0 = 0;
                let s1 = 0;
                let s2 = 0;
                let s3 = 0;
                for (let j = 0; j < d4; j += 4) {
                    s0 += q[j] * vecs[off + j];
                    s1 += q[j + 1] * vecs[off + j + 1];
                    s2 += q[j + 2] * vecs[off + j + 2];
                    s3 += q[j + 3] * vecs[off + j + 3];
                }
                let dot = s0 + s1 + s2 + s3;
                for (let j = d4; j < dim; j++) dot += q[j] * vecs[off + j];
                pushTop(ids[r], dot);
            }
        } else {
            // Fallback (cache disabled via ALMA_NO_OCR_EMBED_CACHE=1 or minimal mock store).
            const candidates = this.store.listOcrEmbeddingsForSearch(OCR_SEARCH_MAX_CANDIDATES, sinceMs);
            for (const f of candidates) {
                if (f.embedding.length !== dim) continue;
                pushTop(f.id, cosineSimilarityWithNormA(q, qMag, f.embedding));
            }
        }

        if (kept === 0) return [];
        const winIds = topIds.slice(0, kept);
        const byId = this.store.getOcrFramesByIds(winIds);
        const results: Array<{ frame: ActivityOcrFrameRow; score: number }> = [];
        for (let i = 0; i < kept; i++) {
            const frame = byId.get(winIds[i]);
            if (frame) results.push({ frame, score: topScores[i] });
        }
        return results;
    }
}

function cosineSimilarityWithNormA(a: Float32Array, normA: number, b: Float32Array): number {
    let dot = 0;
    let nb = 0;
    for (let i = 0; i < a.length; i++) {
        dot += a[i] * b[i];
        nb += b[i] * b[i];
    }
    const denom = normA * Math.sqrt(nb);
    if (denom === 0) return 0;
    return dot / denom;
}
