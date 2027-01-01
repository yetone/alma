import fs from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { gapBackstop, gapCandidates, gapRequest, gapVerdict, markIdentifiers, MAX_GAP_RULES, type GapItem } from './compaction-gaps';

// Shared with server-go/internal/compaction/gaps_test.go.
const CASES = path.join(__dirname, '..', 'server-go', 'internal', 'compaction', 'testdata', 'gap_cases.json');
const cases = JSON.parse(fs.readFileSync(CASES, 'utf8')) as Array<{
    name: string;
    transcript: string;
    note: string;
    previous: string;
    marked: string;
    items: GapItem[];
    answer: string;
    ok: boolean;
    facts: string[];
    rules: string[];
}>;

describe('gap pass', () => {
    for (const c of cases) {
        it(c.name, () => {
            expect(markIdentifiers(c.note, c.transcript, c.previous || null)).toBe(c.marked);
            const items = gapCandidates(c.transcript, c.note, c.previous || null);
            expect(items).toEqual(c.items);
            const v = gapVerdict(items, c.answer, c.note, `${c.previous}\n${c.transcript}`);
            expect(v).toEqual(c.ok ? { facts: c.facts, rules: c.rules } : null);
        });
    }

    it('numbers the items after the note', () => {
        const items: GapItem[] = [
            { kind: 'id', value: '23017', line: 'port `23017` for `feat/live`' },
            { kind: 'id', value: 'feat/live', line: 'port `23017` for `feat/live`' },
            { kind: 'rule', value: '用中文', line: '用中文' },
        ];
        expect(gapRequest('## Active work\nNone', items)).toBe(
            '<note>\n## Active work\nNone\n</note>\n\n<items>\n[1] identifier `23017` — port `23017` for `feat/live`\n[2] identifier `feat/live` — same line as [1]\n[3] user line: 用中文\n</items>'
        );
    });

    it('a failed gap call keeps the facts found by pattern, not every identifier', () => {
        const transcript = 'ASSISTANT:\nUploaded build 202611291530 to TestFlight.\nSee `docs/compaction-notes.md` for the format.';
        const items = gapCandidates(transcript, '## Active work\nNone', null);
        expect(items.map(i => i.value)).toEqual(['docs/compaction-notes.md', '202611291530']);
        expect(gapBackstop(items, transcript, null)).toEqual(['`202611291530` — Uploaded build 202611291530 to TestFlight.']);
    });

    it('gapBackstop skips finished fact lines and Done-only items from previousSummary', () => {
        const previous = [
            '## Active work',
            '- **Done:**',
            '  - Merged branch `feat/old-done` (commit `deadbeef1`)',
            '- **In progress:** testing `feat/open-live`',
            '- **Hard facts (verbatim):**',
            '  - Branch: `feat/open-live`',
        ].join('\n');
        const transcript = [
            'ASSISTANT:',
            'Branch `feat/merged-now` merged into main and closed.',
            'Uploaded build 202611291530 to TestFlight for verification.',
        ].join('\n');
        const items = gapCandidates(transcript, '## Active work\n- **In progress:** verifying build', previous);
        expect(items.map(i => i.value)).not.toContain('feat/old-done');
        expect(items.map(i => i.value)).not.toContain('deadbeef1');
        expect(gapBackstop(items, transcript, previous)).toEqual(['`202611291530` — Uploaded build 202611291530 to TestFlight for verification.']);
    });

    it('keeps only the latest user lines', () => {
        const transcript = ['USER:', ...Array.from({ length: MAX_GAP_RULES + 5 }, (_, i) => `rule number ${i}`)].join('\n');
        const rules = gapCandidates(transcript, '', null);
        expect(rules).toHaveLength(MAX_GAP_RULES);
        expect(rules[0].value).toBe('rule number 5');
    });
});
