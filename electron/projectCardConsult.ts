/**
 * Project-card consultant — "talk it over with Alma" without leaving the card.
 *
 * A person filling in a project card often does not know what each field is
 * for, so they kept closing the card to ask in a chat and coming back to type
 * (Discord report). This is a thin, card-scoped advisor that opens BESIDE the
 * card: it sees the saved card and config, the unsaved draft, every field's
 * meaning and its legal values, and answers only what it is asked.
 *
 * Discipline (same as proposals): it explains, suggests and offers wording —
 * it never fills, ticks or saves. There is no write path from here to the
 * card; the person copies what they like into the fields themselves.
 *
 * The transcript lives in the project folder (`.alma/project-card-consult.json`)
 * so it travels with the project. When it grows past the context budget the
 * older part is folded into a summary that keeps confirmed trade-offs, the
 * reasons behind them and open questions; the original messages stay in the
 * file and in the UI.
 */
import type { Application, Request, Response } from 'express';
import * as fs from 'fs';
import * as path from 'path';
import { app as electronApp } from './headless/electron-shim';
import { databaseService } from './database-sqlite';
import { isBotLaneThread } from './bot-lane';
import { getEffectiveToolModel } from './tool-model';
import { parseModelString } from './model-utils';
import { getAIModelByProviderId } from './ai-model';
import { parseProjectCard, parseProjectConfig, type ProjectCard, type ProjectConfig } from './projectCard';
import { resolveReference } from './references/registry';
import { renderReferenceCard } from './references/context';
import { extractInlineReferences } from '../shared/lib/references/core';

export interface ConsultMessage {
    id: string;
    role: 'user' | 'assistant';
    content: string;
    at: string;
    /** Which model answered (assistant rows only). */
    model?: string;
}

export interface ConsultTranscript {
    version: 1;
    messages: ConsultMessage[];
    /** Older turns folded into prose; `throughId` is the last message it covers. */
    summary?: { text: string; throughId: string; count: number; at: string };
}

/** What the card dialog currently shows — possibly unsaved. */
interface ConsultDraft {
    card?: { brief?: string; focus?: string; resume?: Array<{ uri: string; label: string }> };
    /** Present only while the run-config editor is open. */
    config?: Partial<ProjectConfig> | null;
    cardDirty?: boolean;
}

interface ConsultOption {
    value: string;
    label?: string;
    hint?: string;
}

interface ConsultOptions {
    models?: ConsultOption[];
    agents?: ConsultOption[];
    skills?: ConsultOption[];
    tools?: ConsultOption[];
    mcpServers?: ConsultOption[];
}

const FILE_NAME = 'project-card-consult.json';
/** Characters of retained conversation before older turns get folded away. */
const COMPACT_AT_CHARS = 24_000;
/** How many recent messages always stay verbatim after a fold. */
const KEEP_RECENT = 6;
const MAX_QUESTION = 8_000;
/** @-referenced objects whose contents are resolved into the prompt. */
const MAX_REFERENCED = 10;
/** Body excerpt per referenced object, and for all of them together. */
const REF_BODY_CHARS = 2_000;
const REF_TOTAL_CHARS = 14_000;

function transcriptPath(ws: { id: string; path: string }): string {
    // In the project folder when there is one; otherwise userData so the
    // conversation still survives (the UI never sees the difference).
    try {
        if (ws.path && fs.existsSync(ws.path) && fs.statSync(ws.path).isDirectory()) {
            return path.join(ws.path, '.alma', FILE_NAME);
        }
    } catch {
        /* fall through */
    }
    return path.join(electronApp.getPath('userData'), 'project-consults', `${ws.id}.json`);
}

export function readConsultTranscript(ws: { id: string; path: string }): ConsultTranscript {
    try {
        const raw = fs.readFileSync(transcriptPath(ws), 'utf8');
        const parsed = JSON.parse(raw) as Partial<ConsultTranscript>;
        if (parsed && Array.isArray(parsed.messages)) {
            return {
                version: 1,
                messages: parsed.messages.filter(m => m && (m.role === 'user' || m.role === 'assistant') && typeof m.content === 'string'),
                summary: parsed.summary && typeof parsed.summary.text === 'string' ? parsed.summary : undefined,
            };
        }
    } catch {
        /* no transcript yet */
    }
    return { version: 1, messages: [] };
}

