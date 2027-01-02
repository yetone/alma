import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('../bunSandbox', () => ({ bunSandbox: { executeAndWait: vi.fn() } }));
vi.mock('../database-sqlite', () => ({ databaseService: { getSettings: () => null } }));
vi.mock('../headless/electron-shim', () => ({ app: { getAppPath: () => '/tmp/alma' } }));

const host = vi.hoisted(() => ({ release: '' }));
vi.mock('os', async importOriginal => {
    const actual = await importOriginal<typeof import('os')>();
    const release = () => host.release || actual.release();
    return { ...actual, release, default: { ...actual, release } };
});

const { injectPtcExecutor } = await import('./ptcExecutorTool');
const { buildInitialActiveTools } = await import('./activeToolSet');

const platform = Object.getOwnPropertyDescriptor(process, 'platform')!;

function on(osName: string, release: string) {
    Object.defineProperty(process, 'platform', { ...platform, value: osName });
    host.release = release;
}

describe('run_script availability by operating system', () => {
    beforeEach(() => vi.restoreAllMocks());
    afterEach(() => {
        Object.defineProperty(process, 'platform', platform);
        vi.restoreAllMocks();
    });

    it.each([
        ['macOS 12', 'darwin', '21.6.0', false],
        ['macOS 13', 'darwin', '22.0.0', true],
        ['Linux', 'linux', '6.8.0', true],
        ['Windows', 'win32', '10.0.19045', true],
    ])('%s: offers and auto-selects run_script only where Bun runs', (_name, osName, release, offered) => {
        on(osName, release);
        const tools: Record<string, unknown> = { Bash: { execute: vi.fn() }, Task: {}, TaskOutput: {} };
        injectPtcExecutor(tools, 'http://localhost:23001');
        expect('run_script' in tools).toBe(offered);

        const catalog = new Set(Object.keys(tools));
        // A tool carried over from an earlier turn must not reach the model either.
        const active = buildInitialActiveTools(offered ? ['Bash'] : ['Bash', 'run_script'], catalog, true);
        expect(active.includes('run_script')).toBe(offered);
        expect(active).toEqual(expect.arrayContaining(['Bash', 'Task', 'TaskOutput', 'ToolSearch']));
    });

    it('removes an existing run_script on macOS 12 and keeps delegation opt-in', () => {
        on('darwin', '21.6.0');
        const tools: Record<string, unknown> = { Bash: {}, run_script: {} };
        injectPtcExecutor(tools);
        expect(Object.keys(tools)).toEqual(['Bash']);
        const active = buildInitialActiveTools(['Bash'], new Set(['Bash', 'Task', 'TaskOutput']), false);
        expect(active).not.toContain('run_script');
        expect(active).not.toContain('Task');
    });
});
