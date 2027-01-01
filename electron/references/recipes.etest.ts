import { describe, it, expect, beforeEach } from 'vitest';
import fs from 'fs';
import os from 'os';
import path from 'path';
import type { UIMessage } from 'ai';

/**
 * 合成配方表 engine against the real DB: signals are computed only from a
 * thread's own persisted data, recipes fill deterministically, and the
 * notified/dismissed/extracted lifecycle stays quiet after the first surface.
 *
 * recipes.ts imports databaseService (the singleton), which initializes
 * against the same better-sqlite3 binding; we point the singleton's path at a
 * temp dir before首次 initialize via the exported instance.
 */

// The recipes module uses the exported singleton; the etest harness gives us a
// fresh DatabaseService per test. To keep the engine testable without module
// mocking, we re-implement the wiring locally: build signals through the
// singleton-free pieces by seeding OUR db instance and calling computeThreadSignals
// bound to it via a tiny patch of the module's databaseService import is not
// possible — so instead this test exercises the DB-visible contract:
// tool parts + refs + attachments in, recipe evaluation out, using the module
// with the REAL singleton initialized to a temp path.
import { databaseService } from '../database-sqlite';
import { computeThreadSignals, evaluateRecipes, markRecipeState, RECIPES } from './recipes';

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-recipes-etest-'));
// Point the singleton at an isolated file BEFORE first initialize.
(databaseService as unknown as { dbPath: string }).dbPath = path.join(tmp, 'test.db');

const userMsg = (id: string, text: string, withFile = false): UIMessage =>
    ({
        id,
        role: 'user',
        parts: [{ type: 'text', text }, ...(withFile ? [{ type: 'file', mediaType: 'text/csv', url: 'data:text/csv;base64,QQ==', filename: '费用.csv' }] : [])],
    }) as UIMessage;

const assistantMsg = (id: string, opts?: { write?: string; mcp?: string; text?: string }): UIMessage =>
    ({
        id,
        role: 'assistant',
        parts: [
            { type: 'text', text: opts?.text ?? 'ok' },
            ...(opts?.write
                ? [{ type: 'tool-Write', toolCallId: `call-${id}-w`, state: 'output-available', input: { file_path: opts.write }, output: 'written' }]
                : []),
            ...(opts?.mcp ? [{ type: `tool-${opts.mcp}`, toolCallId: `call-${id}-m`, state: 'output-available', input: {}, output: 'done' }] : []),
        ],
    }) as UIMessage;

let threadId: string;

beforeEach(async () => {
    await databaseService.initialize();
    threadId = databaseService.createThread('recipes').id;
});

describe('computeThreadSignals', () => {
    it('collects turns, attachments, tools, files and corrections from persisted messages', () => {
        databaseService.addMessage(threadId, userMsg('u1', '帮我做费用报表', true), { appendToActivePath: true });
        databaseService.addMessage(threadId, assistantMsg('a1', { write: '/tmp/报表.xlsx' }), { appendToActivePath: true });
        databaseService.addMessage(threadId, userMsg('u2', '不对，口径应该是按部门汇总'), { appendToActivePath: true });
        databaseService.addMessage(threadId, assistantMsg('a2', { write: '/tmp/报表.xlsx', mcp: 'sheets__update' }), { appendToActivePath: true });
        databaseService.addMessage(threadId, userMsg('u3', '重新改成含税金额'), { appendToActivePath: true });
        databaseService.addMessage(threadId, assistantMsg('a3', { write: '/tmp/报表.xlsx' }), { appendToActivePath: true });

        const s = computeThreadSignals(threadId)!;
        expect(s.userTurns).toBe(3);
        expect(s.attachments).toContain('费用.csv');
        expect(s.toolNames.has('Write')).toBe(true);
        expect(s.mcpToolNames.has('sheets__update')).toBe(true);
        expect(s.filesWritten).toEqual(['/tmp/报表.xlsx']);
        expect(s.corrections).toBeGreaterThanOrEqual(2);
    });
});

