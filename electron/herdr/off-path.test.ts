import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { offPathLine, programFolders } from './off-path';

describe.skipIf(process.platform === 'win32')('offPathLine', () => {
    let home = '';
    const put = (text: string, ...at: string[]): string => {
        const file = path.join(home, ...at);
        fs.mkdirSync(path.dirname(file), { recursive: true });
        fs.writeFileSync(file, text, { mode: 0o755 });
        return path.dirname(file);
    };
    beforeEach(() => {
        home = fs.mkdtempSync(path.join(os.tmpdir(), 'off path '));
    });
    afterEach(() => fs.rmSync(home, { recursive: true, force: true }));

    it('starts an agent the shell has no folder for', async () => {
        const dir = put('#!/bin/sh\necho "up $*"\n', '.opencode', 'bin', 'opencode');
        const line = await offPathLine('sh', 'opencode', "opencode --model 'a b'", async () => `/nowhere:${dir}`);
        expect(line).toBe(`env PATH='${dir}':"$PATH" opencode --model 'a b'`);
        expect(execFileSync('/bin/sh', ['-c', line!], { env: { ...process.env, PATH: '/usr/bin:/bin' }, encoding: 'utf8' })).toBe('up --model a b\n');
    });

    it('brings what runs a script', () => {
        const node = put('#!/bin/sh\n', 'node', 'zznode');
        const npm = put('#!/usr/bin/env -S zznode --quiet\n', 'npm', 'zzpi');
        expect(programFolders('zzpi', `${npm}:${node}`)).toEqual([npm, node]);
        expect(programFolders('zzpi', npm)).toEqual([npm]);
    });

    it('is nothing for an agent that is not here, or a shell it cannot be said in', async () => {
        const dir = put('#!/bin/sh\n', 'bin', 'opencode');
        expect(await offPathLine('sh', 'zzgone', 'zzgone', async () => dir)).toBeNull();
        expect(await offPathLine('nu', 'opencode', 'opencode', async () => dir)).toBeNull();
    });
});
