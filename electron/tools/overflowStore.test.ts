import fs from 'node:fs';
import path from 'node:path';
import { createHash } from 'node:crypto';
import { afterAll, beforeEach, describe, expect, it, vi } from 'vitest';

// The archive directory hangs off the home directory; keep it in a temp dir.
const home = vi.hoisted(() => {
    const dir = `${process.env.TMPDIR ?? '/tmp'}/alma-overflow-store-${process.pid}`;
    process.env.HOME = dir;
    process.env.USERPROFILE = dir;
    return dir;
});

import { OVERFLOW_DIR, spillOverflow } from './overflowStore';
import { restoreSecretRefs } from './secretRedaction';

const secret = 'opaque-nonpattern-value-9988';
const log = `$ curl -v\n> Authorization: Bearer ${secret}\n< 200\n`;

describe('spillOverflow', () => {
    beforeEach(() => fs.rmSync(home, { recursive: true, force: true }));
    afterAll(() => fs.rmSync(home, { recursive: true, force: true }));

    it('keeps a credential off the disk, under the name of the text as it came', () => {
        const spill = spillOverflow({ toolName: 'Bash', fieldKey: 'stdout', content: log })!;
        const kept = fs.readFileSync(spill.path, 'utf8');
        expect(kept).not.toContain(secret);
        expect(kept).toContain('> Authorization: Bearer opaq…[redacted 28 chars; write {{alma-secret:');
        expect(kept.startsWith('$ curl -v\n')).toBe(true);
        expect(kept.endsWith('\n< 200\n')).toBe(true);
        expect(spill).toMatchObject({ lines: 4, bytes: Buffer.byteLength(kept) });
        expect(path.basename(spill.path)).toBe(`Bash-stdout-${createHash('sha1').update(log).digest('hex').slice(0, 12)}.log`);
        expect(spillOverflow({ toolName: 'Bash', fieldKey: 'stdout', content: log })).toEqual(spill);
    });

    it('sees a credential through the colours of what printed it', () => {
        const content = `\x1b[1;34m"api_key"\x1b[0m: \x1b[0;32m"${secret}"\x1b[0m\n\x1b[36mAuthorization\x1b[0m: \x1b[32mBearer ${secret}\x1b[0m\n`;
        const spill = spillOverflow({ toolName: 'run_script', fieldKey: 'stdout', content })!;
        const kept = fs.readFileSync(spill.path, 'utf8');
        expect(kept).not.toContain(secret);
        expect(kept).not.toContain('\x1b');
        expect(kept).toMatch(/^"api_key": "opa…\[redacted 28 chars; .*\]"\nAuthorization: Bearer opaq…\[redacted 28 chars; .*\]\n$/);
        expect(restoreSecretRefs(kept)).toBe(`"api_key": "${secret}"\nAuthorization: Bearer ${secret}\n`);
    });

    it.skipIf(process.platform === 'win32')("is this account's alone, also where an older version left it open", () => {
        fs.mkdirSync(OVERFLOW_DIR, { recursive: true, mode: 0o755 });
        const spill = spillOverflow({ toolName: 'Bash', fieldKey: 'stdout', content: log })!;
        expect(fs.statSync(OVERFLOW_DIR).mode & 0o777).toBe(0o700);
        expect(fs.statSync(spill.path).mode & 0o777).toBe(0o600);
    });
});
