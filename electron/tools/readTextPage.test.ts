import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { MAX_TEXT_READ_BYTES, readTextPage, readTextPageFrom, readTextPageFromFile } from './readTextPage';

describe('Read text pagination without skipped bytes', () => {
    it.each(['\n', '\r\n'])('reconstructs every original line across the byte ceiling with %j', separator => {
        const lines = Array.from({ length: 80 }, (_, index) => `${index}:` + '中文🧪'.repeat(130));
        const text = lines.join(separator);
        const recovered: string[] = [];
        let offset = 1;
        for (let page = 0; page < 10; page++) {
            const { content } = readTextPage(text, offset, 2000);
            const marker = content.indexOf('\n\n[Showing lines');
            const source = marker < 0 ? content : content.slice(0, marker);
            expect(Buffer.byteLength(source)).toBeLessThanOrEqual(MAX_TEXT_READ_BYTES);
            expect(source).not.toContain('\uFFFD');
            recovered.push(...source.split('\n'));
            if (marker < 0) break;
            const next = Number(content.match(/Use offset=(\d+) to continue/)![1]);
            expect(next).toBe(offset + source.split('\n').length);
            expect(next).toBeGreaterThan(offset);
            offset = next;
        }
        expect(recovered).toEqual(lines);
    });
    it('does not discard the selected oversized line or falsely claim EOF', () => {
        const text = 'small prefix\n' + '大'.repeat(MAX_TEXT_READ_BYTES) + '\nimportant tail';
        expect(readTextPage(text).content).toContain('Use offset=2 to continue');
        const blocked = readTextPage(text, 2).content;
        expect(blocked).toContain('Line 2 exceeds');
        expect(blocked).toContain('NOT end of file');
        expect(blocked).not.toContain('offset=3');
        expect(readTextPage(text, 3).content).toBe('important tail');
    });
    it('keeps exact-byte boundary, empty lines, final newline and beyond-EOF behavior', () => {
        const line = 'x'.repeat(MAX_TEXT_READ_BYTES);
        expect(readTextPage(line).content).toBe(line);
        expect(readTextPage('a\n\nb\n', 1, 2).content).toBe('a\n\n\n[Showing lines 1-2 of 4. Use offset=3 to continue.]');
        expect(readTextPage('a\n\nb\n', 3).content).toBe('b\n');
        expect(readTextPage('a', 100).content).toBe('');
        expect(readTextPage('a', 0).content).toBe('a');
    });
    it('counts hashline formatting bytes and preserves original line numbers on continuation', () => {
        const text = ['a'.repeat(MAX_TEXT_READ_BYTES - 12), 'tail'].join('\n');
        const format = (line: string, number: number) => `${number}#HASH:${line}`;
        expect(readTextPage(text, 1, 2000, format).content).toContain('Use offset=2 to continue');
        expect(readTextPage(text, 2, 2000, format).content).toBe('2#HASH:tail');
    });
});

async function* chunksOf(text: string, chunkSize: number): AsyncGenerator<Buffer> {
    const buffer = Buffer.from(text, 'utf8');
    for (let offset = 0; offset < buffer.length; offset += chunkSize) {
        yield buffer.subarray(offset, offset + chunkSize);
    }
}

