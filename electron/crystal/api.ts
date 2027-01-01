/**
 * 结晶 HTTP surface.
 *
 * The approval boundary lives here: `POST /:id/confirm` is the ONLY code path
 * to `stage: formal`, it is only ever driven by an explicit user click in the
 * preview dialog, and it re-validates server-side. The AI-facing routes
 * (prefill) can fill values but structurally cannot approve.
 */
import type { Application, Request, Response } from 'express';
import { databaseService } from '../database-sqlite';
import { CHECKLIST_SPECS, CRYSTAL_TYPES, FIELD_HINTS, type Checklist, type CrystalType } from './checklists';
import {
    activeSeeds,
    cancelCrystallization,
    confirmFormal,
    countContours,
    createBundle,
    createSeed,
    editChecklistField,
    getCrystalConfig,
    maybeNotifyReady,
    normalizeConfig,
    relatedCrystals,
    setDismissed,
    setDormant,
    setSlot,
    setType,
    validateCrystal,
    DEFAULT_CONFIG,
    THRESHOLDS,
    type Broadcast,
} from './service';
import type { GenerateSmallText } from './extractor';

/** Service errors that are the caller's fault, by message, with their status. */
const CLIENT_ERRORS: Record<string, number> = {
    'crystal not found': 404,
    'invalid slot': 400,
    'only seeds occupy slots': 400,
    'unknown crystal type': 400,
    'field not in this type checklist': 400,
    'cannot dismiss formal crystal': 400,
    'crystal is dismissed': 400,
};

export function crystalErrorStatus(err: unknown): number {
    const e = err as { message?: string; code?: string };
    if (e.code === 'slots_full' || e.code === 'not_ready') return 409;
    return (e.message && CLIENT_ERRORS[e.message]) || 500;
}

function fail(res: Response, err: unknown): void {
    const e = err as { message?: string; code?: string; validation?: unknown };
    res.status(crystalErrorStatus(err)).json({ error: e.message ?? String(err), code: e.code, validation: e.validation });
}

