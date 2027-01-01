/**
 * HTTP surface for references — consumed by the renderer picker/chips and by
 * the `alma ref` CLI (skill-first: the model never gets a dedicated tool, it
 * shells out to the CLI which hits these routes on loopback).
 */
import type { Application, Request, Response } from 'express';
import { REFERENCE_KINDS, parseReferenceUri, type ReferenceKind } from '../../shared/lib/references/core';
import { databaseService } from '../database-sqlite';
import {
    backfillReferenceLinks,
    createManualLink,
    getBacklinks,
    getOutlinks,
    getReferenceGraph,
    getRelated,
    reindexObjectBodies,
    reindexThreadReferences,
    removeManualLink,
} from './links';
import { createSnippetReference, invalidateFileTreeCache, readCronJobs, registerBuiltinReferenceProviders, renameSnippetReference } from './providers';
import { invalidateResolveCache, listReferenceKinds, registerReferenceProvider, resolveReference, resolveReferences, searchReferences } from './registry';
import {
    createScratchReference,
    deleteScratchReference,
    listScratchReferences,
    promoteScratchReference,
    scratchProvider,
    sweepScratchReferences,
} from './scratch';
import { startScratchClock } from './scratchClock';
import { buildReferencedObjectsContext } from './context';
import { createSnippetFromTurns, type SmallTextGenerator } from './extraction';
import { translateSegments } from './translate';
import { evaluateRecipes, markRecipeState } from './recipes';
import { indexTemporalMessage } from './temporalIndex';
import { readCalendarDateSources } from './calendarDateSources';
import { naturalDateRange, parseDateRangeId } from '../../shared/lib/references/dateRange';
import { acknowledgeTimeClues, ignoreTimeClue, indexMessageTimeClues, readTimeClues } from './timeClues';
import { scheduledTimeClues } from './scheduledTimeClues';
import { readTimeClueDays } from './timeClueDays';

export interface ReferenceApiDeps {
    /** Broadcast to /ws/threads subscribers (renderer + bridges). */
    broadcast: (type: string, data: unknown) => void;
    /** Small-model one-shot text generation (title/summary). Null when no tool model. */
    generateSmallText?: SmallTextGenerator | null;
    /** Set when the Go server owns the scratch tray and runs its clock (B21). */
    goRefsUrl?: string;
}

function str(v: unknown): string | undefined {
    if (typeof v === 'string') return v;
    if (Array.isArray(v) && typeof v[0] === 'string') return v[0];
    return undefined;
}

function parseKinds(raw: string | undefined): ReferenceKind[] | undefined {
    if (!raw) return undefined;
    const kinds = raw
        .split(',')
        .map(k => k.trim())
        .filter((k): k is ReferenceKind => (REFERENCE_KINDS as readonly string[]).includes(k));
    return kinds.length ? kinds : undefined;
}