function writeConsultTranscript(ws: { id: string; path: string }, transcript: ConsultTranscript): void {
    const file = transcriptPath(ws);
    fs.mkdirSync(path.dirname(file), { recursive: true });
    const tmp = `${file}.tmp`;
    fs.writeFileSync(tmp, JSON.stringify(transcript, null, 2));
    fs.renameSync(tmp, file);
}

function newId(): string {
    return `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 8)}`;
}

// ---------------------------------------------------------------------------
// Prompt
// ---------------------------------------------------------------------------

const FIELD_GUIDE = `Fields of a project card and what each one is for:
- brief — one or two sentences on what this project IS: its long-term purpose. Stable; rarely changes.
- focus — one sentence on where the work currently stands or should start next. Changes as the project moves.
- resume — pointers (alma:// URIs) to the threads/messages/objects to reopen when picking the project back up. Chosen with the @ picker. What each pointer (and any @-mention typed into brief/focus or the question) actually contains is listed under REFERENCED OBJECTS — use it to judge whether it is the right place to resume from.
Run configuration (applies to every thread in this project):
- preferredAgents ("residents") — managed agent profiles the main agent should prefer delegating to. A preference, not a restriction.
- preferredSkills — skills to favour in this project. A preference, not a restriction.
- defaultModel — provider:model applied when a thread is opened in this project (the person can still switch per thread).
- defaultReasoningEffort — one of: off, low, medium, high, xhigh, max, ultra, persistent. Empty means the model's own default.
- restricted.tools / restricted.mcpServers / restricted.models / restricted.agents / restricted.skills — ALLOW-LISTS: when a list is non-empty, only the listed items may be used in this project; an empty list means unrestricted. Tools that accompany an allowed tool are allowed with it (Bash → BashOutput/KillShell, Task → TaskOutput). This is a capability boundary, NOT a filesystem sandbox — a shell can still leave the folder.
- completionTemplates — named {name, condition} pairs: what "done" means for recurring kinds of work in this project (e.g. name "PR ready", condition "tests pass and CHANGELOG has an entry").`;

const RULES = `You are the project-card consultant inside Alma, a desktop AI agent app. A person is filling in the project card next to you and asks you things while they type.

Hard rules:
1. You ONLY explain, suggest and offer wording. You CANNOT fill in, tick, select or save anything, and you have no tool to do so. Never say you changed, set or saved something; when you suggest a value, say the person can put it in themselves.
2. Ground every suggestion in the field guide and the AVAILABLE OPTIONS listed below. Never invent a model, agent, skill, tool or MCP server that is not listed. If the list is empty or something is missing, say so.
3. Distinguish SAVED from DRAFT. The saved card/config is what Alma currently applies; the draft is what the person has typed but not saved. Treat your own earlier suggestions as suggestions, not as decisions — only what appears in the saved or draft state has been decided by the person.
4. Answer what was asked, concisely, in the language the person writes in. When they ask for wording, give it verbatim (ready to paste) and keep it short. Do not review every field unprompted.
5. Be honest about limits: the boundary is a capability allow-list, not a sandbox; preferences are not enforced.`;

function fmt(v: unknown): string {
    if (v === undefined || v === null || v === '') return '(empty)';
    if (Array.isArray(v)) return v.length ? v.map(x => (typeof x === 'string' ? x : JSON.stringify(x))).join(', ') : '(empty)';
    return typeof v === 'string' ? v : JSON.stringify(v);
}

function describeConfig(cfg: Partial<ProjectConfig> | null | undefined): string[] {
    const r = cfg?.restricted;
    return [
        `preferredAgents: ${fmt(cfg?.preferredAgents)}`,
        `preferredSkills: ${fmt(cfg?.preferredSkills)}`,
        `defaultModel: ${fmt(cfg?.defaultModel)}`,
        `defaultReasoningEffort: ${fmt(cfg?.defaultReasoningEffort)}`,
        `restricted.tools: ${fmt(r?.tools)}`,
        `restricted.mcpServers: ${fmt(r?.mcpServers)}`,
        `restricted.models: ${fmt(r?.models)}`,
        `restricted.agents: ${fmt(r?.agents)}`,
        `restricted.skills: ${fmt(r?.skills)}`,
        `completionTemplates: ${fmt(cfg?.completionTemplates?.map(tp => `${tp.name} — ${tp.condition}`))}`,
    ];
}

