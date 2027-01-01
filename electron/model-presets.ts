/**
 * Model presets (模型方案): a saved set of models for the sub-agents
 * (settings.agents.profiles[].model), the bots (/api/bots/:id) and the chat
 * being looked at (models.thread), applied in one click from the sidebar
 * footer.
 *
 * The presets live in `~/.config/alma/model-presets.json`, beside mcp.json:
 *
 *   { "active": "gpt", "presets": [{ "id": "gpt", "name": "GPT 主档", "models": { "designer": "p:m", "alma": "p:m", "thread": "p:m" } }] }
 *
 * A key of `models` is a sub-agent profile id, a bot slug, `thread`, or one
 * of the global model settings: `toolModel`, `autoCompact`, `opencode` (the
 * last three fall back to `thread`). Applying a preset writes through the
 * same routes a hand edit does (PUT /api/settings, PUT /api/bots/:id,
 * PUT /api/threads/:id), and syncs ~/.config/opencode/opencode.jsonc for
 * herdr's opencode sessions, so what Go owns there stays in one place;
 * anything missing is skipped and reported, never failed as a whole.
 */
import * as fs from 'node:fs';
import * as path from 'node:path';
import { app } from './headless/electron-shim';

export interface ModelPreset {
    id: string;
    name: string;
    /** profile id / bot slug / "thread" → model string. */
    models: Record<string, string>;
}

export interface ModelPresetsFile {
    active: string | null;
    presets: ModelPreset[];
}

/** The key of `models` that means the chat's own model, not an agent's. */
export const MODEL_PRESETS_THREAD = 'thread';
/** settings.toolModel.model; falls back to thread when absent. */
export const MODEL_PRESETS_TOOL_MODEL = 'toolModel';
/** settings.chat.autoCompact.summaryModel; falls back to thread when absent. */
export const MODEL_PRESETS_AUTO_COMPACT = 'autoCompact';
/** ~/.config/opencode/opencode.jsonc's model; falls back to thread when absent. */
export const MODEL_PRESETS_OPENCODE = 'opencode';

const GLOBAL_MODEL_KEYS = new Set([
    MODEL_PRESETS_THREAD,
    MODEL_PRESETS_TOOL_MODEL,
    MODEL_PRESETS_AUTO_COMPACT,
    MODEL_PRESETS_OPENCODE,
]);

/** ~/.config/opencode/opencode.jsonc — what herdr's opencode sessions read. */
export function opencodeConfigPath(): string {
    return path.join(app.getPath('home'), '.config', 'opencode', 'opencode.jsonc');
}

const OPENCODE_BASE_URLS: Record<string, string> = {
    deepseek: 'https://api.deepseek.com/v1',
    'opencode-go': 'https://opencode.ai/inference/go/openai/v1',
};

const OPENCODE_PROVIDER_NAMES: Record<string, string> = {
    deepseek: 'DeepSeek',
    'opencode-go': 'OpenCode Go',
};

function objectAt(value: unknown): Record<string, unknown> {
    return value && typeof value === 'object' && !Array.isArray(value)
        ? { ...(value as Record<string, unknown>) }
        : {};
}

/** JSONC (comments, trailing commas) to something JSON.parse accepts. */
function stripJsonc(text: string): string {
    let out = '';
    let i = 0;
    while (i < text.length) {
        const ch = text[i];
        const next = text[i + 1];
        if (ch === '"' || ch === "'") {
            const quote = ch;
            out += ch;
            i++;
            while (i < text.length) {
                const c = text[i];
                out += c;
                if (c === '\\' && i + 1 < text.length) {
                    out += text[i + 1];
                    i += 2;
                    continue;
                }
                i++;
                if (c === quote) break;
            }
            continue;
        }
        if (ch === '/' && next === '/') {
            i += 2;
            while (i < text.length && text[i] !== '\n' && text[i] !== '\r') i++;
            continue;
        }
        if (ch === '/' && next === '*') {
            i += 2;
            while (i < text.length && !(text[i] === '*' && text[i + 1] === '/')) i++;
            i += 2;
            continue;
        }
        out += ch;
        i++;
    }
    return out.replace(/,\s*([}\]])/g, '$1');
}