export function registerCrystalRoutes(app: Application, deps: { broadcast: Broadcast; generateSmallText: GenerateSmallText }): void {
    // Overview: slots, backpack, formal, and the anonymous contour count.
    app.get('/api/crystal/overview', (_req: Request, res: Response) => {
        const all = databaseService.crystalList();
        res.json({
            contourCount: countContours(),
            slots: activeSeeds(),
            slotCapacity: THRESHOLDS.seedSlots,
            backpack: all.filter(c => c.stage === 'candidate' && (c.dormant || (c.origin === 'seed' && c.slot === null) || c.origin === 'nucleus')),
            formal: all.filter(c => c.stage === 'formal'),
            dismissed: all.filter(c => c.stage === 'dismissed'),
            types: CRYSTAL_TYPES,
        });
    });

    // Budget dials. The passive path spends a small-model call per turn, so
    // the user owns the switch and the gates.
    app.get('/api/crystal/config', (_req: Request, res: Response) => {
        res.json({ config: getCrystalConfig(), defaults: DEFAULT_CONFIG, seedSlots: THRESHOLDS.seedSlots });
    });

    app.put('/api/crystal/config', (req: Request, res: Response) => {
        try {
            const next = normalizeConfig((req.body ?? {}) as Record<string, unknown>);
            const raw = databaseService.getSettings();
            const parsed = raw ? JSON.parse(raw.settingsData) : {};
            parsed.crystal = next;
            databaseService.saveSettings(JSON.stringify(parsed));
            deps.broadcast('crystal_config_changed', next);
            res.json({ config: next });
        } catch (err) {
            fail(res, err);
        }
    });

    app.get('/api/crystal/bundles', (req: Request, res: Response) => {
        res.json(databaseService.crystalListBundles(typeof req.query.threadId === 'string' ? req.query.threadId : undefined));
    });

    app.post('/api/crystal/bundles', (req: Request, res: Response) => {
        const { threadId, anchorIds, name } = req.body ?? {};
        if (typeof threadId !== 'string' || !Array.isArray(anchorIds) || anchorIds.length === 0) {
            return res.status(400).json({ error: 'threadId and anchorIds are required' });
        }
        res.json(createBundle(threadId, anchorIds.map(String), typeof name === 'string' ? name : undefined));
    });

    app.post('/api/crystal/seeds', (req: Request, res: Response) => {
        const { name, threadId, bundleIds, anchorIds } = req.body ?? {};
        if (typeof name !== 'string' || !name.trim()) return res.status(400).json({ error: 'name is required' });
        try {
            const seed = createSeed(name, {
                threadId: typeof threadId === 'string' ? threadId : undefined,
                bundleIds: Array.isArray(bundleIds) ? bundleIds.map(String) : undefined,
                anchorIds: Array.isArray(anchorIds) ? anchorIds.map(String) : undefined,
            });
            deps.broadcast('crystal_seed_created', { id: seed.id, name: seed.name, slot: seed.slot });
            res.json(seed);
        } catch (err) {
            fail(res, err);
        }
    });

    app.get('/api/crystal/:id', (req: Request, res: Response) => {
        const crystal = databaseService.crystalGet(req.params.id);
        if (!crystal) return res.status(404).json({ error: 'not found' });
        // preview: a turn material's message text, so the list says what it
        // is and the user can tell an unrelated one to remove.
        const materials = databaseService.crystalListMaterials(crystal.id).map(m => {
            const ref = JSON.parse(m.ref);
            const anchor = m.kind === 'turn' && ref && typeof ref === 'object' && typeof ref.anchorId === 'string' ? ref.anchorId : '';
            const preview = anchor ? turnText(anchor).replace(/\s+/g, ' ').trim().slice(0, 200) : '';
            return preview ? { ...m, ref, preview } : { ...m, ref };
        });
        const term = crystal.term_id ? databaseService.crystalGetTerm(crystal.term_id) : undefined;
        let validation = null;
        try {
            validation = validateCrystal(crystal.id);
        } catch {
            /* no type yet */
        }
        res.json({
            ...crystal,
            checklist: JSON.parse(crystal.checklist || '{}'),
            materials,
            validation,
            checklistSpec: crystal.type ? CHECKLIST_SPECS[crystal.type as CrystalType] : null,
            related: relatedCrystals(crystal.id),
            termStats: term
                ? {
                      count: term.count,
                      turns: JSON.parse(term.turn_ids).length,
                      threads: JSON.parse(term.thread_ids).length,
                      days: JSON.parse(term.days).length,
                  }
                : null,
        });
    });

    app.post('/api/crystal/:id/slot', (req: Request, res: Response) => {
        try {
            const slot = req.body?.slot;
            res.json(setSlot(req.params.id, slot === null || slot === undefined ? null : Number(slot)));
        } catch (err) {
            fail(res, err);
        }
    });

    app.post('/api/crystal/:id/dormant', (req: Request, res: Response) => {
        try {
            res.json(setDormant(req.params.id, !!req.body?.dormant));
        } catch (err) {
            fail(res, err);
        }
    });

    app.post('/api/crystal/:id/dismiss', (req: Request, res: Response) => {
        try {
            const dismissed = req.body?.dismissed !== false;
            const crystal = setDismissed(req.params.id, dismissed);
            deps.broadcast(dismissed ? 'crystal_dismissed' : 'crystal_restored', { id: crystal.id, name: crystal.name });
            res.json(crystal);
        } catch (err) {
            fail(res, err);
        }
    });

    app.post('/api/crystal/:id/type', (req: Request, res: Response) => {
        try {
            res.json(setType(req.params.id, req.body?.type as CrystalType));
        } catch (err) {
            fail(res, err);
        }
    });

    app.put('/api/crystal/:id/checklist', (req: Request, res: Response) => {
        const { field, value, sources, conflict } = req.body ?? {};
        if (typeof field !== 'string') return res.status(400).json({ error: 'field is required' });
        try {
            const crystal = editChecklistField(req.params.id, field, {
                value: typeof value === 'string' ? value : undefined,
                sources: Array.isArray(sources) ? sources.map(String) : undefined,
                conflict: typeof conflict === 'boolean' ? conflict : undefined,
            });
            maybeNotifyReady(crystal.id, deps.broadcast);
            res.json({ ...crystal, checklist: JSON.parse(crystal.checklist) });
        } catch (err) {
            fail(res, err);
        }
    });

    // User-added material (a note, or attach a bundle/turn by hand).
    app.post('/api/crystal/:id/material', (req: Request, res: Response) => {
        const { kind, ref } = req.body ?? {};
        if (!['turn', 'bundle', 'note'].includes(kind) || typeof ref !== 'object' || !ref) {
            return res.status(400).json({ error: 'kind (turn|bundle|note) and ref are required' });
        }
        const crystal = databaseService.crystalGet(req.params.id);
        if (!crystal) return res.status(404).json({ error: 'not found' });
        if (crystal.stage === 'dismissed') return fail(res, new Error('crystal is dismissed'));
        const added = databaseService.crystalAddMaterial({ crystalId: crystal.id, kind, ref: JSON.stringify(ref), source: 'user' });
        if (added) {
            crystal.notified = 0;
            crystal.updated_at = new Date().toISOString();
            databaseService.crystalPut(crystal);
        }
        res.json({ added });
    });

    // Remove a material the user judged unrelated (auto ones included).
    app.delete('/api/crystal/:id/material/:mid', (req: Request, res: Response) => {
        const crystal = databaseService.crystalGet(req.params.id);
        if (!crystal) return res.status(404).json({ error: 'not found' });
        if (crystal.stage === 'dismissed') return fail(res, new Error('crystal is dismissed'));
        const mid = Number(req.params.mid);
        if (!Number.isInteger(mid)) return res.status(400).json({ error: 'bad material id' });
        const removed = databaseService.crystalRemoveMaterial(crystal.id, mid);
        if (removed) {
            crystal.updated_at = new Date().toISOString();
            databaseService.crystalPut(crystal);
        }
        res.json({ removed });
    });

    /**
     * LLM prefill — the clerk drafts, with sources, into EMPTY fields only.
     * Returns the draft; nothing is approved and the user edits before any
     * confirm. Requires a model (the passive extractor's absence rule).
     */
    app.post('/api/crystal/:id/prefill', async (req: Request, res: Response) => {
        const crystal = databaseService.crystalGet(req.params.id);
        if (!crystal) return res.status(404).json({ error: 'not found' });
        if (crystal.stage === 'dismissed') return fail(res, new Error('crystal is dismissed'));
        const type = crystal.type as CrystalType | null;
        if (!type) return res.status(409).json({ error: 'set a type first' });
        const materials = databaseService.crystalListMaterials(crystal.id);
        if (!materials.length) return res.status(409).json({ error: 'no materials to draw from' });

        // Assemble source texts (turn materials → message text), each tagged
        // with its anchor so every prefilled value carries provenance.
        // Each carries when it was said or written: an entity's 时间 had
        // nothing to go on and stayed empty (Discord: tangcuyu).
        const sources: Array<{ tag: string; text: string; at: string }> = [];
        for (const m of materials.slice(0, 30)) {
            const ref = JSON.parse(m.ref) as { threadId?: string; anchorId?: string; bundleId?: string; text?: string };
            if (m.kind === 'note' && ref.text) {
                sources.push({ tag: `note:${m.id}`, text: ref.text.slice(0, 800), at: m.created_at });
            } else if (m.kind === 'turn' && ref.threadId && ref.anchorId) {
                const msg = databaseService.getMessageById(ref.anchorId);
                const text = turnText(ref.anchorId);
                if (text.trim()) sources.push({ tag: `turn:${ref.anchorId}`, text: text.slice(0, 800), at: msg?.timestamp || m.created_at });
            }
        }
        if (!sources.length) return res.status(409).json({ error: 'materials have no readable text' });

        const fields = CHECKLIST_SPECS[type];
        const checklist: Checklist = JSON.parse(crystal.checklist || '{}');
        const emptyFields = fields.filter(f => !checklist[f]?.value?.trim());
        if (!emptyFields.length) return res.json({ checklist, filled: [] });
        const existingLines = fields
            .filter(f => !!checklist[f]?.value?.trim())
            .map(f => {
                const lbl = prefillFieldLabel(f);
                const label = lbl ? `${f}（${lbl}）` : f;
                return `- ${label}：${checklist[f]!.value.trim().slice(0, 300)}`;
            });

        const system = [
            `你是一个资料整理员。根据来源材料，为对象「${crystal.name}」预填清单字段。`,
            '每个待填字段输出 {"value": "...", "sources": ["tag", ...]}，键必须使用给出的英文字段名，sources 必须引用给出的材料 tag（不要带方括号，例如 "turn:..." 或 "note:..."），且只引用真正支持该 value 的材料。',
            '可以从材料与已填字段的上下文归纳（例如根据对象在材料中的用途与属性总结一句话定义、由定义推出排除边界、由材料出处写来源），但必须有材料依据；材料里完全没有相关内容的字段才输出 null，绝不编造。',
            '只输出一个 JSON 对象，键为字段名。不要任何解释。',
        ].join('\n');
        const prompt = [
            '待填字段:',
            ...emptyFields.map(f => (FIELD_HINTS[f] ? `- ${f}：${FIELD_HINTS[f]}` : `- ${f}`)),
            ...(existingLines.length ? ['', '已填字段（供参考，勿重复输出）:', ...existingLines] : []),
            '',
            '材料:',
            ...sources.map(s => `[${s.tag}]${recordedAt(s.at)} ${s.text}`),
        ].join('\n');
        try {
            const raw = await deps.generateSmallText(system, prompt);
            if (!raw) return res.status(503).json({ error: 'no model available for prefill' });
            const parsedRaw = parsePrefillJSON(raw);
            if (!parsedRaw || typeof parsedRaw !== 'object' || Array.isArray(parsedRaw)) {
                return res.status(502).json({ error: 'model gave no usable answer' });
            }
            const latest = databaseService.crystalGet(crystal.id);
            if (!latest) return res.status(404).json({ error: 'not found' });
            if (latest.stage === 'dismissed') return fail(res, new Error('crystal is dismissed'));
            if (latest.type !== type) return res.status(409).json({ error: 'crystal type changed' });
            const latestChecklist: Checklist = JSON.parse(latest.checklist || '{}');
            const latestEmptyFields = emptyFields.filter(f => !latestChecklist[f]?.value?.trim() && !latestChecklist[f]?.conflict);
            if (!latestEmptyFields.length) return res.json({ checklist: latestChecklist, filled: [] });
            const parsed = unwrapPrefillObject(parsedRaw as Record<string, unknown>, latestEmptyFields);
            const validTags = new Set(sources.map(s => s.tag));
            const bareTags = buildBareTagMap(sources.map(s => s.tag));
            const filled: string[] = [];
            for (const field of latestEmptyFields) {
                const entry = lookupPrefillEntry(parsed, field);
                if (!entry || typeof entry.value !== 'string' || !entry.value.trim()) continue;
                const rawSrcs = typeof entry.sources === 'string' ? [entry.sources] : (entry.sources ?? []);
                const seen = new Set<string>();
                const srcs: string[] = [];
                for (const s of rawSrcs) {
                    const tag = normalizePrefillTag(String(s), validTags, bareTags);
                    if (tag && !seen.has(tag)) {
                        seen.add(tag);
                        srcs.push(tag);
                    }
                }
                if (!srcs.length) continue; // no provenance, no prefill
                latestChecklist[field] = { value: entry.value.trim(), sources: srcs };
                filled.push(field);
            }
            // 来源 is where the materials came from: when the clerk leaves it
            // empty, the materials themselves are its value (Discord: tangcuyu).
            if (latestEmptyFields.includes('source') && !filled.includes('source')) {
                latestChecklist.source = { value: sourceSummary(sources), sources: sources.map(s => s.tag) };
                filled.push('source');
            }
            // 时间 likewise: when the materials were said or written.
            const span = latestEmptyFields.includes('time') && !filled.includes('time') ? timeSpan(sources) : '';
            if (span) {
                latestChecklist.time = { value: span, sources: sources.map(s => s.tag) };
                filled.push('time');
            }
            latest.checklist = JSON.stringify(latestChecklist);
            latest.updated_at = new Date().toISOString();
            databaseService.crystalPut(latest);
            maybeNotifyReady(latest.id, deps.broadcast);
            res.json({ checklist: latestChecklist, filled });
        } catch (err) {
            fail(res, err);
        }
    });

    app.get('/api/crystal/:id/validate', (req: Request, res: Response) => {
        try {
            res.json(validateCrystal(req.params.id));
        } catch (err) {
            fail(res, err);
        }
    });

    // THE user gate. Reached only from the preview dialog's confirm button.
    app.post('/api/crystal/:id/confirm', (req: Request, res: Response) => {
        try {
            const crystal = confirmFormal(req.params.id, {
                name: typeof req.body?.name === 'string' ? req.body.name : undefined,
                checklist: req.body?.checklist && typeof req.body.checklist === 'object' ? (req.body.checklist as Checklist) : undefined,
            });
            deps.broadcast('crystal_formalized', { id: crystal.id, name: crystal.name, type: crystal.type });
            res.json(crystal);
        } catch (err) {
            fail(res, err);
        }
    });

    app.post('/api/crystal/:id/cancel', (req: Request, res: Response) => {
        try {
            res.json(cancelCrystallization(req.params.id, req.body?.keepObserving !== false));
        } catch (err) {
            fail(res, err);
        }
    });
}

