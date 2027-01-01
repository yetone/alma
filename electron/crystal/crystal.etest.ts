import { describe, it, expect, beforeEach, vi } from 'vitest';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { databaseService, type DatabaseService } from '../database-sqlite';
import {
    activeSeeds,
    cancelCrystallization,
    confirmFormal,
    countContours,
    createBundle,
    createSeed,
    editChecklistField,
    normalizeTerm,
    recordTermOccurrences,
    scanSeedsForTurn,
    scanSeedsSemantically,
    setDismissed,
    setDormant,
    setSlot,
    setType,
    termId,
    validateCrystal,
    THRESHOLDS,
} from './service';
import { registerCrystalRoutes } from './api';
import { validateChecklist } from './checklists';
import { normalizeConfig, relatedCrystals, DEFAULT_CONFIG } from './service';

describe('crystal config', () => {
    it('clamps junk and keeps defaults', () => {
        const c = normalizeConfig({ contour: { count: 'x', turns: -5, spread: 999 }, dormantDays: 0 });
        expect(c.contour.count).toBe(DEFAULT_CONFIG.contour.count);
        expect(c.contour.turns).toBe(2);
        expect(c.contour.spread).toBe(50);
        expect(c.dormantDays).toBe(1);
        expect(c.passiveEnabled).toBe(true);
    });

    it('a nucleus can never be easier to reach than a contour', () => {
        const c = normalizeConfig({ contour: { count: 20, turns: 10, spread: 4 }, nucleus: { count: 3, turns: 3, spread: 1 } });
        expect(c.nucleus.count).toBe(20);
        expect(c.nucleus.turns).toBe(10);
        expect(c.nucleus.spread).toBe(4);
    });

    it('switches are explicit-off only', () => {
        expect(normalizeConfig({}).passiveEnabled).toBe(true);
        expect(normalizeConfig({ passiveEnabled: false }).passiveEnabled).toBe(false);
        expect(normalizeConfig({ semanticScanEnabled: false }).semanticScanEnabled).toBe(false);
    });
});

/**
 * 结晶 lifecycle invariants, against the real DB:
 * - Before nucleus: terms only, no crystal rows, contour stays anonymous.
 * - Dispersion gates (same-turn repeats count once; spread required).
 * - Nucleation assigns a candidate id and back-fills sources.
 * - Seeds occupy at most 3 hard slots; slots_full is a real error.
 * - The validator is mechanical; confirm re-validates server-side and is the
 *   only path to formal; the id survives the upgrade.
 */

// service.ts works against the exported singleton, so the tests do too:
// each case re-points the singleton at a fresh temp database.
let db: DatabaseService;
const noop = () => {};

beforeEach(async () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-crystal-etest-'));
    (databaseService as unknown as { dbPath: string }).dbPath = path.join(dir, 'test.db');
    await databaseService.initialize();
    db = databaseService;
});

const occ = (n: number, opts?: { thread?: string; day?: string }) => ({
    threadId: opts?.thread ?? `th${n % 2}`,
    anchorId: `anchor-${n}`,
    day: opts?.day ?? `2026-08-${String(10 + (n % 5)).padStart(2, '0')}`,
});

describe('normalizeTerm', () => {
    it('rejects generics, numbers, and out-of-range lengths', () => {
        expect(normalizeTerm('这个')).toBeNull();
        expect(normalizeTerm('thing')).toBeNull();
        expect(normalizeTerm('42')).toBeNull();
        expect(normalizeTerm('倒')).toBeNull();
        expect(normalizeTerm('“倒后镜”')).toBe('倒后镜');
        expect(normalizeTerm('  Alma  ')).toBe('alma');
    });
});

