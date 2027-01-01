import * as fs from 'fs';
import * as path from 'path';
import { describe, expect, it } from 'vitest';

// Code comments and other reports name a postmortem by its number alone
// (`postmortem/011`), and an agent looks it up as `postmortem/011*`. Two
// reports with one number mean the reader finds the wrong one (postmortem/863).
const dir = path.join(__dirname, '..', 'postmortem');
const reports = fs.readdirSync(dir).filter(name => name.endsWith('.md') && name !== 'README.md');
const read = (name: string) => fs.readFileSync(path.join(dir, name), 'utf-8');

describe('postmortem numbers', () => {
    it('every report has a number of its own', () => {
        const byNumber = new Map<string, string[]>();
        for (const name of reports) {
            const number = name.match(/^(\d{3,})-/)?.[1] ?? '(none)';
            byNumber.set(number, [...(byNumber.get(number) ?? []), name]);
        }
        const shared = [...byNumber].filter(([number, names]) => number === '(none)' || names.length > 1);
        // Taken by someone else? Rename yours to the highest number + 1.
        expect(shared).toEqual([]);
    });

    it('a report states the number its file has', () => {
        const wrong: string[] = [];
        for (const name of reports) {
            const text = read(name);
            const stated = [
                text.match(/^# (?:PM-)?(\d{3,})(?=\s*[:：·—])/m)?.[1],
                text.match(/事故 ID\*\*\s*\|\s*PM-(\d+)/)?.[1],
            ];
            for (const number of stated) {
                if (number && Number(number) !== parseInt(name, 10)) wrong.push(`${name} says ${number}`);
            }
        }
        expect(wrong).toEqual([]);
    });

    it('links between reports lead to a file', () => {
        const dead: string[] = [];
        for (const name of [...reports, 'README.md']) {
            for (const [, target] of read(name).matchAll(/(?<![\w/])(?:\.\/|postmortem\/)?(\d{3,}-[a-z0-9-]+\.md)/g)) {
                if (!fs.existsSync(path.join(dir, target))) dead.push(`${name} -> ${target}`);
            }
        }
        expect(dead).toEqual([]);
    });
});
