import { app, BrowserWindow, session, type WebContents } from '../headless/electron-shim';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { applyProxyToSession, setupProxyAuth, TOOL_BROWSER_PARTITION, TOOL_BROWSER_USER_AGENT } from '../network';
import { toolHooksContext } from './toolHooks';
import { withOperationTimeout } from './operationTimeout';
import { iabManager } from './iabManager';
import { iabNativeHost } from '../iab-native-host';
import { htmlToMarkdown } from './htmlToMarkdown';
import { MAIN_CONTENT_HTML_SCRIPT, NativeIabBrowser, NATIVE_BROWSER_FALLBACK_HINT, READ_DOM_SCRIPT, usesNativeIabBrowser } from './nativeIabBrowser';
import { databaseService } from '../database-sqlite';

const _require = createRequire(import.meta.url);
// All browser windows now share defaultSession for cookie consistency
const MAX_NAV_TIMEOUT_MS = 30_000;
const MAX_MARKDOWN_CHARS = 60_000;
const MAX_SCREENSHOT_WIDTH = 1024;

const ANTI_DETECTION_SCRIPT = `
    Object.defineProperty(navigator, 'webdriver', {
        get: () => undefined,
        configurable: true
    });
    if (!window.chrome) {
        window.chrome = {
            runtime: {},
            loadTimes: function() {},
            csi: function() {},
            app: {}
        };
    }
    const originalQuery = window.navigator.permissions?.query?.bind(window.navigator.permissions);
    if (originalQuery) {
        window.navigator.permissions.query = (parameters) => {
            if (parameters.name === 'notifications') {
                return Promise.resolve({ state: Notification.permission });
            }
            return originalQuery(parameters);
        };
    }
    delete navigator.__proto__.webdriver;
`;

let readabilityBundle: string | null = null;
const getReadabilityBundle = (): string => {
    if (readabilityBundle) return readabilityBundle;
    const readabilityPath = _require.resolve('@mozilla/readability/Readability.js');
    const source = readFileSync(readabilityPath, 'utf8');
    readabilityBundle = `
        (() => {
            const module = { exports: {} };
            const exports = module.exports;
            ${source}
            window.Readability = module.exports || exports;
        })();
    `;
    return readabilityBundle;
};

/**
 * Network-activity fan-out for one session. Electron allows a single listener
 * per webRequest event per session, and the tool partition is shared (hidden
 * windows of every thread + the sidebar browser), so waits subscribe here
 * instead of each installing — and on cleanup removing — the session listener.
 */
type NetworkEvent = { webContentsId?: number; id: number; phase: 'start' | 'end' };
const networkSubscribers = new Map<Electron.Session, Set<(e: NetworkEvent) => void>>();

const subscribeNetwork = (ses: Electron.Session, fn: (e: NetworkEvent) => void): (() => void) => {
    let subs = networkSubscribers.get(ses);
    if (!subs) {
        const set = new Set<(e: NetworkEvent) => void>();
        subs = set;
        networkSubscribers.set(ses, set);
        const emit = (e: NetworkEvent) => set.forEach(sub => sub(e));
        // onBeforeRequest MUST answer its callback, or every request in the
        // session hangs until the listener is removed (this froze BrowserOpen
        // for good once a page re-navigated during the wait).
        ses.webRequest.onBeforeRequest({ urls: ['*://*/*'] }, (details, callback) => {
            callback({});
            emit({ webContentsId: details.webContentsId, id: details.id, phase: 'start' });
        });
        ses.webRequest.onCompleted({ urls: ['*://*/*'] }, details => emit({ webContentsId: details.webContentsId, id: details.id, phase: 'end' }));
        ses.webRequest.onErrorOccurred({ urls: ['*://*/*'] }, details => emit({ webContentsId: details.webContentsId, id: details.id, phase: 'end' }));
    }
    subs.add(fn);
    return () => {
        const set = networkSubscribers.get(ses);
        if (!set) return;
        set.delete(fn);
        if (set.size > 0) return;
        networkSubscribers.delete(ses);
        ses.webRequest.onBeforeRequest({ urls: ['*://*/*'] }, null);
        ses.webRequest.onCompleted({ urls: ['*://*/*'] }, null);
        ses.webRequest.onErrorOccurred({ urls: ['*://*/*'] }, null);
    };
};

