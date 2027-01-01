import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { expect, it, vi } from 'vitest';
import { listSshConfigHosts } from './sshConfig';

it('discovers SSH aliases in Include globs in lexical order, even with overlapping includes', () => {
    const home = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-ssh-config-'));
    const homedir = vi.spyOn(os, 'homedir').mockReturnValue(home);
    try {
        for (const [name, contents] of Object.entries({
            config: 'Include missing/* ~/.ssh/config.d/* extra/?.conf\nHost local\n',
            'config.d/20-work': 'Host build\n  User ignored\n  Port 2222\n',
            'config.d/10-base': 'Host build\n  User first\nInclude config.d/*\n',
            'config.d/.disabled': 'Host hidden\n',
            'extra/a.conf': 'Host other\n',
            'extra/ab.conf': 'Host unwanted\n',
        })) {
            const file = path.join(home, '.ssh', name);
            fs.mkdirSync(path.dirname(file), { recursive: true });
            fs.writeFileSync(file, contents);
        }
        expect(listSshConfigHosts()).toEqual([{ alias: 'build', user: 'first', port: 2222 }, { alias: 'local' }, { alias: 'other' }]);
    } finally {
        homedir.mockRestore();
        fs.rmSync(home, { recursive: true, force: true });
    }
});
