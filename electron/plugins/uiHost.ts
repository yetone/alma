/**
 * Plugin UI host channel (`/ws/plugins`).
 *
 * In the Electron app a plugin's UI (notifications, quick pick, input box,
 * confirm dialog, status bar items) reaches the renderer over webContents
 * IPC. alma-server has no BrowserWindow, so a native client (the mygo
 * desktop app, which runs alma-server headless as a sidecar) connects here
 * instead and renders the same modals. Electron windows keep priority: a
 * request goes to this channel only when no window can take it.
 *
 * Server → client frames are `{ type, data }`:
 *   plugin_ui_hello            { version }
 *   plugin_bot_sidebar_update { entries: BotSidebarEntry[] }  (botSidebar.ts; full snapshot)
 *   plugin_statusbar_update    { items: StatusBarItemState[] }
 *   plugin_notification_show   { message, type, duration? }
 *   plugin_input_box_show      { requestId, title?, prompt?, placeholder?, value?, password? }
 *   plugin_quick_pick_show     { requestId, items, title?, placeholder?, canSelectMany? }
 *   plugin_confirm_dialog_show { requestId, message, title?, confirmLabel?, cancelLabel?, type? }
 *   plugin_ui_dismiss          { requestId }
 *   plugin_progress_show       { progressId, pluginId, title, cancellable, message?, percent? }  (v2; start and every report)
 *   plugin_progress_end        { progressId }  (v2)
 *   plugin_panels_update       { panels: PluginPanelState[] }  (panelManager.ts; every panel)
 *   plugin_panel_show          { id, toggle? }
 *   plugin_panel_hide          { id }
 *   plugin_panel_message       { id, message }
 * Client → server: `{ type: 'plugin_ui_respond', data: { requestId, value } }`
 * (or POST /api/plugins/respond with the same body); a quick pick with
 * canSelectMany answers an array of the picked values.
 * `{ type: 'plugin_progress_cancel', data: { progressId } }` (or POST
 * /api/plugins/progress/cancel) sets a cancellable task's token.
 * `{ type: 'plugin_panel_message', data: { id, message } }` is what a panel's
 * page posted.
 */

import { WebSocket } from 'ws';

export const PLUGIN_UI_HOST_VERSION = 2;
export const PLUGIN_UI_HOST_PATH = '/ws/plugins';

export interface PluginUIFrame {
    type: string;
    data?: unknown;
}

const clients = new Set<WebSocket>();
const helloProviders = new Set<() => PluginUIFrame[]>();
let responder: ((requestId: string, value: unknown) => boolean) | null = null;
let progressCanceller: ((progressId: string) => boolean) | null = null;
let panelReceiver: ((id: string, message: unknown) => boolean) | null = null;

/** True while at least one native client is connected. */
export function hasPluginUIHost(): boolean {
    for (const ws of clients) if (ws.readyState === WebSocket.OPEN) return true;
    return false;
}

/** Send a frame to every connected client; false when none took it. */
export function sendToPluginUIHost(type: string, data?: unknown): boolean {
    const msg = JSON.stringify({ type, data });
    let sent = false;
    for (const ws of clients) {
        if (ws.readyState !== WebSocket.OPEN) continue;
        try {
            ws.send(msg);
            sent = true;
        } catch {
            // closing
        }
    }
    return sent;
}

/** Frames a client gets right after hello: the status bar, pending requests. */
export function addPluginUIHelloProvider(fn: () => PluginUIFrame[]): void {
    helloProviders.add(fn);
}

/** How a response from a client settles its request (set by context.ts). */
export function setPluginUIResponder(fn: (requestId: string, value: unknown) => boolean): void {
    responder = fn;
}

/** How a client's cancel reaches a withProgress task (set by context.ts). */
export function setPluginUIProgressCanceller(fn: (progressId: string) => boolean): void {
    progressCanceller = fn;
}

/** Where a message from a panel's page goes (set by panelManager.ts). */
export function setPluginUIPanelReceiver(fn: (id: string, message: unknown) => boolean): void {
    panelReceiver = fn;
}

export function cancelPluginUIProgress(progressId: string): boolean {
    return progressCanceller ? progressCanceller(progressId) : false;
}

export function respondPluginUI(requestId: string, value: unknown): boolean {
    return responder ? responder(requestId, value) : false;
}

export function attachPluginUIHostSocket(ws: WebSocket): void {
    clients.add(ws);
    const send = (f: PluginUIFrame) => {
        try {
            ws.send(JSON.stringify(f));
        } catch {
            // closing
        }
    };
    send({ type: 'plugin_ui_hello', data: { version: PLUGIN_UI_HOST_VERSION } });
    for (const fn of helloProviders) {
        try {
            for (const f of fn()) send(f);
        } catch (err) {
            console.error('[PluginUIHost] hello provider failed:', err);
        }
    }
    ws.on('message', raw => {
        try {
            const msg = JSON.parse(raw.toString());
            if (msg?.type === 'plugin_ui_respond' && typeof msg.data?.requestId === 'string') {
                respondPluginUI(msg.data.requestId, msg.data.value ?? null);
            } else if (msg?.type === 'plugin_progress_cancel' && typeof msg.data?.progressId === 'string') {
                cancelPluginUIProgress(msg.data.progressId);
            } else if (msg?.type === 'plugin_panel_message' && typeof msg.data?.id === 'string') {
                panelReceiver?.(msg.data.id, msg.data.message ?? null);
            }
        } catch {
            // ignore malformed frames
        }
    });
    ws.on('close', () => clients.delete(ws));
    ws.on('error', () => clients.delete(ws));
}
