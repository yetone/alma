/**
 * go-bridge(title): a thread's auto title (scheduleThreadTitleGeneration)
 * runs in the Go server (server-go/internal/threadshttp/title.go), which
 * keeps the in-flight set, the attempt counts and the fallback requests,
 * asks the tool model, writes the title and broadcasts through
 * broadcastThreadSync. POST /api/threads/:id/regenerate-title is Go's
 * route too (it defers to this process when Go cannot run it).
 *
 * Wire: POST /__alma_go/title/schedule {threadId, messages, noFallback}
 * answers {done: true} (Go took it, or its checks stopped there) or
 * {fallback: reason} (nothing changed; the caller runs its own scheduler).
 */
import type { UIMessage } from 'ai';
import { goBridgeFetch } from './go-call-frame';

let goServer: { base: string; secret: string } | null = null;

export function useGoTitle(base: string, secret: string): void {
    goServer = base && secret ? { base, secret } : null;
}

export function goTitleOn(): boolean {
    return goServer !== null;
}

/** true when Go took the title; false when the caller runs its own. */
export async function scheduleTitleInGo(threadId: string, messages: UIMessage[], noFallback: boolean): Promise<boolean> {
    const server = goServer;
    if (!server) return false;
    try {
        const body = JSON.stringify({ threadId, messages, noFallback });
        const res = await goBridgeFetch('/__alma_go/title/schedule', body, () =>
            fetch(server.base + '/__alma_go/title/schedule', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret },
                body,
            })
        );
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const out = (await res.json()) as { done?: boolean; fallback?: string };
        if (out.done === true) return true;
        if (out.fallback) console.log('[GoTitle] fallback:', out.fallback);
        return false;
    } catch (error) {
        console.warn('[GoTitle] bridge failed, running the title here:', error);
        return false;
    }
}

/** true when Go handled the ACP session_info_update title; false when Node runs its own. */
export async function applyAcpTitleInGo(threadId: string, title: string): Promise<boolean> {
    const server = goServer;
    if (!server) return false;
    try {
        const body = JSON.stringify({ threadId, title });
        const res = await goBridgeFetch('/__alma_go/title/acp', body, () =>
            fetch(server.base + '/__alma_go/title/acp', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret },
                body,
            })
        );
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const out = (await res.json()) as { done?: boolean };
        return out.done === true;
    } catch (error) {
        console.warn('[GoTitle] ACP title bridge failed, applying here:', error);
        return false;
    }
}
