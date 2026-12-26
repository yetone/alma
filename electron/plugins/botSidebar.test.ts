import { EventEmitter } from 'node:events';
import { afterEach, describe, expect, it } from 'vitest';
import type { WebSocket } from 'ws';
import { clearBotSidebar, setBotSidebar } from './botSidebar';
import { attachPluginUIHostSocket } from './uiHost';

const sockets: EventEmitter[] = [];

function connect() {
    const frames: string[] = [];
    const socket = Object.assign(new EventEmitter(), {
        readyState: 1,
        send: (s: string) => { if (JSON.parse(s).type === 'plugin_bot_sidebar_update') frames.push(s); },
    });
    sockets.push(socket);
    attachPluginUIHostSocket(socket as unknown as WebSocket);
    return () => JSON.parse(frames[frames.length - 1]).data.entries;
}

afterEach(() => {
    for (const socket of sockets.splice(0)) socket.emit('close');
    clearBotSidebar('a');
    clearBotSidebar('b');
});

describe('native bot sidebar', () => {
    it('replays snapshots and only accepts IDs, not plugin-provided labels or actions', () => {
        const current = connect();
        const entry = { botId: 'writer', parentBotId: 'editor', threadIds: ['one', 'one'], name: 'fake' };
        const handle = setBotSidebar('a', [entry]);
        entry.threadIds.push('two');
        const reconnect = connect();
        expect(current()).toEqual([{ botId: 'writer', parentBotId: 'editor', threadIds: ['one'] }]);
        expect(reconnect()).toEqual(current());
        handle.dispose();
        expect(current()).toEqual([]);
        expect(reconnect()).toEqual([]);
    });

    it('keeps the last valid contribution per bot and restores earlier contributors', () => {
        const current = connect();
        const stale = setBotSidebar('a', [{ botId: 'writer' }]);
        setBotSidebar('a', [{ botId: 'writer', parentBotId: 'editor' }]);
        stale.dispose();
        expect(() => setBotSidebar('a', [{ botId: 'x', parentBotId: 'x' }])).toThrow();
        expect(() => setBotSidebar('a', [{ botId: 'x' }, { botId: 'x' }])).toThrow();
        expect(() => setBotSidebar('a', [{ botId: 'x', threadIds: Array(2049).fill('t') }])).toThrow();
        setBotSidebar('b', [{ botId: 'writer', parentBotId: 'producer' }]);
        expect(current()[0].parentBotId).toBe('producer');
        clearBotSidebar('b');
        expect(current()[0].parentBotId).toBe('editor');
        setBotSidebar('a', []);
        expect(current()).toEqual([]);
    });
});
