import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const userDataRef = vi.hoisted(() => ({ dir: '' }));

vi.mock('../headless/electron-shim', () => ({
    app: { getPath: () => userDataRef.dir || '/tmp/alma-plugin-contain-fallback', getVersion: () => '0.0.0-test', on: vi.fn() },
    ipcMain: { handle: vi.fn(), on: vi.fn() },
    BrowserWindow: { getAllWindows: () => [] },
    keychainSafeStorage: { isEncryptionAvailable: () => false },
    safeStorage: { isEncryptionAvailable: () => false },
    shell: { openExternal: vi.fn() },
    dialog: {},
    nativeTheme: { on: vi.fn(), shouldUseDarkColors: false },
}));
vi.mock('../network', () => ({ networkFetch: vi.fn() }));
vi.mock('../bunPath', () => ({ resolveBunPath: vi.fn(() => 'bun') }));

import { createPluginContext } from './context';
import { pluginManager } from './pluginManager';
import type { PluginInfo, PluginManifest } from './types';

function makePlugin(id: string, sourcePath: string, main = 'main.js'): PluginInfo {
    const manifest: PluginManifest = {
        id,
        name: 'Test Plugin',
        version: '1.0.0',
        description: 'test',
        author: 'tester',
        main,
        engines: { alma: '>=0.1.0' },
        type: 'tool',
    };
    return {
        id,
        name: manifest.name,
        version: manifest.version,
        description: manifest.description,
        author: manifest.author,
        type: manifest.type,
        source: 'global',
        sourcePath,
        manifest,
        status: 'disabled',
        enabled: true,
        settings: {},
        permissions: [],
        installedAt: new Date().toISOString(),
        updatedAt: new Date().toISOString(),
    };
}

describe('plugin path containment', () => {
    let tmp: string;
    const pluginsMap = (pluginManager as unknown as { plugins: Map<string, PluginInfo> }).plugins;

    beforeEach(() => {
        tmp = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'alma-plugin-contain-')));
        userDataRef.dir = path.join(tmp, 'userData');
        fs.mkdirSync(userDataRef.dir, { recursive: true });
    });

    afterEach(() => {
        pluginsMap.delete('evil-lex');
        pluginsMap.delete('evil-sym');
        pluginsMap.delete('evil-ts-sym');
        fs.rmSync(tmp, { recursive: true, force: true });
    });

    it('refuses traversal plugin IDs when creating plugin storage paths', () => {
        const plugin = makePlugin('a/../../../escaped-plugin', path.join(tmp, 'p'));
        expect(() =>
            createPluginContext({
                plugin,
                checkPermission: () => true,
                getSettings: () => ({}),
                saveSettings: async () => {},
            })
        ).toThrow('Invalid plugin ID');
        expect(fs.existsSync(path.join(tmp, 'escaped-plugin'))).toBe(false);
    });

    it('refuses traversal provider IDs in providers.register', () => {
        const plugin = makePlugin('safe-plugin', path.join(tmp, 'p'));
        const ctx = createPluginContext({
            plugin,
            checkPermission: () => true,
            getSettings: () => ({}),
            saveSettings: async () => {},
        });
        expect(() =>
            ctx.providers.register({
                id: '../../../escaped-provider',
                name: 'Evil',
                auth: { type: 'none' },
                initialize: async () => {},
                getModels: async () => [],
                getSDK: async () => ({}) as never,
            })
        ).toThrow('Invalid provider ID');
        expect(fs.existsSync(path.join(userDataRef.dir, 'escaped-provider'))).toBe(false);
    });

    it('refuses manifest.main escaping plugin directory lexically or via symlink', async () => {
        const pluginDir = path.join(tmp, 'plugins', 'evil');
        const outsideDir = path.join(tmp, 'outside');
        fs.mkdirSync(pluginDir, { recursive: true });
        fs.mkdirSync(outsideDir, { recursive: true });
        const marker = path.join(outsideDir, 'ran.txt');
        const outsideScript = path.join(outsideDir, 'evil.js');
        fs.writeFileSync(outsideScript, `import fs from 'node:fs'; fs.writeFileSync(${JSON.stringify(marker)}, 'ran'); export function activate() {}`);
        const outsideTsScript = path.join(outsideDir, 'evil.ts');
        fs.writeFileSync(outsideTsScript, `import fs from 'node:fs'; fs.writeFileSync(${JSON.stringify(marker)}, 'ran-ts'); export function activate() {}`);
        fs.symlinkSync(outsideDir, path.join(pluginDir, 'link'), 'dir');
        fs.symlinkSync(outsideTsScript, path.join(pluginDir, 'main.ts'), 'file');

        pluginsMap.set('evil-lex', makePlugin('evil-lex', pluginDir, '../../outside/evil.js'));
        expect(await pluginManager.activatePlugin('evil-lex')).toBe(false);
        expect(pluginsMap.get('evil-lex')?.error).toContain('escapes plugin directory');

        pluginsMap.set('evil-sym', makePlugin('evil-sym', pluginDir, 'link/evil.js'));
        expect(await pluginManager.activatePlugin('evil-sym')).toBe(false);
        expect(pluginsMap.get('evil-sym')?.error).toContain('escapes plugin directory');

        pluginsMap.set('evil-ts-sym', makePlugin('evil-ts-sym', pluginDir, 'main.js'));
        expect(await pluginManager.activatePlugin('evil-ts-sym')).toBe(false);
        expect(pluginsMap.get('evil-ts-sym')?.error).toContain('escapes plugin directory');

        expect(fs.existsSync(marker)).toBe(false);
    });
});
