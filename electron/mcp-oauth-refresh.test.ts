import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { OAuthTokens } from '@modelcontextprotocol/sdk/shared/auth.js';

type Row = Record<string, unknown>;

const h = vi.hoisted(() => {
    const tokens = new Map<string, Row>();
    const servers: Row[] = [];
    const reconnectServer = vi.fn(async () => ({ success: true }));
    const auth = vi.fn(async (_provider: unknown, _opts: unknown) => 'AUTHORIZED');
    return { tokens, servers, reconnectServer, auth };
});

vi.mock('./headless/electron-shim', () => ({
    shell: { openExternal: vi.fn() },
    safeStorage: { isEncryptionAvailable: () => false },
    BrowserWindow: vi.fn(),
}));

vi.mock('./database-sqlite', () => ({
    databaseService: {
        getMCPOAuthTokenByServerId: (id: string) => h.tokens.get(id),
        getAllMCPOAuthTokens: () => Array.from(h.tokens.values()),
        saveMCPOAuthToken: (id: string, data: Row) => {
            const next = { ...(h.tokens.get(id) ?? { id: 'token-1', serverId: id }), ...data };
            h.tokens.set(id, next);
            return next;
        },
        updateMCPOAuthToken: (id: string, updates: Row) => {
            const cur = h.tokens.get(id);
            if (!cur) return undefined;
            const next = { ...cur, ...updates };
            h.tokens.set(id, next);
            return next;
        },
        deleteMCPOAuthToken: (id: string) => h.tokens.delete(id),
        getMCPServerById: (id: string) => h.servers.find(s => s.id === id),
        getMCPServerByName: (name: string) => h.servers.find(s => s.name === name),
    },
}));

vi.mock('./mcp-sdk', () => ({
    loadMcpSdk: async () => ({
        auth: h.auth,
        InvalidGrantError: class InvalidGrantError extends Error {},
        InvalidClientError: class InvalidClientError extends Error {},
        ServerError: class ServerError extends Error {},
        OAuthError: class OAuthError extends Error {},
    }),
}));

vi.mock('./mcp-client', () => ({ mcpClientManager: { reconnectServer: h.reconnectServer } }));

import { MCPServerOAuthProvider, mcpOAuthManager } from './mcp-oauth-service';

const b64 = (s: string) => Buffer.from(s).toString('base64');
const nowSec = () => Math.floor(Date.now() / 1000);

beforeEach(() => {
    h.tokens.clear();
    h.servers.length = 0;
    h.reconnectServer.mockReset();
    h.reconnectServer.mockResolvedValue({ success: true });
    h.auth.mockReset();
    h.auth.mockImplementation(async (provider: unknown) => {
        await (provider as MCPServerOAuthProvider).saveTokens({ access_token: 'refreshed-access', token_type: 'Bearer', expires_in: 3600 });
        return 'AUTHORIZED';
    });
});

describe('MCP OAuth automatic refresh', () => {
    it('refreshes a token keyed by server name and reconnects the active server', async () => {
        h.servers.push({ id: 'uuid-1', name: 'remote-mcp', config: { url: 'https://mcp.example/mcp' } });
        h.tokens.set('remote-mcp', {
            id: 'token-1',
            serverId: 'remote-mcp',
            accessToken: b64('old-access'),
            refreshToken: b64('keep-refresh'),
            expiresAt: nowSec() - 10,
        });

        await mcpOAuthManager.refreshAllTokens();

        expect(h.auth).toHaveBeenCalledTimes(1);
        expect(h.tokens.get('remote-mcp')?.accessToken).toBe(b64('refreshed-access'));
        expect(h.tokens.get('remote-mcp')?.refreshToken).toBe(b64('keep-refresh'));
        expect(h.reconnectServer).toHaveBeenCalledWith('remote-mcp');
    });

    it('still resolves a token keyed by UUID', async () => {
        h.servers.push({ id: 'uuid-1', name: 'remote-mcp', config: { url: 'https://mcp.example/mcp' } });
        h.tokens.set('uuid-1', {
            id: 'token-1',
            serverId: 'uuid-1',
            accessToken: b64('old-access'),
            refreshToken: b64('keep-refresh'),
            expiresAt: nowSec() - 10,
        });

        await mcpOAuthManager.refreshAllTokens();

        expect(h.auth).toHaveBeenCalledTimes(1);
        expect(h.reconnectServer).toHaveBeenCalledWith('remote-mcp');
    });

    it('keeps the stored refresh token when a refresh response omits it, and rotates it when present', async () => {
        h.tokens.set('remote-mcp', {
            id: 'token-1',
            serverId: 'remote-mcp',
            accessToken: b64('old-access'),
            refreshToken: b64('keep-refresh'),
        });
        const provider = new MCPServerOAuthProvider('remote-mcp', 'https://mcp.example/mcp');

        await provider.saveTokens({ access_token: 'new-access', token_type: 'Bearer', expires_in: 3600 } as OAuthTokens);
        expect(h.tokens.get('remote-mcp')?.refreshToken).toBe(b64('keep-refresh'));

        await provider.saveTokens({ access_token: 'newer-access', refresh_token: 'rotated-refresh' } as OAuthTokens);
        expect(h.tokens.get('remote-mcp')?.refreshToken).toBe(b64('rotated-refresh'));
    });

    it('does not ask for re-authorization while an expiring token still has a refresh token', () => {
        h.tokens.set('remote-mcp', {
            id: 'token-1',
            serverId: 'remote-mcp',
            accessToken: b64('valid-access'),
            refreshToken: b64('keep-refresh'),
            expiresAt: nowSec() + 60,
        });
        expect(mcpOAuthManager.getOAuthStatus('remote-mcp').needsReauth).toBe(false);

        h.tokens.set('remote-mcp', { ...h.tokens.get('remote-mcp'), refreshToken: null });
        expect(mcpOAuthManager.getOAuthStatus('remote-mcp').needsReauth).toBe(true);

        h.tokens.set('remote-mcp', { ...h.tokens.get('remote-mcp'), refreshToken: b64('keep-refresh'), expiresAt: nowSec() - 10 });
        expect(mcpOAuthManager.getOAuthStatus('remote-mcp').needsReauth).toBe(true);
    });
});
