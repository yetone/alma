import { execFile } from 'node:child_process';
import { createServer } from 'node:http';
import { promisify } from 'node:util';
import { afterAll, beforeAll, beforeEach, describe, expect, it } from 'vitest';

const run = promisify(execFile);

describe('alma room goal sourceThreadId forwarding', () => {
    const seen: { method?: string; url?: string; body: Record<string, unknown> }[] = [];
    const server = createServer(async (req, res) => {
        let raw = '';
        for await (const chunk of req) raw += chunk;
        const body = raw ? (JSON.parse(raw) as Record<string, unknown>) : {};
        seen.push({ method: req.method, url: req.url, body });
        res.writeHead(200, { 'Content-Type': 'application/json' });
        if (req.url === '/api/rooms') {
            res.end(JSON.stringify({ rooms: [{ threadId: 'room_123456' }] }));
            return;
        }
        if (req.url?.endsWith('/goal/start')) {
            res.end(JSON.stringify({ goal: { id: 'goal_1', title: 'Ship', status: 'executing' }, dispatched: [] }));
            return;
        }
        res.end(JSON.stringify({ id: 'goal_1', title: 'Ship', status: 'planning' }));
    });

    beforeAll(async () => {
        await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
    });
    afterAll(() => server.close());
    beforeEach(() => {
        seen.length = 0;
    });

    function goal(env: Record<string, string | undefined>, ...args: string[]) {
        const address = server.address();
        if (!address || typeof address === 'string') throw new Error('Missing test server port');
        const childEnv: Record<string, string | undefined> = {
            ...process.env,
            ALMA_API_URL: `http://127.0.0.1:${address.port}`,
            ...env,
        };
        if (!('ALMA_ROOM_ID' in env)) delete childEnv.ALMA_ROOM_ID;
        if (!('ALMA_THREAD_ID' in env)) delete childEnv.ALMA_THREAD_ID;
        return run(process.execPath, ['bin/alma', 'room', 'goal', ...args], { env: childEnv });
    }

    it('includes sourceThreadId on set and start when called from an external thread', async () => {
        await goal({ ALMA_THREAD_ID: 'th_caller' }, 'set', 'room_123456', '--title', 'Ship', '--objective', 'Go');
        await goal({ ALMA_THREAD_ID: 'th_caller' }, 'start', 'room_123456');

        const put = seen.find(r => r.method === 'PUT' && r.url === '/api/rooms/room_123456/goal');
        const start = seen.find(r => r.method === 'POST' && r.url === '/api/rooms/room_123456/goal/start');
        expect(put?.body.sourceThreadId).toBe('th_caller');
        expect(start?.body.sourceThreadId).toBe('th_caller');
    });

    it('omits sourceThreadId when ALMA_THREAD_ID equals the room id', async () => {
        await goal({ ALMA_THREAD_ID: 'room_123456' }, 'set', 'room_123456', '--title', 'Ship', '--objective', 'Go');
        await goal({ ALMA_THREAD_ID: 'room_123456' }, 'start', 'room_123456');

        const put = seen.find(r => r.method === 'PUT' && r.url === '/api/rooms/room_123456/goal');
        const start = seen.find(r => r.method === 'POST' && r.url === '/api/rooms/room_123456/goal/start');
        expect(put?.body).not.toHaveProperty('sourceThreadId');
        expect(start?.body).not.toHaveProperty('sourceThreadId');
    });

    it('omits sourceThreadId when ALMA_ROOM_ID equals the room id (room lane)', async () => {
        await goal({ ALMA_ROOM_ID: 'room_123456', ALMA_THREAD_ID: 'lane_1' }, 'set', 'room_123456', '--title', 'Ship', '--objective', 'Go');
        await goal({ ALMA_ROOM_ID: 'room_123456', ALMA_THREAD_ID: 'lane_1' }, 'start', 'room_123456');

        const put = seen.find(r => r.method === 'PUT' && r.url === '/api/rooms/room_123456/goal');
        const start = seen.find(r => r.method === 'POST' && r.url === '/api/rooms/room_123456/goal/start');
        expect(put?.body).not.toHaveProperty('sourceThreadId');
        expect(start?.body).not.toHaveProperty('sourceThreadId');
    });
});