function describeCard(card: { brief?: string; focus?: string; resume?: Array<{ uri: string; label: string }> } | null | undefined): string[] {
    return [`brief: ${fmt(card?.brief)}`, `focus: ${fmt(card?.focus)}`, `resume: ${fmt(card?.resume?.map(p => `${p.label} <${p.uri}>`))}`];
}

function diffLines(saved: string[], draft: string[]): string[] {
    const out: string[] = [];
    for (let i = 0; i < draft.length; i++) if (saved[i] !== draft[i]) out.push(draft[i].split(':')[0]);
    return out;
}

function listOptions(label: string, opts: ConsultOption[] | undefined, max = 80): string {
    if (!opts?.length) return `${label}: (none available)`;
    const rows = opts.slice(0, max).map(o => {
        const name = o.label && o.label !== o.value ? `${o.label} [${o.value}]` : o.value;
        return o.hint ? `${name} — ${o.hint.slice(0, 80)}` : name;
    });
    const more = opts.length > max ? ` … and ${opts.length - max} more` : '';
    return `${label} (${opts.length}): ${rows.join('; ')}${more}`;
}

function buildSystemPrompt(input: {
    ws: { id: string; name: string; path: string };
    savedCard: ProjectCard | null;
    savedConfig: ProjectConfig | null;
    draft: ConsultDraft;
    options: ConsultOptions;
    recentTitles: string[];
    summary?: string;
    referenced?: string;
}): string {
    const { ws, savedCard, savedConfig, draft, options } = input;
    const lines: string[] = [RULES, '', FIELD_GUIDE, ''];
    lines.push(`PROJECT: ${ws.name || path.basename(ws.path)} — folder ${ws.path}`);
    if (input.recentTitles.length) lines.push(`Recent conversations in this project: ${input.recentTitles.map(t => JSON.stringify(t)).join(', ')}`);
    lines.push('');
    const savedCardLines = describeCard(savedCard);
    const savedCfgLines = describeConfig(savedConfig);
    lines.push('SAVED CARD (what Alma currently applies):', ...savedCardLines.map(l => `  ${l}`));
    if (savedCard?.proposal) {
        lines.push(
            `  pending agent proposal (NOT confirmed): ${fmt({ brief: savedCard.proposal.brief, focus: savedCard.proposal.focus, reason: savedCard.proposal.reason })}`
        );
    }
    lines.push('SAVED RUN CONFIG:', ...savedCfgLines.map(l => `  ${l}`));
    lines.push('');
    if (draft.card && draft.cardDirty) {
        const draftLines = describeCard(draft.card);
        const changed = diffLines(savedCardLines, draftLines);
        lines.push(`DRAFT CARD (typed, NOT saved yet${changed.length ? `; differs from saved in: ${changed.join(', ')}` : '; identical to saved'}):`);
        lines.push(...draftLines.map(l => `  ${l}`));
    } else {
        lines.push('DRAFT CARD: no unsaved edits — the card fields show the saved values.');
    }
    if (draft.config) {
        const draftCfg = describeConfig(draft.config);
        const changed = diffLines(savedCfgLines, draftCfg);
        lines.push(
            `DRAFT RUN CONFIG (editor open, NOT saved yet${changed.length ? `; differs from saved in: ${changed.join(', ')}` : '; identical to saved'}):`
        );
        lines.push(...draftCfg.map(l => `  ${l}`));
    } else {
        lines.push('DRAFT RUN CONFIG: the run-config editor is closed — no unsaved config edits.');
    }
    lines.push('');
    lines.push('AVAILABLE OPTIONS (the only legal values):');
    lines.push(`  ${listOptions('models (provider:model)', options.models)}`);
    lines.push(`  ${listOptions('agents', options.agents)}`);
    lines.push(`  ${listOptions('skills', options.skills)}`);
    lines.push(`  ${listOptions('tools', options.tools, 120)}`);
    lines.push(`  ${listOptions('MCP servers', options.mcpServers)}`);
    lines.push('  reasoning effort: off, low, medium, high, xhigh, max, ultra, persistent');
    if (input.referenced) lines.push('', input.referenced);
    if (input.summary) {
        lines.push('', 'EARLIER IN THIS CONSULTATION (summary of the folded-away part — confirmed trade-offs, their reasons, open questions):', input.summary);
    }
    return lines.join('\n');
}

