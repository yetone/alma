import { describe, expect, it, vi } from 'vitest';
import { MODEL_OUTPUT_BUDGET, bufferOverflowNotice, clipOutputForModel, collapseCarriageReturns } from './outputBudget';
import * as overflowStore from './overflowStore';

describe('clipOutputForModel', () => {
    it('hands output that fits through untouched and calls it complete', () => {
        const text = 'ok\n'.repeat(100);
        const result = clipOutputForModel(text);
        expect(result.text).toBe(text);
        expect(result.elided).toBe(0);
    });

    it('keeps both ends of an oversized log', () => {
        const lines = Array.from({ length: 200_000 }, (_, i) => `line ${i}`);
        const text = lines.join('\n');
        const result = clipOutputForModel(text);

        expect(result.elided).toBeGreaterThan(0);
        // The command's own echo and the first error live at the top; the
        // verdict lives at the bottom. Both survive.
        expect(result.text.startsWith('line 0\n')).toBe(true);
        expect(result.text.endsWith('line 199999')).toBe(true);
        expect(result.text).not.toContain('line 100000\n');
    });

    it('bounds what the model reads, not merely what the shell kept', () => {
        // 200k chars is exactly what one background stream may hold, and what
        // BashOutput used to return in full -- ~50k tokens from a single call.
        const result = clipOutputForModel('x'.repeat(200_000));
        expect(result.text.length).toBeLessThan(MODEL_OUTPUT_BUDGET + 500);
    });

    it('says how much is missing and what to do about it', () => {
        const result = clipOutputForModel('y'.repeat(100_000));
        expect(result.text).toContain('elided from the middle');
        expect(result.text).toContain(String(result.elided));
        expect(result.text).toMatch(/grep|head|tail/);
    });

    it('never silently drops anything: elided is zero exactly when nothing was cut', () => {
        const exact = 'z'.repeat(MODEL_OUTPUT_BUDGET);
        expect(clipOutputForModel(exact).elided).toBe(0);
        expect(clipOutputForModel(exact + 'z').elided).toBeGreaterThan(0);
    });

    it('honours a caller-supplied budget', () => {
        const result = clipOutputForModel('q'.repeat(5_000), 1_000);
        expect(result.elided).toBe(4_000);
        expect(result.text).toContain('q'.repeat(300));
    });

    it('collapses carriage-return progress bars while preserving CRLF newlines and trailing ANSI control frames', () => {
        expect(collapseCarriageReturns('dl 10%\rdl 50%\rdl 100%\r\nNext line\r')).toBe('dl 100%\nNext line');
        expect(collapseCarriageReturns('Build succeeded\r\x1b[0m\n100% done\r\x1b[?25h\n')).toBe('Build succeeded\n100% done\n');
        const progress = Array.from({ length: 1_000 }, (_, i) => `Installing ${i}/1000`).join('\r') + '\nDone.';
        const result = clipOutputForModel(progress, 200);
        expect(result.elided).toBe(0);
        expect(result.text).toBe('Installing 999/1000\nDone.');
    });

    it('redacts secrets before persisting overflow archives to disk', async () => {
        const fs = await import('node:fs');
        const secret = 'ghp_1234567890abcdef1234567890abcdef1234';
        const spilled = overflowStore.spillOverflow({
            toolName: 'Bash',
            fieldKey: 'stdout',
            content: `TOKEN=${secret}\n` + 'x'.repeat(200),
        });
        expect(spilled).not.toBeNull();
        try {
            const onDisk = fs.readFileSync(spilled!.path, 'utf8');
            expect(onDisk).not.toContain(secret);
            expect(onDisk).toContain('[redacted');
        } finally {
            if (spilled?.path) fs.rmSync(spilled.path, { force: true });
        }
    });

    it('spills the full unclipped output before truncating when spillOpts is provided', () => {
        const spill = vi.spyOn(overflowStore, 'spillOverflow').mockReturnValue({
            path: '/tmp/overflow/Bash-stdout-1234567890ab.log',
            lines: 500,
            bytes: 40_000,
        });
        try {
            const raw = 'HEAD_MARKER\n' + 'middle line\n'.repeat(3_500) + 'TAIL_MARKER';
            const result = clipOutputForModel(raw, 1_000, { toolName: 'Bash', fieldKey: 'stdout' });
            expect(spill).toHaveBeenCalledWith({ toolName: 'Bash', fieldKey: 'stdout', content: raw });
            expect(result.text).toContain('Full output (500 lines, 40000 bytes) saved to /tmp/overflow/Bash-stdout-1234567890ab.log');
            expect(result.text).toContain('HEAD_MARKER');
            expect(result.text).toContain('TAIL_MARKER');
        } finally {
            spill.mockRestore();
        }
    });
});

describe('bufferOverflowNotice', () => {
    it('distinguishes the unrecoverable head loss from a clip', () => {
        const notice = bufferOverflowNotice('stdout', 200_000);
        expect(notice).toContain('200000');
        expect(notice).toContain('stdout');
        expect(notice).toContain('cannot be recovered');
        // The remedy differs from the clip's: re-running with a filter would
        // not bring back output the shell already threw away.
        expect(notice).toContain('redirecting output to a file');
    });
});
