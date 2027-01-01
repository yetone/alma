import type { WebSocket } from 'ws';
import { BrowserWindow, ipcMain } from '../headless/electron-shim';
import { currentHookThread, runForThread } from './hooks';
import { requireSVG } from './icon';
import type { Disposable } from './types';
import { addPluginUIHelloProvider, sendToPluginUIHost } from './uiHost';

// ============================================================================
// Status Bar Item Types
// ============================================================================

export interface StatusBarItemOptions {
    id: string;
    alignment?: 'left' | 'right';
    priority?: number;
}

export interface StatusBarItemState {
    id: string;
    pluginId: string;
    text: string;
    color?: string;
    tooltip?: string;
    command?: string;
    alignment: 'left' | 'right';
    priority: number;
    visible: boolean;
    /**
     * The thread the text is about: the one whose hook (thread.activated, a
     * reply) set it, none when set outside a hook. The client shows the item
     * beside that thread's conversation.
     */
    threadId?: string;
    /** SVG markup drawn before the text. */
    icon?: string;
    /** 'button': a toolbar button, drawn as an icon with the composer's own. */
    kind?: 'button';
}

export interface StatusBarItem {
    text: string;
    /** Text only: #RGB or #RRGGBB. Set to undefined to follow the theme. */
    color?: string;
    /** SVG markup; `currentColor` follows the theme. */
    icon?: string;
    tooltip?: string;
    command?: string;
    show(): void;
    hide(): void;
    dispose(): void;
}

export interface ToolbarButtonOptions {
    id: string;
    /** SVG markup; `currentColor` follows the theme. */
    icon: string;
    /** What it does: its tooltip and its accessible name. */
    tooltip: string;
    /** Called on a click, with the conversation it was clicked in. */
    onClick?: (event: { threadId?: string }) => unknown;
    /** Or a command to run. onClick wins when both are given. */
    command?: string;
    /** Higher comes first. */
    priority?: number;
}

export interface ToolbarButton extends Disposable {
    icon: string;
    tooltip: string;
    show(): void;
    hide(): void;
}

// ============================================================================
// Status Bar Manager
// ============================================================================

class StatusBarManager {
    private items: Map<string, StatusBarItemState> = new Map();
    private viewers = new Set<WebSocket>();
    private itemCounter = 0;
    /** Toolbar buttons' onClick, by the command their item carries. */
    private clicks: Map<string, (event: { threadId?: string }) => unknown> = new Map();

    /**
     * Create a new status bar item
     */
    createItem(pluginId: string, options: StatusBarItemOptions): StatusBarItem & Disposable {
        const itemId = options.id || `statusbar-${pluginId}-${++this.itemCounter}`;
        const fullId = `${pluginId}:${itemId}`;

        const state: StatusBarItemState = {
            id: fullId,
            pluginId,
            text: '',
            tooltip: undefined,
            command: undefined,
            alignment: options.alignment || 'right',
            priority: options.priority || 0,
            visible: false,
        };

        this.items.set(fullId, state);

        const item: StatusBarItem & Disposable = {
            get text() {
                return state.text;
            },
            set text(value: string) {
                state.text = value;
                state.threadId = currentHookThread();
                statusBarManager.broadcastUpdate();
            },
            get color() {
                return state.color;
            },
            set color(value: string | undefined) {
                const color = typeof value === 'string' && /^#(?:[0-9a-f]{3}){1,2}$/i.test(value) ? value : undefined;
                if (state.color === color) return;
                state.color = color;
                statusBarManager.broadcastUpdate();
            },
            get icon() {
                return state.icon;
            },
            set icon(value: string | undefined) {
                if (value) requireSVG('a status bar item', value);
                state.icon = value;
                statusBarManager.broadcastUpdate();
            },
            get tooltip() {
                return state.tooltip;
            },
            set tooltip(value: string | undefined) {
                state.tooltip = value;
                statusBarManager.broadcastUpdate();
            },
            get command() {
                return state.command;
            },
            set command(value: string | undefined) {
                state.command = value;
                statusBarManager.broadcastUpdate();
            },
            show: () => {
                state.visible = true;
                this.broadcastUpdate();
            },
            hide: () => {
                state.visible = false;
                this.broadcastUpdate();
            },
            dispose: () => {
                this.items.delete(fullId);
                this.broadcastUpdate();
            },
        };

        return item;
    }