describe('passive path', () => {
    it('same-turn repeats count once; latent below contour gate', () => {
        recordTermOccurrences(['倒后镜', '倒后镜', '倒后镜'], occ(1), noop);
        const row = db.crystalGetTerm(termId('倒后镜'))!;
        expect(row.count).toBe(1);
        expect(row.status).toBe('latent');
        expect(db.crystalList()).toHaveLength(0);
    });

    it('contour then nucleus by dispersion; nucleus back-fills sources', () => {
        const events: string[] = [];
        const broadcast = (t: string) => events.push(t);
        for (let i = 1; i <= THRESHOLDS.nucleus.count; i++) {
            recordTermOccurrences(['结晶'], occ(i), broadcast);
        }
        const row = db.crystalGetTerm(termId('结晶'))!;
        expect(row.status).toBe('nucleus');
        expect(events).toContain('crystal_contour_changed');
        expect(events).toContain('crystal_nucleus_formed');
        const crystal = db.crystalGet(row.crystal_id!)!;
        expect(crystal.origin).toBe('nucleus');
        expect(crystal.stage).toBe('candidate');
        expect(crystal.name).toBe('结晶');
        // Retroactive sources: every recorded occurrence became a material.
        expect(db.crystalListMaterials(crystal.id).length).toBe(THRESHOLDS.nucleus.count);
    });

    it('no spread → no contour (dispersion gate, not raw count)', () => {
        for (let i = 1; i <= 6; i++) {
            recordTermOccurrences(['单线词'], { threadId: 'th-only', anchorId: `a${i}`, day: '2026-08-20' }, noop);
        }
        expect(db.crystalGetTerm(termId('单线词'))!.status).toBe('latent');
        expect(countContours()).toBe(0);
    });
});

describe('seeds and slots', () => {
    it('3 hard slots; 4th seed refuses with slots_full; unslot frees', () => {
        createSeed('方向甲', {});
        createSeed('方向乙', {});
        const c = createSeed('方向丙', {});
        expect(activeSeeds().map(s => s.slot)).toEqual([1, 2, 3]);
        expect(() => createSeed('方向丁', {})).toThrowError(/slots_full/);
        setSlot(c.id, null); // 收回背包
        expect(db.crystalGet(c.id)!.dormant).toBe(1);
        const d = createSeed('方向丁', {});
        expect(d.slot).toBe(3);
    });

    it('slotted-seed lexical scan attaches material once per turn', () => {
        const seed = createSeed('小飞机', { threadId: 't1' });
        scanSeedsForTurn('今天又聊到了小飞机的进展', { threadId: 't1', anchorId: 'a1', day: '2026-08-20' }, noop);
        scanSeedsForTurn('今天又聊到了小飞机的进展', { threadId: 't1', anchorId: 'a1', day: '2026-08-20' }, noop);
        scanSeedsForTurn('这条不相关', { threadId: 't1', anchorId: 'a2', day: '2026-08-20' }, noop);
        expect(db.crystalListMaterials(seed.id)).toHaveLength(1);
    });

    it('lexical scan returns the seeds it missed (semantic pass candidates)', () => {
        const hit = createSeed('小飞机', { threadId: 't1' });
        const miss = createSeed('别的方向', { threadId: 't1' });
        const missed = scanSeedsForTurn('小飞机今天怎么样', { threadId: 't1', anchorId: 'a1', day: '2026-08-20' }, noop);
        expect(missed.map(s => s.id)).toEqual([miss.id]);
        expect(db.crystalListMaterials(hit.id)).toHaveLength(1);
        expect(db.crystalListMaterials(miss.id)).toHaveLength(0);
    });

    it('semantic pass is a no-op when no embedding model is loaded (never downloads)', async () => {
        const seed = createSeed('观察方向', { threadId: 't1' });
        await scanSeedsSemantically([seed], '一段完全不含关键词的正常句子内容', { threadId: 't1', anchorId: 'a9', day: '2026-08-20' }, noop);
        expect(db.crystalListMaterials(seed.id)).toHaveLength(0);
    });

    it('dormant seeds are never scanned', () => {
        const seed = createSeed('休眠方向', { threadId: 't1' });
        setSlot(seed.id, null); // → backpack
        const missed = scanSeedsForTurn('休眠方向又被提到了', { threadId: 't1', anchorId: 'a1', day: '2026-08-20' }, noop);
        expect(missed).toHaveLength(0);
        expect(db.crystalListMaterials(seed.id)).toHaveLength(0);
    });

    it('bundle keeps pointers only and can found a seed', () => {
        const bundle = createBundle('t1', ['a1', 'a2'], '观察束');
        const seed = createSeed('从束建种', { bundleIds: [bundle.id] });
        const materials = db.crystalListMaterials(seed.id);
        expect(materials).toHaveLength(1);
        expect(JSON.parse(materials[0].ref).bundleId).toBe(bundle.id);
    });
});

