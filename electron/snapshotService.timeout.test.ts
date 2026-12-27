import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { SnapshotService, SnapshotTimeoutError } from './snapshotService';

describe('SnapshotService timeout', () => {
    let root: string;

    beforeEach(async () => {
        root = await fs.mkdtemp(path.join(os.tmpdir(), 'alma-snap-timeout-'));
    });
    afterEach(async () => {
        await fs.rm(root, { recursive: true, force: true });
    });

    it('returns a snapshot that finishes before the timeout', async () => {
        await fs.writeFile(path.join(root, 'a.txt'), 'hello');
        const snap = await new SnapshotService(root).createSnapshot('ok', { timeoutMs: 5_000 });
        expect(Object.keys(snap.index)).toEqual(['a.txt']);
    });

    it('rejects a snapshot that runs past its timeout', async () => {
        const service = new SnapshotService(root);
        await (service as unknown as { initialize(): Promise<void> }).initialize();
        let started!: () => void;
        const scanStarted = new Promise<void>(resolve => (started = resolve));
        (service as unknown as { scanWorkspace: () => Promise<Record<string, string> | null> }).scanWorkspace = () => {
            started();
            return new Promise(() => {});
        };
        const run = service.createSnapshot('slow', { timeoutMs: 100 });
        const rejected = expect(run).rejects.toBeInstanceOf(SnapshotTimeoutError);
        await scanStarted;
        await rejected;
    });

    it('keeps sharing the in-flight scan after a timeout', async () => {
        const service = new SnapshotService(root);
        await (service as unknown as { initialize(): Promise<void> }).initialize();
        let scans = 0;
        let started!: () => void;
        const scanStarted = new Promise<void>(resolve => (started = resolve));
        (service as unknown as { scanWorkspace: () => Promise<Record<string, string> | null> }).scanWorkspace = () => {
            scans++;
            started();
            return new Promise(() => {});
        };
        const first = service.createSnapshot('one', { timeoutMs: 100 });
        const firstRejected = expect(first).rejects.toBeInstanceOf(SnapshotTimeoutError);
        await scanStarted;
        await firstRejected;
        await expect(service.createSnapshot('two', { timeoutMs: 20 })).rejects.toBeInstanceOf(SnapshotTimeoutError);
        expect(scans).toBe(1);
    });
});
