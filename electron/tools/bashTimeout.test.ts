import { asSchema } from 'ai';
import { describe, expect, it } from 'vitest';
import { bashTool } from './bash';
import { bashInput } from './bashInput';
import { resolveToolTimeoutMs } from './toolHooks';

const read = async (input: Record<string, unknown>) =>
    asSchema(bashTool.inputSchema as never).validate!({ command: 'make', description: 'Build', ...input });

// The same values as Go's TestBashInput.
describe("Bash's time limit", () => {
    it.each([
        [{ timeout_ms: 1_000 }, 1_000],
        [{ timeout_ms: 120_000 }, 120_000],
        [{ timeout_ms: 600_000 }, 600_000],
        // The old name: seconds under 1000, milliseconds from there.
        [{ timeout: 1 }, 1_000],
        [{ timeout: 1.5 }, 1_500],
        [{ timeout: 60 }, 60_000],
        [{ timeout: '60' }, 60_000],
        [{ timeout: 600 }, 600_000],
        [{ timeout: 700 }, 600_000],
        [{ timeout: 999 }, 600_000],
        [{ timeout: 1_000 }, 1_000],
        [{ timeout: 120_000 }, 120_000],
        [{ timeout: null }, undefined],
        [{ timeout: 5, timeout_ms: 90_000 }, 90_000],
        // Cross-harness explicit-seconds aliases.
        [{ timeoutSeconds: 30 }, 30_000],
        [{ timeoutSeconds: '45' }, 45_000],
        [{ timeout_seconds: 120 }, 120_000],
        [{ timeoutSeconds: 1.5 }, 1_500],
        [{ timeoutSeconds: 600 }, 600_000],
        [{ timeoutSeconds: null }, undefined],
        [{ timeoutSeconds: null, timeout: 30 }, 30_000],
        [{ timeoutSeconds: 5, timeout_ms: 90_000 }, 90_000],
    ])('%j is %s ms', async (input, ms) => {
        const r = await read(input);
        expect(r.success && (r.value as Record<string, unknown>).timeout_ms).toBe(ms);
        expect(r.success && Object.keys(r.value as object)).not.toContain('timeout');
        expect(r.success && Object.keys(r.value as object)).not.toContain('timeoutSeconds');
        expect(r.success && Object.keys(r.value as object)).not.toContain('timeout_seconds');
    });

    it.each([
        { timeout_ms: 60 },
        { timeout_ms: 999 },
        { timeout_ms: 600_001 },
        { timeout: 0 },
        { timeout: 600_001 },
        { timeout: true },
        { timeoutSeconds: 700 },
        { timeoutSeconds: 0 },
    ])('%j is refused', async input => expect((await read(input)).success).toBe(false));

    it('says the unit when it refuses a limit under a second', async () => {
        const r = await read({ timeout_ms: 700 });
        expect(r.success ? '' : String(r.error)).toContain('timeout_ms is in milliseconds');
    });

    it('is told to the model as timeout_ms alone', async () => {
        const js = (await asSchema(bashTool.inputSchema as never).jsonSchema) as { properties: Record<string, unknown> };
        expect(js.properties.timeout_ms).toMatchObject({ type: 'integer', minimum: 1_000, maximum: 600_000 });
        expect(js.properties).not.toHaveProperty('timeout');
    });

    // The limit around every tool took the raw 60 for milliseconds and ended
    // the command after 15 seconds.
    it('is never ended early by the limit around it', async () => {
        const r = await read({ timeout: 60 });
        expect(resolveToolTimeoutMs('Bash', r.success && r.value)).toBe(75_000);
    });

    it('leaves the input it is given alone', () => {
        const input = { command: 'x', timeout: 60 };
        expect(bashInput(input)).toEqual({ command: 'x', timeout_ms: 60_000 });
        expect(input).toEqual({ command: 'x', timeout: 60 });
        expect(bashInput(null)).toBe(null);
        expect(bashInput([1])).toEqual([1]);
    });
});
