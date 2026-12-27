/**
 * Turn begin S2: a turn's pre-generation workspace snapshot
 * (snapshotService.createSnapshot) is made by the Go server
 * (server-go/internal/snapshots, threadshttp/snapshot.go).
 *
 * Wire: POST /__alma_go/turn/snapshot {workspacePath, message} answers
 * {snapshot: {id, timestamp, parentId}}, {error} (Go's createSnapshot
 * failed: the caller logs it as its own failure) or {fallback: reason}
 * (nothing was done; the caller snapshots itself). No answer in time counts
 * as a failure too.
 *
 * The HTTP path (go_call frames off) is bounded too: a Go handler wedged on
 * the folder must not hold the turn forever (#585 follow-up to 8e7f287f0).
 */
import { goBridgeFetch } from './go-call-frame';

export const GO_SNAPSHOT_TIMEOUT_MS = 120_000;

export class GoSnapshotTimeoutError extends Error {
    constructor(message: string) {
        super(message);
        this.name = 'GoSnapshotTimeoutError';
    }
}

let goServer: { base: string; secret: string } | null = null;

export function useGoSnapshot(base: string, secret: string): void {
    goServer = base && secret ? { base, secret } : null;
}

/** The snapshot Go made; undefined when the caller snapshots itself. Throws Go's failure or a timeout. */
export async function createSnapshotInGo(workspacePath: string, message: string, timeoutMs = GO_SNAPSHOT_TIMEOUT_MS): Promise<{ id: string } | undefined> {
    const server = goServer;
    if (!server) return undefined;
    let out: { snapshot?: { id?: unknown }; error?: unknown; fallback?: unknown };
    try {
        const body = JSON.stringify({ workspacePath, message });
        const res = await goBridgeFetch('/__alma_go/turn/snapshot', body, () =>
            fetch(server.base + '/__alma_go/turn/snapshot', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret },
                body,
                signal: AbortSignal.timeout(timeoutMs),
            })
        );
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        out = await res.json();
    } catch (error) {
        // Go took the call and is still reading the folder: a second walk here
        // would wait on the same files, without a limit (postmortem 691, #585).
        if (String(error).includes('no answer from Go')) throw error;
        if (error instanceof Error && (error.name === 'TimeoutError' || error.name === 'AbortError')) {
            console.warn('[GoSnapshot] Go snapshot timed out; skipping Node fallback:', error);
            throw new GoSnapshotTimeoutError(error.message);
        }
        console.warn('[GoSnapshot] bridge failed, snapshotting here:', error);
        return undefined;
    }
    if (out.snapshot && typeof out.snapshot.id === 'string') return { id: out.snapshot.id };
    if (typeof out.error === 'string') throw new Error(out.error);
    if (out.fallback) console.log('[GoSnapshot] fallback:', out.fallback);
    return undefined;
}