const PAGE_JS_TIMEOUT_MS = 5_000;

/**
 * Wait for page to be fully loaded by tracking network requests and DOM stability.
 * Always resolves by `maxWaitMs`: every probe into the page is itself bounded, so a
 * page that never settles (or a wedged renderer) can't hold the tool call open.
 */
const waitForPageLoad = (wc: WebContents, maxWaitMs = 15_000): Promise<void> => {
    return new Promise(resolve => {
        // A guest handed to another host dies mid-wait; its session/id accessors throw then.
        if (wc.isDestroyed()) return resolve();
        const wcId = wc.id;
        const networkIdleThreshold = 2000;
        const domStableThreshold = 1500;
        const checkInterval = 300;

        const pending = new Set<number>();
        let lastNetworkActivity = Date.now();
        let lastDomSize = 0;
        let domStableSince = 0;

        const unsubscribe = subscribeNetwork(wc.session, e => {
            if (e.webContentsId !== wcId) return;
            if (e.phase === 'start') pending.add(e.id);
            else pending.delete(e.id);
            lastNetworkActivity = Date.now();
        });

        let finished = false;
        const finish = () => {
            if (finished) return;
            finished = true;
            clearTimeout(deadline);
            unsubscribe();
            resolve();
        };
        const deadline = setTimeout(finish, maxWaitMs);

        const checkStability = async () => {
            if (finished) return;
            if (wc.isDestroyed()) return finish();

            try {
                const domSize = await withOperationTimeout(
                    wc.executeJavaScript<number>('document.body ? document.body.innerHTML.length : 0'),
                    PAGE_JS_TIMEOUT_MS,
                    'Page probe'
                );
                const now = Date.now();
                const networkIdle = pending.size === 0 && now - lastNetworkActivity >= networkIdleThreshold;

                if (domSize === lastDomSize) {
                    if (domStableSince === 0) domStableSince = now;
                } else {
                    domStableSince = 0;
                    lastDomSize = domSize;
                }

                const domStable = domStableSince > 0 && now - domStableSince >= domStableThreshold;

                if (networkIdle && domStable) return finish();
            } catch {
                // Page might be navigating, continue waiting
            }

            setTimeout(checkStability, checkInterval);
        };

        setTimeout(checkStability, 500);
    });
};

/** document.title without a round-trip into the page (never hangs). */
const pageTitle = (wc: WebContents): string => wc.getTitle();

/**
 * Where a thread's Browser* tools act: the agent's own tab in the sidebar
 * browser of the thread's workspace, so the user watches the agent browse — or,
 * where there is no sidebar (headless, no window, no workspace), a hidden
 * off-screen window.
 */
type BrowserTarget = { kind: 'hidden'; win: BrowserWindow } | { kind: 'sidebar'; workspaceId: string };

/**
 * The workspace whose sidebar browser this tool's thread uses — the same rule
 * the artifact sidebar binds with (a thread with artifacts on has its own
 * artifact workspace), so the agent's tab lands in the sidebar the user sees
 * for that thread.
 */
const currentWorkspaceId = (): string | undefined => {
    try {
        const threadId = toolHooksContext.getContext()?.threadId;
        if (!threadId) return undefined;
        const thread = databaseService.getThreadById(threadId);
        if (!thread) return undefined;
        return (thread.enableArtifacts && thread.artifactWorkspaceId ? thread.artifactWorkspaceId : thread.workspaceId) ?? undefined;
    } catch {
        return undefined;
    }
};

/** A navigation superseded by a redirect/re-navigation is not a failure. */
const isAbortedLoad = (e: unknown): boolean => e instanceof Error && /ERR_ABORTED|\(-3\)/.test(e.message);

/** The native desktop app's server: pages open in the app's own browser (see nativeIabBrowser.ts). */
const nativeBrowser = new NativeIabBrowser(iabNativeHost, () => ({ workspaceId: currentWorkspaceId(), threadId: toolHooksContext.getContext()?.threadId }));

class BrowserManager {
    // One target PER thread, so two concurrent turns (or a subagent + its
    // parent) don't fight over the same page's navigation. Keyed by threadId;
    // ad-hoc/CLI calls with no thread context share a 'default' target.
    private targets = new Map<string, BrowserTarget>();