export function registerReferenceRoutes(app: Application, deps: ReferenceApiDeps): void {
    registerBuiltinReferenceProviders();
    registerReferenceProvider(scratchProvider);

    // Temporary references (「加入参考」) — see ./scratch.ts. The clock runs
    // here: once a minute what is due expires (history chips turn to
    // "expired") and rows entering their last three minutes get their one
    // reminder, both announced to every window.
    const sweep = async () => {
        try {
            const { expired, expiring } = await sweepScratchReferences();
            if (expired.length) deps.broadcast('scratch_refs_changed', { reason: 'expired', ids: expired.map(r => r.id) });
            for (const r of expiring) deps.broadcast('scratch_ref_expiring', { id: r.id, label: r.label, kind: r.kind, expiresAt: r.expiresAt });
        } catch (err) {
            console.warn('[References] scratch sweep failed:', err instanceof Error ? err.message : err);
        }
    };
    startScratchClock(sweep, deps.goRefsUrl ?? '');

    app.get('/api/refs/scratch', (_req: Request, res: Response) => {
        try {
            return res.json({ items: listScratchReferences() });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.post('/api/refs/scratch', async (req: Request, res: Response) => {
        const body = (req.body ?? {}) as Parameters<typeof createScratchReference>[0];
        if (!body.kind || !body.payload) return res.status(400).json({ error: 'kind and payload are required' });
        try {
            const created = await createScratchReference(body);
            deps.broadcast('scratch_refs_changed', { reason: 'created', ids: [created.id] });
            return res.json(created);
        } catch (err) {
            return res.status(400).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.delete('/api/refs/scratch/:id', async (req: Request, res: Response) => {
        try {
            const ok = await deleteScratchReference(req.params.id);
            if (ok) deps.broadcast('scratch_refs_changed', { reason: 'deleted', ids: [req.params.id] });
            return res.json({ ok });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    // The user keeps one (升级为 @). Deliberately not a CLI verb: the model
    // may suggest keeping, the person decides.
    app.post('/api/refs/scratch/:id/promote', async (req: Request, res: Response) => {
        try {
            const result = await promoteScratchReference(req.params.id, { threadId: str(req.body?.threadId) ?? null });
            deps.broadcast('scratch_refs_changed', { reason: 'promoted', ids: [req.params.id] });
            if (result.uri.startsWith('alma://snippet/'))
                deps.broadcast('reference_snippet_created', {
                    uri: result.uri,
                    id: result.uri.slice('alma://snippet/'.length),
                    threadId: result.scratch.threadId ?? str(req.body?.threadId) ?? null,
                });
            return res.json(result);
        } catch (err) {
            return res.status(400).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.get('/api/refs/time-clues', (req: Request, res: Response) => {
        const range = parseDateRangeId(str(req.query.rangeId) || '');
        const offset = Number(str(req.query.offset) || '0');
        if (!range || !Number.isSafeInteger(offset) || offset < 0) return res.status(400).json({ error: 'Valid range and offset required' });
        try {
            // Scheduled one-shots ride along with the first page only: they are
            // read live from the job list, not paged out of the clue index.
            const scheduled = offset === 0 ? scheduledTimeClues(readCronJobs(), range, id => databaseService.getThreadById(id)) : [];
            return res.json({ ...readTimeClues(databaseService, range, str(req.query.threadId), offset), scheduled });
        } catch (error) {
            return res.status(422).json({ error: error instanceof Error ? error.message : String(error) });
        }
    });

    app.get('/api/refs/time-clues/days', (req: Request, res: Response) => {
        const range = parseDateRangeId(str(req.query.rangeId) || '');
        if (!range || Date.parse(range.endAt) - Date.parse(range.startAt) > 62 * 86400000) {
            return res.status(400).json({ error: 'Valid range of at most 62 days required' });
        }
        try {
            return res.json(readTimeClueDays(databaseService, range, readCronJobs()));
        } catch (error) {
            return res.status(422).json({ error: error instanceof Error ? error.message : String(error) });
        }
    });

    app.post('/api/refs/time-clues/seen', (req: Request, res: Response) => {
        const { rangeId, ids } = req.body || {};
        const range = typeof rangeId === 'string' ? parseDateRangeId(rangeId) : null;
        if (!range || !Array.isArray(ids) || ids.length > 50 || ids.some(id => typeof id !== 'string' || id.length > 64)) {
            return res.status(400).json({ error: 'Valid range and up to 50 clue IDs required' });
        }
        const today = naturalDateRange('today', new Date(), range.timeZone);
        if (!today || range.startDate !== today.startDate || range.endDate !== today.endDate) {
            return res.status(400).json({ error: 'Seen receipts require the current local day, not past or future dates' });
        }
        try {
            acknowledgeTimeClues(databaseService, range.startDate, ids);
            deps.broadcast('time_clues_seen', { day: range.startDate });
            return res.json({ ok: true });
        } catch (error) {
            return res.status(422).json({ error: error instanceof Error ? error.message : String(error) });
        }
    });

    app.post('/api/refs/time-clues/ignore', (req: Request, res: Response) => {
        const { id } = req.body || {};
        if (typeof id !== 'string' || !id || id.length > 64) return res.status(400).json({ error: 'Clue ID required' });
        try {
            if (!ignoreTimeClue(databaseService, id)) return res.status(404).json({ error: 'Clue not found' });
            deps.broadcast('time_clues_changed', { id });
            return res.json({ ok: true });
        } catch (error) {
            return res.status(422).json({ error: error instanceof Error ? error.message : String(error) });
        }
    });

    app.get('/api/refs/date-calendar', async (req: Request, res: Response) => {
        const range = parseDateRangeId(str(req.query.rangeId) || '');
        if (!range) return res.status(400).json({ error: 'Valid absolute date range required' });
        try {
            return res.json(await readCalendarDateSources(range));
        } catch (error) {
            return res.status(422).json({ error: error instanceof Error ? error.message : String(error) });
        }
    });

    app.post('/api/refs/time-index', async (req: Request, res: Response) => {
        const { threadId, offset = 0, chunkOffset = 0 } = req.body || {};
        if (typeof threadId !== 'string' || !Number.isSafeInteger(offset) || offset < 0 || !Number.isSafeInteger(chunkOffset) || chunkOffset < 0) {
            return res.status(400).json({ error: 'threadId and non-negative integer offsets required' });
        }
        try {
            const result = await indexTemporalMessage(databaseService, deps.generateSmallText || null, threadId, offset, chunkOffset);
            if ('messageId' in result && result.messageId) {
                await indexMessageTimeClues(databaseService, result.messageId);
                deps.broadcast('time_clues_changed', { threadId });
            }
            invalidateResolveCache();
            return res.json(result);
        } catch (error) {
            return res.status(422).json({ error: error instanceof Error ? error.message : String(error) });
        }
    });

    app.get('/api/refs/kinds', (_req: Request, res: Response) => {
        res.json({ kinds: listReferenceKinds() });
    });

    app.get('/api/refs/search', async (req: Request, res: Response) => {
        try {
            const q = str(req.query.q) ?? str(req.query.query) ?? '';
            const kinds = parseKinds(str(req.query.kinds) ?? str(req.query.kind));
            const limit = Number(str(req.query.limit)) || undefined;
            const limitPerKind = Number(str(req.query.limitPerKind)) || undefined;
            const favoritesOnly = str(req.query.favoritesOnly) === 'true';
            const results = await searchReferences(
                { query: q, kinds, limit, limitPerKind, favoritesOnly },
                { threadId: str(req.query.threadId) ?? null, workspaceId: str(req.query.workspaceId) ?? null, timeZone: str(req.query.timeZone), language: str(req.query.lang) }
            );
            res.json({ query: q, results });
        } catch (err) {
            res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    const resolveHandler = async (req: Request, res: Response) => {
        try {
            const body = (req.body ?? {}) as { uri?: string; uris?: string[]; full?: boolean; threadId?: string };
            const single = str(req.query.uri) ?? body.uri;
            const many = Array.isArray(body.uris) ? body.uris : undefined;
            const full = str(req.query.full) === '1' || str(req.query.full) === 'true' || body.full === true;
            const ctx = { threadId: str(req.query.threadId) ?? body.threadId ?? null };
            if (many) {
                const results = await resolveReferences(many.slice(0, 64), { full }, ctx);
                return res.json({ results });
            }
            if (!single) return res.status(400).json({ error: 'uri is required' });
            if (!parseReferenceUri(single)) return res.status(400).json({ error: `Not a reference URI: ${single}` });
            const result = await resolveReference(single, { full }, ctx);
            if (!result) return res.status(404).json({ error: 'not found' });
            return res.json(result);
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    };
    app.get('/api/refs/resolve', resolveHandler);
    app.post('/api/refs/resolve', resolveHandler);

    app.get('/api/refs/backlinks', (req: Request, res: Response) => {
        const uri = str(req.query.uri);
        if (!uri) return res.status(400).json({ error: 'uri is required' });
        const limit = Number(str(req.query.limit)) || 50;
        try {
            return res.json({ uri, backlinks: getBacklinks(uri, limit) });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.get('/api/refs/outlinks', (req: Request, res: Response) => {
        const uri = str(req.query.uri);
        if (!uri) return res.status(400).json({ error: 'uri is required' });
        try {
            return res.json({ uri, outlinks: getOutlinks(uri) });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.get('/api/refs/graph', async (req: Request, res: Response) => {
        const uri = str(req.query.uri);
        if (!uri) return res.status(400).json({ error: 'uri is required' });
        const depth = Number(str(req.query.depth)) || 1;
        try {
            return res.json(await getReferenceGraph(uri, depth, { threadId: str(req.query.threadId) ?? null }));
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.post('/api/refs/backlink-counts', (req: Request, res: Response) => {
        const uris = Array.isArray(req.body?.uris) ? (req.body.uris as string[]).slice(0, 200) : [];
        const canonical = uris.map(u => parseReferenceUri(u)?.uri ?? u);
        try {
            return res.json({ counts: databaseService.countReferenceBacklinks(canonical) });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.get('/api/refs/recent', (req: Request, res: Response) => {
        const limit = Number(str(req.query.limit)) || 20;
        const kind = str(req.query.kind);
        try {
            return res.json({ items: databaseService.getTopReferencedUris(limit, kind) });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    // Snippets
    app.get('/api/refs/snippets', (req: Request, res: Response) => {
        try {
            return res.json({
                snippets: databaseService.listReferenceSnippets({
                    threadId: str(req.query.threadId),
                    query: str(req.query.q),
                    limit: Number(str(req.query.limit)) || 50,
                }),
            });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    // In-place translation of a selection (chat, file preview or the embedded
    // browser): one segment per block, translated together by the tool model,
    // returned in the same order so the caller can write each back where it
    // stood. Nothing is stored — the translation lives only in the DOM.
    app.post('/api/refs/translate', async (req: Request, res: Response) => {
        const body = (req.body ?? {}) as { segments?: unknown; target?: unknown };
        const segments = Array.isArray(body.segments) ? body.segments.filter((s): s is string => typeof s === 'string') : [];
        const target = typeof body.target === 'string' && body.target.trim() ? body.target.trim().slice(0, 40) : 'English';
        if (!segments.length) return res.status(400).json({ error: 'segments are required' });
        if (segments.length > 80 || segments.reduce((n, s) => n + s.length, 0) > 12000) {
            return res.status(413).json({ error: 'Selection too long to translate in place — select less text.' });
        }
        if (!deps.generateSmallText) return res.status(503).json({ error: 'No tool model available — configure one in Settings → General.' });
        try {
            const translations = await translateSegments(segments, target, deps.generateSmallText);
            if (!translations) return res.status(502).json({ error: 'Translation came back unusable — try again.' });
            return res.json({ translations });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.post('/api/refs/snippets', (req: Request, res: Response) => {
        const body = (req.body ?? {}) as { threadId?: string; messageId?: string | null; text?: string; title?: string | null };
        if (!body.threadId || !body.text) return res.status(400).json({ error: 'threadId and text are required' });
        try {
            const created = createSnippetReference({ threadId: body.threadId, messageId: body.messageId ?? null, text: body.text, title: body.title ?? null });
            deps.broadcast('reference_snippet_created', { uri: created.uri, id: created.id, threadId: body.threadId });
            return res.json(created);
        } catch (err) {
            return res.status(400).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    // Create a snippet from selected conversation turns (timeline multi-select).
    app.post('/api/refs/snippets/from-turns', async (req: Request, res: Response) => {
        const body = (req.body ?? {}) as { threadId?: string; anchorMessageIds?: string[]; title?: string | null; aiTitle?: boolean; aiSummary?: boolean };
        if (!body.threadId || !Array.isArray(body.anchorMessageIds) || body.anchorMessageIds.length === 0) {
            return res.status(400).json({ error: 'threadId and anchorMessageIds are required' });
        }
        try {
            const result = await createSnippetFromTurns(
                {
                    threadId: body.threadId,
                    anchorMessageIds: body.anchorMessageIds.slice(0, 40),
                    title: body.title ?? null,
                    aiTitle: body.aiTitle,
                    aiSummary: body.aiSummary,
                },
                deps.generateSmallText ?? null
            );
            deps.broadcast('reference_snippet_created', { uri: result.uri, id: result.id, threadId: body.threadId });
            return res.json(result);
        } catch (err) {
            return res.status(400).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.patch('/api/refs/snippets/:id', (req: Request, res: Response) => {
        const id = req.params.id;
        if (!Object.prototype.hasOwnProperty.call(req.body ?? {}, 'title')) {
            return res.status(400).json({ error: 'title is required' });
        }
        try {
            const result = renameSnippetReference(id, typeof req.body.title === 'string' ? req.body.title : null);
            invalidateResolveCache(result.uri);
            deps.broadcast('reference_snippet_updated', result);
            return res.json(result);
        } catch (err) {
            const message = err instanceof Error ? err.message : String(err);
            return res.status(message === 'Snippet not found' ? 404 : 400).json({ error: message });
        }
    });

    // 合成配方表 — open (filled, not dismissed/extracted) recipes for a thread.
    app.get('/api/refs/recipes', (req: Request, res: Response) => {
        const threadId = str(req.query.threadId);
        if (!threadId) return res.status(400).json({ error: 'threadId is required' });
        try {
            const { open, all } = evaluateRecipes(threadId, str(req.query.lang));
            return res.json({ threadId, open, all });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.post('/api/refs/recipes/state', (req: Request, res: Response) => {
        const body = (req.body ?? {}) as { threadId?: string; recipeId?: string; state?: string };
        if (!body.threadId || !body.recipeId || !['dismissed', 'extracted'].includes(body.state ?? '')) {
            return res.status(400).json({ error: 'threadId, recipeId and state (dismissed|extracted) are required' });
        }
        try {
            markRecipeState(body.threadId, body.recipeId, body.state as 'dismissed' | 'extracted');
            return res.json({ ok: true });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.delete('/api/refs/snippets/:id', (req: Request, res: Response) => {
        const id = req.params.id;
        try {
            const ok = databaseService.deleteReferenceSnippet(id);
            invalidateResolveCache(`alma://snippet/${id}`);
            return res.json({ ok });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    // `alma ref open <uri>` — ask the renderer to navigate to an object.
    app.post('/api/refs/open', (req: Request, res: Response) => {
        const uri = str(req.body?.uri);
        if (!uri || !parseReferenceUri(uri)) return res.status(400).json({ error: 'valid uri is required' });
        deps.broadcast('reference_open', { uri: parseReferenceUri(uri)!.uri, threadId: str(req.body?.threadId) ?? null });
        return res.json({ ok: true });
    });

    // Related objects (manual + body-authored edges, both directions) — the
    // object↔object side of 双链, independent of any message.
    app.get('/api/refs/related', async (req: Request, res: Response) => {
        const uri = str(req.query.uri);
        if (!uri) return res.status(400).json({ error: 'uri is required' });
        try {
            return res.json({ uri, related: await getRelated(uri, { threadId: str(req.query.threadId) ?? null }) });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.post('/api/refs/link', async (req: Request, res: Response) => {
        const body = (req.body ?? {}) as { fromUri?: string; toUri?: string; label?: string | null };
        if (!body.fromUri || !body.toUri) return res.status(400).json({ error: 'fromUri and toUri are required' });
        try {
            await createManualLink(body.fromUri, body.toUri, body.label ?? null);
            invalidateResolveCache();
            deps.broadcast('reference_link_changed', { fromUri: body.fromUri, toUri: body.toUri, op: 'link' });
            return res.json({ ok: true });
        } catch (err) {
            return res.status(400).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    app.post('/api/refs/unlink', (req: Request, res: Response) => {
        const body = (req.body ?? {}) as { fromUri?: string; toUri?: string };
        if (!body.fromUri || !body.toUri) return res.status(400).json({ error: 'fromUri and toUri are required' });
        try {
            const ok = removeManualLink(body.fromUri, body.toUri);
            deps.broadcast('reference_link_changed', { fromUri: body.fromUri, toUri: body.toUri, op: 'unlink' });
            return res.json({ ok });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    // The exact <referenced_objects> block the next generation in this thread
    // would receive — for `alma ref context` and for debugging prompt injection.
    app.get('/api/refs/context', async (req: Request, res: Response) => {
        const threadId = str(req.query.threadId);
        if (!threadId) return res.status(400).json({ error: 'threadId is required' });
        try {
            const thread = databaseService.getThreadWithMessages(threadId);
            if (!thread) return res.status(404).json({ error: 'thread not found' });
            const pinned = thread.workspaceId ? databaseService.getWorkspacePinnedReferences(thread.workspaceId) : [];
            const context = await buildReferencedObjectsContext(
                thread.messages.map(m => m.message),
                { threadId },
                pinned
            );
            return res.json({ threadId, context });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });

    // ------------------------------------------------------------------
    // Project pinned references (双链 scope). Read is open; WRITE is the
    // project-level entry only: the settings UI and the user's own CLI.
    // Model-driven Bash carries ALMA_TOOL_CALL_ID, and `alma workspace pin`
    // refuses under it — no tool exists that mutates pins from a thread.
    // ------------------------------------------------------------------

    app.get('/api/workspaces/:id/pinned-references', (req: Request, res: Response) => {
        const { id } = req.params;
        const workspace = databaseService.getWorkspaceById(id);
        if (!workspace) return res.status(404).json({ error: 'Workspace not found' });
        let own: Array<{ uri: string; label: string }> = [];
        try {
            const parsed = workspace.pinnedReferences ? JSON.parse(workspace.pinnedReferences) : [];
            if (Array.isArray(parsed)) own = parsed.filter(p => typeof p?.uri === 'string');
        } catch {
            /* malformed = empty */
        }
        // `effective` includes worktree-parent pins the workspace inherits.
        return res.json({ own, effective: databaseService.getWorkspacePinnedReferences(id) });
    });

    app.put('/api/workspaces/:id/pinned-references', (req: Request, res: Response) => {
        const { id } = req.params;
        const workspace = databaseService.getWorkspaceById(id);
        if (!workspace) return res.status(404).json({ error: 'Workspace not found' });
        const raw = req.body?.pins;
        if (!Array.isArray(raw)) return res.status(400).json({ error: 'pins must be an array of {uri,label}' });
        if (raw.length > 32) return res.status(400).json({ error: 'too many pins (max 32)' });
        const pins: Array<{ uri: string; label: string }> = [];
        const seen = new Set<string>();
        for (const p of raw) {
            const uri = typeof p?.uri === 'string' ? p.uri.trim() : '';
            const ref = parseReferenceUri(uri);
            if (!ref) return res.status(400).json({ error: `invalid reference uri: ${uri || '(empty)'}` });
            if (seen.has(ref.uri)) continue;
            seen.add(ref.uri);
            pins.push({ uri: ref.uri, label: typeof p?.label === 'string' && p.label.trim() ? p.label.trim() : ref.uri });
        }
        const updated = databaseService.updateWorkspace(id, { pinnedReferences: JSON.stringify(pins) });
        if (!updated) return res.status(404).json({ error: 'Workspace not found' });
        // Like every other workspace-row write, so other windows drop stale pins.
        deps.broadcast('workspace_updated', databaseService.getWorkspaceById(id));
        return res.json({ own: pins, effective: databaseService.getWorkspacePinnedReferences(id) });
    });

    // Maintenance
    app.post('/api/refs/reindex', async (req: Request, res: Response) => {
        try {
            const threadId = str(req.body?.threadId);
            if (threadId) return res.json({ threadId, links: reindexThreadReferences(threadId) });
            invalidateResolveCache();
            invalidateFileTreeCache();
            const messages = backfillReferenceLinks();
            const bodies = await reindexObjectBodies();
            return res.json({ messages: messages ?? { skipped: true }, bodies });
        } catch (err) {
            return res.status(500).json({ error: err instanceof Error ? err.message : String(err) });
        }
    });
}
