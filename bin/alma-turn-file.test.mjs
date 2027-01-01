import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { createServer } from 'node:http';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import test from 'node:test';

const run = promisify(execFile);
const cli = fileURLToPath(new URL('./alma', import.meta.url));

test('ACP room commands use only the current matching turn identity', async t => {
    const dir = await mkdtemp(path.join(os.tmpdir(), 'alma-turn-identity-'));
    t.after(() => rm(dir, { recursive: true, force: true }));
    const requests = [];
    const server = createServer(async (req, res) => {
        for await (const _ of req) { /* drain the request body */ }
        requests.push({ url: req.url, token: req.headers['x-alma-turn-token'], thread: req.headers['x-alma-thread-id'] });
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end('{}');
    });
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    t.after(() => new Promise(resolve => server.close(resolve)));
    const file = path.join(dir, 'turn.json');
    const env = {
        ...process.env, ALMA_API_URL: `http://127.0.0.1:${server.address().port}`,
        ALMA_THREAD_ID: 'lane', ALMA_MESSAGE_ID: '', ALMA_TURN_FILE: file,
        ALMA_BOT_ID: 'stale-bot', ALMA_ROOM_ID: 'stale-room', ALMA_TURN_TOKEN: 'stale-token',
    };
    const pause = async (extra = {}, explicit = false) => {
        const result = await run(process.execPath, [cli, 'room', 'pause', ...(explicit ? ['--room', 'room'] : [])], { env: { ...env, ...extra } });
        assert.doesNotMatch(result.stdout + result.stderr, /test-token|stale-token/);
        return requests.at(-1);
    };

    await t.test('reads refreshed credentials without restarting the ACP agent', async () => {
        for (const n of [1, 2]) {
            await writeFile(file, JSON.stringify({ threadId: 'lane', messageId: `message-${n}`, botId: 'review-host', roomThreadId: 'room', turnToken: `test-token-${n}` }));
            assert.deepEqual(await pause(), { url: '/api/rooms/room/pause', token: `test-token-${n}`, thread: 'lane' });
        }
    });

    await t.test('ended turn clears inherited bot authority', async () => {
        await writeFile(file, JSON.stringify({ threadId: 'lane' }));
        assert.deepEqual(await pause({}, true), { url: '/api/rooms/room/pause', token: undefined, thread: 'lane' });
    });

    await t.test('another thread or message cannot lend its token', async () => {
        await writeFile(file, JSON.stringify({ threadId: 'other-lane', messageId: 'other-message', botId: 'other-bot', roomThreadId: 'other-room', turnToken: 'test-token-other' }));
        assert.equal((await pause({}, true)).token, undefined);
        await writeFile(file, JSON.stringify({ threadId: 'lane', messageId: 'new-message', botId: 'review-host', roomThreadId: 'room', turnToken: 'test-token-new' }));
        assert.equal((await pause({ ALMA_MESSAGE_ID: 'old-message' }, true)).token, undefined);
    });

    await t.test('incomplete, missing and malformed files cannot retain a stale token', async () => {
        for (const state of [
            { threadId: 'lane', messageId: 'm', botId: 'review-host' },
            { threadId: 'lane', messageId: 'm', turnToken: 'test-token' },
            { threadId: 'lane', botId: 'review-host', turnToken: 'test-token' },
        ]) {
            await writeFile(file, JSON.stringify(state));
            assert.equal((await pause({}, true)).token, undefined);
        }
        await writeFile(file, '{broken');
        assert.equal((await pause({}, true)).token, undefined);
        await rm(file);
        assert.equal((await pause({}, true)).token, undefined);
    });

    await t.test('native Bash credentials remain unchanged without an ACP turn file', async () => {
        assert.deepEqual(await pause({ ALMA_TURN_FILE: '' }), { url: '/api/rooms/stale-room/pause', token: 'stale-token', thread: 'lane' });
    });
});
