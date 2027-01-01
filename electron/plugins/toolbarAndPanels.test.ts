import { EventEmitter } from 'node:events';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { WebSocket } from 'ws';
import { currentHookThread } from './hooks';
import { pluginPanelManager } from './panelManager';
import { executeStatusBarCommand, setStatusBarCommandExecutor, statusBarManager } from './statusBarManager';
import { attachPluginUIHostSocket, hasPluginUIHost, sendToPluginUIHost } from './uiHost';

// What a plugin puts on screen itself: a button in the composer's toolbar and
// a page of its own in the side dock (Discord: fan).

const SVG = '<svg viewBox="0 0 24 24"><path d="M4 4h16v16H4z"/></svg>';

type Frame = { type: string; data: any };

const open: EventEmitter[] = [];

/** A connected client: the frames it got, and a way to send one. */
function client(statusBarOnly = false) {
    const frames: Frame[] = [];
    const ws = Object.assign(new EventEmitter(), {
        readyState: 1,
        OPEN: 1,
        send: (s: string) => void frames.push(JSON.parse(s)),
    });
    if (statusBarOnly) statusBarManager.attachViewer(ws as unknown as WebSocket);
    else attachPluginUIHostSocket(ws as unknown as WebSocket);
    open.push(ws);
    return { frames, types: () => frames.map(f => f.type), send: (f: Frame) => ws.emit('message', Buffer.from(JSON.stringify(f))) };
}

afterEach(() => {
    for (const ws of open.splice(0)) ws.emit('close');
    statusBarManager.removePluginItems('p');
    pluginPanelManager.removePluginPanels('p');
    vi.restoreAllMocks();
});

const item = (id: string) => statusBarManager.getVisibleItems().find(i => i.id === id);

describe('status bar text color', () => {
    it('shows live status text in a browser without making it a desktop plugin host', () => {
        const status = statusBarManager.createItem('p', { id: 'speed' });
        status.text = '161.7 tok/s';
        status.color = '#00FF41';
        status.command = 'p.stats';
        status.show();
        statusBarManager.createButton('p', { id: 'open', icon: SVG, tooltip: 'Open' });
        const tab = client(true);
        expect(hasPluginUIHost()).toBe(false);
        expect(sendToPluginUIHost('plugin_input_box_show', { requestId: 'r' })).toBe(false);
        expect(tab.types()).toEqual(['plugin_statusbar_update']);
        const items = tab.frames[0].data.items;
        expect(items).toHaveLength(1);
        expect(items[0]).toMatchObject({ text: '161.7 tok/s', color: '#00FF41' });
        expect(items[0]).not.toHaveProperty('command');

        const desktop = client();
        status.color = '#abc';
        expect(tab.frames.at(-1)!.data.items[0].color).toBe('#abc');
        expect(desktop.frames.at(-1)!.data.items).toHaveLength(2);
        expect(item('p:speed')?.command).toBe('p.stats');
        status.hide();
        expect(tab.frames.at(-1)!.data.items).toEqual([]);
    });

    it('sends live color changes and the current color on reconnect, then restores the theme', () => {
        const c = client();
        const status = statusBarManager.createItem('p', { id: 'speed' });
        status.text = '161.7 tok/s';
        status.show();
        const latest = () => c.frames.at(-1)!.data.items[0];
        expect(latest()).not.toHaveProperty('color');

        status.color = '#00FF41';
        expect(latest()).toMatchObject({ id: 'p:speed', text: '161.7 tok/s', color: '#00FF41' });
        const hello = client().frames.find(f => f.type === 'plugin_statusbar_update');
        expect(hello?.data.items[0].color).toBe('#00FF41');

        status.color = '#abc';
        expect(latest().color).toBe('#abc');
        status.color = undefined;
        expect(latest()).not.toHaveProperty('color');
        status.color = '#00FF41';
        status.color = '#zzzzzz';
        expect(latest()).not.toHaveProperty('color');
    });
});

