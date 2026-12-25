import { afterEach, describe, expect, it, vi } from 'vitest';
import { powerContextScopes, retrievePowerContext } from './powerContext';
import type { AppSettings } from '../shared/types';

function fixture() {
    const thread = { workspaceId: 'tree', isIncognito: false, metadata: { isolated: false } };
    const row = {
        threadId: 'work',
        message: {
            role: 'user',
            parts: [
                { type: 'text', text: 'ALMATULIP721' },
                { type: 'file', url: 'private' },
            ],
        },
        metadata: { source: 'app' },
    };
    const db = {
        getThreadById: () => thread,
        getWorkspaceById: () => ({ isWorktree: true, parentWorkspaceId: 'project' }),
        getMessageById: (id: string) => (id === 'work--u1' ? row : undefined),
    } as unknown as Parameters<typeof retrievePowerContext>[0];
    const settings: AppSettings['memory'] = {
        source: 'powercontext',
        enabled: true,
        autoRetrieve: true,
        autoSummarize: true,
        similarityThreshold: 0.1,
        maxRetrievedMemories: 5,
        powerContext: { autoCapture: true, scopes: { project: 'bound', default: 'personal' } },
    };
    const progress = vi.fn();
    return { thread, settings, row, progress, run: (recallOnly = false) => retrievePowerContext(db, settings, 'work', 'u1', progress, recallOnly) };
}

describe('PowerContext', () => {
    afterEach(() => vi.unstubAllGlobals());

    it('uses the parent Scope and persisted user text, and still captures after failed recall', async () => {
        const { run, progress, settings } = fixture();
        const send = vi
            .fn()
            .mockRejectedValueOnce(new Error('offline'))
            .mockImplementation(() => Response.json({ status: 'accepted' }));
        vi.stubGlobal('fetch', send);
        expect((await run()).context).toBe('');
        expect(progress).toHaveBeenLastCalledWith(expect.objectContaining({ error: 'PowerContext recall failed' }));
        expect(send.mock.calls[0][0]).toBe('http://127.0.0.1:8000/v1/context/prepare');
        expect(JSON.parse(send.mock.calls[0][1].body)).toMatchObject({ scope_id: 'bound', query: 'ALMATULIP721' });
        const captured = JSON.parse(send.mock.calls[1][1].body);
        expect(captured).toMatchObject({ scope_id: 'bound', content: 'ALMATULIP721', metadata: { origin: 'alma', session_id: 'work', prompt_id: 'u1' } });
        settings.autoRetrieve = false;
        await run();
        expect(send).toHaveBeenCalledTimes(3);
        expect(JSON.parse(send.mock.calls[2][1].body)).toEqual(captured);
        await run(true); // Regenerating a reply doesn't submit another user message.
        expect(send).toHaveBeenCalledTimes(3);
    });

    it('keeps recall when capture fails, and treats empty as zero memories', async () => {
        const { run, settings } = fixture();
        const schema = 'powercontext.prepared-context.v1';
        const send = vi
            .fn()
            .mockResolvedValueOnce(Response.json({ schema, status: 'ready', content: 'purple', content_bytes: 6 }))
            .mockResolvedValueOnce(new Response(null, { status: 503 }))
            .mockResolvedValueOnce(Response.json({ schema, status: 'empty', content: null, content_bytes: 0 }));
        vi.stubGlobal('fetch', send);
        expect((await run()).context).toContain('purple');
        settings.powerContext!.autoCapture = false;
        expect(await run()).toEqual({ context: '', usedMemories: [] });
        expect(send).toHaveBeenCalledTimes(3);
    });

    it('skips disabled, incognito, isolated, automated, sensitive and unbound turns', async () => {
        const { run, thread, row, settings } = fixture();
        const send = vi.fn();
        vi.stubGlobal('fetch', send);
        settings.enabled = false;
        await run();
        settings.enabled = true;
        thread.isIncognito = true;
        await run();
        thread.isIncognito = false;
        thread.metadata.isolated = true;
        await run();
        thread.metadata.isolated = false;
        row.metadata.source = 'heartbeat';
        await run();
        row.metadata.source = 'app';
        row.message.parts[0].text = 'password: private';
        await run();
        row.message.parts[0].text = 'normal';
        settings.powerContext!.scopes = { default: 'personal' };
        await run();
        expect(send).not.toHaveBeenCalled();
    });

    it('loads the full Scope picker without forwarding unrelated metadata', async () => {
        const send = vi
            .fn()
            .mockResolvedValueOnce(Response.json({ items: [{ scope_id: 'a', title: 'A', summary: 'private' }], next_cursor: 'page 2' }))
            .mockResolvedValueOnce(Response.json({ items: [{ scope_id: 'b', title: 'B' }], next_cursor: null }));
        vi.stubGlobal('fetch', send);
        expect(await powerContextScopes()).toEqual([
            { id: 'a', title: 'A' },
            { id: 'b', title: 'B' },
        ]);
        expect(send.mock.calls[1][0]).toContain('cursor=page+2');
        await expect(powerContextScopes('http://example.org')).rejects.toThrow();
    });
});
