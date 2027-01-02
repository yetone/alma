/**
 * go-bridge(turntools): the built-in tool catalog the Go server builds a
 * Go-driven turn's tool definitions from
 * (server-go/internal/turntools/builtin_tools.json). Each entry is what
 * toolSchemas puts on the prepare wire for builtInTools[name] after
 * normalizeToolSchemas: type, description, inputSchema (and strict /
 * providerOptions when a tool has them). Edit is recorded twice: the
 * str_replace tool and, as EditHashline, the hashline tool.
 * `TURN_TOOLS_GOLDEN_UPDATE=1` rewrites the file; otherwise Node's live
 * definitions must equal it byte for byte.
 */
import fs from 'fs';
import path from 'path';
import os from 'os';
import { afterEach, describe, expect, it, vi } from 'vitest';

vi.mock('./headless/electron-shim', () => ({
    app: { getPath: () => os.tmpdir(), getAppPath: () => process.cwd(), isPackaged: false, getVersion: () => '0.0.0', on: () => {} },
    safeStorage: { isEncryptionAvailable: () => false },
    shell: {},
    BrowserWindow: class {},
    ...Object.fromEntries(
        ['keychainSafeStorage', 'ipcMain', 'nativeImage', 'Notification', 'net', 'session', 'dialog', 'clipboard', 'screen', 'systemPreferences', 'desktopCapturer', 'webContents', 'Menu', 'Tray', 'globalShortcut', 'powerMonitor', 'nativeTheme', 'protocol', 'utilityProcess', 'crashReporter', 'contextBridge', 'ipcRenderer'].map(k => [k, undefined])
    ),
}));

import { builtInEditTools, builtInTools } from './tools/builtInTools';
import { setHashlineEnabled } from './tools/utils';
import { normalizeToolSchemas } from './turn-tools-schema';
import { builtInCatalogEntries, builtinToolKey, catalogDigest } from './turn-tools';

const CATALOG = path.join(__dirname, '..', 'server-go', 'internal', 'turntools', 'builtin_tools.json');

describe('built-in tool catalog', () => {
    it('keeps Task compact while spelling out when to run a sprint or wait for an agent', () => {
        const description = builtInTools.Task.description!;
        // Leave room for roster changes without restoring the worked examples.
        expect(description.length).toBeLessThan(10_000);
        expect(description).toMatch(/handoff\.harness\.enabled: true.{0,40}only when the user explicitly asks/i);
        expect(description).toMatch(/never enable it on your own/i);
        expect(description).toMatch(/foreground.*never set run_in_background.*wait for completion/i);
        expect(description).toContain('TaskOutput in blocking mode (block: true)');
        expect(description).toContain('still running cannot be resumed');
    });

    it('matches builtin_tools.json', async () => {
        setHashlineEnabled(false);
        const plain = { ...builtInTools };
        setHashlineEnabled(true);
        const hashline = { Edit: builtInTools.Edit };
        setHashlineEnabled(false);
        normalizeToolSchemas(plain);
        normalizeToolSchemas(hashline);
        const got = JSON.stringify(await builtInCatalogEntries(plain, hashline.Edit), null, 2) + '\n';
        if (process.env.TURN_TOOLS_GOLDEN_UPDATE === '1') fs.writeFileSync(CATALOG, got);
        expect(got).toBe(fs.readFileSync(CATALOG, 'utf8'));
    });
});

describe('builtinToolKey', () => {
    const catalog = JSON.parse(fs.readFileSync(CATALOG, 'utf8'));
    const env = (mut?: (k: string) => string | undefined) =>
        [...catalog.tools.map((e: any) => [e.name, e]), ['EditHashline', catalog.hashlineEdit]]
            .map(([k, e]) => `${k}:${mut?.(k) ?? catalogDigest(e)}`)
            .join(',');
    afterEach(() => {
        delete process.env.ALMA_GO_TURN_TOOLS_BUILTIN;
        delete process.env.ALMA_NODE_TURN_TOOLS_BUILTIN;
    });

    it('keys Node\'s own built-ins whose definition matches the catalog', async () => {
        normalizeToolSchemas({ ...builtInTools, Edit: builtInEditTools.strReplace });
        normalizeToolSchemas({ Edit: builtInEditTools.hashline });
        expect(await builtinToolKey('Bash', builtInTools.Bash)).toBeUndefined();
        process.env.ALMA_GO_TURN_TOOLS_BUILTIN = env();
        expect(await builtinToolKey('Bash', builtInTools.Bash)).toBe('Bash');
        expect(await builtinToolKey('Edit', builtInEditTools.strReplace)).toBe('Edit');
        expect(await builtinToolKey('Edit', builtInEditTools.hashline)).toBe('EditHashline');
        // Same name, another object (a plugin's or MCP tool): its own definition.
        expect(await builtinToolKey('Bash', { ...builtInTools.Bash })).toBeUndefined();
        expect(await builtinToolKey('run_script', builtInTools.Bash)).toBeUndefined();
        process.env.ALMA_NODE_TURN_TOOLS_BUILTIN = '1';
        expect(await builtinToolKey('Bash', builtInTools.Bash)).toBeUndefined();
    });

    it('sends the definition when the catalog differs', async () => {
        process.env.ALMA_GO_TURN_TOOLS_BUILTIN = env(k => (k === 'Grep' ? '0000000000000000' : undefined));
        expect(await builtinToolKey('Grep', builtInTools.Grep)).toBeUndefined();
        expect(await builtinToolKey('Glob', builtInTools.Glob)).toBe('Glob');
    });
});