describe('toolbar buttons', () => {
    it('shows at once, and a click reaches onClick with its conversation', async () => {
        const seen: unknown[] = [];
        const button = statusBarManager.createButton('p', {
            id: 'open',
            icon: SVG,
            tooltip: 'Open notes',
            onClick: e => void seen.push([e, currentHookThread()]),
        });
        const it = item('p:button:open');
        expect(it).toMatchObject({ kind: 'button', icon: SVG, tooltip: 'Open notes', visible: true });
        expect(await executeStatusBarCommand('p', it!.command!, 't1')).toBe(true);
        expect(await executeStatusBarCommand('p', it!.command!)).toBe(true);
        expect(seen).toEqual([
            [{ threadId: 't1' }, 't1'],
            [{ threadId: undefined }, undefined],
        ]);
        button.dispose();
        expect(item('p:button:open')).toBeUndefined();
        expect(statusBarManager.clickHandler(it!.command!)).toBeUndefined();
    });

    it('runs a command when it has no onClick, about the conversation it was clicked in', async () => {
        const ran: unknown[] = [];
        setStatusBarCommandExecutor(async (pluginId, command) => void ran.push([pluginId, command, currentHookThread()]));
        statusBarManager.createButton('p', { id: 'cmd', icon: SVG, tooltip: 'Go', command: 'p.go' });
        await executeStatusBarCommand('p', item('p:button:cmd')!.command!, 't2');
        expect(ran).toEqual([['p', 'p.go', 't2']]);
    });

    it('hides, shows and changes in place; a replaced one no longer answers', () => {
        const button = statusBarManager.createButton('p', { id: 'b', icon: SVG, tooltip: 'One' });
        button.hide();
        expect(item('p:button:b')).toBeUndefined();
        button.show();
        button.tooltip = 'Two';
        expect(item('p:button:b')?.tooltip).toBe('Two');
        const next = statusBarManager.createButton('p', { id: 'b', icon: SVG, tooltip: 'Three', onClick: () => {} });
        button.dispose();
        expect(item('p:button:b')?.tooltip).toBe('Three');
        expect(statusBarManager.clickHandler('p:button:b#click')).toBeDefined();
        next.dispose();
    });

    it('says what is wrong with an icon that is not SVG markup', () => {
        expect(() => statusBarManager.createButton('p', { id: 'x', icon: '🧩', tooltip: 'x' })).toThrow(/SVG markup/);
        expect(() => pluginPanelManager.createPanel('p', { id: 'x', title: 'x', icon: 'icon.svg' })).toThrow(/SVG markup/);
        expect(item('p:button:x')).toBeUndefined();
        expect(pluginPanelManager.getPanels()).toEqual([]);
    });

    it('a plugin that goes takes its buttons with it', () => {
        statusBarManager.createButton('p', { id: 'b', icon: SVG, tooltip: 'One', onClick: () => {} });
        statusBarManager.removePluginItems('p');
        expect(item('p:button:b')).toBeUndefined();
        expect(statusBarManager.clickHandler('p:button:b#click')).toBeUndefined();
    });
});

describe('panels', () => {
    it('sends its page before showing it, changes made together as one update', async () => {
        const c = client();
        c.frames.length = 0;
        const panel = pluginPanelManager.createPanel('p', { id: 'notes', title: 'Notes', html: '<p>1</p>' });
        panel.html = '<p>2</p>';
        panel.show();
        await Promise.resolve();
        expect(c.types()).toEqual(['plugin_panels_update', 'plugin_panel_show']);
        expect(c.frames[0].data.panels).toEqual([{ id: 'p:notes', pluginId: 'p', title: 'Notes', html: '<p>2</p>', instance: expect.any(String) }]);
        expect(c.frames[1].data).toEqual({ id: 'p:notes' });
        panel.toggle();
        panel.hide();
        expect(c.frames.slice(2)).toEqual([
            { type: 'plugin_panel_show', data: { id: 'p:notes', toggle: true } },
            { type: 'plugin_panel_hide', data: { id: 'p:notes' } },
        ]);
    });

    it('a client that connects later gets the panels there are', () => {
        pluginPanelManager.createPanel('p', { id: 'notes', title: 'Notes', html: 'x' });
        const c = client();
        expect(c.types()[0]).toBe('plugin_ui_hello');
        expect(c.frames.find(f => f.type === 'plugin_panels_update')?.data.panels).toHaveLength(1);
    });

    it('carries messages both ways, and one failing handler does not stop the others', () => {
        vi.spyOn(console, 'error').mockImplementation(() => {});
        const panel = pluginPanelManager.createPanel('p', { id: 'notes', title: 'Notes' });
        expect(panel.postMessage({ n: 1 })).toBe(false); // no app connected
        const c = client();
        expect(panel.postMessage({ n: 2 })).toBe(true);
        expect(c.frames.at(-1)).toEqual({ type: 'plugin_panel_message', data: { id: 'p:notes', message: { n: 2 } } });

        const got: unknown[] = [];
        panel.onMessage(() => {
            throw new Error('no');
        });
        const sub = panel.onMessage(m => void got.push(m));
        c.send({ type: 'plugin_panel_message', data: { id: 'p:notes', message: { save: 'a' } } });
        sub.dispose();
        c.send({ type: 'plugin_panel_message', data: { id: 'p:notes', message: 'late' } });
        c.send({ type: 'plugin_panel_message', data: { id: 'p:gone', message: 'x' } });
        expect(got).toEqual([{ save: 'a' }]);
    });

    it('does nothing once disposed, and goes with its plugin', async () => {
        const c = client();
        const panel = pluginPanelManager.createPanel('p', { id: 'a', title: 'A' });
        pluginPanelManager.createPanel('p', { id: 'b', title: 'B' });
        panel.dispose();
        await Promise.resolve();
        c.frames.length = 0;
        panel.show();
        expect(panel.postMessage(1)).toBe(false);
        expect(c.frames).toEqual([]);
        pluginPanelManager.removePluginPanels('p');
        await Promise.resolve();
        expect(c.frames).toEqual([{ type: 'plugin_panels_update', data: { panels: [] } }]);
    });
});
