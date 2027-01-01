/**
 * go-bridge(turns): the pieces of run_script a Go turn drives through the
 * bridge's ptc ops (server-go/internal/turns/native_runscript.go) must be the
 * ones Node's own execute uses: the session's tool scope, the savings note
 * and the per-call detail.
 */
import { describe, expect, it, vi } from 'vitest';

const recorded: unknown[] = [];
vi.mock('./ptcStats', () => ({ ptcStats: { recordRun: (r: unknown) => recorded.push(r) } }));
vi.mock('../database-sqlite', () => ({ databaseService: { getSettings: () => null } }));

const { NATIVE_TOOL } = await import('./nativeTool');
const { PTC_EXECUTOR, createPtcExecutorTool, ptcCloseSession, ptcDiscardSession, ptcOpenSession, ptcPrepare } = await import('./ptcExecutorTool');
const { ptcSessionManager } = await import('./ptcSession');
const { toolHooksContext } = await import('./toolHooks');

describe('run_script for Go turns', () => {
    const siblings = { Read: { description: 'r' }, Task: { description: 't' }, ToolSearch: { description: 's' } };

    it('tags the tool native and keeps its state on it', () => {
        const t = createPtcExecutorTool(siblings, { apiBaseUrl: 'http://127.0.0.1:9', almaBin: '/bin/alma' }) as unknown as Record<symbol, unknown>;
        expect(t[NATIVE_TOOL]).toBe('run_script');
        expect(t[PTC_EXECUTOR]).toEqual({ siblingTools: siblings, apiBaseUrl: 'http://127.0.0.1:9', almaBin: expect.any(String) });
        const prep = ptcPrepare(t[PTC_EXECUTOR] as never);
        expect(prep.apiBaseUrl).toBe('http://127.0.0.1:9');
        expect(prep.preamble).toContain('almaTool');
    });

    it('opens a session without denylisted tools, in the turn context, and closes it with the note', () => {
        const state = { siblingTools: siblings, apiBaseUrl: 'http://x', almaBin: '/a' };
        const s = toolHooksContext.runWithContext({ threadId: 'th', messageId: 'ms' }, () => ptcOpenSession(state, 'call-1'));
        const live = ptcSessionManager.verify(s.id, s.token)!;
        expect(Object.keys(live.tools)).toEqual(['Read']);
        expect(live.context).toEqual({ threadId: 'th', messageId: 'ms', source: 'ptc-sandbox', parentToolCallId: 'call-1' });

        ptcSessionManager.recordCall(s.id, { name: 'Read', args: { path: '/x' }, ok: true, durationMs: 12.6, resultTokens: 50, resultPreview: 'abc' });
        const closed = ptcCloseSession(s.id, 8);
        expect(closed).toEqual({
            toolCalls: [{ name: 'Read', ok: true, durationMs: 13, error: undefined, args: expect.any(String), resultPreview: 'abc', resultTokens: 50 }],
            savedTokens: 42,
            note: 'Only stdout is shown to you; 1 tool result(s) (~50 tokens) stayed in the sandbox, saving ~42 context tokens.',
        });
        expect(recorded.at(-1)).toEqual({ toolCalls: 1, resultTokens: 50, stdoutTokens: 8 });
        expect(ptcSessionManager.verify(s.id, s.token)).toBeNull();

        // Closing an unknown (or discarded) session: no calls, no savings.
        const s2 = ptcOpenSession(state, 'call-2');
        ptcDiscardSession(s2.id);
        expect(ptcSessionManager.verify(s2.id, s2.token)).toBeNull();
        expect(ptcCloseSession(s2.id, 3)).toEqual({
            toolCalls: [],
            savedTokens: 0,
            note: 'Only stdout is shown to you; 0 tool result(s) (~0 tokens) stayed in the sandbox, saving ~0 context tokens.',
        });
    });

    it('propagates visionInput from toolHooksContext onto the opened PTC session', () => {
        const state = { siblingTools: siblings, apiBaseUrl: 'http://x', almaBin: '/a' };

        const sTrue = toolHooksContext.runWithContext({ threadId: 'th', messageId: 'ms', visionInput: true }, () => ptcOpenSession(state, 'call-v1'));
        expect(ptcSessionManager.verify(sTrue.id, sTrue.token)?.context.visionInput).toBe(true);
        ptcDiscardSession(sTrue.id);

        const sFalse = toolHooksContext.runWithContext({ threadId: 'th', messageId: 'ms', visionInput: false }, () => ptcOpenSession(state, 'call-v2'));
        expect(ptcSessionManager.verify(sFalse.id, sFalse.token)?.context.visionInput).toBe(false);
        ptcDiscardSession(sFalse.id);

        const sUndef = toolHooksContext.runWithContext({ threadId: 'th', messageId: 'ms' }, () => ptcOpenSession(state, 'call-v3'));
        expect(ptcSessionManager.verify(sUndef.id, sUndef.token)?.context).not.toHaveProperty('visionInput');
        ptcDiscardSession(sUndef.id);
    });
});