    /** The target key for the current tool-execution thread (or 'default'). */
    private currentKey(): string {
        return toolHooksContext.getContext()?.threadId || 'default';
    }

    private liveWebContents(target: BrowserTarget | undefined): WebContents | null {
        if (!target) return null;
        if (target.kind === 'hidden') return target.win.isDestroyed() ? null : target.win.webContents;
        // The sidebar tab may have been closed by the user since.
        const wc = iabManager.toolWebContents(target.workspaceId);
        return wc && !wc.isDestroyed() ? wc : null;
    }

    async ensureWindow(): Promise<BrowserWindow> {
        if (process.env.ALMA_HEADLESS === '1') {
            throw new Error(`Browser tools are not available in headless server mode. ${NATIVE_BROWSER_FALLBACK_HINT}`);
        }

        await app.whenReady();

        const key = this.currentKey();
        const existing = this.targets.get(key);
        if (existing?.kind === 'hidden' && !existing.win.isDestroyed()) {
            return existing.win;
        }

        // Shared tool partition — inherits the sidebar browser's imported Chrome
        // logins and keeps traffic off the main app's defaultSession.
        const browserSession = session.fromPartition(TOOL_BROWSER_PARTITION);
        await applyProxyToSession(browserSession);

        // Create window off-screen so it doesn't disrupt the user's view
        const winW = 1280;
        const winH = 800;

        const win = new BrowserWindow({
            width: winW,
            height: winH,
            x: -winW - 100,
            y: -winH - 100,
            show: false,
            title: 'Alma Browser',
            webPreferences: {
                nodeIntegration: false,
                contextIsolation: true,
                session: browserSession,
            },
        });
        const target: BrowserTarget = { kind: 'hidden', win };
        this.targets.set(key, target);

        setupProxyAuth(win.webContents);
        // Per-webContents UA spoof — scoped to this window, never leaks onto the
        // shared partition's user-facing sidebar browser.
        win.webContents.setUserAgent(TOOL_BROWSER_USER_AGENT);
        win.webContents.setAudioMuted(true);

        // Anti-detection on every navigation
        win.webContents.on('did-start-navigation', () => {
            if (!win.isDestroyed()) {
                win.webContents.executeJavaScript(ANTI_DETECTION_SCRIPT).catch(() => {});
            }
        });

        win.on('closed', () => {
            if (this.targets.get(key) === target) this.targets.delete(key);
        });

        return win;
    }

    isOpen(): boolean {
        return this.liveWebContents(this.targets.get(this.currentKey())) !== null;
    }

    /**
     * The page this thread's Browser* calls act on. A sidebar tab is re-created
     * (and rebound) when the user switches threads — its page reloads in the
     * background host — so give it a moment to come back before giving up.
     */
    private async getTarget(): Promise<WebContents> {
        const target = this.targets.get(this.currentKey());
        let wc = this.liveWebContents(target);
        if (!wc && target?.kind === 'sidebar') {
            const deadline = Date.now() + 15000; // rebinds on the reloaded page's dom-ready
            while (!wc && Date.now() < deadline) {
                await new Promise(r => setTimeout(r, 150));
                wc = this.liveWebContents(target);
            }
            if (!wc) throw new Error('The browser tab was closed. Use BrowserOpen again.');
        }
        if (!wc) {
            throw new Error('Browser window is not open. Use BrowserOpen first.');
        }
        return wc;
    }

    /**
     * Load `url` in the agent's own tab in the thread's sidebar browser: the
     * sidebar opens on it when the thread is on screen, otherwise the tab is
     * kept alive in the background and the floating PIP shows it. Returns null
     * only where there is no sidebar to use — headless mode, no main window, a
     * thread without a workspace, or a tab that could not be opened — and the
     * caller then uses a hidden window instead of failing the call.
     */
    private async navigateInSidebar(_url: string): Promise<{ url: string; title: string } | null> {
        return null;
    }

