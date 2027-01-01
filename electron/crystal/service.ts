/**
 * 结晶 (crystallization) lifecycle service.
 *
 * The pre-object stage of @-objects: repeated appellations (LLM-extracted,
 * deterministically counted) condense through fixed, non-negotiable gates —
 *
 *   被动:  重复计数 → 轮廓(contour, 前台只有数字) → 晶核(nucleus, 候选ID+回溯)
 *   主动:  Timeline 记录束 → 晶种(seed, 建立即候选@, 占用 3 个硬槽位之一)
 *   汇合:  材料积累 → 固定清单齐备 → 验证器提醒 → 【只有用户】确认 → 正式@对象
 *
 * Hard rules encoded structurally, not by prompt:
 * - Before nucleus there is NO object: no id, no @, no reference_links rows.
 *   Occurrence positions are kept only for later retro-traceability.
 * - The LLM is a clerk: it extracts appellations and prefills checklists with
 *   sources. There is no code path by which it approves crystallization —
 *   confirmFormal() is only reachable from the user-facing HTTP route and
 *   re-validates server-side.
 * - Only the 3 slotted seeds get per-turn association scans. Everything in
 *   the backpack is dormant and costs nothing. Nuclei accumulate mechanically
 *   (same-term counting only) and auto-sleep after idle.
 * - A formal crystal resolves to CONTENT only. It is not executable and the
 *   crystal kind has no execution path; promotion to Skill/rule stays a
 *   separate, higher gate that this module does not provide.
 */
import { databaseService, type CrystalRow, type CrystalTermRow } from '../database-sqlite';
import { CHECKLIST_SPECS, validateChecklist, type Checklist, type CrystalType } from './checklists';

// ---------------------------------------------------------------------------
// Thresholds — dispersion-first, not raw counts (same message repeating ten
// times counts once; what matters is spread across turns/threads/days).
// ---------------------------------------------------------------------------

export const THRESHOLDS = {
    contour: { count: 4, turns: 3, spread: 2 }, // spread = max(threads, days)
    nucleus: { count: 8, turns: 5, spread: 2 },
    /** Nucleus with no new material for this long goes back to the backpack. */
    dormantAfterMs: 14 * 24 * 3600_000,
    /** Cap stored occurrence positions (retro-traceability, not analytics). */
    maxOccurrences: 500,
    seedSlots: 3,
} as const;

/**
 * User-facing budget dials. The passive path spends a small-model call per
 * turn, so it is switchable — and the gates are the user's, not ours. Slot
 * count stays fixed at 3: it is the attention budget the design is built on.
 */
export interface CrystalConfig {
    passiveEnabled: boolean;
    semanticScanEnabled: boolean;
    contour: { count: number; turns: number; spread: number };
    nucleus: { count: number; turns: number; spread: number };
    dormantDays: number;
}

export const DEFAULT_CONFIG: CrystalConfig = {
    passiveEnabled: true,
    semanticScanEnabled: true,
    contour: { ...THRESHOLDS.contour },
    nucleus: { ...THRESHOLDS.nucleus },
    dormantDays: 14,
};

const clampInt = (v: unknown, lo: number, hi: number, fallback: number): number => {
    const n = Math.round(Number(v));
    return Number.isFinite(n) ? Math.min(hi, Math.max(lo, n)) : fallback;
};

export function getCrystalConfig(): CrystalConfig {
    try {
        const raw = databaseService.getSettings();
        const parsed = raw ? (JSON.parse(raw.settingsData)?.crystal ?? {}) : {};
        return normalizeConfig(parsed);
    } catch {
        return { ...DEFAULT_CONFIG };
    }
}

export function normalizeConfig(input: Record<string, unknown>): CrystalConfig {
    const gate = (v: unknown, d: { count: number; turns: number; spread: number }) => {
        const o = (v ?? {}) as Record<string, unknown>;
        return {
            count: clampInt(o.count, 2, 200, d.count),
            turns: clampInt(o.turns, 2, 200, d.turns),
            spread: clampInt(o.spread, 1, 50, d.spread),
        };
    };
    const contour = gate(input.contour, DEFAULT_CONFIG.contour);
    const nucleus = gate(input.nucleus, DEFAULT_CONFIG.nucleus);
    // A nucleus can never be easier to reach than a contour — the stages
    // would collapse into each other and "轮廓" would stop meaning anything.
    nucleus.count = Math.max(nucleus.count, contour.count);
    nucleus.turns = Math.max(nucleus.turns, contour.turns);
    nucleus.spread = Math.max(nucleus.spread, contour.spread);
    return {
        passiveEnabled: input.passiveEnabled !== false,
        semanticScanEnabled: input.semanticScanEnabled !== false,
        contour,
        nucleus,
        dormantDays: clampInt(input.dormantDays, 1, 3650, DEFAULT_CONFIG.dormantDays),
    };
}

