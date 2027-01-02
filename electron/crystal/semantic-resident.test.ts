import type { AddressInfo } from 'node:net';
import express from 'express';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';

const db = vi.hoisted(() => ({ crystalAddMaterial: vi.fn(() => true), crystalPut: vi.fn() }));
vi.mock('../database-sqlite', () => ({ databaseService: db }));
vi.mock('../headless/electron-shim', () => ({ app: { getPath: () => '/tmp/alma-crystal-embed-test' } }));

const pipelines = vi.hoisted(() => ({ calls: [] as string[], embedded: [] as { model: string; text: string }[] }));
vi.mock('@huggingface/transformers', () => ({
    env: {},
    pipeline: async (_task: string, model: string) => {
        pipelines.calls.push(model);
        const fn = async (text: string) => {
            pipelines.embedded.push({ model, text });
            return { data: new Float32Array([1, 0]) };
        };
        return Object.assign(fn, { dispose: async () => {} });
    },
}));

const { LocalEmbeddingService, localEmbeddingService } = await import('../local-embedding-service');
const { scanSeedsSemantically } = await import('./service');
const { registerCrystalGoBridge } = await import('./goBridge');
type CrystalRow = import('../database-sqlite').CrystalRow;

const E5 = 'Xenova/multilingual-e5-small';
const MINILM = 'Xenova/all-MiniLM-L6-v2';
const multi = 'Xenova/paraphrase-multilingual-MiniLM-L12-v2';

let svc: InstanceType<typeof LocalEmbeddingService>;
let server: import('node:http').Server;
let base = '';

// Route the singleton used by the scanner to a fresh in-process service.
const singleton = localEmbeddingService as unknown as Record<string, unknown>;
const methods = ['isReady', 'loadModel', 'generateEmbedding', 'residentModelId', 'generateResidentEmbedding'] as const;

function seed(id: string): CrystalRow {
    return {
        id,
        origin: 'seed',
        stage: 'candidate',
        name: '小飞机',
        type: null,
        checklist: '{}',
        notified: 0,
        dormant: 0,
        slot: 1,
        term_id: null,
        created_at: '',
        updated_at: '',
        formal_at: null,
    } as CrystalRow;
}
const occ = { threadId: 't1', anchorId: 'a1', day: '2027-01-01' };
const scan = (id: string) => scanSeedsSemantically([seed(id)], '那个飞行器的进度怎么样了', occ, () => {});
const bridge = async (body: Record<string, unknown>) =>
    (
        await fetch(base + '/__alma_go/crystal', {
            method: 'POST',
            headers: { 'content-type': 'application/json' },
            body: JSON.stringify({ op: 'embed-local', ...body }),
        })
    ).json();

beforeAll(async () => {
    const app = express();
    app.use(express.json());
    registerCrystalGoBridge(app, () => true, {
        getThread: () => null,
        anchorProcessed: () => false,
        smallText: () => null,
        embedder: localEmbeddingService,
    });
    server = app.listen(0, '127.0.0.1');
    await new Promise(r => server.once('listening', r));
    base = 'http://127.0.0.1:' + (server.address() as AddressInfo).port;
});
afterAll(() => server.close());

beforeEach(() => {
    vi.spyOn(console, 'log').mockImplementation(() => {});
    pipelines.calls.length = 0;
    pipelines.embedded.length = 0;
    db.crystalAddMaterial.mockClear();
    svc = new LocalEmbeddingService({ inProcess: true });
    for (const m of methods) {
        const target = svc as unknown as Record<string, (...args: unknown[]) => unknown>;
        if (typeof target[m] === 'function') singleton[m] = (...args: unknown[]) => target[m](...args);
    }
});
afterEach(() => {
    for (const m of methods) delete singleton[m];
    vi.restoreAllMocks();
});

describe('Crystal semantic scan uses the resident embedding model', () => {
    it('scans with the resident multilingual model without loading the default model', async () => {
        await svc.loadModel('multilingual-e5-small');
        await scan('direct');
        expect(pipelines.calls).toEqual([E5]);
        expect(pipelines.embedded.map(x => x.model)).toEqual([E5, E5]);
        expect(db.crystalAddMaterial).toHaveBeenCalledTimes(1);
    });

    it('recomputes cached seed vectors when the resident model changes', async () => {
        await svc.loadModel('multilingual-e5-small');
        await scan('switch');
        await scan('switch');
        expect(pipelines.embedded.filter(x => x.text === '小飞机')).toEqual([{ model: E5, text: '小飞机' }]);

        svc.releaseForDelete(E5);
        await svc.loadModel('paraphrase-multilingual-MiniLM-L12-v2');
        await scan('switch');
        expect(pipelines.embedded.filter(x => x.text === '小飞机')).toEqual([
            { model: E5, text: '小飞机' },
            { model: multi, text: '小飞机' },
        ]);
        expect(pipelines.calls).not.toContain(MINILM);
    });

    it('embeds Go bridge requests with the resident model', async () => {
        await svc.loadModel('multilingual-e5-small');
        expect(await bridge({ texts: ['飞行器进度'] })).toEqual({ ready: true, vectors: [[1, 0]], model: E5 });
        expect(pipelines.calls).toEqual([E5]);
    });

    it('does not load or download a model when none is resident', async () => {
        await scan('none');
        expect(await bridge({ texts: ['飞行器进度'] })).toEqual({ ready: false });
        expect(await bridge({ texts: ['飞行器进度'], goReady: true })).toEqual({ ready: false });
        expect(db.crystalAddMaterial).not.toHaveBeenCalled();
        expect(pipelines.calls).toEqual([]);

        await svc.loadModel('multilingual-e5-small');
        expect(await bridge({ texts: ['飞行器进度'], model: MINILM })).toEqual({ ready: true, vectors: [null], model: MINILM });
        expect(pipelines.calls).toEqual([E5]);
    });
});