    async navigate(url: string): Promise<{ url: string; title: string }> {
        if (usesNativeIabBrowser()) return nativeBrowser.navigate(url);
        const visible = await this.navigateInSidebar(url);
        if (visible) return visible;

        const win = await this.ensureWindow();
        const wc = win.webContents;

        const loadTimeout = setTimeout(() => {
            if (!win.isDestroyed()) wc.stop();
        }, MAX_NAV_TIMEOUT_MS);

        try {
            await win.loadURL(url);
        } catch (e) {
            // Pages that re-navigate while loading (Google search appends `sei=`)
            // reject the first load with ERR_ABORTED; the page still arrives.
            if (!isAbortedLoad(e) || win.isDestroyed()) throw e;
        } finally {
            clearTimeout(loadTimeout);
        }

        await waitForPageLoad(wc);

        return { url: wc.getURL(), title: pageTitle(wc) };
    }

    async click(selector: string): Promise<{ success: boolean; error?: string }> {
        if (usesNativeIabBrowser()) return nativeBrowser.click(selector);
        const wc = await this.getTarget();
        try {
            const result = await wc.executeJavaScript<{ success: boolean; error?: string }>(`
                (function() {
                    const el = document.querySelector(${JSON.stringify(selector)});
                    if (!el) return { success: false, error: 'Element not found: ' + ${JSON.stringify(selector)} };
                    el.scrollIntoView({ behavior: 'smooth', block: 'center' });
                    el.click();
                    return { success: true };
                })()
            `);
            await new Promise(r => setTimeout(r, 500));
            return result;
        } catch (e) {
            return { success: false, error: e instanceof Error ? e.message : String(e) };
        }
    }

    async type(selector: string, text: string, pressEnter = false): Promise<{ success: boolean; error?: string }> {
        if (usesNativeIabBrowser()) return nativeBrowser.type(selector, text, pressEnter);
        const wc = await this.getTarget();
        try {
            const result = await wc.executeJavaScript<{ success: boolean; error?: string }>(`
                (function() {
                    const el = document.querySelector(${JSON.stringify(selector)});
                    if (!el) return { success: false, error: 'Element not found: ' + ${JSON.stringify(selector)} };
                    el.focus();
                    el.value = ${JSON.stringify(text)};
                    el.dispatchEvent(new Event('input', { bubbles: true }));
                    el.dispatchEvent(new Event('change', { bubbles: true }));
                    return { success: true };
                })()
            `);
            if (pressEnter && result.success) {
                await wc.executeJavaScript(`
                    document.querySelector(${JSON.stringify(selector)}).dispatchEvent(
                        new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true })
                    );
                    document.querySelector(${JSON.stringify(selector)}).dispatchEvent(
                        new KeyboardEvent('keypress', { key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true })
                    );
                    document.querySelector(${JSON.stringify(selector)}).dispatchEvent(
                        new KeyboardEvent('keyup', { key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true })
                    );
                `);
                // Also submit the form if the element is inside one
                await wc
                    .executeJavaScript(
                        `
                    (function() {
                        const el = document.querySelector(${JSON.stringify(selector)});
                        if (el && el.form) el.form.requestSubmit();
                    })()
                `
                    )
                    .catch(() => {});
            }
            await new Promise(r => setTimeout(r, 300));
            return result;
        } catch (e) {
            return { success: false, error: e instanceof Error ? e.message : String(e) };
        }
    }

    async screenshot(): Promise<{
        success: boolean;
        image_base64?: string;
        width?: number;
        height?: number;
        url?: string;
        title?: string;
        error?: string;
    }> {
        if (usesNativeIabBrowser()) return nativeBrowser.screenshot();
        const wc = await this.getTarget();
        try {
            const image = await wc.capturePage();
            const size = image.getSize();

            let imageBuffer: Buffer;
            if (size.width > MAX_SCREENSHOT_WIDTH) {
                const ratio = MAX_SCREENSHOT_WIDTH / size.width;
                const resized = image.resize({
                    width: MAX_SCREENSHOT_WIDTH,
                    height: Math.round(size.height * ratio),
                });
                imageBuffer = resized.toJPEG(60);
            } else {
                imageBuffer = image.toJPEG(80);
            }

            const url = wc.getURL();
            const title = pageTitle(wc);

            return {
                success: true,
                image_base64: imageBuffer.toString('base64'),
                width: size.width,
                height: size.height,
                url,
                title,
            };
        } catch (e) {
            return { success: false, error: e instanceof Error ? e.message : String(e) };
        }
    }

