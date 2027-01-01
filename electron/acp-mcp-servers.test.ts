import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { convertMcpServersToACPFormat, resolveAcpMcpServers, resolveMcpCommand } from './acp-session-manager';
import { withAgentPluginServers } from './agentPlugins';
import type { MCPServer } from './database-schema';

const server = (name: string, config: Record<string, unknown>, enabled = true) =>
    ({ id: name, name, enabled, config }) as unknown as MCPServer;

// GitHub #308: session/new's stdio servers must be ACP's McpServerStdio (env a
// list of { name, value }), and a bare command must not depend on the agent's PATH.
// GitHub #1711: URL servers project Streamable HTTP as `http` (default) vs explicit
// `sse`, carry headers, and resolve from mcp.json (+ plugins) with DB fallback.
describe('ACP mcpServers', () => {
    it('sends stdio, Streamable HTTP, and SSE servers in ACP shape with env/headers lists', () => {
        const result = convertMcpServersToACPFormat([
            server('fs', { command: '/opt/bin/mcp-fs', args: ['-v'], env: { TOKEN: 'x', PATH: '/custom' } }),
            server('off', { command: 'x' }, false),
            server('magpie', { url: 'http://127.0.0.1:3425/mcp/magpie/hub/alma', headers: { Authorization: 'Bearer tok', 'X-Org': 'acme' } }),
            server('streamable', { url: 'https://mcp.example.com/mcp', transport: 'streamable-http' }),
            server('legacy-sse', { url: 'http://127.0.0.1:1/sse', transport: 'sse', headers: { 'X-Key': 'secret' } }),
            server('type-sse', { url: 'https://old.example.com/events', type: 'sse' }),
            server('type-http', { url: 'https://new.example.com/mcp', type: 'http' }),
            server('malformed', {}),
        ]);
        expect(result).toEqual([
            {
                name: 'fs',
                command: '/opt/bin/mcp-fs',
                args: ['-v'],
                env: [
                    { name: 'TOKEN', value: 'x' },
                    { name: 'PATH', value: '/custom' },
                ],
            },
            {
                type: 'http',
                name: 'magpie',
                url: 'http://127.0.0.1:3425/mcp/magpie/hub/alma',
                headers: [
                    { name: 'Authorization', value: 'Bearer tok' },
                    { name: 'X-Org', value: 'acme' },
                ],
            },
            {
                type: 'http',
                name: 'streamable',
                url: 'https://mcp.example.com/mcp',
                headers: [],
            },
            {
                type: 'sse',
                name: 'legacy-sse',
                url: 'http://127.0.0.1:1/sse',
                headers: [{ name: 'X-Key', value: 'secret' }],
            },
            {
                type: 'sse',
                name: 'type-sse',
                url: 'https://old.example.com/events',
                headers: [],
            },
            {
                type: 'http',
                name: 'type-http',
                url: 'https://new.example.com/mcp',
                headers: [],
            },
        ]);
    });

    it('resolves acpMcpServerIds from mcp.json (+ plugins), skips disabled/missing, and falls back to legacy DB', () => {
        const home = fs.mkdtempSync(path.join(os.tmpdir(), 'acp-mcp-home-'));
        try {
            const pluginDir = path.join(home, '.agents', 'plugins', 'acme');
            fs.mkdirSync(pluginDir, { recursive: true });
            fs.writeFileSync(
                path.join(pluginDir, 'plugin.json'),
                JSON.stringify({ $schema: 'https://agent-plugins.org/schemas/plugin.json', name: 'acme' })
            );
            fs.writeFileSync(
                path.join(pluginDir, 'mcp.json'),
                JSON.stringify({
                    mcpServers: {
                        docs: { type: 'streamable-http', url: 'https://docs.acme.test/mcp', headers: { 'X-Plugin': '1' } },
                    },
                })
            );

            const mcpJsonServers = {
                magpie: { url: 'http://127.0.0.1:3425/mcp/magpie/hub/alma', headers: { 'X-Hub': 'alma' } },
                sseSrv: { url: 'https://sse.example.com/sse', transport: 'sse' },
                disabledInFile: { url: 'https://off.example.com/mcp', disabled: true },
                disabledByFlag: { command: '/opt/bin/off', enabled: false },
            };
            const legacyRows = new Map<string, MCPServer>([
                // Same ID as mcp.json entry: mcp.json must win (including disabled state).
                ['magpie', server('magpie', { command: 'legacy-bridge' }, true)],
                ['disabledInFile', server('disabledInFile', { url: 'https://legacy-enabled.example.com/mcp' }, true)],
                // Legacy-only rows remain supported for backward compatibility.
                ['legacy-only', server('legacy-only', { command: '/opt/bin/legacy', args: ['--stdio'] }, true)],
                ['legacy-off', server('legacy-off', { command: '/opt/bin/legacy-off' }, false)],
            ]);

            const resolved = resolveAcpMcpServers(
                ['magpie', 'sseSrv', 'acme-docs', 'disabledInFile', 'disabledByFlag', 'legacy-only', 'legacy-off', 'missing', 'toString'],
                {
                    configServers: withAgentPluginServers(mcpJsonServers, home),
                    getLegacyServer: id => legacyRows.get(id),
                }
            );

            const converted = convertMcpServersToACPFormat(resolved, { local: false });
            expect(converted).toEqual([
                {
                    type: 'http',
                    name: 'magpie',
                    url: 'http://127.0.0.1:3425/mcp/magpie/hub/alma',
                    headers: [{ name: 'X-Hub', value: 'alma' }],
                },
                {
                    type: 'sse',
                    name: 'sseSrv',
                    url: 'https://sse.example.com/sse',
                    headers: [],
                },
                {
                    type: 'http',
                    name: 'acme-docs',
                    url: 'https://docs.acme.test/mcp',
                    headers: [{ name: 'X-Plugin', value: '1' }],
                },
                {
                    name: 'legacy-only',
                    command: '/opt/bin/legacy',
                    args: ['--stdio'],
                    env: [],
                },
            ]);
        } finally {
            fs.rmSync(home, { recursive: true, force: true });
        }
    });

    it('resolves a bare command on this computer and passes its PATH along', () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'acp-mcp-'));
        const bin = path.join(dir, process.platform === 'win32' ? 'mcp-tool.exe' : 'mcp-tool');
        fs.writeFileSync(bin, '#!/bin/sh\n', { mode: 0o755 });
        const env = { PATH: dir, PATHEXT: '.EXE' } as unknown as NodeJS.ProcessEnv;
        expect(resolveMcpCommand('mcp-tool', env)).toBe(bin);
        expect(resolveMcpCommand('not-there', env)).toBe('not-there');
        expect(resolveMcpCommand('./rel/x', env)).toBe('./rel/x');

        const [local] = convertMcpServersToACPFormat([server('t', { command: 'not-there-either' })]);
        expect(local).toMatchObject({ command: 'not-there-either', env: [{ name: 'PATH', value: process.env.PATH }] });
        const [remote] = convertMcpServersToACPFormat([server('t', { command: 'npx' })], { local: false });
        expect(remote).toEqual({ name: 't', command: 'npx', args: [], env: [] });
        fs.rmSync(dir, { recursive: true, force: true });
    });
});
