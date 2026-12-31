import { convertToModelMessages, type UIMessage } from 'ai';
import { describe, it, expect, vi } from 'vitest';
import { toolHooksContext, modelCanSeeImages, runWithVisionInput, visionToolBlockReason } from './toolHooks';
import { readTool } from './read';
import { screenshotTool } from './screenshot';
import { browserScreenshotTool } from './browser';
import { chromeRelayScreenshotTool } from './chromeRelay';

vi.mock('./chromeRelayManager', () => ({ chromeRelayManager: {} }));

/**
 * Regression suite for the image-on-a-text-model wedge.
 *
 * Observed on a benchmark run: Read of a 710KB PNG on a text-only model inlined
 * the payload as raw base64 TEXT, the provider returned 502 on every subsequent
 * request, and the task ended with nothing written. Two separate tasks died this
 * way. The invariant these tests pin: no image content part is ever emitted to a
 * model that has not been positively confirmed to have vision.
 */

const IMAGE_OUTPUT = {
    content: 'Image /app/x.png: 4096×4096, image/png, 710.4KB.',
    is_image: true,
    image_base64: 'iVBORw0KGgoAAAANSUhEUg',
    mime_type: 'image/png',
};

// eslint-disable-next-line @typescript-eslint/no-explicit-any
const toModelOutput = (t: any, output: unknown) => t.toModelOutput({ output } as any);

const withVision = <T>(vision: boolean | undefined, fn: () => T): T =>
    toolHooksContext.runWithContext({ threadId: 't', messageId: 'm', visionInput: vision }, fn);

describe('modelCanSeeImages', () => {
    it('is false when no context is set at all', () => {
        expect(modelCanSeeImages()).toBe(false);
    });

    it('is false when capabilities could not be resolved (undefined)', () => {
        // The load-bearing case: models.dev unreachable inside a sandbox leaves
        // vision undefined. Unknown must not read as "probably yes".
        expect(withVision(undefined, modelCanSeeImages)).toBe(false);
    });

    it('is false for a model explicitly without vision', () => {
        expect(withVision(false, modelCanSeeImages)).toBe(false);
    });

    it('is true only for a positively vision-capable model', () => {
        expect(withVision(true, modelCanSeeImages)).toBe(true);
    });
});

describe('Read.toModelOutput', () => {
    it('degrades a stored image to text when the model cannot see', () => {
        const out = withVision(false, () => toModelOutput(readTool, IMAGE_OUTPUT));
        expect(out.type).toBe('text');
        expect(String(out.value)).toContain('[image not loaded');
        expect(String(out.value)).not.toContain(IMAGE_OUTPUT.image_base64);
    });

    it('degrades on unknown capabilities too', () => {
        const out = withVision(undefined, () => toModelOutput(readTool, IMAGE_OUTPUT));
        expect(out.type).toBe('text');
        expect(String(out.value)).not.toContain(IMAGE_OUTPUT.image_base64);
    });

    it('still emits real image content to a vision model', () => {
        const out = withVision(true, () => toModelOutput(readTool, IMAGE_OUTPUT));
        expect(out.type).toBe('content');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        const parts = out.value as any[];
        expect(parts.some(p => p.type === 'file' && p.data?.type === 'data' && p.data?.data === IMAGE_OUTPUT.image_base64)).toBe(true);
    });

    it('emits no deprecated part shape', () => {
        // The flat `image-data` / `file-data` shapes still work, but the SDK
        // warns once per request and the warning has no coordinate in it, so a
        // regression here is invisible until someone reads a benchmark log.
        const out = withVision(true, () => toModelOutput(readTool, IMAGE_OUTPUT));
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        const parts = out.value as any[];
        expect(parts.some(p => p.type === 'image-data' || p.type === 'file-data')).toBe(false);
    });
});

