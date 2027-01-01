import { tool, zodSchema, jsonSchema } from 'ai';
import { z } from 'zod';
import { execFile } from 'child_process';
import { writeFile, readFile, rm } from 'fs/promises';
import { tmpdir } from 'os';
import { join } from 'path';
import { promisify } from 'util';
import { asBrowserAgent, chromeRelayManager } from './chromeRelayManager';
import { tagNativeTool } from './nativeTool';
import { imageNotLoadedNotice, modelCanSeeImages } from './toolHooks';

const execFileAsync = promisify(execFile);

// ---- ChromeRelayListTabs ----

const chromeRelayListTabsOutput = z.object({
    tabs: z.array(
        z.object({
            id: z.number(),
            url: z.string(),
            title: z.string(),
            active: z.boolean(),
        })
    ),
});

export const chromeRelayListTabsTool = tool({
    description:
        "List all open tabs in the user's real Chrome browser. Returns tab IDs, URLs, titles, and active state. Use this to discover which tabs are available before interacting with them.",
    inputSchema: jsonSchema({ type: 'object', properties: {}, required: [], additionalProperties: false }),
    outputSchema: zodSchema(chromeRelayListTabsOutput),
    execute: async () => {
        const tabs = await chromeRelayManager.listTabs();
        return { tabs };
    },
});

// ---- ChromeRelayNavigate ----

const chromeRelayNavigateInput = z.object({
    tabId: z.number().optional().describe('Tab ID to navigate. If omitted, creates a new tab.'),
    url: z.string().describe('URL to navigate to'),
});

const chromeRelayNavigateOutput = z.object({
    url: z.string(),
    title: z.string(),
    tabId: z.number(),
});

export const chromeRelayNavigateTool = tool({
    description:
        "Open a URL in the user's own Chrome, signed in as they are, in a tab of your own behind the one they are looking at. If tabId is omitted, creates a new tab; a tab of the user's is left as it is and its page opens in a tab of yours. Open and operate pages in the sidebar browser (BrowserOpen) first, and use this when the user asks for their Chrome, the task is about a page already open there, or the sidebar browser cannot do the job (e.g. it lacks a login). Use ChromeRelayListTabs first to see available tabs.",
    inputSchema: zodSchema(chromeRelayNavigateInput),
    outputSchema: zodSchema(chromeRelayNavigateOutput),
    execute: async ({ tabId, url }) => {
        if (tabId === undefined) {
            const tab = await chromeRelayManager.createTab(url);
            return { url: tab.url, title: tab.title, tabId: tab.id };
        }
        const result = await chromeRelayManager.navigate(tabId, url);
        return { ...result, tabId };
    },
});

// ---- ChromeRelayClick ----

const chromeRelayElementFacts = z.object({
    tag: z.string(),
    id: z.string().optional(),
    text: z.string().optional(),
    href: z.string().optional(),
    type: z.string().optional(),
    name: z.string().optional(),
    visible: z.boolean(),
    hiddenReason: z.string().optional(),
    disabled: z.boolean().optional(),
    readOnly: z.boolean().optional(),
    editable: z.boolean().optional(),
});

const chromeRelayClickInput = z.object({
    tabId: z.number().describe('Tab ID'),
    selector: z.string().describe('A ref from ChromeRelayReadDom (e.g. "e4") or a CSS selector. Prefer the ref — it points at exactly the element you read.'),
    index: z.number().optional().describe('Which match to click when a CSS selector matches several. Default 0 (the first).'),
    allowHidden: z
        .boolean()
        .optional()
        .describe('Click even if the element is invisible to the user (display:none, zero-size…). Default false — a person could not click such an element.'),
});

