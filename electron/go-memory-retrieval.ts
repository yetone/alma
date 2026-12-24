/**
 * go-bridge(memory-retrieval): a turn's memory retrieval
 * (retrieveMemoriesForContext) runs in the Go server
 * (server-go/internal/memories/retrieve.go): the incognito and settings
 * checks, the query rewrite, the embedding, the search and the context.
 *
 * Wire: POST /__alma_go/memory-retrieval answers NDJSON events: `progress`
 * (onProgress's stages), then `result`, or `fallback` when Go cannot run it.
 */

import { currentLlmSession, withSessionHeader } from './llm-session';

let goServer: { base: string; secret: string } | null = null;

export function useGoMemoryRetrieval(base: string, secret: string): void {
    goServer = base && secret ? { base, secret } : null;
}

export function goMemoryRetrievalOn(): boolean {
    return goServer !== null;
}

export interface UsedMemory {
    id: string;
    content: string;
}

export interface MemoryRetrievalProgress {
    stage: 'retrieving' | 'ready';
    message: string;
    retrievedMemories?: UsedMemory[];
    /** No embedding provider resolves: the app shows a setup hint (X: Xezn_w). */
    noEmbeddingModel?: boolean;
    /** Why the retrieval failed (the embedding call's error), for the app. */
    error?: string;
}

export interface GoMemoryRetrievalRequest {
    message: string;
    threadId: string;
    userMessageId?: string;
    recallOnly?: boolean;
    userId?: string;
    toolModel?: string;
}

export interface MemoryRetrieval {
    context: string;
    usedMemories: UsedMemory[];
}

/**
 * Runs one retrieval in Go: its result, or null when Go hands it back
 * (fallback) and the caller runs its own. A transport failure throws.
 */
export async function retrieveMemoriesInGo(
    req: GoMemoryRetrievalRequest,
    onProgress?: (progress: MemoryRetrievalProgress) => void
): Promise<MemoryRetrieval | null> {
    const server = goServer;
    if (!server) return null;
    const res = await fetch(server.base + '/__alma_go/memory-retrieval', {
        method: 'POST',
        // The turn's chat names Go's model call as x-session-id (Magpie groups by it).
        headers: withSessionHeader({ 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret }, currentLlmSession()),
        body: JSON.stringify(req),
    });
    if (!res.ok || !res.body) throw new Error(`Go bridge memory-retrieval: HTTP ${res.status}`);
    const decoder = new TextDecoder();
    let buffered = '';
    const reader = res.body.getReader();
    const handle = (line: string): { done: MemoryRetrieval | null } | undefined => {
        if (!line.trim()) return undefined;
        const ev = JSON.parse(line) as Record<string, any>;
        if (ev.type === 'progress') {
            const p: MemoryRetrievalProgress = { stage: ev.stage, message: ev.message };
            if (Array.isArray(ev.retrievedMemories)) p.retrievedMemories = ev.retrievedMemories;
            if (ev.noEmbeddingModel === true) p.noEmbeddingModel = true;
            if (typeof ev.error === 'string') p.error = ev.error;
            onProgress?.(p);
            return undefined;
        }
        if (ev.type === 'result') return { done: ev.result as MemoryRetrieval };
        if (ev.type === 'fallback') {
            console.warn('[GoMemoryRetrieval] fallback:', ev.reason);
            return { done: null };
        }
        return undefined;
    };
    try {
        for (;;) {
            const { value, done } = await reader.read();
            if (value) buffered += decoder.decode(value, { stream: true });
            let nl: number;
            while ((nl = buffered.indexOf('\n')) >= 0) {
                const line = buffered.slice(0, nl);
                buffered = buffered.slice(nl + 1);
                const out = handle(line);
                if (out) return out.done;
            }
            if (done) break;
        }
        const out = handle(buffered);
        if (out) return out.done;
        throw new Error('Go bridge memory-retrieval: stream ended without a result');
    } finally {
        reader.cancel().catch(() => {});
    }
}