describe('screenshot tools', () => {
    const shot = { success: true, image_base64: 'AAAA', full_image_path: '/tmp/s.png', width: 100, height: 50 };
    const browserShot = { success: true, image_base64: 'AAAA', width: 100, height: 50, url: 'https://x', title: 'X' };

    it('does not capture the desktop at all for a text-only model', async () => {
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        const execute = (screenshotTool as any).execute as (input: { region: 'full' }) => Promise<{ success: boolean; error?: string }>;
        const result = await withVision(false, () => execute({ region: 'full' }));
        expect(result.success).toBe(false);
        expect(result.error).toMatch(/does not support vision/);
    });

    it('Screenshot withholds the payload from a text-only model', () => {
        const out = withVision(false, () => toModelOutput(screenshotTool, shot));
        expect(out.type).toBe('text');
        expect(String(out.value)).not.toContain('AAAA');
        // The path still reaches the agent so it can act on the file another way.
        expect(String(out.value)).toContain('/tmp/s.png');
    });

    it('BrowserScreenshot withholds the payload from a text-only model', () => {
        const out = withVision(false, () => toModelOutput(browserScreenshotTool, browserShot));
        expect(out.type).toBe('text');
        expect(String(out.value)).not.toContain('AAAA');
    });

    it("BrowserScreenshot hands the vision gate's reason to the model as is", () => {
        const reason = visionToolBlockReason('BrowserScreenshot', {}, false)!;
        expect(withVision(false, () => toModelOutput(browserScreenshotTool, reason))).toEqual({ type: 'text', value: reason });
    });

    it("ChromeRelayScreenshot hands the vision gate's reason to the model as is", () => {
        const reason = visionToolBlockReason('ChromeRelayScreenshot', {}, undefined)!;
        expect(reason).toContain('not confirmed');
        expect(toModelOutput(chromeRelayScreenshotTool, reason)).toEqual({ type: 'text', value: reason });
        expect(toModelOutput(chromeRelayScreenshotTool, { success: false })).toEqual({ type: 'text', value: 'Screenshot failed' });
    });

    it('ChromeRelayScreenshot withholds the payload from text-only and unconfirmed models', () => {
        const relayShot = {
            success: true,
            image_base64: 'AAAA',
            full_image_path: '/tmp/chrome.jpg',
            width: 1024,
            height: 768,
            url: 'https://example.test',
            title: 'Example',
        };
        const noVision = withVision(false, () => toModelOutput(chromeRelayScreenshotTool, relayShot));
        expect(noVision.type).toBe('text');
        expect(String(noVision.value)).not.toContain('AAAA');
        expect(String(noVision.value)).toContain('/tmp/chrome.jpg');
        expect(String(noVision.value)).toContain('no vision capability');

        const unknownVision = withVision(undefined, () => toModelOutput(chromeRelayScreenshotTool, relayShot));
        expect(unknownVision.type).toBe('text');
        expect(String(unknownVision.value)).toContain('not confirmed');

        const withVis = withVision(true, () => toModelOutput(chromeRelayScreenshotTool, relayShot));
        expect(withVis.type).toBe('content');
        expect(withVis.value[1]).toMatchObject({ type: 'file', mediaType: 'image/jpeg', filename: '/tmp/chrome.jpg' });
    });

    it('both still deliver images to a vision model with filename attached', () => {
        const shotOut = withVision(true, () => toModelOutput(screenshotTool, shot));
        expect(shotOut.type).toBe('content');
        expect(shotOut.value[1]).toMatchObject({ type: 'file', filename: '/tmp/s.png' });
        expect(withVision(true, () => toModelOutput(browserScreenshotTool, browserShot)).type).toBe('content');
        const readOut = withVision(true, () => toModelOutput(readTool, IMAGE_OUTPUT));
        expect(readOut.type).toBe('content');
        expect(readOut.value[1]).toMatchObject({ type: 'file', filename: '/app/x.png' });
    });
});

describe('replayed history (cross-turn)', () => {
    // Reported on Discord: a vision model Read an image on turn 1; on turn 2 the
    // same tool result reached the model as "[image not loaded: ... no vision
    // capability]". History was converted before the turn's tool-hooks context
    // existed, so toModelOutput saw no capability at all.
    const history: UIMessage[] = [
        { id: 'u1', role: 'user', parts: [{ type: 'text', text: 'look at x.png' }] },
        {
            id: 'a1',
            role: 'assistant',
            parts: [
                {
                    type: 'tool-Read',
                    toolCallId: 'c1',
                    state: 'output-available',
                    input: { file_path: '/app/x.png' },
                    output: IMAGE_OUTPUT,
                } as never,
            ],
        },
        { id: 'u2', role: 'user', parts: [{ type: 'text', text: 'what color is it?' }] },
    ];
    const toolResult = (messages: Awaited<ReturnType<typeof convertToModelMessages>>) => {
        const msg = messages.find(m => m.role === 'tool');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        return (msg?.content as any[]).find(p => p.type === 'tool-result')?.output;
    };
    const convert = () => convertToModelMessages(history, { tools: { Read: readTool } });

    it('a vision model still sees the turn-1 image on turn 2', async () => {
        const output = await runWithVisionInput(true, convert).then(toolResult);
        expect(output.type).toBe('content');
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        expect((output.value as any[]).some(p => p.type === 'file' && p.data?.data === IMAGE_OUTPUT.image_base64)).toBe(true);
    });

    it('overrides a stale capability already in context (model switched)', async () => {
        const output = await withVision(false, () => runWithVisionInput(true, convert)).then(toolResult);
        expect(output.type).toBe('content');
    });

    it('a text-only model still gets text, and is told why', async () => {
        const output = await runWithVisionInput(false, convert).then(toolResult);
        expect(output.type).toBe('text');
        expect(output.value).toContain('has no vision capability');
        expect(output.value).not.toContain(IMAGE_OUTPUT.image_base64);
    });

    it('missing context degrades but does not claim the model lacks vision', async () => {
        const output = await convert().then(toolResult);
        expect(output.type).toBe('text');
        expect(output.value).toContain('not confirmed to support image input');
        expect(output.value).not.toContain('no vision capability');
    });

    it('keeps the rest of the context for code that reads it', () => {
        const ctx = toolHooksContext.runWithContext({ threadId: 't9', messageId: 'm9', source: 'x' }, () =>
            runWithVisionInput(true, () => toolHooksContext.getContext())
        );
        expect(ctx).toMatchObject({ threadId: 't9', messageId: 'm9', source: 'x', visionInput: true });
    });
});