const chromeRelayClickOutput = z.object({
    success: z.boolean(),
    error: z.string().optional(),
    selector: z.string().optional(),
    element: chromeRelayElementFacts.optional().describe('What was actually clicked'),
    matchCount: z.number().optional().describe('How many elements the selector matched'),
    matchedIndex: z.number().optional().describe('Which of those was clicked'),
    navigated: z.object({ from: z.string(), to: z.string() }).optional().describe('Set when the click changed the page URL'),
    openedTabs: z
        .array(z.object({ id: z.number(), url: z.string(), title: z.string() }))
        .optional()
        .describe('Tabs the click opened. They are NOT attached to Alma.'),
    note: z.string().optional(),
});

export const chromeRelayClickTool = tool({
    description:
        'Click an element in a Chrome browser tab. Pass a ref from ChromeRelayReadDom (e.g. "e4") or a CSS selector. ' +
        'The receipt says what was actually clicked: how many elements matched, which one was used, its tag/id/text/href, ' +
        'whether the page navigated, and whether new tabs were opened. Invisible elements are refused unless allowHidden is set.',
    inputSchema: zodSchema(chromeRelayClickInput),
    outputSchema: zodSchema(chromeRelayClickOutput),
    execute: async ({ tabId, selector, index, allowHidden }) => {
        return chromeRelayManager.click(tabId, selector, { index, allowHidden });
    },
});

// ---- ChromeRelayType ----

const chromeRelayTypeInput = z.object({
    tabId: z.number().describe('Tab ID'),
    selector: z.string().describe('A ref from ChromeRelayReadDom (e.g. "e10") or a CSS selector for the field.'),
    text: z.string().describe('Text to type'),
    pressEnter: z.boolean().optional().default(false).describe('Press Enter after typing'),
});

const chromeRelayTypeOutput = z.object({
    success: z.boolean(),
    error: z.string().optional(),
    reason: z.string().optional().describe('Why it failed: not_found | not_editable | disabled | readonly | not_visible | write_failed | ref_unresolved'),
    target: chromeRelayElementFacts.optional(),
    value: z.string().optional().describe('What the field actually contains afterwards'),
    note: z.string().optional(),
});

export const chromeRelayTypeTool = tool({
    description:
        'Type text into a field in a Chrome browser tab. Accepts a ChromeRelayReadDom ref or a CSS selector. ' +
        'Reports the value the field actually holds afterwards, and on failure names the cause (missing, not a text field, disabled, readonly, invisible).',
    inputSchema: zodSchema(chromeRelayTypeInput),
    outputSchema: zodSchema(chromeRelayTypeOutput),
    execute: async ({ tabId, selector, text, pressEnter }) => {
        return chromeRelayManager.type(tabId, selector, text, pressEnter);
    },
});

// ---- ChromeRelayScreenshot ----

/**
 * Maximum width for the image sent to the model context.
 * Raw Chrome screenshots can be very large (e.g. 2560px+ on Retina) and produce
 * base64 strings of 500KB-2MB+ that blow up the context window.
 * 1024px wide is enough for the model to read text and see UI elements (~50-150KB).
 */
const CHROME_SCREENSHOT_MAX_MODEL_WIDTH = 1024;

const chromeRelayScreenshotInput = z.object({
    tabId: z.number().optional().describe('Tab ID. If omitted, captures the active tab.'),
});

const chromeRelayScreenshotOutput = z.object({
    success: z.boolean(),
    image_base64: z.string().optional(),
    full_image_path: z.string().optional(),
    width: z.number().optional(),
    height: z.number().optional(),
    url: z.string().optional(),
    title: z.string().optional(),
    error: z.string().optional(),
});

