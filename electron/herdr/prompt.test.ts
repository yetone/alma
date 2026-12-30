import { describe, expect, it } from 'vitest';

import { waitsOnPerson } from './core-status';
import { argConflict, commandNotFound, looksLikeShellPrompt, permissionPrompt, shellQuestion, trustPrompt } from './prompt';

const screen = [
    '╭──────────────────────────────────────────────╮',
    '│ Bash command                                 │',
    '│   rm -rf build                               │',
    '│ Do you want to proceed?                      │',
    '│ ❯ 1. Yes                                     │',
    "│   2. Yes, and don't ask again for rm         │",
    '│   3. No, and tell Claude what to do (esc)    │',
    '╰──────────────────────────────────────────────╯',
    '',
].join('\n');

describe('permissionPrompt', () => {
    it('finds a yes/no question and keeps the screen around it', () => {
        const p = permissionPrompt(screen);
        expect(p?.question).toBe('Do you want to proceed?');
        expect(p?.screen.startsWith('╭')).toBe(true);
        expect(p?.screen.endsWith('╯')).toBe(true);
    });

    it('ignores a question that is not yes/no', () => {
        expect(permissionPrompt('Which one?\n❯ 1. Search\n  2. Sync\n  3. Type something')).toBeNull();
        expect(permissionPrompt('$ ls\n1. Yes')).toBeNull();
    });

    it('cuts the top of a long screen but never the question', () => {
        const long = Array.from({ length: 30 }, (_, i) => `line ${i} ${'x'.repeat(120)}`).join('\n') + '\n' + screen;
        const p = permissionPrompt(long);
        expect(p?.question).toBe('Do you want to proceed?');
        expect(Buffer.byteLength(p!.screen, 'utf8')).toBeLessThanOrEqual(1_500);
        expect(p?.screen).toContain('Do you want to proceed?');
    });

    it('finds an omp tool-approval box and drops the composer under it', () => {
        const omp = [
            '╭─ Allow tool: bash ─────────────────────────────────────────╮',
            '│ Command: git log -n 15 --oneline                           │',
            '│ ❯ Approve                                                  │',
            '│   Approve bash for this session                            │',
            '│   Deny                                                     │',
            '├────────────────────────────────────────────────────────────┤',
            '│ ↑/↓ choose · ⏎ select · ⌃⏎/⌃Q approve · ⎋ deny · ⌃O details│',
            '╰────────────────────────────────────────────────────────────╯',
            ' π > ◕ xhigh > …/alma',
            '╰─',
        ].join('\n');
        const p = permissionPrompt(omp);
        expect(p?.question).toBe('Allow tool: bash');
        expect(p?.screen.startsWith('╭─ Allow tool: bash')).toBe(true);
        expect(p?.screen.endsWith('╯')).toBe(true);
        expect(p?.screen).not.toContain('xhigh');
    });
});

describe('trustPrompt', () => {
    it("finds Claude Code's and Codex's trust-this-folder screens", () => {
        const claude = [
            ' Accessing workspace:',
            '',
            ' /Users/me/code/blog',
            '',
            ' Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open',
            ' source project, or work from your team). If not, take a moment to review what\'s in this folder first.',
            '',
            ' ❯ 1. Yes, I trust this folder',
            '   2. No, exit',
            '',
            ' Enter to confirm · Esc to cancel',
        ].join('\n');
        expect(trustPrompt(claude)).toMatch(/^Quick safety check: Is this a project you created or one you trust\?/);
        const codex = ['> Do you trust the contents of this directory? Working with untrusted contents comes with higher risk.', '', '› 1. Yes, continue', '  2. No, quit'].join('\n');
        expect(trustPrompt(codex)).toMatch(/Do you trust the contents of this directory\?/);
    });

    it("finds CodeBuddy Code's, whose first choice has no Yes", () => {
        const codebuddy = [
            '╭────────────────────────────────────────────────────────────────────────╮',
            '│ Do you trust the files in this folder?                                 │',
            '│                                                                        │',
            '│ /w/plain                                                               │',
            '│                                                                        │',
            '│   > 1. Trust folder only (plain)                                       │',
            '│     2. Trust parent folder (w/**)                                      │',
            '│     3. Trust folder and all subdirectories (plain/**)                  │',
            '│     4. No, exit (escape)                                               │',
            '│                                                                        │',
            '│ Enter to confirm · Esc to exit                                         │',
            '╰────────────────────────────────────────────────────────────────────────╯',
        ].join('\n');
        expect(trustPrompt(codebuddy)).toMatch(/^Do you trust the files in this folder\?/);
        expect(waitsOnPerson(codebuddy)).toBe(true);
    });

    it('ignores other questions and a ready agent', () => {
        expect(trustPrompt(screen)).toBeNull();
        expect(trustPrompt('> Try "fix the trust check in this folder"\n? for shortcuts')).toBeNull();
    });
});

