/**
 * PhoneBrowser* tools: drive the browser inside the user's paired phone
 * (the Android app's WebView), over the phone's own network and sign-ins.
 * The counterpart of Browser* (the sidebar browser on this computer).
 *
 * Which one to use is the model's judgement, informed by where the user
 * is talking from — see the phone-browser skill. Nothing here routes
 * automatically.
 *
 * Commands travel over /ws/phone-browser to the phone
 * (electron/phone-browser-hub.ts). If the phone browser is not connected
 * every tool returns an explicit error instead of pretending.
 *
 * Deliberately NOT tagNativeTool'd: the Go turn runner hands these back
 * to Node (/turn/tool), where the hub lives.
 */
import { tool, zodSchema, jsonSchema } from 'ai';
import { z } from 'zod';
import { phoneBrowserHub } from '../phone-browser-hub';
import { imageNotLoadedNotice, modelCanSeeImages } from './toolHooks';

async function run(action: string, args: Record<string, unknown> = {}, timeoutMs?: number) {
    const r = await phoneBrowserHub.command(action, args, timeoutMs);
    if (!r.ok) return { __error: r.error || `Phone browser "${action}" failed` };
    return r.data ?? {};
}

const str = (v: unknown) => (typeof v === 'string' ? v : '');
const bool = (v: unknown) => v === true;

// ---- PhoneBrowserOpen ----

export const phoneBrowserOpenTool = tool({
    description:
        'Open a URL in the browser inside the user\'s phone (their phone network, their phone sign-ins — e.g. Douyin/Xiaohongshu share links that block datacenter IPs). ' +
        'The page shows as a live card in the phone chat, where the user can watch, take over, or stop you. The session persists across calls. ' +
        'When the user is talking from the phone this is usually the natural browser; from the computer, BrowserOpen is. Load the phone-browser skill for the details.',
    inputSchema: zodSchema(z.object({ url: z.string().url().describe('The URL to open in the phone browser') })),
    outputSchema: zodSchema(z.object({ url: z.string(), title: z.string(), error: z.string().optional() })),
    execute: async ({ url }) => {
        const r: any = await run('open', { url }, 60_000);
        return { url: str(r.url) || url, title: str(r.title), ...(r.__error ? { error: r.__error } : {}) };
    },
});

// ---- PhoneBrowserRead ----

export const phoneBrowserReadTool = tool({
    description: 'Read the current phone-browser page as text (title, URL and the visible page text). Read before you click or type.',
    inputSchema: jsonSchema({ type: 'object', properties: {}, required: [], additionalProperties: false }),
    outputSchema: zodSchema(z.object({ url: z.string(), title: z.string(), markdown: z.string(), truncated: z.boolean(), error: z.string().optional() })),
    execute: async () => {
        const r: any = await run('read');
        return { url: str(r.url), title: str(r.title), markdown: str(r.markdown), truncated: bool(r.truncated), ...(r.__error ? { error: r.__error } : {}) };
    },
});

// ---- PhoneBrowserReadDom ----

export const phoneBrowserReadDomTool = tool({
    description:
        'List the interactive elements (links, buttons, inputs) on the current phone-browser page as a JSON array with text and a CSS selector for each. ' +
        'Use it to discover what you can click or type into before PhoneBrowserClick / PhoneBrowserType. Password field values are never included.',
    inputSchema: jsonSchema({ type: 'object', properties: {}, required: [], additionalProperties: false }),
    outputSchema: zodSchema(z.object({ url: z.string(), title: z.string(), elements: z.string(), error: z.string().optional() })),
    execute: async () => {
        const r: any = await run('readDom');
        return { url: str(r.url), title: str(r.title), elements: str(r.elements) || '[]', ...(r.__error ? { error: r.__error } : {}) };
    },
});

// ---- PhoneBrowserClick ----

export const phoneBrowserClickTool = tool({
    description:
        'Click an element in the phone browser by CSS selector (from PhoneBrowserReadDom). The element is scrolled into view first. ' +
        'Actions that leave a trace under the user\'s account (posting, liking, following, submitting) need the user\'s go-ahead first — see the phone-browser skill.',
    inputSchema: zodSchema(z.object({ selector: z.string().describe('CSS selector of the element to click') })),
    outputSchema: zodSchema(z.object({ success: z.boolean(), url: z.string().optional(), title: z.string().optional(), error: z.string().optional() })),
    execute: async ({ selector }) => {
        const r: any = await run('click', { selector });
        return { success: !r.__error && r.success !== false, url: str(r.url) || undefined, title: str(r.title) || undefined, ...(r.__error ? { error: r.__error } : {}) };
    },
});

// ---- PhoneBrowserType ----