export const chromeRelayScreenshotTool = tool({
    description:
        'Take a visual screenshot of a Chrome browser tab. Returns a resized preview for model context and saves full resolution to disk. Use this only when visual layout or images matter. For reading text content, use ChromeRelayRead instead.',
    inputSchema: zodSchema(chromeRelayScreenshotInput),
    outputSchema: zodSchema(chromeRelayScreenshotOutput),
    execute: async ({ tabId }) => {
        const raw = await chromeRelayManager.screenshot(tabId);
        if (!raw.success || !raw.image_base64) {
            return { success: false, error: raw.error || 'Screenshot failed' };
        }

        const ts = Date.now();
        const fullFile = join(tmpdir(), `alma-chrome-screenshot-full-${ts}.jpg`);
        const thumbFile = join(tmpdir(), `alma-chrome-screenshot-thumb-${ts}.jpg`);

        try {
            // Decode base64 to file
            const buf = Buffer.from(raw.image_base64, 'base64');
            await writeFile(fullFile, buf);

            // Get dimensions and resize using sips (macOS) or fallback
            let thumbBase64: string;
            const width = raw.width ?? 0;
            const height = raw.height ?? 0;

            if (width > CHROME_SCREENSHOT_MAX_MODEL_WIDTH && process.platform === 'darwin') {
                try {
                    await execFileAsync(
                        '/usr/bin/sips',
                        ['--resampleWidth', String(CHROME_SCREENSHOT_MAX_MODEL_WIDTH), '--setProperty', 'formatOptions', '60', fullFile, '--out', thumbFile],
                        { timeout: 10_000, windowsHide: true }
                    );
                    thumbBase64 = (await readFile(thumbFile)).toString('base64');
                    await rm(thumbFile, { force: true });
                } catch {
                    // Fallback: use original base64
                    thumbBase64 = raw.image_base64;
                }
            } else {
                thumbBase64 = raw.image_base64;
            }

            return {
                success: true,
                image_base64: thumbBase64,
                full_image_path: fullFile,
                width,
                height,
                url: raw.url,
                title: raw.title,
            };
        } catch (err) {
            return {
                success: false,
                error: err instanceof Error ? err.message : 'Failed to process screenshot',
            };
        }
    },
    toModelOutput: ({ output: result }) => {
        // The vision gate's reason (toolHooks visionToolBlockReason) is the
        // output as a string: the model reads it, not "Screenshot failed".
        if (typeof result !== 'object' || result === null) {
            return { type: 'text' as const, value: typeof result === 'string' ? result : String(result ?? '') };
        }
        if (result.success && result.image_base64) {
            // As Screenshot and BrowserScreenshot: a model not confirmed to see
            // images gets the caption, which names the saved file (#1629).
            if (!modelCanSeeImages()) {
                return {
                    type: 'text' as const,
                    value: `Chrome tab screenshot (${result.width}x${result.height}) - ${result.title} (${result.url}). Full resolution saved at: ${result.full_image_path}\n${imageNotLoadedNotice()}`,
                };
            }
            return {
                type: 'content' as const,
                value: [
                    {
                        type: 'text' as const,
                        text: `Chrome tab screenshot (${result.width}x${result.height}, resized to ${CHROME_SCREENSHOT_MAX_MODEL_WIDTH}px wide for context) - ${result.title} (${result.url}). Full resolution saved at: ${result.full_image_path}`,
                    },
                    {
                        type: 'file' as const,
                        data: { type: 'data' as const, data: result.image_base64 },
                        mediaType: 'image/jpeg',
                        ...(result.full_image_path ? { filename: result.full_image_path } : {}),
                    },
                ],
            };
        }
        return { type: 'text' as const, value: result.error || 'Screenshot failed' };
    },
});

// ---- ChromeRelayRead ----

const chromeRelayReadInput = z.object({
    tabId: z.number().describe('Tab ID to read'),
});

const chromeRelayReadOutput = z.object({
    url: z.string(),
    title: z.string(),
    markdown: z.string(),
    truncated: z.boolean(),
});

export const chromeRelayReadTool = tool({
    description:
        'Read and extract text content from a Chrome browser tab as clean markdown. This is the PREFERRED tool for reading, summarizing, or understanding page content. Uses Mozilla Readability for clean article extraction. Prefer this over ChromeRelayScreenshot when the user wants to read or understand text content.',
    inputSchema: zodSchema(chromeRelayReadInput),
    outputSchema: zodSchema(chromeRelayReadOutput),
    execute: async ({ tabId }) => {
        return chromeRelayManager.readContent(tabId);
    },
});