export interface TermOccurrence {
    threadId: string;
    anchorId: string;
    day: string; // YYYY-MM-DD
}

const now = () => new Date().toISOString();

function newId(prefix: string): string {
    return `${prefix}_${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`;
}

/** Stable term id — djb2 over the normalized term (no object identity implied). */
export function termId(normalized: string): string {
    let h = 5381;
    for (let i = 0; i < normalized.length; i++) h = (h * 33) ^ normalized.charCodeAt(i);
    return `t${(h >>> 0).toString(36)}`;
}

/** Normalize an LLM-extracted appellation; null = rejected. */
export function normalizeTerm(raw: string): string | null {
    let t = raw
        .trim()
        .replace(/^["'“”‘’`《〈【[(]+|["'“”‘’`》〉】\])(]+$/g, '')
        .replace(/\s+/g, ' ');
    if (/^[a-zA-Z0-9 ._-]+$/.test(t)) t = t.toLowerCase();
    if (t.length < 2 || t.length > 24) return null;
    if (/^\d+$/.test(t)) return null;
    if (GENERIC_TERMS.has(t)) return null;
    return t;
}

// Deterministic backstop for LLM slips — generic referring words that are
// never appellations no matter how often they recur.
const GENERIC_TERMS = new Set([
    '这个',
    '那个',
    '这些',
    '那些',
    '东西',
    '问题',
    '事情',
    '功能',
    '需求',
    '方案',
    '项目',
    '代码',
    '文件',
    '错误',
    '用户',
    '大佬',
    '你好',
    'this',
    'that',
    'thing',
    'things',
    'issue',
    'problem',
    'feature',
    'project',
    'code',
    'file',
    'error',
    'user',
    'stuff',
    'it',
]);

interface DispersionSets {
    turns: string[];
    threads: string[];
    days: string[];
}

function meets(sets: DispersionSets, count: number, gate: { count: number; turns: number; spread: number }): boolean {
    return count >= gate.count && sets.turns.length >= gate.turns && Math.max(sets.threads.length, sets.days.length) >= gate.spread;
}

export type Broadcast = (type: string, data: unknown) => void;

// ---------------------------------------------------------------------------
// Passive path: record extracted appellations for one user turn.
// ---------------------------------------------------------------------------

export interface TurnRecordResult {
    nucleated: CrystalRow[];
    contoured: number;
    woken: CrystalRow[];
}

export function recordTermOccurrences(terms: string[], occ: TermOccurrence, broadcast: Broadcast): TurnRecordResult {
    const result: TurnRecordResult = { nucleated: [], contoured: 0, woken: [] };
    const config = getCrystalConfig();
    const unique = [...new Set(terms.map(normalizeTerm).filter((t): t is string => !!t))];
    for (const term of unique) {
        const id = termId(term);
        const existing = databaseService.crystalGetTerm(id);
        const row: CrystalTermRow = existing ?? {
            id,
            term,
            status: 'latent',
            count: 0,
            turn_ids: '[]',
            thread_ids: '[]',
            days: '[]',
            occurrences: '[]',
            crystal_id: null,
            created_at: now(),
            updated_at: now(),
        };
        const sets: DispersionSets = { turns: JSON.parse(row.turn_ids), threads: JSON.parse(row.thread_ids), days: JSON.parse(row.days) };
        if (sets.turns.includes(occ.anchorId)) continue; // same-turn repeats count once
        sets.turns.push(occ.anchorId);
        if (!sets.threads.includes(occ.threadId)) sets.threads.push(occ.threadId);
        if (!sets.days.includes(occ.day)) sets.days.push(occ.day);
        const occurrences: TermOccurrence[] = JSON.parse(row.occurrences);
        if (occurrences.length < THRESHOLDS.maxOccurrences) occurrences.push(occ);
        row.count += 1;
        row.turn_ids = JSON.stringify(sets.turns);
        row.thread_ids = JSON.stringify(sets.threads);
        row.days = JSON.stringify(sets.days);
        row.occurrences = JSON.stringify(occurrences);
        row.updated_at = now();

        if (row.status === 'nucleus' && row.crystal_id) {
            // Mechanical accumulation onto the nucleus; a dormant one wakes on
            // its own term reappearing (the user's wake rule). Dismissed
            // candidates stay dismissed and never accumulate or wake.
            const crystal = databaseService.crystalGet(row.crystal_id);
            if (crystal && crystal.stage !== 'dismissed') {
                const added = databaseService.crystalAddMaterial({
                    crystalId: crystal.id,
                    kind: 'turn',
                    ref: JSON.stringify({ threadId: occ.threadId, anchorId: occ.anchorId }),
                    source: 'auto',
                });
                if (added) crystal.notified = 0; // 实质新增材料 → 允许再次提醒
                if (crystal.dormant) {
                    crystal.dormant = 0;
                    result.woken.push(crystal);
                    broadcast('crystal_woken', { id: crystal.id, name: crystal.name });
                }
                crystal.updated_at = now();
                databaseService.crystalPut(crystal);
            }
        } else if (row.status === 'latent' && meets(sets, row.count, config.contour)) {
            row.status = 'contour';
            result.contoured += 1;
            // Deliberately anonymous: the front-end may show "待产生晶核: N"
            // but never the term itself at this stage.
            broadcast('crystal_contour_changed', { contourCount: countContours() + 1 });
        }

        if (row.status === 'contour' && meets(sets, row.count, config.nucleus)) {
            row.status = 'nucleus';
            const crystal = nucleate(row, occurrences);
            row.crystal_id = crystal.id;
            result.nucleated.push(crystal);
            broadcast('crystal_nucleus_formed', { id: crystal.id, name: crystal.name });
        }

        databaseService.crystalPutTerm(row);
    }
    return result;
}

/** Nucleus formation: candidate id assigned, sources back-filled retroactively. */
function nucleate(row: CrystalTermRow, occurrences: TermOccurrence[]): CrystalRow {
    const crystal: CrystalRow = {
        id: newId('cry'),
        origin: 'nucleus',
        stage: 'candidate',
        name: row.term,
        type: null,
        dormant: 0,
        slot: null,
        term_id: row.id,
        checklist: '{}',
        notified: 0,
        created_at: now(),
        updated_at: now(),
        formal_at: null,
    };
    databaseService.crystalPut(crystal);
    for (const occ of occurrences) {
        databaseService.crystalAddMaterial({
            crystalId: crystal.id,
            kind: 'turn',
            ref: JSON.stringify({ threadId: occ.threadId, anchorId: occ.anchorId }),
            source: 'auto',
        });
    }
    return crystal;
}

export function countContours(): number {
    return databaseService.crystalListTerms('contour').length;
}

// ---------------------------------------------------------------------------
// Active path: bundles and seeds.
// ---------------------------------------------------------------------------

export function createBundle(threadId: string, anchorIds: string[], name?: string): { id: string } {
    const id = newId('bun');
    databaseService.crystalInsertBundle({
        id,
        name: name?.trim() || null,
        thread_id: threadId,
        anchor_ids: JSON.stringify(anchorIds),
        created_at: now(),
    });
    return { id };
}

export function createSeed(name: string, opts: { threadId?: string; bundleIds?: string[]; anchorIds?: string[] }): CrystalRow {
    const used = activeSeeds();
    if (used.length >= THRESHOLDS.seedSlots) {
        throw Object.assign(new Error('slots_full'), { code: 'slots_full' });
    }
    const slots = new Set(used.map(s => s.slot));
    let slot = 1;
    while (slots.has(slot)) slot += 1;
    const crystal: CrystalRow = {
        id: newId('cry'),
        origin: 'seed',
        stage: 'candidate',
        name: name.trim(),
        type: null,
        dormant: 0,
        slot,
        term_id: null,
        checklist: '{}',
        notified: 0,
        created_at: now(),
        updated_at: now(),
        formal_at: null,
    };
    databaseService.crystalPut(crystal);
    for (const bundleId of opts.bundleIds ?? []) {
        databaseService.crystalAddMaterial({ crystalId: crystal.id, kind: 'bundle', ref: JSON.stringify({ bundleId }), source: 'user' });
    }
    for (const anchorId of opts.anchorIds ?? []) {
        databaseService.crystalAddMaterial({
            crystalId: crystal.id,
            kind: 'turn',
            ref: JSON.stringify({ threadId: opts.threadId ?? null, anchorId }),
            source: 'user',
        });
    }
    return crystal;
}

export function activeSeeds(): CrystalRow[] {
    return databaseService
        .crystalList()
        .filter(c => c.origin === 'seed' && c.stage === 'candidate' && !c.dormant && c.slot !== null)
        .sort((a, b) => (a.slot ?? 0) - (b.slot ?? 0));
}

function attachSeedMaterial(seed: CrystalRow, occ: TermOccurrence, source: string, broadcast: Broadcast): boolean {
    const fresh = databaseService.crystalGet(seed.id);
    if (!fresh || fresh.stage !== 'candidate' || fresh.origin !== 'seed' || fresh.dormant || fresh.slot === null) {
        return false;
    }
    const added = databaseService.crystalAddMaterial({
        crystalId: fresh.id,
        kind: 'turn',
        ref: JSON.stringify({ threadId: occ.threadId, anchorId: occ.anchorId }),
        source,
    });
    if (added) {
        fresh.notified = 0; // 实质新增材料 → 允许再次提醒
        fresh.updated_at = now();
        databaseService.crystalPut(fresh);
        broadcast('crystal_material_added', { id: fresh.id, source });
    }
    return added;
}

/**
 * Slotted-seed association scan for one user turn — lexical, zero-LLM.
 * Only the 3 slotted seeds are scanned; the backpack costs nothing.
 */
export function scanSeedsForTurn(rawText: string, occ: TermOccurrence, broadcast: Broadcast): CrystalRow[] {
    const lower = rawText.toLowerCase();
    const unmatched: CrystalRow[] = [];
    for (const seed of activeSeeds()) {
        const name = seed.name.toLowerCase();
        if (name && lower.includes(name)) {
            attachSeedMaterial(seed, occ, 'auto', broadcast);
            continue;
        }
        unmatched.push(seed); // candidate for the semantic pass
    }
    return unmatched;
}

/**
 * Semantic pass for the seeds a literal match missed — a seed is an
 * "观察方向", not a keyword, so "那个飞行器的进度" should reach the 小飞机 seed.
 *
 * Budget discipline: runs ONLY for slotted seeds a lexical pass already
 * rejected, ONLY when the local embedding model is already loaded (never
 * triggers a download or a network call), and caches the seed-side vector.
 * If anything is unavailable the turn simply stays lexical-only.
 */
const SEMANTIC_THRESHOLD = 0.62;
const seedVectorCache = new Map<string, { key: string; vec: number[] }>();

function cosine(a: number[], b: number[]): number {
    let dot = 0;
    for (let i = 0; i < a.length && i < b.length; i++) dot += a[i] * b[i];
    return dot; // generateEmbedding returns L2-normalized vectors
}

export async function scanSeedsSemantically(seeds: CrystalRow[], rawText: string, occ: TermOccurrence, broadcast: Broadcast): Promise<void> {
    if (!seeds.length) return;
    const text = rawText.trim().slice(0, 800);
    if (text.length < 8) return;
    const { localEmbeddingService } = await import('../local-embedding-service');
    if (!localEmbeddingService.isReady()) return; // never force a model load here
    let turnVec: number[];
    try {
        turnVec = await localEmbeddingService.generateEmbedding(text);
    } catch {
        return;
    }
    for (const seed of seeds) {
        // The seed's own description of its direction: its name plus whatever
        // checklist values it already carries.
        const checklist = JSON.parse(seed.checklist || '{}') as Record<string, { value?: string }>;
        const parts = [seed.name, ...Object.values(checklist).map(v => v?.value ?? '')].filter(Boolean);
        const key = parts.join(' | ').slice(0, 400);
        try {
            let cached = seedVectorCache.get(seed.id);
            if (!cached || cached.key !== key) {
                cached = { key, vec: await localEmbeddingService.generateEmbedding(key) };
                seedVectorCache.set(seed.id, cached);
            }
            if (cosine(cached.vec, turnVec) >= SEMANTIC_THRESHOLD) {
                attachSeedMaterial(seed, occ, 'auto-semantic', broadcast);
            }
        } catch {
            /* one seed failing must not stop the others */
        }
    }
}

/** Move a seed in/out of a slot; nucleus rows never occupy slots. */
export function setSlot(id: string, slot: number | null): CrystalRow {
    const crystal = databaseService.crystalGet(id);
    if (!crystal) throw new Error('crystal not found');
    if (crystal.stage === 'dismissed') throw new Error('crystal is dismissed');
    if (crystal.origin !== 'seed' && slot !== null) throw new Error('only seeds occupy slots');
    if (slot !== null) {
        if (!Number.isInteger(slot) || slot < 1 || slot > THRESHOLDS.seedSlots) throw new Error('invalid slot');
        const clash = activeSeeds().find(s => s.slot === slot && s.id !== id);
        if (clash) throw Object.assign(new Error('slots_full'), { code: 'slots_full' });
        crystal.dormant = 0;
    }
    crystal.slot = slot;
    if (slot === null && crystal.origin === 'seed') crystal.dormant = 1; // 收回背包
    crystal.updated_at = now();
    databaseService.crystalPut(crystal);
    return crystal;
}

export function setDormant(id: string, dormant: boolean): CrystalRow {
    const crystal = databaseService.crystalGet(id);
    if (!crystal) throw new Error('crystal not found');
    if (crystal.stage === 'dismissed') throw new Error('crystal is dismissed');
    crystal.dormant = dormant ? 1 : 0;
    if (dormant) crystal.slot = null;
    crystal.updated_at = now();
    databaseService.crystalPut(crystal);
    return crystal;
}

/** Dismiss (ignore) or restore a candidate crystal; formal crystals cannot be dismissed. */
export function setDismissed(id: string, dismissed: boolean): CrystalRow {
    const crystal = databaseService.crystalGet(id);
    if (!crystal) throw new Error('crystal not found');
    if (crystal.stage === 'formal') throw new Error('cannot dismiss formal crystal');
    if (dismissed) {
        crystal.stage = 'dismissed';
        crystal.dormant = 1;
        crystal.slot = null;
        crystal.notified = 1;
        crystal.updated_at = now();
        databaseService.crystalPut(crystal);
        return crystal;
    }
    if (crystal.stage === 'dismissed') {
        crystal.stage = 'candidate';
        crystal.dormant = 1;
        crystal.notified = 1;
        crystal.updated_at = now();
        databaseService.crystalPut(crystal);
    }
    return crystal;
}

/** Lazy idle sweep: nuclei with no new material for the window go dormant. */
export function sweepIdleNuclei(): void {
    const cutoff = Date.now() - getCrystalConfig().dormantDays * 24 * 3600_000;
    for (const c of databaseService.crystalList()) {
        if (c.origin === 'nucleus' && c.stage === 'candidate' && !c.dormant && Date.parse(c.updated_at) < cutoff) {
            c.dormant = 1;
            databaseService.crystalPut(c);
        }
    }
}

// ---------------------------------------------------------------------------
// Relations — derived, never asserted.
// ---------------------------------------------------------------------------

export interface CrystalRelation {
    id: string;
    name: string;
    stage: string;
    origin: string;
    /** How many formation materials the two crystals literally share. */
    shared: number;
}

/**
 * Crystals that were formed out of overlapping conversations. This is a
 * COMPUTED overlap of material pointers — not an AI judgement about meaning,
 * so every relation is checkable by opening the shared turns. Crystals
 * condensing from the same turns are usually facets of one thing (or the
 * evidence that two of them should be merged), which is exactly the kind of
 * call only the user should make.
 */
export function relatedCrystals(id: string, limit = 8): CrystalRelation[] {
    const mine = new Set(databaseService.crystalListMaterials(id).map(m => `${m.kind}:${m.ref}`));
    if (!mine.size) return [];
    const out: CrystalRelation[] = [];
    for (const other of databaseService.crystalList()) {
        if (other.id === id || other.stage === 'dismissed') continue;
        let shared = 0;
        for (const m of databaseService.crystalListMaterials(other.id)) {
            if (mine.has(`${m.kind}:${m.ref}`)) shared += 1;
        }
        if (shared > 0) out.push({ id: other.id, name: other.name, stage: other.stage, origin: other.origin, shared });
    }
    return out.sort((a, b) => b.shared - a.shared).slice(0, limit);
}

// ---------------------------------------------------------------------------
// Maturation: checklist, validator, and the USER-ONLY upgrade.
// ---------------------------------------------------------------------------

export function setType(id: string, type: CrystalType): CrystalRow {
    if (!CHECKLIST_SPECS[type]) throw new Error('unknown crystal type');
    const crystal = databaseService.crystalGet(id);
    if (!crystal) throw new Error('crystal not found');
    if (crystal.stage === 'dismissed') throw new Error('crystal is dismissed');
    crystal.type = type;
    // Re-typing keeps overlapping field values, drops the rest.
    const old: Checklist = JSON.parse(crystal.checklist || '{}');
    const next: Checklist = {};
    for (const field of CHECKLIST_SPECS[type]) {
        if (old[field]) next[field] = old[field];
    }
    crystal.checklist = JSON.stringify(next);
    crystal.notified = 0;
    crystal.updated_at = now();
    databaseService.crystalPut(crystal);
    return crystal;
}

export function editChecklistField(id: string, field: string, patch: { value?: string; sources?: string[]; conflict?: boolean }): CrystalRow {
    const crystal = databaseService.crystalGet(id);
    if (!crystal) throw new Error('crystal not found');
    if (crystal.stage === 'dismissed') throw new Error('crystal is dismissed');
    const type = crystal.type as CrystalType | null;
    if (!type || !CHECKLIST_SPECS[type]?.includes(field)) throw new Error('field not in this type checklist');
    const checklist: Checklist = JSON.parse(crystal.checklist || '{}');
    const entry = checklist[field] ?? { value: '', sources: [] };
    if (patch.value !== undefined) entry.value = patch.value;
    if (patch.sources !== undefined) entry.sources = patch.sources;
    if (patch.conflict !== undefined) entry.conflict = patch.conflict;
    checklist[field] = entry;
    crystal.checklist = JSON.stringify(checklist);
    crystal.updated_at = now();
    databaseService.crystalPut(crystal);
    return crystal;
}

export function validateCrystal(id: string): ReturnType<typeof validateChecklist> {
    const crystal = databaseService.crystalGet(id);
    if (!crystal) throw new Error('crystal not found');
    return validateChecklist(crystal.type as CrystalType | null, JSON.parse(crystal.checklist || '{}'));
}

/** After material/checklist changes: announce readiness ONCE (recipe-banner style). */
export function maybeNotifyReady(id: string, broadcast: Broadcast): void {
    const crystal = databaseService.crystalGet(id);
    if (!crystal || crystal.stage !== 'candidate' || crystal.notified) return;
    const v = validateCrystal(id);
    if (v.ready) {
        crystal.notified = 1;
        crystal.updated_at = now();
        databaseService.crystalPut(crystal);
        broadcast('crystal_ready', { id: crystal.id, name: crystal.name, type: crystal.type });
    }
}

/**
 * THE gate. Only the HTTP route (user click) reaches this, and it re-validates
 * regardless of what any prefill claimed. In-place upgrade: same id, so every
 * trail, material and backlink written against the candidate survives.
 */
export function confirmFormal(id: string, edits?: { name?: string; checklist?: Checklist }): CrystalRow {
    const crystal = databaseService.crystalGet(id);
    if (!crystal) throw new Error('crystal not found');
    if (crystal.stage === 'dismissed') throw new Error('crystal is dismissed');
    if (crystal.stage === 'formal') return crystal;
    if (edits?.name?.trim()) crystal.name = edits.name.trim();
    if (edits?.checklist) crystal.checklist = JSON.stringify(edits.checklist);
    databaseService.crystalPut(crystal);
    const v = validateCrystal(id);
    if (!v.ready) {
        throw Object.assign(new Error('checklist incomplete'), { code: 'not_ready', validation: v });
    }
    crystal.stage = 'formal';
    crystal.formal_at = now();
    crystal.slot = null; // 晶种占用的槽位自动释放
    crystal.dormant = 0;
    crystal.updated_at = now();
    databaseService.crystalPut(crystal);
    return crystal;
}

/** Cancel from preview: nucleus → backpack; seed stays observing unless told to sleep. */
export function cancelCrystallization(id: string, keepObserving?: boolean): CrystalRow {
    const crystal = databaseService.crystalGet(id);
    if (!crystal) throw new Error('crystal not found');
    if (crystal.stage === 'dismissed') throw new Error('crystal is dismissed');
    crystal.notified = 1; // no re-nagging until material actually grows
    if (crystal.origin === 'nucleus' || keepObserving === false) {
        crystal.dormant = 1;
        crystal.slot = null;
    }
    crystal.updated_at = now();
    databaseService.crystalPut(crystal);
    return crystal;
}
