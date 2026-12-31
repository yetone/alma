/**
 * Credentials must not reach the model, because reaching the model means
 * reaching the conversation history, the database, and the bug report the user
 * pastes it into. Reported: reading ~/.config/alma/mcp.json during
 * troubleshooting put a GitHub PAT and a Brave key into the transcript.
 *
 * The other half matters just as much: redaction that fires on ordinary output
 * makes tool results untrustworthy, so the false-positive cases below are not
 * padding.
 */

import { describe, expect, it } from 'vitest';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { createHash } from 'node:crypto';
import { redactSecrets, redactForArchive, containsSecret, restoreSecretRefs, clearSecretRefs, adoptGoSecretRefs, useGoSecretRefs } from './secretRedaction';
import { cleanToolResult } from './toolResultCleaner';

// Shaped like the real thing, valid nowhere.
const PAT = 'github_pat_11ABCDEFG0abcdefghijklmnopqrstuvwxyz1234567890ABCD';
const CLASSIC = 'ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789';
const BRAVE = 'BSAxyz123ABCdef456GHIjkl789MNO';

describe('redactSecrets', () => {
    it('redacts the mcp.json shapes that were reported', () => {
        const config = JSON.stringify({
            mcpServers: {
                github: { env: { GITHUB_PERSONAL_ACCESS_TOKEN: PAT } },
                brave: { env: { BRAVE_API_KEY: BRAVE } },
            },
        });
        const out = redactSecrets(config);

        expect(out).not.toContain(PAT);
        expect(out).not.toContain(BRAVE);
        // Enough of a prefix survives to recognise which credential it was.
        expect(out).toContain('github_pat_');
        expect(out).toContain('redacted');
    });

    it('redacts a bearer header and a key=value pair', () => {
        expect(redactSecrets(`Authorization: Bearer ${CLASSIC}`)).not.toContain(CLASSIC);
        expect(redactSecrets('api_key=s3cr3t-value-not-a-known-shape')).not.toContain('s3cr3t-value-not-a-known-shape');
    });

    it('leaves ordinary output alone', () => {
        const samples = [
            'const token = process.env.GITHUB_TOKEN;',
            'api_key: ${GITHUB_TOKEN}',
            'apiKey: "your-api-key-here"',
            'token: null',
            'Read 42 lines from src/index.ts',
            'sk-'.padEnd(10, 'x'), // too short to be a real key
        ];
        for (const s of samples) {
            expect(redactSecrets(s), s).toBe(s);
        }
    });

    it('does not double-redact', () => {
        const once = redactSecrets(`token: ${CLASSIC}`);
        expect(redactSecrets(once)).toBe(once);
    });

    it('never rewrites the inside of a base64 image payload', () => {
        // Regression: a screenshot's base64 contained "+BSA" followed by 144
        // base64 chars, which satisfied the Brave-key pattern; the marker written
        // into the image corrupted it and every later turn of the thread failed
        // at the API with "string argument should contain only ASCII characters".
        const run = 'iVBORw0KGgoAAAANSUhEUgAAA'.repeat(12) + '+BSA' + 'x1y2z3'.repeat(30) + '+DjAJ0' + 'Qm9keQ'.repeat(40) + '==';
        expect(run.length).toBeGreaterThan(200);
        expect(containsSecret(run)).toBe(false);
        expect(redactSecrets(run)).toBe(run);
        // …while a real key next to the blob is still caught.
        const mixed = `token: ${CLASSIC}\n${run}`;
        expect(redactSecrets(mixed)).not.toContain(CLASSIC);
        expect(redactSecrets(mixed)).toContain(run);
    });

    it('containsSecret gates the expensive pass', () => {
        expect(containsSecret('nothing to see here')).toBe(false);
        expect(containsSecret(`key: ${PAT}`)).toBe(true);
    });

    it('finds a bearer header whose value has no known shape, and not a placeholder in its place', () => {
        expect(containsSecret('Authorization: Bearer opaque-nonpattern-value-9988')).toBe(true);
        expect(containsSecret('{"headers": {"Authorization": "Bearer opaque-nonpattern-value-9988"}}')).toBe(true);
        expect(containsSecret('authorization = token opaque-nonpattern-value-9988')).toBe(true);
        for (const doc of ['$API_KEY_2', '${API_KEY_2}', '<your-token-1>', 'YOUR_API_KEY_1', 'your-key-123', 'process.env.KEY_1', 'credentials']) {
            expect(containsSecret(`curl -H "Authorization: Bearer ${doc}"`), doc).toBe(false);
        }
    });
});

