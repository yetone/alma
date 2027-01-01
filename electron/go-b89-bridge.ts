// go-bridge(b89): /api/tts (server-go/PLAN.md "B89"). The Go server owns the
// local-TTS setup, the provider test, the engine catalog and the model and
// voice files; the speech runtime stays here — the sherpa worker, the MLX
// engine workers and their installs are this process's children, and the
// channels' voice replies share them. Go asks for exactly these ops:
//
// 'paths'        {}       → {resources, appPath, sherpa}
// 'runtime'      {}       → {active, running: {id: bool}, installing: {id: state|null}}
// 'synthesize'   {text, context?, cloudFailed?} → {audio} | {error}
// 'generate'     {text, cloudFailed?} → {audio: base64|null} | {error}
//
// cloudFailed (G196): Go's cloud voice failed with this message; the
// on-device voice takes over, or the message is the answer.
// 'prewarm'      {text}   → {ok}
// 'ensure-model' {lang}   → {ok: true} | {error}
// 'cancel-model' {lang}   → {ok: true} (aborts sherpa's in-flight voice download)
// 'install'      {engine} → {ok: true}   (the install reports through ttsEvents)
// 'cancel'       {engine} → {ok: true}
// 'release'      {engine} → {installing}  (worker stopped, install cancelled; Go then deletes the files)

import type express from 'express';

export const B89_ENGINE_IDS = ['cosyvoice2', 'cosyvoice3', 'qwen3'] as const;
type EngineId = (typeof B89_ENGINE_IDS)[number];

export interface B89Deps {
    resourcesPath: () => string;
    appPath: () => string;
    sherpaAvailable: () => Promise<boolean>;
    activeEngine: () => string | null;
    running: (id: EngineId) => boolean;
    installState: (id: EngineId) => unknown;
    synthesize: (text: string, context?: string, cloudFailed?: string) => Promise<string>;
    textToSpeech: (text: string, cloudFailed?: string) => Promise<Buffer | null>;
    prewarm: (text: string) => void;
    ensureModel: (lang: 'zh' | 'en') => Promise<void>;
    cancelModel: (lang: 'zh' | 'en') => void;
    install: (id: EngineId) => Promise<unknown>;
    cancelInstall: (id: EngineId) => void;
    stopEngine: (id: EngineId) => void;
}

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));
const isEngine = (v: unknown): v is EngineId => typeof v === 'string' && (B89_ENGINE_IDS as readonly string[]).includes(v);

export function registerB89GoBridge(app: express.Express, authorized: (req: express.Request) => boolean, deps: B89Deps): void {
    app.post('/__alma_go/tts', async (req, res) => {
        if (!authorized(req)) return res.status(403).end();
        const { op, text, lang, engine, context, cloudFailed } = (req.body ?? {}) as Record<string, unknown>;
        const failed = typeof cloudFailed === 'string' ? cloudFailed : undefined;
        const needsText = op === 'synthesize' || op === 'generate' || op === 'prewarm';
        if (needsText && typeof text !== 'string') return res.status(400).end();
        if ((op === 'install' || op === 'cancel' || op === 'release') && !isEngine(engine)) return res.status(400).end();
        switch (op) {
            case 'paths':
                return res.json({ resources: deps.resourcesPath(), appPath: deps.appPath(), sherpa: await deps.sherpaAvailable() });
            case 'runtime': {
                const running: Record<string, boolean> = {};
                const installing: Record<string, unknown> = {};
                for (const id of B89_ENGINE_IDS) {
                    running[id] = deps.running(id);
                    installing[id] = deps.installState(id) ?? null;
                }
                return res.json({ active: deps.activeEngine() ?? null, running, installing });
            }
            case 'synthesize':
                try {
                    return res.json({ audio: await deps.synthesize(text as string, typeof context === 'string' ? context : undefined, failed) });
                } catch (e) {
                    return res.json({ error: message(e) });
                }
            case 'generate':
                try {
                    const buf = await deps.textToSpeech(text as string, failed);
                    return res.json({ audio: buf ? buf.toString('base64') : null });
                } catch (e) {
                    return res.json({ error: message(e) });
                }
            case 'prewarm':
                try {
                    deps.prewarm(text as string);
                    return res.json({ ok: true });
                } catch {
                    return res.json({ ok: false });
                }
            case 'ensure-model':
                try {
                    await deps.ensureModel(lang === 'en' ? 'en' : 'zh');
                    return res.json({ ok: true });
                } catch (e) {
                    return res.json({ error: message(e) });
                }
            case 'cancel-model':
                deps.cancelModel(lang === 'en' ? 'en' : 'zh');
                return res.json({ ok: true });
            case 'install':
                deps.install(engine as EngineId).catch(() => {
                    // reported through engine-error events
                });
                return res.json({ ok: true });
            case 'cancel':
                deps.cancelInstall(engine as EngineId);
                return res.json({ ok: true });
            case 'release':
                deps.stopEngine(engine as EngineId);
                deps.cancelInstall(engine as EngineId);
                return res.json({ installing: B89_ENGINE_IDS.some(id => deps.installState(id) != null) });
            default:
                return res.status(400).end();
        }
    });
}
