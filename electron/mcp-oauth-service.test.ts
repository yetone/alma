import { afterEach, describe, expect, it, vi } from 'vitest';

type TokenRow = {
    accessToken: string | null;
    refreshToken: string | null;
    expiresAt: number | null;
    lastRefreshAt: string | null;
    createdAt: string;
    updatedAt: string;
    scope: string | null;
    lastError: string | null;
};

let tokenRow: TokenRow | undefined;

vi.mock('./database-sqlite', () => ({
    databaseService: {
        getMCPOAuthTokenByServerId: () => tokenRow,
    },
}));

import { mcpOAuthManager, oauthRefreshLeadSeconds } from './mcp-oauth-service';

function isoAt(unix: number): string {
    return new Date(unix * 1000).toISOString();
}

function row(partial: Partial<TokenRow> & Pick<TokenRow, 'expiresAt'>): TokenRow {
    const issued = partial.lastRefreshAt ?? isoAt(Math.floor(Date.now() / 1000));
    return {
        accessToken: 'enc',
        refreshToken: 'enc-r',
        lastRefreshAt: issued,
        createdAt: issued,
        updatedAt: issued,
        scope: null,
        lastError: null,
        ...partial,
    };
}

describe('MCP OAuth short-lived tokens', () => {
    afterEach(() => {
        tokenRow = undefined;
        vi.useRealTimers();
    });

    it('keeps a 300s lead for long-lived tokens and halves it for ttl <= 300s', () => {
        expect(oauthRefreshLeadSeconds(4600, 1000)).toBe(300);
        expect(oauthRefreshLeadSeconds(1288, 1000)).toBe(144);
        expect(oauthRefreshLeadSeconds(1288, null)).toBe(300);
    });

    it('treats a freshly issued 288s token as authorized and not needing re-auth', async () => {
        const now = 1_800_000_000;
        vi.useFakeTimers();
        vi.setSystemTime(now * 1000);
        tokenRow = row({
            expiresAt: now + 288,
            lastRefreshAt: isoAt(now),
            createdAt: isoAt(now),
            updatedAt: isoAt(now),
        });

        expect(mcpOAuthManager.getOAuthStatus('ibkr')).toMatchObject({
            isAuthorized: true,
            needsReauth: false,
        });
        await expect(mcpOAuthManager.refreshTokenIfNeeded('ibkr', 'https://api.ibkr.com/v1/api/mcp-public')).resolves.toBe('valid');
    });

    it('refreshes a 288s token only inside the proportional lead window', async () => {
        const now = 1_800_000_000;
        vi.useFakeTimers();
        vi.setSystemTime(now * 1000);
        const issued = now - (288 - 145);
        tokenRow = row({
            expiresAt: now + 145,
            lastRefreshAt: isoAt(issued),
            createdAt: isoAt(issued),
            updatedAt: isoAt(issued),
        });
        await expect(mcpOAuthManager.refreshTokenIfNeeded('ibkr', 'https://example.test/mcp')).resolves.toBe('valid');

        const issuedLead = now - (288 - 143);
        tokenRow = row({
            expiresAt: now + 143,
            refreshToken: null,
            lastRefreshAt: isoAt(issuedLead),
            createdAt: isoAt(issuedLead),
            updatedAt: isoAt(issuedLead),
        });
        expect(mcpOAuthManager.getOAuthStatus('ibkr').needsReauth).toBe(true);
        await expect(mcpOAuthManager.refreshTokenIfNeeded('ibkr', 'https://example.test/mcp')).resolves.toBe('needs_reauth');
    });

    it('still uses the 300s lead window for a 3600s token', async () => {
        const now = 1_800_000_000;
        vi.useFakeTimers();
        vi.setSystemTime(now * 1000);
        const issued = now - (3600 - 301);
        tokenRow = row({
            expiresAt: now + 301,
            lastRefreshAt: isoAt(issued),
            createdAt: isoAt(issued),
            updatedAt: isoAt(issued),
        });
        expect(mcpOAuthManager.getOAuthStatus('long')).toMatchObject({ isAuthorized: true, needsReauth: false });
        await expect(mcpOAuthManager.refreshTokenIfNeeded('long', 'https://example.test/mcp')).resolves.toBe('valid');

        const issuedSoon = now - (3600 - 300);
        tokenRow = row({
            expiresAt: now + 300,
            refreshToken: null,
            lastRefreshAt: isoAt(issuedSoon),
            createdAt: isoAt(issuedSoon),
            updatedAt: isoAt(issuedSoon),
        });
        await expect(mcpOAuthManager.refreshTokenIfNeeded('long', 'https://example.test/mcp')).resolves.toBe('needs_reauth');
    });
});