describe('recipe evaluation lifecycle', () => {
    it('repeatable-doc-task fills with input+corrections+tools+output and goes quiet after dismissal', () => {
        databaseService.addMessage(threadId, userMsg('u1', '', true), { appendToActivePath: true });
        databaseService.addMessage(threadId, assistantMsg('a1', { write: '/tmp/out.xlsx' }), { appendToActivePath: true });
        databaseService.addMessage(threadId, userMsg('u2', '不对，改成按月'), { appendToActivePath: true });
        databaseService.addMessage(threadId, assistantMsg('a2', { write: '/tmp/out.xlsx' }), { appendToActivePath: true });
        databaseService.addMessage(threadId, userMsg('u3', '应该是含税'), { appendToActivePath: true });
        databaseService.addMessage(threadId, assistantMsg('a3', { write: '/tmp/out.xlsx' }), { appendToActivePath: true });

        const first = evaluateRecipes(threadId);
        const target = first.fresh.find(r => r.id === 'repeatable-doc-task');
        expect(target).toBeDefined();
        expect(target!.extractPrompt).toContain('用户消息');
        expect(target!.extractPrompt).toContain('alma://thread/');
        expect(target!.extractPrompt).toContain('alchemy');

        const english = evaluateRecipes(threadId, 'en-US').fresh.find(r => r.id === 'repeatable-doc-task');
        expect(english?.title).toBe('Repeatable document/report task');
        expect(english?.slots[0].label).toBe('Input materials (attachments or file references)');
        expect(english?.extractPrompt).toContain('User message');
        expect(english?.extractPrompt).toContain('Materials:');
        expect(english?.extractPrompt).toContain('Requirements:');

        const locales = [
            ['en-US', 'Repeatable document/report task', 'Materials:', 'User message'],
            ['ja', '繰り返せる文書／レポート作業', '資料：', 'ユーザーメッセージ'],
            ['ko', '반복 가능한 문서/보고서 작업', '자료:', '사용자 메시지'],
            ['ru', 'Повторяемая работа с документами/отчётами', 'Материалы:', 'Сообщение пользователя'],
            ['tr', 'Tekrarlanabilir belge/rapor görevi', 'Malzemeler:', 'Kullanıcı mesajı'],
            ['vi', 'Tác vụ tài liệu/báo cáo có thể lặp lại', 'Tài liệu:', 'Tin nhắn người dùng'],
            ['zh', '可重复的文档/报表任务', '材料：', '用户消息'],
            ['zh-TW', '可重复的文档/报表任务', '材料：', '用户消息'],
        ] as const;
        const localized = locales.map(([language]) => evaluateRecipes(threadId, language).fresh.find(r => r.id === 'repeatable-doc-task')!);
        locales.forEach(([, title, heading, fallback], i) => {
            expect(localized[i].title).toBe(title);
            expect(localized[i].extractPrompt).toContain(heading);
            expect(localized[i].extractPrompt).toContain(fallback);
            if (locales[i][0] === 'ko') {
                expect(localized[i].extractPrompt).toContain('skill');
                expect(localized[i].extractPrompt).toContain('turn');
                expect(localized[i].extractPrompt).toContain('"');
                expect(localized[i].extractPrompt).not.toContain('「');
            }
        });
        expect(localized[6].extractPrompt).toBe(target!.extractPrompt);
        expect(localized[7].extractPrompt).toBe(target!.extractPrompt);
        markRecipeState(threadId, 'repeatable-doc-task', 'notified');
        const second = evaluateRecipes(threadId);
        expect(second.fresh.find(r => r.id === 'repeatable-doc-task')).toBeUndefined();
        expect(second.open.find(r => r.id === 'repeatable-doc-task')).toBeDefined();

        // dismissed → gone from both
        markRecipeState(threadId, 'repeatable-doc-task', 'dismissed');
        const third = evaluateRecipes(threadId);
        expect(third.open.find(r => r.id === 'repeatable-doc-task')).toBeUndefined();
    });

    it('does not fire on a thread without the materials', () => {
        databaseService.addMessage(threadId, userMsg('u1', '你好'), { appendToActivePath: true });
        databaseService.addMessage(threadId, assistantMsg('a1', { text: '你好呀' }), { appendToActivePath: true });
        const { fresh, open } = evaluateRecipes(threadId);
        expect(fresh).toHaveLength(0);
        expect(open).toHaveLength(0);
    });

    it('every preset recipe has slots and a stable id', () => {
        const ids = new Set<string>();
        for (const r of RECIPES) {
            expect(r.slots.length).toBeGreaterThan(0);
            expect(ids.has(r.id)).toBe(false);
            ids.add(r.id);
        }
    });
});
