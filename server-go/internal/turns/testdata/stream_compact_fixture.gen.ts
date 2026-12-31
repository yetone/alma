// Generates server-go/internal/turns/testdata/stream_compact_fixture.json: what
// cleanToolResult (electron/tools/toolResultCleaner.ts) gives the model, and
// what it archives, for commands with a lot of output (#1629). Go's
// TestStreamCompactionMatchesNode replays it, with DIR for the archive's
// directory, whose path is 200 characters long: the notice that names it is
// part of the budget. To regenerate, from the repo root:
// `npx -y tsx@4 server-go/internal/turns/testdata/stream_compact_fixture.gen.ts > server-go/internal/turns/testdata/stream_compact_fixture.json`
import { createHash } from 'node:crypto';
import * as fs from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';

// A long text is told by how to make it: [text, times, text, times, …], with
// `#` for the round.
type Recipe = (string | number)[];
const make = (recipe: Recipe): string => {
    let out = '';
    for (let i = 0; i < recipe.length; i += 2) {
        for (let n = 0; n < (recipe[i + 1] as number); n++) out += (recipe[i] as string).replaceAll('#', String(n));
    }
    return out;
};
const sha = (s: string) => createHash('sha256').update(s).digest('hex');

type Case = { name: string; tool: string; fields: Record<string, Recipe>; clip?: boolean; edited?: boolean };
const cases: Case[] = [
    { name: 'fits', tool: 'Bash', fields: { stdout: ['line #\n', 50], stderr: [] }, clip: true },
    { name: 'too many lines', tool: 'Bash', fields: { stdout: ['line #\n', 1000], stderr: [] }, clip: true },
    {
        name: 'too many characters',
        tool: 'Bash',
        fields: { stdout: ['a line of the log, number #, that says a little more than most\n', 390], stderr: [] },
        clip: true,
    },
    { name: 'one long line', tool: 'Bash', fields: { stdout: ['start ', 1, 'x', 20000, ' end', 1], stderr: [] }, clip: true },
    { name: 'past the clip', tool: 'Bash', fields: { stdout: ['line # of the build\n', 5000], stderr: ['warning #\n', 5000] }, clip: true },
    { name: 'past the archive', tool: 'Bash', fields: { stdout: ['0123456789abcdef', 260000], stderr: [] }, clip: true },
    { name: 'a plugin changed it', tool: 'Bash', fields: { stdout: ['line # of the build\n', 5000], stderr: [] }, clip: true, edited: true },
    { name: 'a background shell', tool: 'BashOutput', fields: { stdout: ['line # of the build\n', 5000], stderr: ['e#\n', 300] }, clip: true },
    { name: 'a script', tool: 'run_script', fields: { stdout: ['row #\n', 3000], stderr: ['trace #\n', 200] } },
    {
        name: 'output and rawOutput',
        tool: 'BrowserEval',
        fields: { output: ['line # of the output\n', 300], rawOutput: ['raw #\n', 300], content: ['row # of a document\n', 300] },
    },
    { name: 'an emoji at each cut', tool: 'Bash', fields: { stdout: ['😀', 9000], stderr: ['a', 1, '😀', 9000] }, clip: true },
    { name: 'a few redraws', tool: 'Bash', fields: { stdout: ['Downloading #%\r', 101, '\ndone\n', 1], stderr: [] }, clip: true },
    {
        name: 'a progress bar',
        tool: 'Bash',
        fields: {
            stdout: ['$ install\n', 1, '\r#% |███░░| #/1000 [00:#<00:09, 44.5it/s]', 1000, '\nerror: disk full\n', 1],
            stderr: ['\r\x1b[KReceiving objects: #% (#/900), 1.# MiB | 2.1 MiB/s', 900, ', done.\n', 1],
        },
        clip: true,
    },
    { name: 'a spinner', tool: 'Bash', fields: { stdout: ['\r⠋ building #s', 300, '\r⠙ linking #s', 300, '\r', 1, '✓ built\n', 1], stderr: [] }, clip: true },
    { name: 'redraws that say different things', tool: 'Bash', fields: { stdout: ['step a\rstep b\r', 300, '\n', 1], stderr: [] }, clip: true },
    { name: 'old Mac line endings', tool: 'Bash', fields: { stdout: ['alpha\rbeta\rgamma\r', 500], stderr: [] }, clip: true },
    { name: 'redraws and a long log', tool: 'Bash', fields: { stdout: ['\r#%', 100, '\n', 1, 'line # of the build\n', 5000], stderr: [] }, clip: true },
    { name: 'CRLF', tool: 'Bash', fields: { stdout: ['line #\r\n', 1000], stderr: [] }, clip: true },
    { name: 'escapes make it too long', tool: 'Bash', fields: { stdout: ['"\\"', 3900], stderr: ['"\\"', 1900] }, clip: true },
    {
        name: 'a credential',
        tool: 'Bash',
        // In pieces: the repository holds nothing that looks like a real key.
        fields: { stdout: ['API_KEY=sk-ant-api03-', 1, 'Ab1', 30, '\n', 1, 'line # of the build\n', 5000], stderr: [] },
        clip: true,
    },
    {
        name: 'credentials only the archive has',
        tool: 'Bash',
        fields: { stdout: ['line # of the build\n', 2000, '> Authorization: Bearer opaque-😀#-value\n', 80, 'line # of the build\n', 3000], stderr: [] },
        clip: true,
    },
    {
        name: 'a placeholder in the docs',
        tool: 'Bash',
        fields: { stdout: ['curl -H "Authorization: Bearer $API_KEY_2" #\n', 3000], stderr: [] },
        clip: true,
    },
];

async function main() {
    const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'stream-compact-'));
    const inHome = '/.config/alma/tool-overflow'.length;
    process.env.HOME = path.join(temp, 'h'.repeat(200 - inHome - temp.length - 1));
    // Read when they load, so only now.
    const { OVERFLOW_DIR } = await import('../../../../electron/tools/overflowStore');
    const { clipOutputForModel, keepFullOutput } = await import('../../../../electron/tools/outputBudget');
    const { cleanToolResult } = await import('../../../../electron/tools/toolResultCleaner');
    if (OVERFLOW_DIR.length !== 200) throw new Error(`the archive is at ${OVERFLOW_DIR}`);
    const out = cases.map(c => {
        fs.rmSync(OVERFLOW_DIR, { recursive: true, force: true });
        const full = Object.fromEntries(Object.entries(c.fields).map(([key, recipe]) => [key, make(recipe)]));
        let result: Record<string, unknown> = { ...full };
        if (c.clip) {
            const stdout = clipOutputForModel(full.stdout);
            const stderr = clipOutputForModel(full.stderr);
            result = { stdout: stdout.text, stderr: stderr.text, stdoutComplete: stdout.elided === 0, stderrComplete: stderr.elided === 0 };
            keepFullOutput(result as { stdout: string; stderr: string }, full as { stdout: string; stderr: string });
            if (c.edited) result.stdout = '[seen by a plugin]\n' + result.stdout;
        }
        const cleaned = JSON.stringify(cleanToolResult(c.tool, result)).replaceAll(OVERFLOW_DIR, 'DIR');
        const files = fs.existsSync(OVERFLOW_DIR) ? fs.readdirSync(OVERFLOW_DIR).sort() : [];
        return { ...c, cleaned, files: files.map(name => ({ name, sha: sha(fs.readFileSync(path.join(OVERFLOW_DIR, name), 'utf8')) })) };
    });
    process.stdout.write(JSON.stringify(out, null, 1) + '\n');
    fs.rmSync(temp, { recursive: true, force: true });
}

void main();