    async readContent(): Promise<{ url: string; title: string; markdown: string; truncated: boolean }> {
        if (usesNativeIabBrowser()) {
            const page = await nativeBrowser.readHtml(MAIN_CONTENT_HTML_SCRIPT);
            const markdown = htmlToMarkdown(page.html);
            const truncated = markdown.length > MAX_MARKDOWN_CHARS;
            return { url: page.url, title: page.title, markdown: truncated ? markdown.slice(0, MAX_MARKDOWN_CHARS) + '\n...' : markdown, truncated };
        }
        const wc = await this.getTarget();

        // Inject Readability on a cloned document to preserve the live DOM
        await wc.executeJavaScript(getReadabilityBundle());

        const article = await wc.executeJavaScript<{ title?: string; content?: string } | null>(`
            (function() {
                const Readability = window.Readability;
                if (typeof Readability !== 'function') return null;
                const reader = new Readability(document.cloneNode(true));
                const parsed = reader.parse();
                if (!parsed) return null;
                return { title: parsed.title, content: parsed.content };
            })()
        `);

        const html = article?.content ?? (await wc.executeJavaScript<string>(MAIN_CONTENT_HTML_SCRIPT));

        const markdown = htmlToMarkdown(html);
        const truncated = markdown.length > MAX_MARKDOWN_CHARS;
        const sliced = truncated ? markdown.slice(0, MAX_MARKDOWN_CHARS) + '\n...' : markdown;
        const title = article?.title ?? pageTitle(wc);
        const url = wc.getURL();

        return { url, title, markdown: sliced, truncated };
    }

    async goBack(): Promise<{ success: boolean; url: string; title: string }> {
        if (usesNativeIabBrowser()) return nativeBrowser.goBack();
        const wc = await this.getTarget();
        if (!wc.canGoBack()) {
            return { success: false, url: wc.getURL(), title: pageTitle(wc) };
        }
        wc.goBack();
        await waitForPageLoad(wc);
        const url = wc.getURL();
        const title = pageTitle(wc);
        return { success: true, url, title };
    }

    async goForward(): Promise<{ success: boolean; url: string; title: string }> {
        if (usesNativeIabBrowser()) return nativeBrowser.goForward();
        const wc = await this.getTarget();
        if (!wc.canGoForward()) {
            return { success: false, url: wc.getURL(), title: pageTitle(wc) };
        }
        wc.goForward();
        await waitForPageLoad(wc);
        const url = wc.getURL();
        const title = pageTitle(wc);
        return { success: true, url, title };
    }

    async reload(): Promise<{ url: string; title: string }> {
        if (usesNativeIabBrowser()) return nativeBrowser.reload();
        const wc = await this.getTarget();
        wc.reload();
        await waitForPageLoad(wc);
        const url = wc.getURL();
        const title = pageTitle(wc);
        return { url, title };
    }

    async readDom(): Promise<{ url: string; title: string; elements: string }> {
        if (usesNativeIabBrowser()) return nativeBrowser.readDom(READ_DOM_SCRIPT);
        const wc = await this.getTarget();
        const elements = await wc.executeJavaScript<string>(READ_DOM_SCRIPT);
        const url = wc.getURL();
        const title = pageTitle(wc);
        return { url, title, elements };
    }

    async evaluate(code: string): Promise<{ result: string; error?: string }> {
        if (usesNativeIabBrowser()) return nativeBrowser.evaluate(code);
        const wc = await this.getTarget();
        try {
            const result = await wc.executeJavaScript(code);
            return { result: typeof result === 'string' ? result : JSON.stringify(result, null, 2) };
        } catch (e) {
            return { result: '', error: e instanceof Error ? e.message : String(e) };
        }
    }

    close(): void {
        const key = this.currentKey();
        const target = this.targets.get(key);
        // A sidebar tab is left for the user; only the hidden window is ours to destroy.
        if (target?.kind === 'hidden' && !target.win.isDestroyed()) {
            target.win.destroy();
        }
        this.targets.delete(key);
    }
}

export const browserManager = new BrowserManager();