/** turnText is a stored message's text parts joined, '' when it is gone. */
function turnText(anchorId: string): string {
    const msg = databaseService.getMessageById(anchorId);
    return msg
        ? (msg.message.parts ?? []).map(p => ((p as { type?: string; text?: string }).type === 'text' ? (p as { text?: string }).text : '')).join(' ')
        : '';
}

/** localStamp is an ISO time as local "2026-12-01 14:03", '' when unreadable. */
function localStamp(iso: string): string {
    const d = new Date(iso);
    if (!iso || Number.isNaN(d.getTime())) return '';
    const p = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

/** recordedAt is a material's line prefix: "（记录于 2026-12-01 14:03）". */
export function recordedAt(iso: string): string {
    const t = localStamp(iso);
    return t ? `（记录于 ${t}）` : '';
}

/** timeSpan is the 时间 field drawn from the materials: their day, or first to last day. */
export function timeSpan(sources: Array<{ at: string }>): string {
    const days = sources
        .map(s => localStamp(s.at).slice(0, 10))
        .filter(Boolean)
        .sort();
    if (!days.length) return '';
    const first = days[0];
    const last = days[days.length - 1];
    return first === last ? first : `${first} 至 ${last}`;
}

/** sourceSummary is the 来源 field drawn from the materials: "2 段对话、1 条笔记". */
export function sourceSummary(sources: Array<{ tag: string }>): string {
    const turns = sources.filter(s => s.tag.startsWith('turn:')).length;
    const notes = sources.filter(s => s.tag.startsWith('note:')).length;
    const parts: string[] = [];
    if (turns) parts.push(`${turns} 段对话`);
    if (notes) parts.push(`${notes} 条笔记`);
    return '来自 ' + parts.join('、');
}

/**
 * parsePrefillJSON reads the clerk's answer: bare JSON, fenced JSON, or JSON
 * with a sentence around it (tool models often add one) — the outermost
 * {...} is tried when the whole text is not JSON.
 */
export function parsePrefillJSON(raw: string): unknown {
    const cleaned = raw.replace(/^```(?:json)?\s*|\s*```$/g, '').trim();
    try {
        return JSON.parse(cleaned);
    } catch {
        /* fall through */
    }
    const a = cleaned.indexOf('{');
    const b = cleaned.lastIndexOf('}');
    if (a >= 0 && b > a) {
        try {
            return JSON.parse(cleaned.slice(a, b + 1));
        } catch {
            /* not JSON */
        }
    }
    return null;
}

function prefillFieldLabel(field: string): string {
    const h = FIELD_HINTS[field];
    if (!h) return '';
    const i = h.indexOf('——');
    return (i > 0 ? h.slice(0, i) : h).trim();
}

export function buildBareTagMap(tags: readonly string[]): Map<string, string> {
    const bare = new Map<string, string>();
    const ambig = new Set<string>();
    for (const tag of tags) {
        const i = tag.indexOf(':');
        if (i < 0 || i + 1 >= tag.length) continue;
        const b = tag.slice(i + 1);
        if (bare.has(b) && bare.get(b) !== tag) {
            ambig.add(b);
            bare.delete(b);
        } else if (!ambig.has(b)) {
            bare.set(b, tag);
        }
    }
    return bare;
}

export function normalizePrefillTag(raw: string, validTags: ReadonlySet<string>, bareTags: ReadonlyMap<string, string>): string {
    let t = raw.trim();
    if (validTags.has(t)) return t;
    if (t.startsWith('[')) t = t.slice(1).trim();
    const close = t.indexOf(']');
    if (close >= 0) t = t.slice(0, close).trim();
    t = t.replace(/[\s（(].*$/, '').trim();
    if (validTags.has(t)) return t;
    return bareTags.get(t) ?? '';
}

export function lookupPrefillEntry(parsed: Record<string, unknown>, field: string): { value?: unknown; sources?: string | unknown[] } | null {
    const direct = parsed[field];
    if (direct && typeof direct === 'object' && !Array.isArray(direct)) {
        return direct as { value?: unknown; sources?: string | unknown[] };
    }
    const wantLower = field.toLowerCase();
    const wantLabel = prefillFieldLabel(field);
    for (const [k, v] of Object.entries(parsed)) {
        if (!v || typeof v !== 'object' || Array.isArray(v)) continue;
        const kt = k.trim();
        const kl = kt.toLowerCase();
        const matched =
            kl === wantLower ||
            (wantLabel !== '' && kt === wantLabel) ||
            kl.startsWith(`${wantLower}（`) ||
            kl.startsWith(`${wantLower}(`) ||
            kl.startsWith(`${wantLower}：`) ||
            kl.startsWith(`${wantLower}:`);
        if (matched) return v as { value?: unknown; sources?: string | unknown[] };
    }
    return null;
}

export function unwrapPrefillObject(parsed: Record<string, unknown>, emptyFields: readonly string[]): Record<string, unknown> {
    for (const f of emptyFields) {
        if (lookupPrefillEntry(parsed, f)) return parsed;
    }
    for (const wrapper of ['checklist', 'fields', 'data', 'result']) {
        const inner = parsed[wrapper];
        if (inner && typeof inner === 'object' && !Array.isArray(inner)) {
            for (const f of emptyFields) {
                if (lookupPrefillEntry(inner as Record<string, unknown>, f)) {
                    return inner as Record<string, unknown>;
                }
            }
        }
    }
    return parsed;
}