describe('maturation gate', () => {
    it('validator is mechanical; confirm refuses until every field has value+source; id survives', () => {
        const seed = createSeed('测试对象', {});
        setType(seed.id, 'concept');
        expect(validateCrystal(seed.id).ready).toBe(false);
        expect(() => confirmFormal(seed.id)).toThrowError(/checklist incomplete/);

        for (const field of ['definition', 'includes', 'excludes', 'examples', 'source']) {
            editChecklistField(seed.id, field, { value: `${field} 内容`, sources: ['turn:a1'] });
        }
        expect(validateCrystal(seed.id).ready).toBe(true);

        // conflict flag blocks
        editChecklistField(seed.id, 'source', { conflict: true });
        expect(() => confirmFormal(seed.id)).toThrowError(/checklist incomplete/);
        editChecklistField(seed.id, 'source', { conflict: false });

        const formal = confirmFormal(seed.id);
        expect(formal.id).toBe(seed.id); // 原地升级
        expect(formal.stage).toBe('formal');
        expect(formal.slot).toBeNull(); // 槽位自动释放
        expect(activeSeeds()).toHaveLength(0);
    });

    it('cancel: nucleus → backpack, no re-nag without new material', () => {
        for (let i = 1; i <= THRESHOLDS.nucleus.count; i++) recordTermOccurrences(['取消词'], occ(i), noop);
        const crystal = db.crystalGet(db.crystalGetTerm(termId('取消词'))!.crystal_id!)!;
        const after = cancelCrystallization(crystal.id);
        expect(after.dormant).toBe(1);
        expect(after.notified).toBe(1);
        // Its term reappearing wakes it and re-allows reminders.
        const events: string[] = [];
        recordTermOccurrences(['取消词'], occ(99, { thread: 'th9', day: '2026-08-21' }), t => events.push(t));
        const woken = db.crystalGet(crystal.id)!;
        expect(woken.dormant).toBe(0);
        expect(woken.notified).toBe(0);
        expect(events).toContain('crystal_woken');
    });

    it('related crystals are a computed material overlap, not a claim', () => {
        const a = createSeed('甲', { threadId: 't1', anchorIds: ['x1', 'x2'] });
        const b = createSeed('乙', { threadId: 't1', anchorIds: ['x2', 'x3'] });
        const c = createSeed('丙', { threadId: 't1', anchorIds: ['z9'] });
        const relA = relatedCrystals(a.id);
        expect(relA.map(r => r.id)).toEqual([b.id]);
        expect(relA[0].shared).toBe(1);
        expect(relatedCrystals(c.id)).toEqual([]);
    });

    it('validateChecklist rejects missing type outright', () => {
        expect(validateChecklist(null, {}).ready).toBe(false);
        expect(validateChecklist(null, {}).missing).toContain('type');
    });
});

