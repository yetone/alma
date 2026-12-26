import type { Disposable } from './types';
import { addPluginUIHelloProvider, sendToPluginUIHost } from './uiHost';

/** Display hints only. Names, enabled state and chat ownership come from the client. */
export interface BotSidebarEntry {
    botId: string;
    parentBotId?: string;
    threadIds?: string[];
}

const layouts = new Map<string, BotSidebarEntry[]>();
const event = 'plugin_bot_sidebar_update';

function snapshot() {
    // A later registration wins per bot. Removing it reveals the earlier one.
    const rows = new Map<string, BotSidebarEntry>();
    for (const entries of layouts.values()) {
        for (const entry of entries) rows.set(entry.botId, entry);
    }
    return { entries: [...rows.values()] };
}

addPluginUIHelloProvider(() => layouts.size ? [{ type: event, data: snapshot() }] : []);

function id(value: string): string {
    if (typeof value !== 'string' || !value.trim() || value.length > 256) throw new TypeError('Invalid sidebar ID');
    return value;
}

export function setBotSidebar(pluginId: string, entries: BotSidebarEntry[]): Disposable {
    if (!Array.isArray(entries) || entries.length > 512) throw new TypeError('Expected at most 512 bot rows');
    const seen = new Set<string>();
    let count = 0;
    const rows = entries.map(({ botId, parentBotId, threadIds = [] }) => {
        if (seen.has(id(botId)) || parentBotId === botId) throw new TypeError('Duplicate or self-parented bot');
        seen.add(botId);
        if (!Array.isArray(threadIds) || (count += threadIds.length) > 2048) throw new TypeError('Expected at most 2048 chats');
        return {
            botId,
            ...(parentBotId === undefined ? {} : { parentBotId: id(parentBotId) }),
            threadIds: [...new Set(threadIds.map(id))],
        };
    });
    layouts.delete(pluginId);
    if (rows.length) layouts.set(pluginId, rows);
    sendToPluginUIHost(event, snapshot());
    return {
        dispose() {
            if (layouts.get(pluginId) === rows) clearBotSidebar(pluginId);
        },
    };
}

export function clearBotSidebar(pluginId: string): void {
    if (layouts.delete(pluginId)) sendToPluginUIHost(event, snapshot());
}
