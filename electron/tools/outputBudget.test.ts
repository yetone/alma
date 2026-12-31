import { describe, expect, it, vi } from 'vitest';
import { MODEL_OUTPUT_BUDGET, bufferOverflowNotice, clipOutputForModel, collapseCarriageReturns, prepareBridgeBashResult } from './outputBudget';
import * as overflowStore from './overflowStore';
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

    it('collapses carriage-return progress bars while preserving CRLF newlines and trailing ANSI control frames', () => {
        expect(collapseCarriageReturns('dl 10%\rdl 50%\rdl 100%\r\nNext line\r')).toBe('dl 100%\nNext line');
        expect(collapseCarriageReturns('Build succeeded\r\x1b[0m\n100% done\r\x1b[?25h\n')).toBe('Build succeeded\n100% done\n');
        const progress = Array.from({ length: 1_000 }, (_, i) => `Installing ${i}/1000`).join('\r') + '\nDone.';
        const result = clipOutputForModel(progress, 200);
        expect(result.elided).toBe(0);
        expect(result.text).toBe('Installing 999/1000\nDone.');
    });

    it('redacts secrets (including opaque Authorization Bearer tokens) before persisting overflow archives to disk', async () => {
        const fs = await import('node:fs');
        const secret = 'ghp_1234567890abcdef1234567890abcdef1234';
        const opaqueBearer = 'opaque-session-token-987654321';
        const spilled = overflowStore.spillOverflow({
            toolName: 'Bash',
            fieldKey: 'stdout',
            content: `TOKEN=${secret}\nAuthorization: Bearer ${opaqueBearer}\n` + 'x'.repeat(200),
        });
        expect(spilled).not.toBeNull();
        try {
            const onDisk = fs.readFileSync(spilled!.path, 'utf8');
            expect(onDisk).not.toContain(secret);
            expect(onDisk).not.toContain(opaqueBearer);
            expect(onDisk).toContain('[redacted');
        } finally {
            if (spilled?.path) fs.rmSync(spilled.path, { force: true });
        }
    });

    it('prepareBridgeBashResult restores valid upstreamSpills, rejects out-of-dir paths, and clips fallback streams', () => {
        const validPath = `${overflowStore.OVERFLOW_DIR}/Bash-stdout-112233445566.log`;
        const spillSpy = vi.spyOn(overflowStore, 'spillOverflow').mockReturnValue({
            path: `${overflowStore.OVERFLOW_DIR}/Bash-stdout-fallback9999.log`,
            lines: 500,
            bytes: 35_000,
        });
        try {
            // 1. Valid upstream spill from Go is reused without re-spilling.
            const obj1 = { stdout: 'x'.repeat(16_000), stderr: '', exitCode: 0 };
            prepareBridgeBashResult('Bash', obj1, {
                stdout: { path: validPath, lines: 1200, bytes: 45_000 },
                stderr: { path: '/etc/passwd', lines: 10, bytes: 200 },
            });
            const cleaned1 = cleanToolResult('Bash', obj1) as { stdout: string };
            expect(spillSpy).not.toHaveBeenCalled();
            expect(cleaned1.stdout).toContain(`Full output (1200 lines, 45000 bytes) saved to ${validPath}`);

            // 2. Out-of-dir path is ignored so it cannot spoof spill provenance.
            const obj2 = { stdout: '', stderr: 'e'.repeat(10_000), exitCode: 1 };
            prepareBridgeBashResult('Bash', obj2, { stderr: { path: '/etc/passwd', lines: 10, bytes: 200 } });
            const cleaned2 = cleanToolResult('Bash', obj2) as { stderr: string };
            expect(cleaned2.stderr).not.toContain('/etc/passwd');
            expect(spillSpy).toHaveBeenCalledTimes(1);

            // 3. clipStreams runs Node pre-clip + spill on unclipped Go fallback streams.
            spillSpy.mockClear();
            const unclipped = 'HEAD_FB\n' + 'mid\n'.repeat(10_000) + 'TAIL_FB';
            const obj3 = { stdout: unclipped, stderr: '', stdoutComplete: true, stderrComplete: true, exitCode: 0 };
            prepareBridgeBashResult('Bash', obj3, undefined, ['stdout']);
            expect(spillSpy).toHaveBeenCalledTimes(1);
            expect(obj3.stdoutComplete).toBe(false);
            const cleaned3 = cleanToolResult('Bash', obj3) as { stdout: string };
            expect(spillSpy).toHaveBeenCalledTimes(1); // reused by cleanToolResult, not spilled twice
            expect(cleaned3.stdout).toContain('Bash-stdout-fallback9999.log');

            // 4. run_script fallback stream >256K spills full text and hard-caps in Node.
            spillSpy.mockClear();
            const hugeScript = 'a'.repeat(260_000);
            const obj4 = { success: true, stdout: hugeScript, exitCode: 0 };
            prepareBridgeBashResult('run_script', obj4, undefined, ['stdout']);
            expect(spillSpy).toHaveBeenCalledWith({ toolName: 'run_script', fieldKey: 'stdout', content: hugeScript });
            expect(obj4.stdout).toContain('[run_script stdout hard-capped: 260000 chars; full output saved to ');
        } finally {
            spillSpy.mockRestore();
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

    it('strips ANSI escapes before redacting and spilling colorized jq/httpie secrets', async () => {
        const fs = await import('node:fs');
        const { restoreSecretRefs } = await import('./secretRedaction');
        const jqVal = ['jq', 'color', 'val', '6452097518'].join('-');
        const httpieVal = ['httpie', 'opaque', 'val', '402490'].join('-');
        const bearerVal = ['bearer', 'ansi', 'val', '5006514'].join('-');
        const colored =
            'HEAD\n' +
            `\x1b[1;34m"api_key"\x1b[0m: \x1b[0;32m"${jqVal}"\x1b[0m\n` +
            `\x1b[36mAuthorization\x1b[0m: \x1b[32mBearer ${httpieVal}\x1b[0m\n` +
            `Authorization: Bearer \x1b[32m${bearerVal}\x1b[0m\n` +
            'pad\n'.repeat(1_000) +
            'TAIL';
        const res = clipOutputForModel(colored, 1_000, { toolName: 'Bash', fieldKey: 'stdout' });
        expect(res.spill).not.toBeNull();
        const disk = fs.readFileSync(res.spill!.path, 'utf8');
        try {
            expect(disk).not.toContain('\x1b');
            expect(disk).not.toContain(jqVal);
            expect(disk).not.toContain(httpieVal);
            expect(disk).not.toContain(bearerVal);
            expect(disk).toContain(`${jqVal.slice(0, 3)}…[redacted`);
            expect(disk).toContain(`${httpieVal.slice(0, 4)}…[redacted`);
            expect(disk).toContain(`${bearerVal.slice(0, 4)}…[redacted`);
            const restored = restoreSecretRefs(disk);
            expect(restored).toContain(`"api_key": "${jqVal}"`);
            expect(restored).toContain(`Authorization: Bearer ${httpieVal}`);
            expect(restored).toContain(`Authorization: Bearer ${bearerVal}`);
        } finally {
            try {
                fs.unlinkSync(res.spill!.path);
            } catch {
                /* ignore cleanup error */
            }
        }
        expect(overflowStore.spillOverflow({ toolName: 'Bash', fieldKey: 'stdout', content: '\x1b[32m\x1b[0m' })).toBeNull();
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
