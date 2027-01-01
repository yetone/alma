import { describe, expect, it, vi } from 'vitest';

vi.mock('../database-sqlite', () => ({ databaseService: {} }));

import { buildBareTagMap, crystalErrorStatus, lookupPrefillEntry, normalizePrefillTag, recordedAt, timeSpan, unwrapPrefillObject } from './api';

describe('crystalErrorStatus', () => {
    it('maps client mistakes to 4xx', () => {
        expect(crystalErrorStatus(new Error('crystal not found'))).toBe(404);
        for (const m of [
            'invalid slot',
            'only seeds occupy slots',
            'unknown crystal type',
            'field not in this type checklist',
            'cannot dismiss formal crystal',
            'crystal is dismissed',
        ]) {
            expect(crystalErrorStatus(new Error(m))).toBe(400);
        }
        expect(crystalErrorStatus(Object.assign(new Error('slots_full'), { code: 'slots_full' }))).toBe(409);
        expect(crystalErrorStatus(Object.assign(new Error('checklist incomplete'), { code: 'not_ready' }))).toBe(409);
    });

    it('keeps everything else a 500', () => {
        expect(crystalErrorStatus(new Error('SQLITE_BUSY'))).toBe(500);
        expect(crystalErrorStatus('boom')).toBe(500);
    });
});

// An entity's 时间 is drawn from when its materials were said or written
// when the clerk leaves it empty (Discord: tangcuyu).
describe('prefill time', () => {
    it('tags each material with its local time and spans their days', () => {
        const at = (d: Date) => d.toISOString();
        const a = new Date(2026, 10, 28, 9, 5);
        const b = new Date(2026, 11, 1, 14, 3);
        expect(recordedAt(at(b))).toBe('（记录于 2026-12-01 14:03）');
        expect(recordedAt('')).toBe('');
        expect(timeSpan([{ at: at(b) }])).toBe('2026-12-01');
        expect(timeSpan([{ at: at(b) }, { at: at(a) }, { at: 'bad' }])).toBe('2026-11-28 至 2026-12-01');
        expect(timeSpan([{ at: '' }])).toBe('');
    });
});

describe('prefill key and tag normalization', () => {
    it('normalizes bracketed, timestamped, and bare source tags while rejecting unknown tags', () => {
        const tags = ['turn:abc-1', 'note:7'];
        const valid = new Set(tags);
        const bare = buildBareTagMap(tags);
        expect(normalizePrefillTag('turn:abc-1', valid, bare)).toBe('turn:abc-1');
        expect(normalizePrefillTag('[turn:abc-1]', valid, bare)).toBe('turn:abc-1');
        expect(normalizePrefillTag('[turn:abc-1]（记录于 2026-12-15 10:12）', valid, bare)).toBe('turn:abc-1');
        expect(normalizePrefillTag('abc-1', valid, bare)).toBe('turn:abc-1');
        expect(normalizePrefillTag('[note:7]', valid, bare)).toBe('note:7');
        expect(normalizePrefillTag('note:999999', valid, bare)).toBe('');
    });

    it('resolves wrapped and localized Chinese checklist field keys', () => {
        const wrapped = { checklist: { 定义: { value: '内核低开销观测方法', sources: '[turn:abc-1]' } } };
        const inner = unwrapPrefillObject(wrapped, ['definition']);
        const entry = lookupPrefillEntry(inner, 'definition');
        expect(entry?.value).toBe('内核低开销观测方法');
    });
});