// ---- ChromeRelayReadDom ----

const chromeRelayReadDomInput = z.object({
    tabId: z.number().describe('Tab ID to read'),
});

const chromeRelayReadDomOutput = z.object({
    url: z.string(),
    title: z.string(),
    elements: z.string().describe('One visible interactive element per line: ref role "name" <tag#id> href=… sel=… [flags]'),
    usage: z.string().optional().describe('How to use the refs in this snapshot'),
});

export const chromeRelayReadDomTool = tool({
    description:
        'List the visible interactive elements (links, buttons, inputs, selects…) of a Chrome tab. Each line carries a ref plus the ' +
        "element's tag, id, href and a ready-made CSS selector, so you never have to guess a selector or dump HTML to find one. " +
        'Pass a ref straight to ChromeRelayClick / ChromeRelayType. Refs belong to this snapshot — re-read after the page changes.',
    inputSchema: zodSchema(chromeRelayReadDomInput),
    outputSchema: zodSchema(chromeRelayReadDomOutput),
    execute: async ({ tabId }) => {
        return chromeRelayManager.readDom(tabId);
    },
});

// ---- ChromeRelayEval ----

const chromeRelayEvalInput = z.object({
    tabId: z.number().describe('Tab ID'),
    code: z.string().describe('JavaScript code to execute in the page context'),
});

const chromeRelayEvalOutput = z.object({
    result: z.string(),
    type: z.string().optional().describe('JS type/subtype of the result'),
    error: z.string().optional(),
});

export const chromeRelayEvalTool = tool({
    description:
        "Execute JavaScript in a Chrome tab's page context and return the stringified result. Promises are awaited, so `await fetch(...)` " +
        'and `new Promise(...)` return their resolved value. Prefer ChromeRelayReadDom for finding elements — it already reports ids, hrefs and selectors.',
    inputSchema: zodSchema(chromeRelayEvalInput),
    outputSchema: zodSchema(chromeRelayEvalOutput),
    execute: async ({ tabId, code }) => {
        return chromeRelayManager.evaluate(tabId, code);
    },
});

// ---- ChromeRelayScroll ----

const chromeRelayScrollInput = z.object({
    tabId: z.number().describe('Tab ID'),
    direction: z.enum(['up', 'down']).describe('Scroll direction'),
    amount: z.number().optional().default(500).describe('Scroll amount in pixels'),
});

const chromeRelayScrollOutput = z.object({
    success: z.boolean(),
});

export const chromeRelayScrollTool = tool({
    description: 'Scroll a Chrome browser tab up or down by a specified pixel amount.',
    inputSchema: zodSchema(chromeRelayScrollInput),
    outputSchema: zodSchema(chromeRelayScrollOutput),
    execute: async ({ tabId, direction, amount }) => {
        await chromeRelayManager.scroll(tabId, direction, amount);
        return { success: true };
    },
});

// ---- ChromeRelayUpload ----

const chromeRelayUploadInput = z.object({
    tabId: z.number().describe('Tab ID'),
    selector: z.string().optional().default('input[type="file"]').describe('CSS selector for the file input element'),
    filePath: z.string().describe('Absolute path to the file to upload'),
});

const chromeRelayUploadOutput = z.object({
    success: z.boolean(),
    error: z.string().optional(),
});

export const chromeRelayUploadTool = tool({
    description:
        'Upload a file to a file input element in a Chrome browser tab. Use this to attach images to tweets, Slack messages, etc. The file input is usually hidden — this tool finds it and sets the file directly via CDP.',
    inputSchema: zodSchema(chromeRelayUploadInput),
    outputSchema: zodSchema(chromeRelayUploadOutput),
    execute: async ({ tabId, selector, filePath }) => {
        return chromeRelayManager.uploadFile(tabId, selector, filePath);
    },
});