    /**
     * Create a toolbar button: an icon among the composer's own tools, shown
     * at once (Discord: fan).
     */
    createButton(pluginId: string, options: ToolbarButtonOptions): ToolbarButton {
        if (!options?.id || typeof options.id !== 'string') throw new Error('createToolbarButton needs an id');
        requireSVG('createToolbarButton', options.icon);
        const id = `${pluginId}:button:${options.id}`;
        const click = `${id}#click`;
        const state: StatusBarItemState = {
            id,
            pluginId,
            text: '',
            tooltip: options.tooltip,
            icon: options.icon,
            kind: 'button',
            command: options.onClick ? click : options.command,
            alignment: 'left',
            priority: options.priority || 0,
            visible: true,
        };
        if (options.onClick) this.clicks.set(click, options.onClick);
        else this.clicks.delete(click);
        this.items.set(id, state);
        this.broadcastUpdate();

        const update = (change: Partial<StatusBarItemState>) => {
            Object.assign(state, change);
            if (this.items.get(id) === state) this.broadcastUpdate();
        };
        return {
            get icon() {
                return state.icon ?? '';
            },
            set icon(value: string) {
                requireSVG('a toolbar button', value);
                update({ icon: value });
            },
            get tooltip() {
                return state.tooltip ?? '';
            },
            set tooltip(value: string) {
                update({ tooltip: value });
            },
            show: () => update({ visible: true }),
            hide: () => update({ visible: false }),
            dispose: () => {
                // Not a later button that took its id.
                if (this.items.get(id) !== state) return;
                this.items.delete(id);
                this.clicks.delete(click);
                this.broadcastUpdate();
            },
        };
    }

    /** The onClick behind a command, if it is a toolbar button's. */
    clickHandler(command: string): ((event: { threadId?: string }) => unknown) | undefined {
        return this.clicks.get(command);
    }

    /**
     * Get all visible status bar items
     */
    getVisibleItems(): StatusBarItemState[] {
        return Array.from(this.items.values())
            .filter(item => item.visible)
            .sort((a, b) => {
                // Sort by alignment first (left before right)
                if (a.alignment !== b.alignment) {
                    return a.alignment === 'left' ? -1 : 1;
                }
                // Then by priority (higher priority first)
                return b.priority - a.priority;
            });
    }

    /**
     * Get all status bar items (for debugging)
     */
    getAllItems(): StatusBarItemState[] {
        return Array.from(this.items.values());
    }

    /**
     * Remove all items for a plugin
     */
    removePluginItems(pluginId: string): void {
        let removed = false;
        for (const [id, item] of this.items.entries()) {
            if (item.pluginId === pluginId) {
                this.items.delete(id);
                this.clicks.delete(`${id}#click`);
                removed = true;
            }
        }
        if (removed) this.broadcastUpdate();
    }

    /** Browser tabs can read status text without becoming hosts for desktop prompts and panels. */
    attachViewer(ws: WebSocket): void {
        this.viewers.add(ws);
        ws.on('close', () => this.viewers.delete(ws));
        ws.on('error', () => this.viewers.delete(ws));
        this.sendToViewers(this.getVisibleItems(), [ws]);
    }

    private sendToViewers(items: StatusBarItemState[], viewers: Iterable<WebSocket>): void {
        const text = items.filter(i => i.kind !== 'button' && i.text).map(i => ({ ...i, command: undefined }));
        const frame = JSON.stringify({ type: 'plugin_statusbar_update', data: { items: text } });
        for (const ws of viewers) {
            if (ws.readyState !== ws.OPEN) continue;
            try {
                ws.send(frame);
            } catch {
                this.viewers.delete(ws);
            }
        }
    }

    /** Broadcast status bar updates to all windows. */
    broadcastUpdate(): void {
        const items = this.getVisibleItems();
        const windows = BrowserWindow.getAllWindows();

        for (const win of windows) {
            if (!win.isDestroyed()) {
                win.webContents.send('plugin-statusbar-update', { items });
            }
        }
        // The native client (alma-server's /ws/plugins host channel).
        sendToPluginUIHost('plugin_statusbar_update', { items });
        if (this.viewers.size) this.sendToViewers(items, this.viewers);
    }

    /**
     * Clear all items
     */
    clear(): void {
        this.items.clear();
        this.broadcastUpdate();
    }
}

// Singleton instance
export const statusBarManager = new StatusBarManager();

addPluginUIHelloProvider(() => [{ type: 'plugin_statusbar_update', data: { items: statusBarManager.getVisibleItems() } }]);

// Command executor callback - set by pluginManager
let commandExecutor: ((pluginId: string, command: string) => Promise<void>) | null = null;

export function setStatusBarCommandExecutor(executor: (pluginId: string, command: string) => Promise<void>): void {
    commandExecutor = executor;
}

/** Run a status bar item's command, as the renderer's click does (POST /api/plugins/statusbar/execute). */
export async function executeStatusBarCommand(pluginId: string, command: string, threadId?: string): Promise<boolean> {
    // Text the click sets is about the conversation it was clicked in.
    const run = <T>(fn: () => T): T => (threadId ? runForThread(threadId, fn) : fn());
    const click = statusBarManager.clickHandler(command);
    if (click) {
        await run(() => click({ threadId }));
        return true;
    }
    const executor = commandExecutor;
    if (!executor) return false;
    await run(() => executor(pluginId, command));
    return true;
}

// Register IPC handler for getting current status bar state
if (typeof ipcMain?.handle === 'function') {
    ipcMain.handle('plugin-statusbar-get-state', () => {
        return { items: statusBarManager.getVisibleItems() };
    });
}

// Register IPC handler for executing status bar commands
if (typeof ipcMain?.handle === 'function') {
    ipcMain.handle('plugin-statusbar-execute-command', async (_event, pluginId: string, command: string) => {
        if (commandExecutor) {
            await commandExecutor(pluginId, command);
        } else {
            console.error('[StatusBar] No command executor set');
        }
    });
}
