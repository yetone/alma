/**
 * Programmatic Tool Calling (PTC) — session registry.
 *
 * A PTC session scopes which tools sandboxed model-written code may call, and
 * carries the execution context (threadId/messageId) so nested tool calls made
 * from the sandbox are attributed to the right conversation.
 *
 * The sandbox (a separate Bun process) cannot see the in-memory tool map, so it
 * calls back over loopback HTTP (`POST /api/tools/invoke`). Each session hands
 * the sandbox a one-time bearer token; the invoke endpoint verifies the token
 * and only allows tools registered in that session.
 */

import crypto from 'node:crypto';

export interface PtcToolCallRecord {
    name: string;
    args: unknown;
    ok: boolean;
    durationMs: number;
    error?: string;
    /** Estimated tokens of the tool result — kept out of the model's context by PTC. */
    resultTokens?: number;
    /** Truncated preview of the tool result, for UI observability only (never sent to the model). */
    resultPreview?: string;
}

export interface PtcSessionContext {
    threadId: string;
    messageId: string;
    source?: string;
    /** toolCallId of the run_script tool part — lets live inner-call events attach to it. */
    parentToolCallId?: string;
    /** Turn model's image-input capability, forwarded into /api/tools/invoke tool hooks. */
    visionInput?: boolean;
}

/**
 * Decode Go's `X-Alma-Go-Ptc` bridge header (base64 JSON) into a PTC session
 * context and turn id. Returns null on malformed payloads.
 */
export function parseGoPtcContextHeader(raw: string): (PtcSessionContext & { turnId: string }) | null {
    let parsed: unknown;
    try {
        parsed = JSON.parse(Buffer.from(raw, 'base64').toString('utf8'));
    } catch {
        return null;
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null;
    const p = parsed as Record<string, unknown>;
    const str = (v: unknown) => (typeof v === 'string' ? v : '');
    return {
        threadId: str(p.threadId),
        messageId: str(p.messageId),
        source: str(p.source) || undefined,
        parentToolCallId: str(p.parentToolCallId) || undefined,
        ...(typeof p.visionInput === 'boolean' ? { visionInput: p.visionInput } : {}),
        turnId: str(p.turnId),
    };
}

/**
 * Resolve the image-input capability for an ad-hoc `/api/tools/invoke` call
 * scoped to a thread (e.g. the claude-subscription MCP bridge or CLI). Fails
 * closed (`undefined`) when the thread has no model or capability lookup fails.
 */
export async function resolveAdHocPtcVisionInput(
    threadModel: string | null | undefined,
    threadId: string,
    opts: {
        isImageRejected: (model: string) => boolean;
        resolveCapabilities: (model: string, options?: { threadId?: string }) => Promise<{ vision?: boolean }>;
    }
): Promise<boolean | undefined> {
    if (!threadModel) return undefined;
    if (opts.isImageRejected(threadModel)) return false;
    try {
        const caps = await opts.resolveCapabilities(threadModel, { threadId });
        return typeof caps?.vision === 'boolean' ? caps.vision : undefined;
    } catch {
        return undefined;
    }
}

export interface PtcSession {
    id: string;
    token: string;
    /** Resolved AI SDK tool objects the sandbox is allowed to invoke (name -> tool). */
    tools: Record<string, unknown>;
    context: PtcSessionContext;
    createdAt: number;
    calls: PtcToolCallRecord[];
}

// Sessions are short-lived (they live only for the duration of one run_script
// execution) but we expire defensively in case a sandbox is killed mid-run.
const SESSION_TTL_MS = 10 * 60 * 1000;

class PtcSessionManager {
    private sessions = new Map<string, PtcSession>();

    create(tools: Record<string, unknown>, context: PtcSessionContext): PtcSession {
        const id = `ptc-${Date.now()}-${crypto.randomBytes(6).toString('hex')}`;
        const token = crypto.randomBytes(32).toString('hex');
        const session: PtcSession = {
            id,
            token,
            tools,
            context,
            createdAt: Date.now(),
            calls: [],
        };
        this.sessions.set(id, session);
        return session;
    }

    /** Look up a session and verify its bearer token (constant-time compare). */
    verify(id: string | undefined, token: string | undefined): PtcSession | null {
        if (!id || !token) return null;
        const session = this.sessions.get(id);
        if (!session) return null;
        const a = Buffer.from(session.token);
        const b = Buffer.from(token);
        if (a.length !== b.length || !crypto.timingSafeEqual(a, b)) return null;
        return session;
    }

    recordCall(id: string, record: PtcToolCallRecord): void {
        const session = this.sessions.get(id);
        if (session) session.calls.push(record);
    }

    destroy(id: string): PtcSession | null {
        const session = this.sessions.get(id) ?? null;
        this.sessions.delete(id);
        return session;
    }

    /** Remove sessions older than the TTL (defensive cleanup). */
    cleanup(): void {
        const cutoff = Date.now() - SESSION_TTL_MS;
        for (const [id, session] of this.sessions.entries()) {
            if (session.createdAt < cutoff) this.sessions.delete(id);
        }
    }
}

export const ptcSessionManager = new PtcSessionManager();

setInterval(() => ptcSessionManager.cleanup(), 5 * 60 * 1000).unref?.();
