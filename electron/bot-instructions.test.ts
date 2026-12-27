import { DatabaseSync } from 'node:sqlite';
import { expect, it, vi } from 'vitest';

vi.mock('./database-sqlite', () => ({ databaseService: { getSqlite: vi.fn(), getSettings: () => null } }));
vi.mock('./mood-context', () => ({ loadMoodContext: () => ({ parentThreadPrompt: '', emotionPrompt: '', fatiguePrompt: '' }) }));
vi.mock('./persona-context', () => ({
    loadPersonaContext: () => ({
        userContext: '',
        ownerName: 'Ann',
        userMdMissing: false,
        soulContext: 'Soul',
        securityContext: '',
        fileMemoryContext: 'Memory',
        selfiePrompt: '',
        activeTasksPrompt: '',
        travelPrompt: '',
    }),
}));
vi.mock('./shellDetector', () => ({ getShellInfo: () => ({ type: 'pwsh', path: 'pwsh' }), isPwsh: () => true }));

import { databaseService } from './database-sqlite';
import { buildBasePrompt } from './turn-prompt';

it('reads the current speaker on each local Node fallback, including existing chats and ACP', async () => {
    const db = new DatabaseSync(':memory:');
    vi.mocked(databaseService.getSqlite).mockReturnValue(db as unknown as ReturnType<typeof databaseService.getSqlite>);
    try {
        db.exec(`CREATE TABLE chat_threads(id TEXT, metadata TEXT);
            CREATE TABLE bots(id TEXT, slug TEXT, dm_thread_id TEXT);
            CREATE TABLE bot_instructions(id TEXT, content TEXT);
            CREATE TABLE bot_instruction_bindings(bot_id TEXT, instruction_id TEXT, position INTEGER, enabled INTEGER);
            INSERT INTO bots VALUES ('a','writer','dm'), ('b','reviewer',NULL);
            INSERT INTO chat_threads VALUES ('dm','{}'), ('old','{bad'), ('plain','{}'), ('room','{}'),
                ('chat','{"botChat":{"botId":"b"}}'), ('lane','{"botLane":{"botId":"a"}}'), ('blind','{"isolated":true,"botDm":{"botId":"a"}}');
            INSERT INTO bot_instructions VALUES ('s','first-body'), ('p','private-body'), ('d','disabled-body');
            INSERT INTO bot_instruction_bindings VALUES ('a','s',1,1), ('b','s',0,1), ('a','p',0,1), ('b','d',1,0);`);
        const prompt = (threadId: string, botId?: string, isolated = false, acp = false) =>
            buildBasePrompt({ threadId, botId, now: new Date(1), crewCatalog: null, acp, isolated });
        const plain = await prompt('plain');
        expect(await prompt('old')).toEqual(plain);
        for (const text of ['first-body', 'edited-body', 'first-body']) {
            db.prepare('UPDATE bot_instructions SET content = ? WHERE id = ?').run(text, 's');
            const a = await prompt('dm');
            expect(a.systemPrompt).toContain(`private-body\n\n${text}\n</alma-bot-instructions>`);
            expect(a.dynamicContext).not.toContain(text);
            expect(a.fileMemoryContext).toBe('Memory');
            expect((await prompt('lane', 'b')).systemPrompt).toBe(a.systemPrompt);
            for (const b of [await prompt('chat'), await prompt('room', 'b', false, true)]) {
                expect(b.systemPrompt).toContain(text);
                expect(b.systemPrompt).not.toMatch(/private-body|disabled-body/);
            }
        }
        for (const result of [plain, await prompt('blind'), await prompt('dm', 'a', true), await prompt('chat', 'b', true, true)]) {
            expect(result.systemPrompt).not.toContain('alma-bot-instructions');
        }
        db.exec("DELETE FROM bot_instruction_bindings WHERE bot_id = 'b'");
        expect(await prompt('chat')).toEqual(plain);
        expect((await prompt('dm')).systemPrompt).toContain('first-body');
    } finally {
        db.close();
    }
});