describe('a masked text', () => {
    it.each([
        ['Authorization: Bearer ', CLASSIC],
        ['Authorization: Bearer ', 'ab12-session-' + '9'.repeat(16)],
        ['api_key=', '1ab' + 'x'.repeat(20)],
    ])('is masked once, stays as it is and names the value: %s%s', (head, value) => {
        clearSecretRefs();
        const once = redactSecrets(head + value);
        expect(once.match(/…\[redacted/g)).toHaveLength(1);
        expect(restoreSecretRefs(once.match(/\{\{alma-secret:[0-9a-f]{10}\}\}/)![0])).toBe(value);
        expect(containsSecret(once)).toBe(false);
        expect(redactSecrets(once)).toBe(once);
        expect(redactForArchive(head + value)).toBe(once);
    });
});

describe('redactForArchive', () => {
    it('masks what a tool result has masked, and nothing in a text without a credential', () => {
        const text = `line 1\nAuthorization: Bearer ${CLASSIC}\nline 3`;
        expect(redactForArchive(text)).toBe(redactSecrets(text));
        const doc = 'Authorization: Bearer $OPENAI_API_KEY';
        expect(redactForArchive(doc)).toBe(doc);
    });

    it('leaves the references of other chats in the store when every line has a credential', () => {
        clearSecretRefs();
        const token = redactSecrets(`token: ${CLASSIC}`).match(/\{\{alma-secret:[0-9a-f]{10}\}\}/)![0];
        const kept = redactForArchive(Array.from({ length: 2_000 }, (_, i) => `Authorization: Bearer opaque-value-${i}`).join('\n'));
        expect(kept).not.toContain('opaque-value');
        expect(kept.match(/alma-secret:/g)).toHaveLength(50);
        expect(kept.split('\n')[1_999]).toBe('Authorization: Bearer opaq…[redacted 17 chars]');
        expect(restoreSecretRefs(token)).toBe(CLASSIC);
    });
});

describe('cleanToolResult redacts on every return path', () => {
    it('redacts a plain Read result', () => {
        const out = cleanToolResult('Read', { content: `GITHUB_TOKEN=${PAT}` }) as { content: string };
        expect(out.content).not.toContain(PAT);
    });

    it('redacts nested inside arrays and objects', () => {
        const out = cleanToolResult('Bash', { stdout: 'ok', matches: [{ line: `Authorization: Bearer ${CLASSIC}` }] }) as {
            matches: { line: string }[];
        };
        expect(out.matches[0].line).not.toContain(CLASSIC);
    });

    it('redacts even for a tool with no cleaning profile', () => {
        const out = cleanToolResult('SomeUnknownTool', { text: `key ${BRAVE}` }) as { text: string };
        expect(out.text).not.toContain(BRAVE);
    });

    it('skips image payload fields entirely', () => {
        const image_base64 = 'AAAA'.repeat(10) + `+${BRAVE}+` + 'BBBB'.repeat(10); // short enough to match if scanned
        const read = { is_image: true, image_base64, mime_type: 'image/png', content: 'Image x.png' };
        expect(cleanToolResult('Read', read)).toBe(read);
        const mcp = { content: [{ type: 'image', data: image_base64, mimeType: 'image/png' }] };
        expect(cleanToolResult('screenshot', mcp)).toStrictEqual(mcp);
    });

    it('leaves clean results untouched by identity', () => {
        const input = { content: 'no credentials in here at all' };
        expect(cleanToolResult('Read', input)).toBe(input);
    });
});

describe('secret reference tokens', () => {
    // The mask used to be a dead end: an agent asked to rewrite a leaked key out
    // of a repository could not name the bytes it had to replace, guessed a
    // regex for the shape, re-checked with the same regex that had already
    // failed, and reported the repo clean. The token gives it the exact value
    // back on the way to the shell without putting it in the transcript.
    it('round-trips a redacted value through the token the mask names', () => {
        clearSecretRefs();
        const masked = redactSecrets(`AWS_SECRET_ACCESS_KEY=${CLASSIC}`);
        expect(masked).not.toContain(CLASSIC);

        const id = masked.match(/\{\{alma-secret:([0-9a-f]{10})\}\}/)?.[1];
        expect(id).toBeTruthy();

        const command = `sed -i "s|{{alma-secret:${id}}}|REDACTED|g" .env`;
        expect(restoreSecretRefs(command)).toBe(`sed -i "s|${CLASSIC}|REDACTED|g" .env`);
    });

    it('resolves the whole mask when the model pastes it back verbatim', () => {
        clearSecretRefs();
        const masked = redactSecrets(`token: ${CLASSIC}`).replace('token: ', '');
        expect(restoreSecretRefs(`grep -F '${masked}' .`)).toBe(`grep -F '${CLASSIC}' .`);
    });

    it('leaves a token this process never issued exactly as written', () => {
        clearSecretRefs();
        const text = 'echo {{alma-secret:0123456789}}';
        expect(restoreSecretRefs(text)).toBe(text);
    });

    it('is a no-op on text with no token', () => {
        const text = 'ls -la /app';
        expect(restoreSecretRefs(text)).toBe(text);
    });
});

describe('adoptGoSecretRefs (G256)', () => {
    it("restores a reference the Go server issued, and only a value of that id", async () => {
        clearSecretRefs();
        const id = createHash('sha256').update(CLASSIC).digest('hex').slice(0, 10);
        const asked: string[][] = [];
        const server = createServer((req, res) => {
            let body = '';
            req.on('data', c => (body += c));
            req.on('end', () => {
                expect(req.url).toBe('/__alma_go/secret-refs');
                expect(req.headers['x-alma-go-secret']).toBe('s3');
                asked.push((JSON.parse(body) as { ids: string[] }).ids);
                res.setHeader('Content-Type', 'application/json');
                res.end(JSON.stringify({ values: { [id]: CLASSIC, '0123456789': 'not-its-value' } }));
            });
        });
        await new Promise<void>(r => server.listen(0, '127.0.0.1', () => r()));
        try {
            useGoSecretRefs(`http://127.0.0.1:${(server.address() as AddressInfo).port}/`, 's3');
            const command = `echo {{alma-secret:${id}}} {{alma-secret:0123456789}}`;
            await adoptGoSecretRefs([command, 'no token']);
            expect(asked).toEqual([[id, '0123456789']]);
            expect(restoreSecretRefs(command)).toBe(`echo ${CLASSIC} {{alma-secret:0123456789}}`);
            // Known now: not asked again.
            await adoptGoSecretRefs([`x {{alma-secret:${id}}}`]);
            expect(asked).toHaveLength(1);
        } finally {
            useGoSecretRefs('', '');
            server.close();
            clearSecretRefs();
        }
    });
});
