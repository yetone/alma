/**
 * go-bridge(crystal) (server-go/PLAN.md "B21"): with ALMA_GO_CRYSTAL_URL the
 * Go server owns 结晶 — its routes and the turn-end extractor. Node hands it
 * the turn end and answers its questions about what lives here: the thread's
 * user turns (getThreadWithMessages), the tool model's small text and the
 * local embedding model.
 */
import type { Express, Request } from 'express';
import type { UIMessage } from 'ai';
import { uiMessageText } from '../references/messageText';

/** MAX_TURNS_PER_RUN in ./extractor: only these rows are read. */
const MAX_TURNS_PER_RUN = 3;

export interface CrystalGoBridgeDeps {
    getThread(threadId: string): { messages: { id: string; message: UIMessage; timestamp?: string | null }[] } | null | undefined;
    anchorProcessed(anchorId: string): boolean;
    smallText(): ((system: string, prompt: string) => Promise<string | null>) | null;
    embedder: {
        residentModelId(): string | null;
        generateResidentEmbedding(text: string, model: string): Promise<number[]>;
    };
}

/**
 * The turn-end hook: Go's extractor when the gate is on, else Node's own
 * scheduleCrystalExtraction. A failure is logged the way the extractor logs.
 */
export function crystalTurnEnd(goUrl: string, post: (base: string, path: string, body: unknown) => Promise<unknown>, threadId: string, local: () => void): void {
    if (!goUrl) return local();
    void post(goUrl, '/__alma_go/crystal-node', { op: 'turn-end', threadId }).catch(err => {
        console.warn('[Crystal] extraction failed:', err instanceof Error ? err.message : err);
    });
}

export function registerCrystalGoBridge(app: Express, authorized: (req: Request) => boolean, deps: CrystalGoBridgeDeps): void {
    app.post('/__alma_go/crystal', async (req, res) => {
        if (!authorized(req)) return res.status(403).end();
        const op: unknown = req.body?.op;
        if (op === 'turns') {
            const threadId: unknown = req.body?.threadId;
            if (typeof threadId !== 'string') return res.status(400).end();
            const thread = deps.getThread(threadId);
            if (!thread) return res.json({ found: false, rows: [] });
            const unprocessed = thread.messages.filter(row => row.message.role === 'user' && !deps.anchorProcessed(row.id));
            const firstRead = Math.max(unprocessed.length - MAX_TURNS_PER_RUN, 0);
            return res.json({
                found: true,
                rows: unprocessed.map((row, i) =>
                    i < firstRead
                        ? { id: row.id }
                        : { id: row.id, text: uiMessageText(row.message) ?? '', day: String(row.timestamp ?? new Date().toISOString()).slice(0, 10) },
                ),
            });
        }
        if (op === 'brief-material') {
            // B85: the brief pipeline's material — Go condenses, cuts and
            // hashes; the text is uiMessageText of each user/assistant row.
            const threadId: unknown = req.body?.threadId;
            if (typeof threadId !== 'string') return res.status(400).end();
            const thread = deps.getThread(threadId);
            if (!thread) return res.json({ found: false, rows: [] });
            const rows = thread.messages
                .filter(row => row.message?.role === 'user' || row.message?.role === 'assistant')
                .map(row => ({ role: row.message.role, text: uiMessageText(row.message) }));
            return res.json({ found: true, rows });
        }
        if (op === 'small-text') {
            const { system, prompt } = req.body ?? {};
            if (typeof system !== 'string' || typeof prompt !== 'string') return res.status(400).end();
            const fn = deps.smallText();
            return res.json({ text: fn ? await fn(system, prompt) : null });
        }
        if (op === 'embed-local') {
            const texts: unknown = req.body?.texts;
            if (!Array.isArray(texts) || !texts.every(t => typeof t === 'string')) return res.status(400).end();
            // Go uses its own resident model directly. Here, embed only with
            // a model already loaded in Node; never load or download one.
            const requested: unknown = req.body?.model;
            const model = typeof requested === 'string' && requested ? requested : deps.embedder.residentModelId();
            if (!model || !deps.embedder.residentModelId()) return res.json({ ready: false });
            const vectors: (number[] | null)[] = [];
            for (const text of texts) {
                try {
                    vectors.push(await deps.embedder.generateResidentEmbedding(text, model));
                } catch {
                    vectors.push(null);
                }
            }
            return res.json({ ready: true, vectors, model });
        }
        res.status(400).end();
    });
}