// ---------------------------------------------------------------------------
// Referenced objects
// ---------------------------------------------------------------------------

/**
 * The card's resume pointers and any @-mention in brief/focus/the question are
 * alma:// URIs. The consultant has no tools, so without this it only ever saw
 * `label <alma://thread/…>` and could not tell what a pointer leads to
 * (Discord: "咨询只能看到 @内容 的字符代码"). Resolve each one and hand over its
 * card plus a bounded excerpt of its body — for conversations the tail, since
 * "where to resume" is about where it ended.
 */
function collectReferenced(savedCard: ProjectCard | null, draft: ConsultDraft, question: string): Array<{ uri: string; label: string }> {
    const out = new Map<string, string>();
    const add = (uri: string | undefined, label: string | undefined) => {
        if (uri && !out.has(uri)) out.set(uri, label || uri);
    };
    for (const card of [draft.card, savedCard]) {
        for (const p of card?.resume ?? []) add(p?.uri, p?.label);
        for (const text of [card?.brief, card?.focus]) for (const t of extractInlineReferences(text)) add(t.ref.uri, t.label);
    }
    for (const t of extractInlineReferences(question)) add(t.ref.uri, t.label);
    return Array.from(out, ([uri, label]) => ({ uri, label })).slice(0, MAX_REFERENCED);
}

function excerpt(body: string, max: number, tail: boolean): string {
    const t = body.trim();
    if (t.length <= max) return t;
    if (!tail) return t.slice(0, max).trimEnd() + '\n…';
    const head = Math.floor(max * 0.25);
    return `${t.slice(0, head).trimEnd()}\n… (${t.length - max} chars omitted) …\n${t.slice(t.length - (max - head)).trimStart()}`;
}

export async function buildReferencedSection(refs: Array<{ uri: string; label: string }>, workspaceId: string): Promise<string> {
    if (!refs.length) return '';
    const resolved = await Promise.all(refs.map(r => resolveReference(r.uri, { full: true }, { workspaceId }).catch(() => null)));
    const lines = ['REFERENCED OBJECTS (what the @-pointers above lead to — read-only context; you cannot open anything else):'];
    let budget = REF_TOTAL_CHARS;
    refs.forEach((ref, i) => {
        const r = resolved[i];
        if (!r) {
            lines.push(`- @${ref.label} → ${ref.uri} (could not be resolved)`);
            return;
        }
        // Drop the card's `→ alma …` command hints: they are for agents with a
        // shell, and this consultant has none.
        lines.push(
            renderReferenceCard(r, ref.label)
                .split('\n')
                .filter(l => !/^\s*→ /.test(l))
                .join('\n')
        );
        let body = r.body?.trim();
        // A thread transcript opens with a reading-rules preamble; start at the
        // first turn so the excerpt's head budget goes to the conversation.
        if (body && r.kind === 'thread') {
            const firstTurn = body.indexOf('\n### ');
            if (firstTurn > 0) body = body.slice(firstTurn + 1);
        }
        if (!body || budget <= 0) return;
        const text = excerpt(body, Math.min(REF_BODY_CHARS, budget), r.kind === 'thread');
        budget -= text.length;
        lines.push('  content:', ...text.split('\n').map(l => `    ${l}`));
    });
    return lines.join('\n');
}

// ---------------------------------------------------------------------------
// Model
// ---------------------------------------------------------------------------

/** Model for the card's one-shot helpers (consult + draft): the pick, the
 *  project default, the chat default, the tool model, then any enabled model
 *  (a one-model setup may have none of the defaults set). */
export async function resolveConsultModel(requested: string | undefined, savedConfig: ProjectConfig | null): Promise<{ id: string; model: unknown } | null> {
    const candidates: string[] = [];
    if (requested) candidates.push(requested);
    if (savedConfig?.defaultModel) candidates.push(savedConfig.defaultModel);
    try {
        const settings = databaseService.getSettings();
        const parsed = settings ? JSON.parse(settings.settingsData) : null;
        if (typeof parsed?.chat?.defaultModel === 'string' && parsed.chat.defaultModel) candidates.push(parsed.chat.defaultModel);
    } catch {
        /* ignore */
    }
    const tool = await getEffectiveToolModel();
    if (tool.model) candidates.push(tool.model);
    for (const p of databaseService.getAllProviders()) {
        if (!p.enabled || p.type === 'acp' || !Array.isArray(p.models) || !p.models[0]) continue;
        candidates.push(`${p.id}:${p.models[0]}`);
    }
    for (const id of candidates) {
        const parsed = parseModelString(id);
        if (!parsed) continue;
        const model = await getAIModelByProviderId(parsed.providerId, parsed.modelId, { usage: { purpose: 'tool' } }).catch(() => null);
        if (model) return { id, model };
    }
    return null;
}