describe('dismiss and restore', () => {
    it('dismissing a seed releases its slot, removes it from backpack, and puts it in dismissed', () => {
        const seed = createSeed('噪音种', {});
        expect(seed.slot).toBe(1);
        expect(activeSeeds().map(s => s.id)).toEqual([seed.id]);

        const dismissed = setDismissed(seed.id, true);
        expect(dismissed.stage).toBe('dismissed');
        expect(dismissed.dormant).toBe(1);
        expect(dismissed.slot).toBeNull();
        expect(dismissed.notified).toBe(1);
        expect(activeSeeds()).toHaveLength(0);

        const all = db.crystalList();
        const backpack = all.filter(c => c.stage === 'candidate' && (c.dormant || (c.origin === 'seed' && c.slot === null) || c.origin === 'nucleus'));
        expect(backpack.map(c => c.id)).not.toContain(seed.id);
        expect(all.filter(c => c.stage === 'dismissed').map(c => c.id)).toEqual([seed.id]);
    });

    it('dismissed nucleus never accumulates material, wakes, or re-nucleates on new mentions', () => {
        for (let i = 1; i <= THRESHOLDS.nucleus.count; i++) recordTermOccurrences(['噪音词'], occ(i), noop);
        const termBefore = db.crystalGetTerm(termId('噪音词'))!;
        const crystalId = termBefore.crystal_id!;
        const materialsBefore = db.crystalListMaterials(crystalId).length;

        const dismissed = setDismissed(crystalId, true);
        expect(dismissed.stage).toBe('dismissed');
        expect(dismissed.dormant).toBe(1);
        expect(dismissed.notified).toBe(1);

        const events: string[] = [];
        for (let i = 100; i < 100 + THRESHOLDS.nucleus.count; i++) {
            const res = recordTermOccurrences(['噪音词'], occ(i, { thread: `th-noise-${i}`, day: `2026-09-${String(1 + (i % 20)).padStart(2, '0')}` }), t =>
                events.push(t)
            );
            expect(res.woken).toHaveLength(0);
            expect(res.nucleated).toHaveLength(0);
        }

        expect(events).not.toContain('crystal_woken');
        expect(events).not.toContain('crystal_nucleus_formed');
        expect(db.crystalList()).toHaveLength(1);
        expect(db.crystalListMaterials(crystalId)).toHaveLength(materialsBefore);
        const stillDismissed = db.crystalGet(crystalId)!;
        expect(stillDismissed.stage).toBe('dismissed');
        expect(stillDismissed.dormant).toBe(1);
        const termAfter = db.crystalGetTerm(termId('噪音词'))!;
        expect(termAfter.status).toBe('nucleus');
        expect(termAfter.crystal_id).toBe(crystalId);
    });

    it('restoring a dismissed nucleus returns it to dormant candidate backpack and lets future mentions wake it', () => {
        for (let i = 1; i <= THRESHOLDS.nucleus.count; i++) recordTermOccurrences(['可恢复词'], occ(i), noop);
        const crystalId = db.crystalGetTerm(termId('可恢复词'))!.crystal_id!;
        const materialsBefore = db.crystalListMaterials(crystalId).length;

        setDismissed(crystalId, true);
        const restored = setDismissed(crystalId, false);
        expect(restored.stage).toBe('candidate');
        expect(restored.dormant).toBe(1);
        expect(restored.notified).toBe(1);

        // Restoring an already-candidate crystal is a safe no-op.
        const again = setDismissed(crystalId, false);
        expect(again.stage).toBe('candidate');
        expect(again.dormant).toBe(1);

        const events: string[] = [];
        const res = recordTermOccurrences(['可恢复词'], occ(200, { thread: 'th-wake', day: '2026-09-25' }), t => events.push(t));
        expect(res.woken.map(c => c.id)).toEqual([crystalId]);
        expect(events).toContain('crystal_woken');
        const woken = db.crystalGet(crystalId)!;
        expect(woken.dormant).toBe(0);
        expect(woken.notified).toBe(0);
        expect(db.crystalListMaterials(crystalId)).toHaveLength(materialsBefore + 1);
    });

    it('guards formal crystals against dismiss and dismissed crystals against confirmFormal/setSlot', () => {
        const seed = createSeed('正式对象', {});
        setType(seed.id, 'concept');
        for (const field of ['definition', 'includes', 'excludes', 'examples', 'source']) {
            editChecklistField(seed.id, field, { value: `${field} 内容`, sources: ['turn:a1'] });
        }
        confirmFormal(seed.id);
        expect(() => setDismissed(seed.id, true)).toThrowError('cannot dismiss formal crystal');
        expect(() => setDismissed(seed.id, false)).toThrowError('cannot dismiss formal crystal');
        expect(() => setDismissed('missing-id', true)).toThrowError('crystal not found');

        const noise = createSeed('被忽略种', {});
        setDismissed(noise.id, true);
        expect(() => confirmFormal(noise.id)).toThrowError('crystal is dismissed');
        expect(() => setSlot(noise.id, 1)).toThrowError('crystal is dismissed');
        expect(() => setSlot(noise.id, null)).toThrowError('crystal is dismissed');
    });

    it('relatedCrystals excludes dismissed items', () => {
        const a = createSeed('甲', { threadId: 't1', anchorIds: ['x1', 'x2'] });
        const b = createSeed('乙', { threadId: 't1', anchorIds: ['x2', 'x3'] });
        expect(relatedCrystals(a.id).map(r => r.id)).toEqual([b.id]);
        setDismissed(b.id, true);
        expect(relatedCrystals(a.id)).toEqual([]);
    });

    it('HTTP routes expose overview.dismissed and POST /:id/dismiss with broadcasts and 400 guards', () => {
        type Handler = (req: unknown, res: unknown) => unknown;
        const routes = new Map<string, Handler>();
        const fakeApp = {
            get: (p: string, h: Handler) => routes.set(`GET ${p}`, h),
            post: (p: string, h: Handler) => routes.set(`POST ${p}`, h),
            put: (p: string, h: Handler) => routes.set(`PUT ${p}`, h),
            delete: (p: string, h: Handler) => routes.set(`DELETE ${p}`, h),
        };
        const events: Array<{ type: string; data: unknown }> = [];
        registerCrystalRoutes(fakeApp as never, {
            broadcast: (type, data) => events.push({ type, data }),
            generateSmallText: async () => null,
        });

        const call = (key: string, req: { params?: Record<string, string>; body?: Record<string, unknown>; query?: Record<string, unknown> } = {}) => {
            let status = 200;
            let body: unknown;
            const res = {
                status(code: number) {
                    status = code;
                    return this;
                },
                json(payload: unknown) {
                    body = payload;
                    return this;
                },
            };
            routes.get(key)!(req, res);
            return { status, body };
        };

        const seed = createSeed('路由测试种', {});
        const dismissRes = call('POST /api/crystal/:id/dismiss', { params: { id: seed.id }, body: {} });
        expect(dismissRes.status).toBe(200);
        expect((dismissRes.body as { stage: string }).stage).toBe('dismissed');
        expect(events.at(-1)).toEqual({ type: 'crystal_dismissed', data: { id: seed.id, name: '路由测试种' } });

        const overview = call('GET /api/crystal/overview').body as { backpack: Array<{ id: string }>; dismissed: Array<{ id: string }> };
        expect(overview.backpack.map(c => c.id)).not.toContain(seed.id);
        expect(overview.dismissed.map(c => c.id)).toEqual([seed.id]);

        const slotErr = call('POST /api/crystal/:id/slot', { params: { id: seed.id }, body: { slot: 1 } });
        expect(slotErr.status).toBe(400);
        const confirmErr = call('POST /api/crystal/:id/confirm', { params: { id: seed.id }, body: {} });
        expect(confirmErr.status).toBe(400);

        const restoreRes = call('POST /api/crystal/:id/dismiss', { params: { id: seed.id }, body: { dismissed: false } });
        expect(restoreRes.status).toBe(200);
        expect((restoreRes.body as { stage: string }).stage).toBe('candidate');
        expect(events.at(-1)).toEqual({ type: 'crystal_restored', data: { id: seed.id, name: '路由测试种' } });

        setType(seed.id, 'concept');
        for (const field of ['definition', 'includes', 'excludes', 'examples', 'source']) {
            editChecklistField(seed.id, field, { value: `${field} 内容`, sources: ['turn:a1'] });
        }
        confirmFormal(seed.id);
        const formalErr = call('POST /api/crystal/:id/dismiss', { params: { id: seed.id }, body: { dismissed: true } });
        expect(formalErr.status).toBe(400);
    });

    it('H1 regression: dismissing a seed during async prefill + reusing slot 1 never resurrects or causes slot collision', async () => {
        type Handler = (req: unknown, res: unknown) => unknown;
        const routes = new Map<string, Handler>();
        const fakeApp = {
            get: (p: string, h: Handler) => routes.set(`GET ${p}`, h),
            post: (p: string, h: Handler) => routes.set(`POST ${p}`, h),
            put: (p: string, h: Handler) => routes.set(`PUT ${p}`, h),
            delete: (p: string, h: Handler) => routes.set(`DELETE ${p}`, h),
        };
        let resolveLLM!: (val: string) => void;
        const llmPromise = new Promise<string>(resolve => {
            resolveLLM = resolve;
        });
        registerCrystalRoutes(fakeApp as never, {
            broadcast: noop,
            generateSmallText: async () => llmPromise,
        });

        const seed = createSeed('竞态种', {});
        expect(seed.slot).toBe(1);
        setType(seed.id, 'concept');
        db.crystalAddMaterial({ crystalId: seed.id, kind: 'note', ref: JSON.stringify({ text: '一段用于预填的笔记内容' }), source: 'user' });
        const matId = db.crystalListMaterials(seed.id)[0].id;

        let status = 200;
        let body: unknown;
        const res = {
            status(code: number) {
                status = code;
                return this;
            },
            json(payload: unknown) {
                body = payload;
                return this;
            },
        };
        const prefillPromise = routes.get('POST /api/crystal/:id/prefill')!({ params: { id: seed.id }, body: {} }, res);

        // While prefill is in-flight: dismiss the seed and occupy slot 1 with a new seed.
        setDismissed(seed.id, true);
        const replacement = createSeed('新占位种', {});
        expect(replacement.slot).toBe(1);

        resolveLLM(JSON.stringify({ definition: { value: '不该被写回的定义', sources: [`note:${matId}`] } }));
        await prefillPromise;

        expect(status).toBe(400);
        expect((body as { error: string }).error).toBe('crystal is dismissed');

        const afterSeed = db.crystalGet(seed.id)!;
        expect(afterSeed.stage).toBe('dismissed');
        expect(afterSeed.slot).toBeNull();
        expect(afterSeed.dormant).toBe(1);
        expect(JSON.parse(afterSeed.checklist)).toEqual({});
        expect(activeSeeds().map(s => ({ id: s.id, slot: s.slot }))).toEqual([{ id: replacement.id, slot: 1 }]);
    });

    it('H2 regression: dismissing a seed during async scanSeedsSemantically never attaches material or resurrects it', async () => {
        const { localEmbeddingService } = await import('../local-embedding-service');
        const seed = createSeed('语义竞态种', { threadId: 't1' });
        const events: string[] = [];

        let releaseEmbedding!: () => void;
        const gate = new Promise<void>(resolve => {
            releaseEmbedding = resolve;
        });
        const readySpy = vi.spyOn(localEmbeddingService, 'isReady').mockReturnValue(true);
        let calls = 0;
        const embedSpy = vi.spyOn(localEmbeddingService, 'generateEmbedding').mockImplementation(async () => {
            calls += 1;
            if (calls === 1) await gate;
            return [1, 0, 0];
        });

        try {
            const scanPromise = scanSeedsSemantically(
                [seed],
                '一段足够长且语义高度匹配的用户消息内容',
                { threadId: 't1', anchorId: 'a-sem-1', day: '2026-09-26' },
                t => events.push(t)
            );
            // Dismiss while embedding is in-flight.
            setDismissed(seed.id, true);
            releaseEmbedding();
            await scanPromise;
        } finally {
            readySpy.mockRestore();
            embedSpy.mockRestore();
        }

        const after = db.crystalGet(seed.id)!;
        expect(after.stage).toBe('dismissed');
        expect(after.slot).toBeNull();
        expect(after.dormant).toBe(1);
        expect(db.crystalListMaterials(seed.id)).toHaveLength(0);
        expect(events).not.toContain('crystal_material_added');
    });

    it('M1 regression: dismissed crystal rejects all write service methods and HTTP endpoints with 400', async () => {
        type Handler = (req: unknown, res: unknown) => unknown;
        const routes = new Map<string, Handler>();
        const fakeApp = {
            get: (p: string, h: Handler) => routes.set(`GET ${p}`, h),
            post: (p: string, h: Handler) => routes.set(`POST ${p}`, h),
            put: (p: string, h: Handler) => routes.set(`PUT ${p}`, h),
            delete: (p: string, h: Handler) => routes.set(`DELETE ${p}`, h),
        };
        registerCrystalRoutes(fakeApp as never, {
            broadcast: noop,
            generateSmallText: async () => '{}',
        });

        const call = async (key: string, req: { params?: Record<string, string>; body?: Record<string, unknown> } = {}) => {
            let status = 200;
            let body: unknown;
            const res = {
                status(code: number) {
                    status = code;
                    return this;
                },
                json(payload: unknown) {
                    body = payload;
                    return this;
                },
            };
            await routes.get(key)!(req, res);
            return { status, body: body as { error?: string } };
        };

        const seed = createSeed('只读防护种', {});
        setType(seed.id, 'concept');
        db.crystalAddMaterial({ crystalId: seed.id, kind: 'note', ref: JSON.stringify({ text: '已有材料' }), source: 'user' });
        const mid = String(db.crystalListMaterials(seed.id)[0].id);
        setDismissed(seed.id, true);

        // Service-level write guards
        expect(() => setDormant(seed.id, false)).toThrowError('crystal is dismissed');
        expect(() => setType(seed.id, 'entity')).toThrowError('crystal is dismissed');
        expect(() => editChecklistField(seed.id, 'definition', { value: 'x' })).toThrowError('crystal is dismissed');
        expect(() => cancelCrystallization(seed.id)).toThrowError('crystal is dismissed');
        expect(() => setSlot(seed.id, 1)).toThrowError('crystal is dismissed');
        expect(() => confirmFormal(seed.id)).toThrowError('crystal is dismissed');

        // HTTP-level write guards
        const checks = [
            await call('POST /api/crystal/:id/dormant', { params: { id: seed.id }, body: { dormant: false } }),
            await call('POST /api/crystal/:id/type', { params: { id: seed.id }, body: { type: 'entity' } }),
            await call('PUT /api/crystal/:id/checklist', { params: { id: seed.id }, body: { field: 'definition', value: 'x' } }),
            await call('POST /api/crystal/:id/cancel', { params: { id: seed.id }, body: {} }),
            await call('POST /api/crystal/:id/material', { params: { id: seed.id }, body: { kind: 'note', ref: { text: 'new' } } }),
            await call('DELETE /api/crystal/:id/material/:mid', { params: { id: seed.id, mid } }),
            await call('POST /api/crystal/:id/prefill', { params: { id: seed.id }, body: {} }),
            await call('POST /api/crystal/:id/slot', { params: { id: seed.id }, body: { slot: 1 } }),
            await call('POST /api/crystal/:id/confirm', { params: { id: seed.id }, body: {} }),
        ];
        for (const r of checks) {
            expect(r.status).toBe(400);
            expect(r.body.error).toBe('crystal is dismissed');
        }
    });
});
