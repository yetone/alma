import { describe, expect, it, vi } from 'vitest';
import { parseGoPtcContextHeader, resolveAdHocPtcVisionInput } from './ptcSession';
import { toolHooksContext, wrapToolsWithHooks } from './toolHooks';

const encodeHeader = (payload: unknown): string => Buffer.from(JSON.stringify(payload), 'utf8').toString('base64');

describe('parseGoPtcContextHeader', () => {
    it('decodes visionInput true and false from X-Alma-Go-Ptc', () => {
        const withTrue = parseGoPtcContextHeader(
            encodeHeader({ threadId: 'th1', messageId: 'm1', source: 'ptc-sandbox', parentToolCallId: 'tc1', turnId: 'tu1', visionInput: true })
        );
        expect(withTrue).toEqual({
            threadId: 'th1',
            messageId: 'm1',
            source: 'ptc-sandbox',
            parentToolCallId: 'tc1',
            turnId: 'tu1',
            visionInput: true,
        });

        const withFalse = parseGoPtcContextHeader(encodeHeader({ threadId: 'th1', messageId: 'm1', turnId: 'tu1', visionInput: false }));
        expect(withFalse?.visionInput).toBe(false);
    });

    it('omits visionInput when absent or non-boolean and rejects malformed headers', () => {
        const withoutVision = parseGoPtcContextHeader(encodeHeader({ threadId: 'th1', messageId: 'm1', turnId: 'tu1' }));
        expect(withoutVision).not.toBeNull();
        expect(withoutVision).not.toHaveProperty('visionInput');

        const nonBool = parseGoPtcContextHeader(encodeHeader({ threadId: 'th1', messageId: 'm1', turnId: 'tu1', visionInput: 'true' }));
        expect(nonBool).not.toBeNull();
        expect(nonBool).not.toHaveProperty('visionInput');

        expect(parseGoPtcContextHeader('not-valid-json')).toBeNull();
        expect(parseGoPtcContextHeader(encodeHeader(['array']))).toBeNull();
    });
});

describe('resolveAdHocPtcVisionInput', () => {
    it('resolves vision from thread model and honors image rejection memory', async () => {
        const resolveCapabilities = vi.fn(async (model: string) => {
            if (model === 'magpie:opendesign/deepseek-v4.1-flash-eco') return { vision: true };
            if (model === 'custom:text-only') return { vision: false };
            return {};
        });

        await expect(
            resolveAdHocPtcVisionInput('magpie:opendesign/deepseek-v4.1-flash-eco', 'th1', {
                isImageRejected: () => false,
                resolveCapabilities,
            })
        ).resolves.toBe(true);
        expect(resolveCapabilities).toHaveBeenCalledWith('magpie:opendesign/deepseek-v4.1-flash-eco', { threadId: 'th1' });

        // Image rejection memory overrides a catalog vision=true claim.
        await expect(
            resolveAdHocPtcVisionInput('magpie:opendesign/deepseek-v4.1-flash-eco', 'th1', {
                isImageRejected: m => m === 'magpie:opendesign/deepseek-v4.1-flash-eco',
                resolveCapabilities,
            })
        ).resolves.toBe(false);

        await expect(
            resolveAdHocPtcVisionInput('custom:text-only', 'th1', {
                isImageRejected: () => false,
                resolveCapabilities,
            })
        ).resolves.toBe(false);

        // Fails closed (undefined) when model is missing, unknown, or lookup throws.
        await expect(
            resolveAdHocPtcVisionInput('custom:unknown', 'th1', {
                isImageRejected: () => false,
                resolveCapabilities,
            })
        ).resolves.toBeUndefined();

        await expect(
            resolveAdHocPtcVisionInput(null, 'th1', {
                isImageRejected: () => false,
                resolveCapabilities,
            })
        ).resolves.toBeUndefined();

        await expect(
            resolveAdHocPtcVisionInput('custom:broken', 'th1', {
                isImageRejected: () => false,
                resolveCapabilities: async () => {
                    throw new Error('db unavailable');
                },
            })
        ).resolves.toBeUndefined();
    });
});

describe('vision gate under /api/tools/invoke context', () => {
    it('allows BrowserScreenshot and image Read when visionInput is true and blocks otherwise', async () => {
        const screenshotExec = vi.fn(async () => ({ success: true, image_base64: 'iVBORw0' }));
        const readExec = vi.fn(async () => ({ content: 'image-data' }));
        const tools = wrapToolsWithHooks({
            BrowserScreenshot: { execute: screenshotExec },
            Read: { execute: readExec },
        }) as {
            BrowserScreenshot: { execute: (args: Record<string, unknown>, opts: { toolCallId: string }) => Promise<unknown> };
            Read: { execute: (args: Record<string, unknown>, opts: { toolCallId: string }) => Promise<unknown> };
        };

        const allowedShot = await toolHooksContext.runWithContext(
            { threadId: 'th1', messageId: 'm1', source: 'ptc-sandbox', rawToolResults: true, visionInput: true },
            () => tools.BrowserScreenshot.execute({}, { toolCallId: 'ptc-1' })
        );
        expect(allowedShot).toEqual({ success: true, image_base64: 'iVBORw0' });
        expect(screenshotExec).toHaveBeenCalledTimes(1);

        const allowedRead = await toolHooksContext.runWithContext(
            { threadId: 'th1', messageId: 'm1', source: 'ptc-sandbox', rawToolResults: true, visionInput: true },
            () => tools.Read.execute({ file_path: '/tmp/shot.png' }, { toolCallId: 'ptc-2' })
        );
        expect(allowedRead).toEqual({ content: 'image-data' });
        expect(readExec).toHaveBeenCalledTimes(1);

        const deniedFalse = await toolHooksContext.runWithContext(
            { threadId: 'th1', messageId: 'm1', source: 'ptc-sandbox', rawToolResults: true, visionInput: false },
            () => tools.BrowserScreenshot.execute({}, { toolCallId: 'ptc-3' })
        );
        expect(String(deniedFalse)).toContain('does not support image input');

        const deniedUnknown = await toolHooksContext.runWithContext({ threadId: 'th1', messageId: 'm1', source: 'ptc-sandbox', rawToolResults: true }, () =>
            tools.BrowserScreenshot.execute({}, { toolCallId: 'ptc-4' })
        );
        expect(String(deniedUnknown)).toContain('is not confirmed to support image input');
        expect(screenshotExec).toHaveBeenCalledTimes(1);
    });
});
