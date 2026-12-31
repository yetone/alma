/**
 * Go replays these two files (edit_diff_test.go, stream_compact_test.go), so a
 * change to what Node says that leaves them behind would let the two drift.
 * Each is written by the .gen.ts beside it: `tsx <name>.gen.ts > <name>.json`.
 */
import { execFile } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { promisify } from 'node:util';
import { describe, expect, it } from 'vitest';

const testdata = path.join(__dirname, '..', '..', 'server-go', 'internal', 'turns', 'testdata');

describe.skipIf(process.platform === 'win32')('the texts Go must match', { timeout: 60_000 }, () => {
    it.each(['edit_diff_fixture', 'stream_compact_fixture'])('%s.json is what its generator writes', async name => {
        const { stdout } = await promisify(execFile)(process.execPath, ['--import', 'tsx', path.join(testdata, `${name}.gen.ts`)], { maxBuffer: 16 << 20 });
        expect(stdout === (await readFile(path.join(testdata, `${name}.json`), 'utf8'))).toBe(true);
    });
});