/** Why a one-shot call came back without text, in words the pane can show. */
export function emptyAnswerError(modelId: string, finishReason: string | undefined, reasoningText: string | undefined): string {
    const thought = reasoningText && reasoningText.trim() ? ' (it only produced thinking)' : '';
    return `${modelId} returned no answer${thought}, finish reason: ${finishReason ?? 'unknown'}. Try again or pick another model.`;
}

function retained(transcript: ConsultTranscript): ConsultMessage[] {
    if (!transcript.summary) return transcript.messages;
    const idx = transcript.messages.findIndex(m => m.id === transcript.summary?.throughId);
    return idx >= 0 ? transcript.messages.slice(idx + 1) : transcript.messages;
}

/**
 * The consultation as draft input: the summary of folded turns plus the most
 * recent ones, newest kept when it runs long. Drafting from the consult pane
 * reads this so the proposal reflects what was discussed there.
 */
export function consultDigestForDraft(ws: { id: string; path: string }, maxChars = 6000): string {
    const transcript = readConsultTranscript(ws);
    const lines = retained(transcript).map(m => `${m.role === 'user' ? 'User' : 'Consultant'}: ${m.content}`);
    let body = '';
    for (let i = lines.length - 1; i >= 0; i--) {
        if (body.length + lines[i].length > maxChars) break;
        body = `${lines[i]}\n\n${body}`;
    }
    const summary = transcript.summary?.text ? `Earlier (summarized): ${transcript.summary.text.slice(0, 1500)}\n\n` : '';
    return (summary + body).trim();
}

/**
 * Fold older retained turns into the summary once they outgrow the budget.
 * Keeps the last KEEP_RECENT messages verbatim. Failure leaves the transcript
 * untouched — the prompt then just drops the oldest turns for this call.
 */
async function maybeCompact(transcript: ConsultTranscript, model: unknown): Promise<ConsultTranscript> {
    const live = retained(transcript);
    const chars = live.reduce((n, m) => n + m.content.length, 0);
    if (chars <= COMPACT_AT_CHARS || live.length <= KEEP_RECENT + 2) return transcript;
    const fold = live.slice(0, live.length - KEEP_RECENT);
    try {
        const { generateText } = await import('ai');
        const result = await generateText({
            model: model as never,
            system: 'You condense a consultation about a project card (its brief, focus, resume pointers and run configuration). Write a compact summary in the language of the conversation that keeps: (1) every trade-off the person CONFIRMED and why; (2) suggestions that were made but NOT confirmed, marked as such; (3) open questions still to decide. Plain text, no preamble, no markdown headings.',
            prompt: [
                transcript.summary ? `Existing summary of even earlier turns:\n${transcript.summary.text}\n\nNewer turns to fold in:` : 'Turns to summarise:',
                ...fold.map(m => `${m.role === 'user' ? 'PERSON' : 'CONSULTANT'}: ${m.content}`),
            ].join('\n\n'),
            abortSignal: AbortSignal.timeout(60_000),
        });
        const text = result.text?.trim();
        if (!text) return transcript;
        const count = (transcript.summary?.count ?? 0) + fold.length;
        return { ...transcript, summary: { text, throughId: fold[fold.length - 1].id, count, at: new Date().toISOString() } };
    } catch (err) {
        console.warn('[ProjectCardConsult] compaction failed:', err instanceof Error ? err.message : err);
        return transcript;
    }
}

// ---------------------------------------------------------------------------
// Routes
// ---------------------------------------------------------------------------

