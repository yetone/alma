import * as fs from 'node:fs';
import { describe, expect, it, vi } from 'vitest';
import { MODEL_OUTPUT_BUDGET, bufferOverflowNotice, clipOutputForModel, collapseCarriageReturns, prepareBridgeBashResult } from './outputBudget';
import * as overflowStore from './overflowStore';
import { restoreSecretRefs } from './secretRedaction';
import { cleanToolResult } from './toolResultCleaner';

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

    it('collapses CR progress bars, spills redacted ANSI-stripped archives, and handles bridge provenance/fallbacks', () => {
        expect(collapseCarriageReturns('dl 10%\rdl 50%\rdl 100%\r\nNext line\r')).toBe('dl 100%\nNext line');
        expect(collapseCarriageReturns('Build succeeded\r\x1b[0m\n100% done\r\x1b[?25h\n')).toBe('Build succeeded\n100% done\n');
        const bar = Array.from({ length: 1_000 }, (_, i) => `Installing ${i}/1000`).join('\r') + '\nDone.';
        expect(clipOutputForModel(bar, 200)).toMatchObject({ elided: 0, text: 'Installing 999/1000\nDone.' });
        const [pat, j] = ['ghp_' + 'a'.repeat(36), (...p: string[]) => p.join('-')];
        const [jq, httpie, bearer] = [j('jq', 'color', 'val', '6452097518'), j('httpie', 'opaque', 'val', '402490'), j('bearer', 'ansi', 'val', '5006514')];
        const colored =
            `HEAD\nTOKEN=${pat}\n\x1b[1;34m"api_key"\x1b[0m: \x1b[0;32m"${jq}"\x1b[0m\n` +
            `\x1b[36mAuthorization\x1b[0m: \x1b[32mBearer ${httpie}\x1b[0m\nAuthorization: Bearer \x1b[32m${bearer}\x1b[0m\n${'pad\n'.repeat(1_000)}TAIL`;
        const res = clipOutputForModel(colored, 1_000, { toolName: 'Bash', fieldKey: 'stdout' });
        expect(res.text).toContain(`saved to ${res.spill!.path}`);
        const disk = fs.readFileSync(res.spill!.path, 'utf8');
        fs.rmSync(res.spill!.path, { force: true });
        expect(disk).not.toContain('\x1b');
        for (const s of [pat, jq, httpie, bearer]) expect(disk).not.toContain(s);
        for (const p of [jq.slice(0, 3), httpie.slice(0, 4), bearer.slice(0, 4)]) expect(disk).toContain(`${p}…[redacted`);
        const restored = restoreSecretRefs(disk);
        for (const s of [`"api_key": "${jq}"`, `Authorization: Bearer ${httpie}`, `Authorization: Bearer ${bearer}`]) expect(restored).toContain(s);
        expect(overflowStore.spillOverflow({ toolName: 'Bash', fieldKey: 'stdout', content: '\x1b[32m\x1b[0m' })).toBeNull();
        const [validPath, bad] = [`${overflowStore.OVERFLOW_DIR}/Bash-stdout-112233445566.log`, { path: '/etc/passwd', lines: 10, bytes: 200 }];
        const fbSpill = { path: `${overflowStore.OVERFLOW_DIR}/Bash-stdout-fallback9999.log`, lines: 500, bytes: 35_000 };
        const spy = vi.spyOn(overflowStore, 'spillOverflow').mockReturnValue(fbSpill);
        const clean = (t: string, o: Record<string, unknown>) => cleanToolResult(t, o) as Record<string, string>;
        try {
            const o1 = { stdout: 'x'.repeat(16_000), stderr: '', exitCode: 0 };
            prepareBridgeBashResult('Bash', o1, { stdout: { path: validPath, lines: 1200, bytes: 45_000 }, stderr: bad });
            expect(clean('Bash', o1).stdout).toContain(`Full output (1200 lines, 45000 bytes) saved to ${validPath}`);
            expect(spy).not.toHaveBeenCalled();
            const o2 = { stdout: '', stderr: 'e'.repeat(10_000), exitCode: 1 };
            prepareBridgeBashResult('Bash', o2, { stderr: bad });
            expect(clean('Bash', o2).stderr).not.toContain('/etc/passwd');
            expect(spy).toHaveBeenCalledTimes(1);
            spy.mockClear();
            const o3 = { stdout: 'HEAD_FB\n' + 'mid\n'.repeat(10_000) + 'TAIL_FB', stderr: '', stdoutComplete: true, stderrComplete: true, exitCode: 0 };
            prepareBridgeBashResult('Bash', o3, undefined, ['stdout']);
            expect(o3.stdoutComplete).toBe(false);
            expect(clean('Bash', o3).stdout).toContain('Bash-stdout-fallback9999.log');
            expect(spy).toHaveBeenCalledTimes(1);
            spy.mockClear();
            const o4 = { success: true, stdout: 'a'.repeat(260_000), exitCode: 0 };
            prepareBridgeBashResult('run_script', o4, undefined, ['stdout']);
            expect(spy).toHaveBeenCalledWith({ toolName: 'run_script', fieldKey: 'stdout', content: 'a'.repeat(260_000) });
            expect(o4.stdout).toContain('[run_script stdout hard-capped: 260000 chars; full output saved to ');
        } finally {
            spy.mockRestore();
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