export const phoneBrowserTypeTool = tool({
    description:
        'Type text into an input or textarea in the phone browser. Never type passwords or verification codes: when a page asks for those, stop and let the user type them on the phone themselves.',
    inputSchema: zodSchema(
        z.object({
            selector: z.string().describe('CSS selector of the input or textarea element'),
            text: z.string().describe('Text to type into the element'),
            pressEnter: z.boolean().optional().default(false).describe('Whether to press Enter after typing (useful for search boxes)'),
        }),
    ),
    outputSchema: zodSchema(z.object({ success: z.boolean(), error: z.string().optional() })),
    execute: async ({ selector, text, pressEnter }) => {
        const r: any = await run('type', { selector, text, pressEnter: pressEnter === true });
        return { success: !r.__error && r.success !== false, ...(r.__error ? { error: r.__error } : {}) };
    },
});

// ---- PhoneBrowserScroll ----

export const phoneBrowserScrollTool = tool({
    description: 'Scroll the phone-browser page. Positive dy scrolls down (pixels, roughly one screen is 700). Use it to load more of a feed, then PhoneBrowserRead again.',
    inputSchema: zodSchema(
        z.object({
            dy: z.number().optional().default(700).describe('Pixels to scroll down (negative scrolls up)'),
        }),
    ),
    outputSchema: zodSchema(z.object({ success: z.boolean(), scrollY: z.number().optional(), error: z.string().optional() })),
    execute: async ({ dy }) => {
        const r: any = await run('scroll', { dy: dy ?? 700 });
        return { success: !r.__error && r.success !== false, scrollY: typeof r.scrollY === 'number' ? r.scrollY : undefined, ...(r.__error ? { error: r.__error } : {}) };
    },
});

// ---- PhoneBrowserScreenshot ----

export const phoneBrowserScreenshotTool = tool({
    description: 'Screenshot the current phone-browser page as the user sees it on their phone. Use it to see layout, verify an action, or check whether a login/captcha wall is showing.',
    inputSchema: jsonSchema({ type: 'object', properties: {}, required: [], additionalProperties: false }),
    outputSchema: zodSchema(
        z.object({
            success: z.boolean(),
            image_base64: z.string().optional(),
            width: z.number().optional(),
            height: z.number().optional(),
            url: z.string().optional(),
            title: z.string().optional(),
            error: z.string().optional(),
        }),
    ),
    execute: async () => {
        const r: any = await run('screenshot');
        if (r.__error) return { success: false, error: r.__error };
        return {
            success: typeof r.image_base64 === 'string' && r.image_base64.length > 0,
            image_base64: str(r.image_base64) || undefined,
            width: typeof r.width === 'number' ? r.width : undefined,
            height: typeof r.height === 'number' ? r.height : undefined,
            url: str(r.url) || undefined,
            title: str(r.title) || undefined,
        };
    },
    toModelOutput: ({ output: result }) => {
        if (typeof result !== 'object' || result === null) {
            return { type: 'text' as const, value: typeof result === 'string' ? result : String(result ?? '') };
        }
        if (result.success && result.image_base64) {
            if (!modelCanSeeImages()) {
                return { type: 'text' as const, value: `Phone browser screenshot (${result.width}x${result.height}) - ${result.title} (${result.url})\n${imageNotLoadedNotice()}` };
            }
            return {
                type: 'content' as const,
                value: [
                    { type: 'text' as const, text: `Phone browser screenshot (${result.width}x${result.height}) - ${result.title} (${result.url})` },
                    {
                        type: 'file' as const,
                        data: { type: 'data' as const, data: result.image_base64 },
                        mediaType: result.image_base64.startsWith('iVBOR') ? 'image/png' : 'image/jpeg',
                    },
                ],
            };
        }
        return { type: 'text' as const, value: result.error || 'Phone browser screenshot failed' };
    },
});

// ---- PhoneBrowserBack ----

export const phoneBrowserBackTool = tool({
    description: 'Go back one page in the phone browser history.',
    inputSchema: jsonSchema({ type: 'object', properties: {}, required: [], additionalProperties: false }),
    outputSchema: zodSchema(z.object({ success: z.boolean(), url: z.string(), title: z.string(), error: z.string().optional() })),
    execute: async () => {
        const r: any = await run('back');
        return { success: !r.__error && r.success !== false, url: str(r.url), title: str(r.title), ...(r.__error ? { error: r.__error } : {}) };
    },
});

// ---- PhoneBrowserClose ----

export const phoneBrowserCloseTool = tool({
    description: 'Close the phone-browser page and clear the card. Cookies/sign-ins on the phone are kept, so the next open is still signed in.',
    inputSchema: jsonSchema({ type: 'object', properties: {}, required: [], additionalProperties: false }),
    outputSchema: zodSchema(z.object({ closed: z.boolean(), error: z.string().optional() })),
    execute: async () => {
        const r: any = await run('close', {}, 15_000);
        return { closed: !r.__error, ...(r.__error ? { error: r.__error } : {}) };
    },
});