export function registerProjectCardConsultRoutes(app: Application): void {
    const wsOf = (req: Request, res: Response) => {
        const ws = databaseService.getWorkspaceById(req.params.id) as
            | { id: string; name: string; path: string; projectCard?: string | null; projectConfig?: string | null }
            | null
            | undefined;
        if (!ws) {
            res.status(404).json({ error: 'Workspace not found' });
            return null;
        }
        return ws;
    };

    app.get('/api/workspaces/:id/project-card/consult', (req: Request, res: Response) => {
        const ws = wsOf(req, res);
        if (!ws) return;
        res.json({ transcript: readConsultTranscript(ws), file: transcriptPath(ws) });
    });

    app.delete('/api/workspaces/:id/project-card/consult', (req: Request, res: Response) => {
        const ws = wsOf(req, res);
        if (!ws) return;
        try {
            fs.rmSync(transcriptPath(ws), { force: true });
        } catch {
            /* nothing to remove */
        }
        res.json({ transcript: { version: 1, messages: [] } satisfies ConsultTranscript });
    });

    app.post('/api/workspaces/:id/project-card/consult', async (req: Request, res: Response) => {
        const ws = wsOf(req, res);
        if (!ws) return;
        const question = typeof req.body?.question === 'string' ? req.body.question.trim().slice(0, MAX_QUESTION) : '';
        if (!question) return res.status(400).json({ error: 'question is required' });
        const draft: ConsultDraft = req.body?.draft && typeof req.body.draft === 'object' ? req.body.draft : {};
        const options: ConsultOptions = req.body?.options && typeof req.body.options === 'object' ? req.body.options : {};
        const requestedModel = typeof req.body?.model === 'string' ? req.body.model : undefined;

        const savedCard = parseProjectCard(ws.projectCard);
        const savedConfig = parseProjectConfig(ws.projectConfig);
        const resolved = await resolveConsultModel(requestedModel, savedConfig);
        if (!resolved)
            return res
                .status(503)
                .json({ error: 'No model available to consult — pick a default model for the project or configure a tool model in Settings → General.' });

        let transcript = readConsultTranscript(ws);
        const userMsg: ConsultMessage = { id: newId(), role: 'user', content: question, at: new Date().toISOString() };
        transcript = { ...transcript, messages: [...transcript.messages, userMsg] };
        // Persist the question first so a model failure never loses it.
        writeConsultTranscript(ws, transcript);

        transcript = await maybeCompact(transcript, resolved.model);
        const live = retained(transcript);
        // Hard ceiling for the prompt even when compaction failed.
        let budget = COMPACT_AT_CHARS * 1.5;
        const window: ConsultMessage[] = [];
        for (let i = live.length - 1; i >= 0; i--) {
            budget -= live[i].content.length;
            if (budget < 0 && window.length >= 2) break;
            window.unshift(live[i]);
        }

        const recentTitles = databaseService
            .getThreadsByWorkspaceId(ws.id)
            .filter(t => !isBotLaneThread(t))
            .slice(0, 10)
            .map(t => t.title)
            .filter((t): t is string => typeof t === 'string' && t.length > 0);
        const referenced = await buildReferencedSection(collectReferenced(savedCard, draft, question), ws.id).catch(err => {
            console.warn('[ProjectCardConsult] resolving references failed:', err);
            return '';
        });
        const system = buildSystemPrompt({ ws, savedCard, savedConfig, draft, options, recentTitles, summary: transcript.summary?.text, referenced });

        try {
            const { generateText } = await import('ai');
            const result = await generateText({
                model: resolved.model as never,
                system,
                messages: window.map(m => ({ role: m.role, content: m.content })),
                abortSignal: AbortSignal.timeout(120_000),
            });
            const text = result.text?.trim();
            if (!text) {
                console.warn('[ProjectCardConsult] empty answer', {
                    model: resolved.id,
                    finishReason: result.finishReason,
                    reasoningChars: result.reasoningText?.length ?? 0,
                });
                return res.status(502).json({ error: emptyAnswerError(resolved.id, result.finishReason, result.reasoningText), transcript });
            }
            const answer: ConsultMessage = { id: newId(), role: 'assistant', content: text, at: new Date().toISOString(), model: resolved.id };
            transcript = { ...transcript, messages: [...transcript.messages, answer] };
            writeConsultTranscript(ws, transcript);
            return res.json({ answer, transcript });
        } catch (err) {
            // Keep the summary if compaction ran; the question is already on disk.
            writeConsultTranscript(ws, transcript);
            console.error('[ProjectCardConsult] answer failed:', err);
            return res.status(502).json({ error: err instanceof Error ? err.message : 'Consult failed', transcript });
        }
    });
}
