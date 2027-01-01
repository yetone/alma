/**
 * Regression tests for preserving turn `visionInput` across run_script (PTC)
 * tool invocations (both Node-held PTC sessions and Go ptchost `X-Alma-Go-Ptc`
 * forwarded sessions).
 */
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { describe, expect, it, vi } from 'vitest';

vi.mock('./ptcStats', () => ({ ptcStats: { recordRun: () => {} } }));
vi.mock('../database-sqlite', () => ({ databaseService: { getSettings: () => null } }));

const { ptcOpenSession, ptcDiscardSession } = await import('./ptcExecutorTool');
const { buildPtcInvokeToolContext, parseGoPtcContextHeader, ptcSessionManager } = await import('./ptcSession');
const { toolHooksContext, wrapToolsWithHooks } = await import('./toolHooks');
const { readTool } = await import('./read');

// Minimal valid 1x1 PNG (67 bytes) so readTool exercises the real image path.
const ONE_BY_ONE_PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/p9sAAAAASUVORK5CYII=', 'base64');

const encodeGoPtcHeader = (payload: unknown): string => Buffer.from(JSON.stringify(payload), 'utf8').toString('base64');

describe('PTC session visionInput preservation', () => {
    it('captures tri-state visionInput (true / false / undefined) on ptcOpenSession', () => {
        const siblings = { Read: readTool };
        const state = { siblingTools: siblings, apiBaseUrl: 'http://127.0.0.1:23001', almaBin: '/bin/alma' };

        const sTrue = toolHooksContext.runWithContext({ threadId: 'th', messageId: 'ms', visionInput: true }, () => ptcOpenSession(state, 'call-true'));
        const liveTrue = ptcSessionManager.verify(sTrue.id, sTrue.token)!;
        expect(liveTrue.context.visionInput).toBe(true);
        ptcDiscardSession(sTrue.id);

        const sFalse = toolHooksContext.runWithContext({ threadId: 'th', messageId: 'ms', visionInput: false }, () => ptcOpenSession(state, 'call-false'));
        const liveFalse = ptcSessionManager.verify(sFalse.id, sFalse.token)!;
        expect(liveFalse.context.visionInput).toBe(false);
        ptcDiscardSession(sFalse.id);

        const sUndef = toolHooksContext.runWithContext({ threadId: 'th', messageId: 'ms' }, () => ptcOpenSession(state, 'call-undef'));
        const liveUndef = ptcSessionManager.verify(sUndef.id, sUndef.token)!;
        expect(liveUndef.context.visionInput).toBeUndefined();
        expect('visionInput' in liveUndef.context).toBe(false);
        ptcDiscardSession(sUndef.id);
    });

    it('parses X-Alma-Go-Ptc header with tri-state visionInput and ignores non-boolean values', () => {
        const withTrue = parseGoPtcContextHeader(
            encodeGoPtcHeader({
                threadId: 'th-1',
                messageId: 'm-1',
                source: 'ptc-sandbox',
                parentToolCallId: 'tc-1',
                turnId: 'tu-1',
                visionInput: true,
            })
        );
        expect(withTrue).toEqual({
            turnId: 'tu-1',
            context: {
                threadId: 'th-1',
                messageId: 'm-1',
                source: 'ptc-sandbox',
                parentToolCallId: 'tc-1',
                visionInput: true,
            },
        });

        const withFalse = parseGoPtcContextHeader(encodeGoPtcHeader({ threadId: 'th-1', messageId: 'm-1', turnId: 'tu-1', visionInput: false }));
        expect(withFalse?.context.visionInput).toBe(false);

        // Backwards-compatible when omitted.
        const omitted = parseGoPtcContextHeader(encodeGoPtcHeader({ threadId: 'th-1', messageId: 'm-1', turnId: 'tu-1' }));
        expect(omitted?.context.visionInput).toBeUndefined();
        expect('visionInput' in omitted!.context).toBe(false);

        // Non-boolean values are ignored (stay undefined / fail-closed).
        for (const bad of [null, 'true', 'false', 1, 0, {}, []]) {
            const parsed = parseGoPtcContextHeader(encodeGoPtcHeader({ threadId: 'th-1', messageId: 'm-1', turnId: 'tu-1', visionInput: bad }));
            expect(parsed?.context.visionInput).toBeUndefined();
            expect('visionInput' in parsed!.context).toBe(false);
        }

        // Invalid headers return null.
        expect(parseGoPtcContextHeader(undefined)).toBeNull();
        expect(parseGoPtcContextHeader('')).toBeNull();
        expect(parseGoPtcContextHeader(Buffer.from('not-json').toString('base64'))).toBeNull();
        expect(parseGoPtcContextHeader(encodeGoPtcHeader(['not', 'an', 'object']))).toBeNull();
    });

    it('preserves tri-state vision gating for Read image and screenshot tools across Node and Go PTC paths', async () => {
        const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'alma-ptc-vision-'));
        const imgPath = path.join(dir, 'sample.png');
        const txtPath = path.join(dir, 'note.txt');
        await fs.writeFile(imgPath, ONE_BY_ONE_PNG);
        await fs.writeFile(txtPath, 'hello ptc\n');

        try {
            const wrapped = wrapToolsWithHooks({
                Read: readTool,
                BrowserScreenshot: {
                    description: 'fake browser screenshot',
                    execute: async () => ({ success: true, image_base64: 'AAAA', width: 10, height: 10 }),
                },
                ChromeRelayScreenshot: {
                    description: 'fake relay screenshot',
                    execute: async () => ({ success: true, image_base64: 'BBBB', width: 10, height: 10 }),
                },
            }) as unknown as Record<string, { execute: (input: unknown, opts: unknown) => Promise<unknown> }>;

            const state = { siblingTools: wrapped, apiBaseUrl: 'http://127.0.0.1:23001', almaBin: '/bin/alma' };

            const invokeViaNodeSession = async (turnVision: boolean | undefined, toolName: string, args: Record<string, unknown>) => {
                const s = toolHooksContext.runWithContext(
                    { threadId: 'th', messageId: 'ms', ...(turnVision !== undefined ? { visionInput: turnVision } : {}) },
                    () => ptcOpenSession(state, 'call-1')
                );
                try {
                    const live = ptcSessionManager.verify(s.id, s.token)!;
                    const toolObj = live.tools[toolName] as { execute: (input: unknown, opts: unknown) => Promise<unknown> };
                    const invokeCtx = buildPtcInvokeToolContext(live.context);
                    expect(invokeCtx.rawToolResults).toBe(true);
                    return await toolHooksContext.runWithContext(invokeCtx, () => toolObj.execute(args, { toolCallId: `ptc-${toolName}` }));
                } finally {
                    ptcDiscardSession(s.id);
                }
            };

            const invokeViaGoHeader = async (turnVision: boolean | undefined, toolName: string, args: Record<string, unknown>) => {
                const header = encodeGoPtcHeader({
                    threadId: 'th',
                    messageId: 'ms',
                    source: 'ptc-sandbox',
                    parentToolCallId: 'call-1',
                    turnId: 'tu-1',
                    ...(turnVision !== undefined ? { visionInput: turnVision } : {}),
                });
                const parsed = parseGoPtcContextHeader(header)!;
                const invokeCtx = buildPtcInvokeToolContext(parsed.context);
                expect(invokeCtx.rawToolResults).toBe(true);
                return await toolHooksContext.runWithContext(invokeCtx, () => wrapped[toolName].execute(args, { toolCallId: `go-ptc-${toolName}` }));
            };

            for (const invoke of [invokeViaNodeSession, invokeViaGoHeader]) {
                // visionInput: true -> image Read and screenshots succeed
                const imgRes = (await invoke(true, 'Read', { file_path: imgPath })) as {
                    is_image?: boolean;
                    image_base64?: string;
                    mime_type?: string;
                };
                expect(imgRes.is_image).toBe(true);
                expect(imgRes.mime_type).toBe('image/png');
                expect(imgRes.image_base64).toBe(ONE_BY_ONE_PNG.toString('base64'));
                expect(await invoke(true, 'BrowserScreenshot', {})).toEqual({ success: true, image_base64: 'AAAA', width: 10, height: 10 });
                expect(await invoke(true, 'ChromeRelayScreenshot', {})).toEqual({ success: true, image_base64: 'BBBB', width: 10, height: 10 });

                // visionInput: false -> blocked with "does not support" (never "is not confirmed"), text Read still works
                const falseImg = await invoke(false, 'Read', { file_path: imgPath });
                expect(String(falseImg)).toContain('does not support image input');
                expect(String(falseImg)).not.toContain('is not confirmed');
                const falseShot = await invoke(false, 'BrowserScreenshot', {});
                expect(String(falseShot)).toContain('does not support image input');
                expect(String(falseShot)).not.toContain('is not confirmed');
                const falseRelay = await invoke(false, 'ChromeRelayScreenshot', {});
                expect(String(falseRelay)).toContain('does not support image input');
                const falseTxt = (await invoke(false, 'Read', { file_path: txtPath })) as { content: string };
                expect(falseTxt.content).toContain('hello ptc');

                // visionInput: undefined -> blocked with "is not confirmed to support", text Read still works
                const undefImg = await invoke(undefined, 'Read', { file_path: imgPath });
                expect(String(undefImg)).toContain('is not confirmed to support image input');
                const undefShot = await invoke(undefined, 'BrowserScreenshot', {});
                expect(String(undefShot)).toContain('is not confirmed to support image input');
                const undefTxt = (await invoke(undefined, 'Read', { file_path: txtPath })) as { content: string };
                expect(undefTxt.content).toContain('hello ptc');
            }
        } finally {
            await fs.rm(dir, { recursive: true, force: true });
        }
    });
});
