import { describe, expect, it } from 'vitest';
import { pickShell } from './user-shell';

const has =
    (...files: string[]) =>
    (f: string) =>
        files.includes(f);

describe('pickShell', () => {
    it.each([
        ['its own', '/usr/bin/fish', 'linux', '/bin/bash', has('/usr/bin/fish', '/bin/bash'), '/usr/bin/fish'],
        ['sh is a choice too', '/bin/sh', 'linux', '/bin/bash', has('/bin/sh', '/bin/bash'), '/bin/sh'],
        ["none: the account's", undefined, 'linux', '/usr/bin/zsh', has('/usr/bin/zsh', '/bin/bash'), '/usr/bin/zsh'],
        ['a bare name', 'bash', 'linux', '/usr/bin/zsh', has('/usr/bin/zsh', '/bin/bash'), '/usr/bin/zsh'],
        ['one that is gone', '/usr/bin/fish', 'linux', '/bin/bash', has('/bin/bash'), '/bin/bash'],
        ["a service's account", '/usr/sbin/nologin', 'linux', '/bin/false', has('/usr/sbin/nologin', '/bin/false', '/bin/bash'), '/bin/bash'],
        ['no account, no bash', undefined, 'linux', '', has('/bin/sh'), '/bin/sh'],
        ['bash elsewhere', undefined, 'linux', '', has('/usr/local/bin/bash'), '/usr/local/bin/bash'],
        ['macOS', undefined, 'darwin', '', has('/bin/zsh', '/bin/bash'), '/bin/zsh'],
    ] as const)('%s', (_name, env, platform, account, runs, want) => {
        expect(pickShell(env, platform, () => account, runs)).toBe(want);
    });
});