describe('Read text pagination over a stream', () => {
    const cases: Array<[string, number, number]> = [
        ['', 1, 2000],
        ['a', 1, 2000],
        ['a\n', 1, 2000],
        ['a\n', 2, 2000],
        ['a', 2, 2000],
        ['a\n\nb\n', 1, 2],
        ['a\n\nb\n', 3, 2000],
        ['a\r\nb\r\n', 1, 1],
        ['a\r\nb\r\n', 2, 1],
        ['a\r\nb\r\n', 1, 2000],
        ['one\r\ntwo\r\nthree', 1, 2000],
        ['one\r\ntwo\r\nthree', 2, 2000],
        ['one\r\ntwo\r\nthree', 4, 2000],
        ['a\n\n', 1, 2000],
        ['\r\n', 1, 2000],
        ['\r', 1, 2000],
        ['x'.repeat(MAX_TEXT_READ_BYTES), 1, 2000],
        ['x'.repeat(MAX_TEXT_READ_BYTES + 1), 1, 2000],
        ['small\n' + '大'.repeat(MAX_TEXT_READ_BYTES) + '\nimportant tail', 1, 2000],
        ['small\n' + '大'.repeat(MAX_TEXT_READ_BYTES) + '\nimportant tail', 2, 2000],
        ['small\n' + '大'.repeat(MAX_TEXT_READ_BYTES) + '\nimportant tail', 3, 2000],
        [Array.from({ length: 2500 }, (_, i) => `line ${i}`).join('\n') + '\n', 2000, 2000],
        ['a'.repeat(MAX_TEXT_READ_BYTES - 12) + '\ntail', 1, 2000],
    ];
    for (const [text, offset, limit] of cases) {
        for (const chunkSize of [1, 7, 4096]) {
            it(`matches readTextPage for ${JSON.stringify(text.slice(0, 26))} offset=${offset} limit=${limit} chunk=${chunkSize}`, async () => {
                const expected = readTextPage(text, offset, limit).content;
                const actual = (await readTextPageFrom(chunksOf(text, chunkSize), offset, limit)).content;
                expect(actual).toBe(expected);
            });
        }
    }

    it('matches readTextPage with hashline formatting and a formatter', async () => {
        const text = ['a'.repeat(MAX_TEXT_READ_BYTES - 12), 'tail'].join('\n');
        const format = (line: string, number: number) => `${number}#HASH:${line}`;
        for (const chunkSize of [1, 11, 4096]) {
            expect((await readTextPageFrom(chunksOf(text, chunkSize), 1, 2000, format)).content).toBe(readTextPage(text, 1, 2000, format).content);
            expect((await readTextPageFrom(chunksOf(text, chunkSize), 2, 2000, format)).content).toBe('2#HASH:tail');
        }
    });

    it('matches readTextPage on randomized line shapes and chunk boundaries', async () => {
        let seed = 749;
        const random = () => {
            seed = (seed * 1664525 + 1013904223) >>> 0;
            return seed / 0x100000000;
        };
        const bits = ['', 'a', '\r', '\r\r', 'x\ry', '日本語', '🧪', '\x00', '\ufeff', '  ', 'k'.repeat(900)];
        const suffixes = ['\n', '\r\n', '\n\n'];
        for (let round = 0; round < 400; round++) {
            let text = '';
            const lines = Math.floor(random() * 10);
            for (let index = 0; index < lines; index++) {
                const count = Math.floor(random() * 3);
                for (let part = 0; part < count; part++) text += bits[Math.floor(random() * bits.length)];
                text += suffixes[Math.floor(random() * suffixes.length)];
            }
            if (random() < 0.5) text += bits[Math.floor(random() * bits.length)];
            const offset = Math.floor(random() * 16) - 2;
            const limit = 1 + Math.floor(random() * 14);
            const chunkSize = [1, 7, 4096][Math.floor(random() * 3)];
            const format = random() < 0.5 ? (line: string, number: number) => `${number}:${line}` : undefined;
            const expected = readTextPage(text, offset, limit, format).content;
            const actual = (await readTextPageFrom(chunksOf(text, chunkSize), offset, limit, format)).content;
            expect(actual, `round ${round} offset=${offset} limit=${limit} chunk=${chunkSize}`).toBe(expected);
        }
    });

    it('reads a local file in pieces and propagates stream errors', async () => {
        const dir = await mkdtemp(path.join(tmpdir(), 'alma-readpage-'));
        const file = path.join(dir, 'log.txt');
        try {
            const lines = Array.from({ length: 500 }, (_, index) => `line ${index}`);
            await writeFile(file, lines.join('\r\n') + '\r\n');
            expect((await readTextPageFromFile(file, 10, 5)).content).toBe(readTextPage(lines.join('\r\n') + '\r\n', 10, 5).content);
        } finally {
            await rm(dir, { recursive: true, force: true });
        }
        async function* broken(): AsyncGenerator<Buffer> {
            yield Buffer.from('one\ntwo\n');
            throw new Error('boom');
        }
        await expect(readTextPageFrom(broken())).rejects.toThrow('boom');
    });
});