describe('a new shell', () => {
    it('says it has no such agent, in its own words', () => {
        expect(commandNotFound('yetone@mac2 ~ % pi\nzsh: command not found: pi\nyetone@mac2 ~ % ', 'pi')).toEqual(['zsh: command not found: pi']);
        expect(commandNotFound('me@box:~$ codex\ncodex: command not found\nme@box:~$ ', 'codex')).toEqual(['codex: command not found']);
        expect(commandNotFound('$ claude\nsh: 1: claude: not found\n$ ', 'claude')).toEqual(['sh: 1: claude: not found']);
        expect(commandNotFound("> opencode\nfish: Unknown command: opencode\n> ", 'opencode')).toEqual(['fish: Unknown command: opencode']);
        expect(commandNotFound("PS C:\\> pi\npi: The term 'pi' is not recognized as a name of a cmdlet, function, script file, or executable program.", 'pi')).toHaveLength(1);
        expect(commandNotFound("C:\\>pi\n'pi' is not recognized as an internal or external command,", 'pi')).toHaveLength(1);
        // Another command missing, or the agent itself saying "not found" about something else.
        expect(commandNotFound('zsh: command not found: pip\n% ', 'pi')).toEqual([]);
        expect(commandNotFound('% pi\n pi v1.8.0\n Warning: No models available', 'pi')).toEqual([]);
    });

    it('detects mutually exclusive CLI flag errors, including wrapped lines', () => {
        expect(
            argConflict(
                "me@box:~$ codex --dangerously-bypass-approvals-and-sandbox\nerror: the argument '--ask-for-approval <APPROVAL_POLICY>' cannot be used with '--dangerously-bypass-approvals-and-sandbox'\nme@box:~$ ",
            ),
        ).toEqual(["error: the argument '--ask-for-approval <APPROVAL_POLICY>' cannot be used with '--dangerously-bypass-approvals-and-sandbox'"]);
        expect(
            argConflict("error: the argument '--ask-for-approval <APPROVAL_POLICY>' cannot be used with\n  '--dangerously-bypass-approvals-and-sandbox'\n\nUsage: codex"),
        ).toEqual(["error: the argument '--ask-for-approval <APPROVAL_POLICY>' cannot be used with '--dangerously-bypass-approvals-and-sandbox'"]);
        expect(argConflict('% codex\nWelcome to Codex')).toEqual([]);
    });

    it('asks a yes/no question its startup waits on', () => {
        expect(shellQuestion('Last login: Mon Nov  9\n[oh-my-zsh] Would you like to update? [Y/n] \n\n')).toBe('[oh-my-zsh] Would you like to update? [Y/n]');
        expect(shellQuestion('Continue? (y/n): ')).toBe('Continue? (y/n):');
        expect(shellQuestion('me@mac app % ')).toBeNull();
        // Answered: the prompt is the bottom line now.
        expect(shellQuestion('[oh-my-zsh] Would you like to update? [Y/n] n\nme@mac app % ')).toBeNull();
    });

    it('ends like a prompt', () => {
        for (const p of ['me@mac app % ', 'user@box:~/app$ ', '❯ ', '➜  app git:(main) ✗ ', 'PS C:\\work> ', 'root@x:/# '])
            expect(looksLikeShellPrompt(`Last login: Mon\n${p}`)).toBe(true);
        expect(looksLikeShellPrompt('Loading nvm...')).toBe(false);
        expect(looksLikeShellPrompt('')).toBe(false);
    });
});