function dateStamp(d: Date): string {
    const p = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}`;
}

function providerFromApi(list: unknown, id: string): Record<string, unknown> | undefined {
    const items = Array.isArray(list)
        ? list
        : list && typeof list === 'object' && Array.isArray((list as Record<string, unknown>).providers)
          ? ((list as Record<string, unknown>).providers as unknown[])
          : [];
    for (const item of items) {
        if (item && typeof item === 'object' && !Array.isArray(item)) {
            const p = item as Record<string, unknown>;
            if (p.id === id) return p;
        }
    }
    return undefined;
}

/**
 * Writes `model` (providerId:modelId) into ~/.config/opencode/opencode.jsonc:
 * top-level model as provider/model, and that provider's baseURL + apiKey
 * (read from Alma's providers, never hard-coded). Other fields and providers
 * are kept; the first edit of the day backs the file up beside it.
 */
async function syncOpencodeConfig(model: string, api: ModelPresetsApi, file: string): Promise<void> {
    const colon = model.indexOf(':');
    const provider = colon > 0 ? model.slice(0, colon) : '';
    const modelId = colon > 0 ? model.slice(colon + 1) : '';
    if (!provider || !modelId) throw new Error(`model "${model}" is not provider:model`);

    const providers = await api.getProviders();
    const almaProvider = providerFromApi(providers, provider);
    if (!almaProvider) throw new Error(`provider ${provider} not found`);

    let config: Record<string, unknown> = {};
    const exists = fs.existsSync(file);
    if (exists) {
        const raw = fs.readFileSync(file, 'utf8').replace(/^\uFEFF/, '');
        if (raw.trim()) {
            const parsed: unknown = JSON.parse(stripJsonc(raw));
            if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
                throw new Error('opencode.jsonc is not a JSON object');
            }
            config = { ...(parsed as Record<string, unknown>) };
        }
    }

    const providersConfig = objectAt(config.provider);
    const entry = objectAt(providersConfig[provider]);
    const options = objectAt(entry.options);
    const baseURL =
        OPENCODE_BASE_URLS[provider] ||
        (typeof almaProvider.baseURL === 'string' && almaProvider.baseURL.trim()) ||
        (typeof options.baseURL === 'string' && options.baseURL.trim()) ||
        '';
    if (baseURL) options.baseURL = baseURL;
    const apiKey = typeof almaProvider.apiKey === 'string' ? almaProvider.apiKey.trim() : '';
    if (apiKey) options.apiKey = apiKey;
    entry.options = options;
    if (typeof entry.npm !== 'string' || !entry.npm) entry.npm = '@ai-sdk/openai-compatible';
    if (typeof entry.name !== 'string' || !entry.name) {
        entry.name = OPENCODE_PROVIDER_NAMES[provider] || provider;
    }
    providersConfig[provider] = entry;
    config.provider = providersConfig;
    config.model = `${provider}/${modelId}`;

    fs.mkdirSync(path.dirname(file), { recursive: true });
    if (exists) {
        const bak = `${file}.bak-${dateStamp(new Date())}`;
        if (!fs.existsSync(bak)) fs.copyFileSync(file, bak);
    }
    fs.writeFileSync(file, `${JSON.stringify(config, null, 2)}\n`, 'utf8');
}

/** A bad request (400) or an unknown preset (404). */
export class ModelPresetsError extends Error {
    status: number;
    constructor(message: string, status = 400) {
        super(message);
        this.name = 'ModelPresetsError';
        this.status = status;
    }
}

/** ~/.config/alma/model-presets.json — beside mcp.json. */
export function modelPresetsPath(): string {
    return path.join(app.getPath('home'), '.config', 'alma', 'model-presets.json');
}

const empty = (): ModelPresetsFile => ({ active: null, presets: [] });

/** validateModelPresets is PUT /api/model-presets' check: presets is an array with unique ids. */
export function validateModelPresets(input: unknown): ModelPresetsFile {
    if (!input || typeof input !== 'object' || Array.isArray(input)) {
        throw new ModelPresetsError('Invalid model presets data');
    }
    const body = input as Record<string, unknown>;
    if (body.presets !== undefined && !Array.isArray(body.presets)) {
        throw new ModelPresetsError('presets must be an array');
    }
    const raw = Array.isArray(body.presets) ? body.presets : [];
    const presets: ModelPreset[] = [];
    const seen = new Set<string>();
    for (let i = 0; i < raw.length; i++) {
        const item = raw[i];
        if (!item || typeof item !== 'object' || Array.isArray(item)) {
            throw new ModelPresetsError(`presets[${i}] must be an object`);
        }
        const p = item as Record<string, unknown>;
        const id = typeof p.id === 'string' ? p.id.trim() : '';
        if (!id) throw new ModelPresetsError(`presets[${i}].id is required`);
        if (seen.has(id)) throw new ModelPresetsError(`duplicate preset id: ${id}`);
        seen.add(id);
        const name = typeof p.name === 'string' && p.name.trim() ? p.name.trim() : id;
        const models: Record<string, string> = {};
        const rawModels = p.models;
        if (rawModels && typeof rawModels === 'object' && !Array.isArray(rawModels)) {
            for (const [k, v] of Object.entries(rawModels as Record<string, unknown>)) {
                const key = k.trim();
                if (!key || typeof v !== 'string' || !v.trim()) continue;
                models[key] = v.trim();
            }
        }
        presets.push({ id, name, models });
    }
    // A preset that is gone cannot stay active (a typo in a hand-edited file
    // must not leave the sidebar chip without a scheme to name).
    const active = typeof body.active === 'string' && seen.has(body.active) ? body.active : null;
    return { active, presets };
}

/** readModelPresets: a missing or unreadable file is an empty list, not an error. */
export function readModelPresets(file: string = modelPresetsPath()): ModelPresetsFile {
    let raw: string;
    try {
        raw = fs.readFileSync(file, 'utf8');
    } catch {
        return empty();
    }
    try {
        return validateModelPresets(JSON.parse(raw));
    } catch (err) {
        console.warn('[model-presets] ignoring unreadable file:', err instanceof Error ? err.message : String(err));
        return empty();
    }
}

/** saveModelPresets writes the file (making its folder) and returns what it wrote. */
export function saveModelPresets(data: ModelPresetsFile, file: string = modelPresetsPath()): ModelPresetsFile {
    const clean = validateModelPresets(data);
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, `${JSON.stringify(clean, null, 2)}\n`, 'utf8');
    return clean;
}

/** What a preset left behind: the keys it set, and the ones it could not. */
export interface ModelPresetApplied {
    profiles: string[];
    bots: string[];
    thread: string;
    skipped: { key: string; reason: string }[];
}

export interface ModelPresetActivateResult {
    active: string | null;
    applied: ModelPresetApplied;
}

/**
 * The server the activation writes through. `apiModelPresets(base)` is the
 * live one; tests pass their own.
 */
export interface ModelPresetsApi {
    /** GET /api/settings — its agents.profiles name the sub-agent profiles. */
    getSettings(): Promise<Record<string, unknown>>;
    /** PUT /api/settings — the same store the Settings window writes. */
    putSettings(patch: Record<string, unknown>): Promise<void>;
    /** PUT /api/bots/:id { model } */
    putBotModel(idOrSlug: string, model: string): Promise<void>;
    /** PUT /api/threads/:id { model } */
    putThreadModel(threadId: string, model: string): Promise<void>;
    /** GET /api/providers — where opencode's provider apiKey comes from. */
    getProviders(): Promise<unknown>;
}

async function errorText(response: Response): Promise<string> {
    try {
        const body = (await response.json()) as { error?: unknown };
        if (typeof body.error === 'string' && body.error) return body.error;
    } catch {
        /* not JSON: fall through to the status line */
    }
    return `${response.status} ${response.statusText}`.trim();
}

/** apiModelPresets talks to the server at base (its public, loopback address). */
export function apiModelPresets(base: string): ModelPresetsApi {
    const root = base.replace(/\/+$/, '');
    const call = async (method: string, route: string, body?: unknown): Promise<unknown> => {
        const response = await fetch(root + route, {
            method,
            headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
            body: body === undefined ? undefined : JSON.stringify(body),
        });
        if (!response.ok) throw new ModelPresetsError(await errorText(response), response.status);
        const text = await response.text();
        return text ? JSON.parse(text) : {};
    };
    return {
        async getSettings() {
            return (await call('GET', '/api/settings')) as Record<string, unknown>;
        },
        async putSettings(patch) {
            await call('PUT', '/api/settings', patch);
        },
        async putBotModel(idOrSlug, model) {
            await call('PUT', `/api/bots/${encodeURIComponent(idOrSlug)}`, { model });
        },
        async putThreadModel(threadId, model) {
            await call('PUT', `/api/threads/${encodeURIComponent(threadId)}`, { model, skipUpdatedAt: true });
        },
        async getProviders() {
            return await call('GET', '/api/providers');
        },
    };
}

/**
 * activateModelPreset applies preset `id`: the sub-agent profiles' models,
 * then the bots', then the chat's own when a threadId was given, and writes
 * `active` back to the file. Keys the settings, the bots or the thread do not
 * have are listed in `applied.skipped`; the rest still applies.
 */
export async function activateModelPreset(
    id: string,
    threadId: string,
    api: ModelPresetsApi,
    file: string = modelPresetsPath()
): Promise<ModelPresetActivateResult> {
    const data = readModelPresets(file);
    const preset = data.presets.find(p => p.id === id);
    if (!preset) throw new ModelPresetsError(`No model preset with id ${id}`, 404);

    const applied: ModelPresetApplied = { profiles: [], bots: [], thread: '', skipped: [] };
    const threadModel = preset.models[MODEL_PRESETS_THREAD] ?? '';
    const autoCompactModel = preset.models[MODEL_PRESETS_AUTO_COMPACT] || threadModel;
    const toolModel = preset.models[MODEL_PRESETS_TOOL_MODEL] || threadModel;
    const opencodeModel = preset.models[MODEL_PRESETS_OPENCODE] || threadModel;
    const others = Object.keys(preset.models).filter(k => !GLOBAL_MODEL_KEYS.has(k));
    const needsSettings = others.length > 0 || !!threadModel || !!autoCompactModel || !!toolModel;

    // 1. Settings: the sub-agent profiles, the chat's default and compaction
    //    summary models, and the tool model — all in the Settings store.
    if (needsSettings) {
        let settings: Record<string, unknown> | null = null;
        try {
            settings = await api.getSettings();
        } catch (err) {
            // No profile list to match against: every key falls through to the
            // bots below, and this says why nothing in settings was set.
            applied.skipped.push({ key: 'settings', reason: err instanceof Error ? err.message : String(err) });
        }
        if (settings) {
            const agents = objectAt(settings.agents);
            let profiles: Record<string, unknown>[] = [];
            if (Array.isArray(agents.profiles)) {
                profiles = (agents.profiles as unknown[]).map(p =>
                    p && typeof p === 'object' && !Array.isArray(p) ? { ...(p as Record<string, unknown>) } : {}
                );
            }
            const next = profiles.slice();
            const candidate: string[] = [];
            for (const key of others) {
                const at = next.findIndex(p => typeof p.id === 'string' && p.id === key);
                if (at < 0) continue;
                next[at] = { ...next[at], model: preset.models[key] };
                candidate.push(key);
            }
            const patch: Record<string, unknown> = {};
            if (candidate.length > 0) patch.agents = { ...agents, profiles: next };
            let touchedAutoCompact = false;
            let touchedToolModel = false;
            let touchedChat = false;
            const chat = objectAt(settings.chat);
            if (threadModel) {
                chat.defaultModel = threadModel;
                touchedChat = true;
            }
            if (autoCompactModel) {
                chat.autoCompact = { ...objectAt(chat.autoCompact), summaryModel: autoCompactModel };
                touchedChat = true;
                touchedAutoCompact = true;
            }
            if (touchedChat) patch.chat = chat;
            if (toolModel) {
                patch.toolModel = { ...objectAt(settings.toolModel), model: toolModel };
                touchedToolModel = true;
            }
            if (Object.keys(patch).length > 0) {
                try {
                    await api.putSettings(patch);
                    applied.profiles = candidate;
                } catch (err) {
                    const reason = err instanceof Error ? err.message : String(err);
                    for (const key of candidate) {
                        applied.skipped.push({ key, reason: `settings not saved: ${reason}` });
                    }
                    if (touchedAutoCompact) {
                        applied.skipped.push({ key: MODEL_PRESETS_AUTO_COMPACT, reason: `settings not saved: ${reason}` });
                    }
                    if (touchedToolModel) {
                        applied.skipped.push({ key: MODEL_PRESETS_TOOL_MODEL, reason: `settings not saved: ${reason}` });
                    }
                }
            } else {
                applied.profiles = candidate;
            }
        }
    }

    // 2. Whatever is left is a bot slug (a profile id the settings do not have
    //    is tried as one too, and reported if it is neither).
    for (const key of others) {
        if (applied.profiles.includes(key)) continue;
        try {
            await api.putBotModel(key, preset.models[key]);
            applied.bots.push(key);
        } catch (err) {
            const reason = err instanceof Error ? err.message : String(err);
            applied.skipped.push({ key, reason: reason || 'unknown profile or bot' });
        }
    }

    // 3. The chat's own model, only for the thread the client named.
    if (threadId && threadModel) {
        try {
            await api.putThreadModel(threadId, threadModel);
            applied.thread = threadId;
        } catch (err) {
            const reason = err instanceof Error ? err.message : String(err);
            applied.skipped.push({ key: MODEL_PRESETS_THREAD, reason: reason || `thread ${threadId} not found` });
        }
    }

    // 4. opencode (herdr's sessions read ~/.config/opencode/opencode.jsonc).
    if (opencodeModel) {
        try {
            await syncOpencodeConfig(opencodeModel, api, opencodeConfigPath());
        } catch (err) {
            const reason = err instanceof Error ? err.message : String(err);
            applied.skipped.push({ key: MODEL_PRESETS_OPENCODE, reason });
        }
    }

    // 5. Remember which scheme is on.
    try {
        saveModelPresets({ active: preset.id, presets: data.presets }, file);
    } catch (err) {
        const reason = err instanceof Error ? err.message : String(err);
        applied.skipped.push({ key: 'active', reason: `not saved: ${reason}` });
    }
    return { active: preset.id, applied };
}