// ---- ChromeRelayBack ----

const chromeRelayBackInput = z.object({
    tabId: z.number().describe('Tab ID'),
});

const chromeRelayBackOutput = z.object({
    success: z.boolean(),
});

export const chromeRelayBackTool = tool({
    description: "Navigate back in a Chrome browser tab's history.",
    inputSchema: zodSchema(chromeRelayBackInput),
    outputSchema: zodSchema(chromeRelayBackOutput),
    execute: async ({ tabId }) => {
        await chromeRelayManager.goBack(tabId);
        return { success: true };
    },
});

// ---- ChromeRelayForward ----

const chromeRelayForwardInput = z.object({
    tabId: z.number().describe('Tab ID'),
});

const chromeRelayForwardOutput = z.object({
    success: z.boolean(),
});

export const chromeRelayForwardTool = tool({
    description: "Navigate forward in a Chrome browser tab's history.",
    inputSchema: zodSchema(chromeRelayForwardInput),
    outputSchema: zodSchema(chromeRelayForwardOutput),
    execute: async ({ tabId }) => {
        await chromeRelayManager.goForward(tabId);
        return { success: true };
    },
});

// ---- ChromeRelayCloseTab ----

const chromeRelayCloseTabInput = z.object({
    tabId: z.number().describe('Tab ID to close'),
});

const chromeRelayCloseTabOutput = z.object({
    success: z.boolean(),
    tabId: z.number(),
});

export const chromeRelayCloseTabTool = tool({
    description: "Close a tab in the user's Chrome browser by tabId.",
    inputSchema: zodSchema(chromeRelayCloseTabInput),
    outputSchema: zodSchema(chromeRelayCloseTabOutput),
    execute: async ({ tabId }) => {
        await chromeRelayManager.closeTab(tabId);
        return { success: true, tabId };
    },
});

// These are an agent's: they stay in its chat's own tab group.
for (const t of [
    chromeRelayListTabsTool,
    chromeRelayNavigateTool,
    chromeRelayClickTool,
    chromeRelayTypeTool,
    chromeRelayScreenshotTool,
    chromeRelayReadTool,
    chromeRelayReadDomTool,
    chromeRelayEvalTool,
    chromeRelayScrollTool,
    chromeRelayUploadTool,
    chromeRelayBackTool,
    chromeRelayForwardTool,
    chromeRelayCloseTabTool,
]) {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    const { execute } = t as any;
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    (t as any).execute = (...args: unknown[]) => asBrowserAgent(() => execute(...args));
}

// go-bridge(turns): when the Go server owns the extension's socket
// (chromeRelayManager.goMode), native_chromerelay.go runs these on its hub.
tagNativeTool(chromeRelayListTabsTool, 'ChromeRelayListTabs');
tagNativeTool(chromeRelayNavigateTool, 'ChromeRelayNavigate');
tagNativeTool(chromeRelayClickTool, 'ChromeRelayClick');
tagNativeTool(chromeRelayTypeTool, 'ChromeRelayType');
tagNativeTool(chromeRelayScreenshotTool, 'ChromeRelayScreenshot');
tagNativeTool(chromeRelayReadTool, 'ChromeRelayRead');
tagNativeTool(chromeRelayReadDomTool, 'ChromeRelayReadDom');
tagNativeTool(chromeRelayEvalTool, 'ChromeRelayEval');
tagNativeTool(chromeRelayScrollTool, 'ChromeRelayScroll');
tagNativeTool(chromeRelayUploadTool, 'ChromeRelayUpload');
tagNativeTool(chromeRelayBackTool, 'ChromeRelayBack');
tagNativeTool(chromeRelayForwardTool, 'ChromeRelayForward');
tagNativeTool(chromeRelayCloseTabTool, 'ChromeRelayCloseTab');
