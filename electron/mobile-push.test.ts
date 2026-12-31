import { describe, it, expect } from 'vitest';
import {
    MobileDeviceRevokedError,
    MobilePushService,
    findDuplicateDevices,
    isValidDeviceToken,
    replyCollapseId,
    type MobilePushDevice,
    type MobilePushFrame,
} from './mobile-push';

const TOKEN_A = 'a'.repeat(64);
const TOKEN_B = 'b'.repeat(64);
/** FCM registration tokens are opaque and case-sensitive. */
const FCM_TOKEN = 'cXyZ12_-:APA91b' + 'Ab9'.repeat(45);

function harness(opts: { connected?: boolean; pairingKey?: string; now?: () => Date } = {}) {
    const rows = new Map<string, MobilePushDevice>();
    const revoked = new Set<string>();
    const sent: MobilePushFrame[] = [];
    const store = {
        listMobilePushDevices: () => [...rows.values()],
        upsertMobilePushDevice: (d: MobilePushDevice) => void rows.set(d.token, d),
        deleteMobilePushDevice: (t: string) => void rows.delete(t),
        listRevokedMobileDevices: () => [...revoked],
        addRevokedMobileDevice: (key: string) => void revoked.add(key),
    };
    const transport = {
        send: (frame: MobilePushFrame) => {
            if (opts.connected === false) return false;
            sent.push(frame);
            return true;
        },
        pairingKey: () => opts.pairingKey ?? null,
    };
    const service = new MobilePushService(store, transport, opts.now ?? (() => new Date('2026-09-21T10:00:00Z')));
    return { rows, revoked, sent, service };
}

describe('isValidDeviceToken', () => {
    it('accepts APNs hex tokens only', () => {
        expect(isValidDeviceToken(TOKEN_A)).toBe(true);
        expect(isValidDeviceToken('A'.repeat(64))).toBe(false);
        expect(isValidDeviceToken('abc')).toBe(false);
        expect(isValidDeviceToken(42)).toBe(false);
    });
});

describe('MobilePushService.registerDevice', () => {
    it('stores a row keyed by token and keeps createdAt on re-registration', () => {
        const { rows, service } = harness();
        const first = service.registerDevice({ token: TOKEN_A, platform: 'ios', deviceName: 'iPhone', appVersion: '1.16' });
        expect(first.environment).toBe('production');
        expect(rows.size).toBe(1);
        const again = service.registerDevice({ token: TOKEN_A, environment: 'development' });
        expect(again.createdAt).toBe(first.createdAt);
        expect(again.environment).toBe('development');
        expect(again.deviceName).toBe('iPhone');
        expect(rows.size).toBe(1);
    });

    it('rejects garbage', () => {
        const { service } = harness();
        expect(() => service.registerDevice({ token: 'nope' })).toThrow(/token/);
        expect(() => service.registerDevice({ token: TOKEN_A, platform: 'windows' })).toThrow(/platform/);
        // An APNs-shaped token is not an FCM token, and the other way round.
        expect(() => service.registerDevice({ token: TOKEN_A, platform: 'android' })).toThrow(/token/);
        expect(() => service.registerDevice({ token: FCM_TOKEN, platform: 'ios' })).toThrow(/token/);
    });
});

describe('MobilePushService.notify', () => {
    it('sends one notification per phone with the APNs shape the relay forwards', () => {
        const { sent, service } = harness();
        service.registerDevice({ token: TOKEN_A });
        service.registerDevice({ token: TOKEN_B, environment: 'development' });
        const frame = service.notify({ threadId: 't1', title: 'Fix the build', body: 'Done — 3 files changed.', kind: 'reply' });
        expect(frame).not.toBeNull();
        expect(sent).toHaveLength(1);
        expect(frame!.t).toBe('push');
        expect(frame!.notifications.map(n => [n.token, n.environment])).toEqual([
            [TOKEN_A, 'production'],
            [TOKEN_B, 'development'],
        ]);
        const n = frame!.notifications[0];
        expect(n.collapseId).toBe('reply:t1');
        expect(n.payload).toEqual({
            aps: { alert: { title: 'Fix the build', body: 'Done — 3 files changed.' }, sound: 'alma-chime.wav', 'thread-id': 't1' },
            alma: { kind: 'reply', threadId: 't1' },
        });
    });

    it('names the Mac it came from, so a phone paired with several can switch to it', () => {
        const { service } = harness({ pairingKey: '0123456789abcdef' });
        service.registerDevice({ token: TOKEN_A });
        const frame = service.notify({ threadId: 't1', title: 'x', body: 'y', kind: 'reply' });
        expect(frame!.notifications[0].payload.alma).toEqual({ kind: 'reply', threadId: 't1', mac: '0123456789abcdef' });
    });

    it('sends nothing without phones, without a body, or without a relay socket', () => {
        const offline = harness({ connected: false });
        offline.service.registerDevice({ token: TOKEN_A });
        expect(offline.service.notify({ threadId: 't', title: 'x', body: 'y', kind: 'reply' })).toBeNull();

        const { sent, service } = harness();
        expect(service.notify({ threadId: 't', title: 'x', body: 'y', kind: 'reply' })).toBeNull();
        service.registerDevice({ token: TOKEN_A });
        expect(service.notify({ threadId: 't', title: 'x', body: '   ', kind: 'reply' })).toBeNull();
        expect(sent).toHaveLength(0);
    });

    it('sends nothing for a "(no output)" body: the clients hide such a reply', () => {
        const { sent, service } = harness();
        service.registerDevice({ token: TOKEN_A });
        for (const body of ['(no output)', '（无输出）', '**no output**', '(no output京)']) {
            expect(service.notify({ threadId: 't', title: 'herdr · alma', body, kind: 'reply' })).toBeNull();
        }
        expect(sent).toHaveLength(0);
        // A real reply that ends in the words still reads.
        expect(service.notify({ threadId: 't', title: 'x', body: 'Ran the linter, the second time (no output)', kind: 'reply' })).not.toBeNull();
        expect(sent).toHaveLength(1);
    });

    it('clamps long previews and collapses whitespace', () => {
        const { service } = harness();
        service.registerDevice({ token: TOKEN_A });
        const frame = service.notify({ threadId: 't', title: 'T'.repeat(200), body: 'a\n\n b '.repeat(100), kind: 'question', data: { requestId: 'q1' } });
        const alert = (frame!.notifications[0].payload.aps as { alert: { title: string; body: string } }).alert;
        expect(alert.title.length).toBeLessThanOrEqual(80);
        expect(alert.body.length).toBeLessThanOrEqual(180);
        expect(alert.body).not.toMatch(/\n/);
        expect(frame!.notifications[0].payload.alma).toEqual({ kind: 'question', threadId: 't', requestId: 'q1' });
    });

    it('keeps five offline Android replies independent while preserving the legacy key', () => {
        const { service } = harness();
        service.registerDevice({ token: FCM_TOKEN, platform: 'android' });
        const reply = { kind: 'reply' as const, threadId: 'chat', title: 'Alma', body: 'News' };
        for (const messageId of ['1', '2', '3', '4', '5']) {
            const n = service.notify({ ...reply, data: { messageId } })!.notifications[0];
            expect(n).not.toHaveProperty('collapseId');
            expect(n.payload).toMatchObject({ data: { messageId } });
        }
        expect(service.notify(reply)!.notifications[0].collapseId).toBe('reply:chat');
    });

    it('gives distinct reply messages in the same thread distinct collapseIds while coalescing retries', () => {
        const { service } = harness();
        service.registerDevice({ token: TOKEN_A, platform: 'ios' });
        service.registerDevice({ token: FCM_TOKEN, platform: 'android' });

        const f1 = service.notify({ threadId: 'my3426odzatux3u9hgx', title: 'Alma', body: 'Reminder 1', kind: 'reply', data: { messageId: 'efbcced7' } });
        const f2 = service.notify({ threadId: 'my3426odzatux3u9hgx', title: 'Alma', body: 'Reminder 2', kind: 'reply', data: { messageId: '11d22bd5' } });
        const retry1 = service.notify({ threadId: 'my3426odzatux3u9hgx', title: 'Alma', body: 'Reminder 1', kind: 'reply', data: { messageId: 'efbcced7' } });

        expect(f1!.notifications[0].collapseId).toBe('reply:my3426odzatux3u9hgx:efbcced7');
        expect(f2!.notifications[0].collapseId).toBe('reply:my3426odzatux3u9hgx:11d22bd5');
        expect(f1!.notifications[0].collapseId).not.toBe(f2!.notifications[0].collapseId);
        // FCM only queues four different collapse keys. The phone groups
        // independent data messages and coalesces retries by messageId.
        for (const [frame, id] of [
            [f1, 'efbcced7'],
            [f2, '11d22bd5'],
            [retry1, 'efbcced7'],
        ] as const) {
            const android = frame!.notifications[1];
            expect(android).not.toHaveProperty('collapseId');
            expect(android.payload).toMatchObject({ data: { messageId: id } });
        }
        // Retrying the same message still coalesces under the same collapseId.
        expect(retry1!.notifications[0].collapseId).toBe(f1!.notifications[0].collapseId);

        // Long threadId + messageId (> 64 UTF-8 bytes) stays within APNs's 64-byte limit without losing uniqueness.
        const longThread = '550e8400-e29b-41d4-a716-446655440000';
        const longA = replyCollapseId(longThread, '6ba7b810-9dad-11d1-80b4-00c04fd430c8');
        const longB = replyCollapseId(longThread, '6ba7b810-9dad-11d1-80b4-00c04fd430c9');
        expect(longA).toBe('reply:h:a57d27f0aae4d977');
        expect(Buffer.byteLength(longA, 'utf8')).toBeLessThanOrEqual(64);
        expect(longA).not.toBe(longB);
        // Non-ASCII UTF-8 bytes are also bounded to 64 bytes.
        const cjk = replyCollapseId('线程'.repeat(10), '消息'.repeat(5));
        expect(Buffer.byteLength(cjk, 'utf8')).toBeLessThanOrEqual(64);
        expect(cjk).toMatch(/^reply:h:[0-9a-f]{16}$/);
    });
});

describe('MobilePushService.handleResult', () => {
    it('forgets tokens APNs reports as dead and keeps the rest', () => {
        const { rows, service } = harness();
        service.registerDevice({ token: TOKEN_A });
        service.registerDevice({ token: TOKEN_B });
        service.handleResult({
            t: 'pushed',
            id: 'p1',
            results: [
                { token: TOKEN_A, status: 410, reason: 'Unregistered' },
                { token: TOKEN_B, status: 429, reason: 'TooManyRequests' },
            ],
        });
        expect([...rows.keys()]).toEqual([TOKEN_B]);
        service.handleResult({ t: 'pushed', id: 'p2', results: [{ token: TOKEN_B, status: 400, reason: 'BadDeviceToken' }] });
        expect(rows.size).toBe(0);
    });

    it('ignores an unsupported relay without touching the registry', () => {
        const { rows, service } = harness();
        service.registerDevice({ token: TOKEN_A });
        service.handleResult({ t: 'pushed', id: 'p1', unsupported: true });
        expect(rows.size).toBe(1);
    });
});

const TOKEN_C = 'c'.repeat(64);
const ID_1 = '11111111-1111-4111-8111-111111111111';
const ID_2 = '22222222-2222-4222-8222-222222222222';

/** A clock the test advances by one minute per registration. */
function ticking() {
    let t = Date.parse('2026-09-21T10:00:00Z');
    return () => new Date((t += 60_000));
}

function legacyRow(token: string, name: string | null, updatedAt: string): MobilePushDevice {
    return { token, platform: 'ios', environment: 'production', deviceId: null, deviceName: name, appVersion: '1.60', createdAt: updatedAt, updatedAt };
}

describe('paired phones: one row per phone', () => {
    it('a reinstall (new APNs token, same device id) replaces the old row', () => {
        const { rows, service } = harness({ now: ticking() });
        const first = service.registerDevice({ token: TOKEN_A, deviceName: 'iPhone', deviceId: ID_1 });
        service.registerDevice({ token: TOKEN_B, deviceName: 'iPhone', deviceId: ID_1, environment: 'development' });
        expect([...rows.keys()]).toEqual([TOKEN_B]);
        expect(rows.get(TOKEN_B)!.createdAt).toBe(first.createdAt);
        expect(service.listPairedPhones()).toHaveLength(1);
    });

    it('the first registration with an id absorbs the legacy rows under its name', () => {
        const { rows, service } = harness({ now: ticking() });
        rows.set(TOKEN_A, legacyRow(TOKEN_A, 'iPhone', '2026-09-01T00:00:00.000Z'));
        rows.set(TOKEN_C, legacyRow(TOKEN_C, 'iPad', '2026-09-01T00:00:00.000Z'));
        service.registerDevice({ token: TOKEN_B, deviceName: 'iPhone', deviceId: ID_1 });
        expect([...rows.keys()].sort()).toEqual([TOKEN_B, TOKEN_C]);
        expect(rows.get(TOKEN_B)!.createdAt).toBe('2026-09-01T00:00:00.000Z');
    });

    it('two phones with ids stay two rows, even under the same name', () => {
        const { service } = harness({ now: ticking() });
        service.registerDevice({ token: TOKEN_A, deviceName: 'iPhone', deviceId: ID_1 });
        service.registerDevice({ token: TOKEN_B, deviceName: 'iPhone', deviceId: ID_2 });
        service.registerDevice({ token: TOKEN_A, deviceName: 'iPhone', deviceId: ID_1 });
        expect(service.listPairedPhones()).toHaveLength(2);
    });

    it('lists legacy duplicates once, newest first, keeping the most recently seen', () => {
        const { rows, service } = harness();
        rows.set(TOKEN_A, legacyRow(TOKEN_A, 'iPhone', '2026-09-01T00:00:00.000Z'));
        rows.set(TOKEN_B, legacyRow(TOKEN_B, 'iPhone', '2026-09-10T00:00:00.000Z'));
        rows.set(TOKEN_C, legacyRow(TOKEN_C, 'iPad', '2026-09-05T00:00:00.000Z'));
        expect(findDuplicateDevices([...rows.values()]).map(d => d.token)).toEqual([TOKEN_A]);
        const list = service.listPairedPhones();
        expect(list.map(r => [r.name, r.lastSeenAt])).toEqual([
            ['iPhone', Date.parse('2026-09-10T00:00:00.000Z')],
            ['iPad', Date.parse('2026-09-05T00:00:00.000Z')],
        ]);
        expect(list.every(r => r.revocable === false)).toBe(true);
        // The handle never exposes the APNs token.
        expect(list.some(r => r.id.includes('aaaa') || r.id.includes('bbbb'))).toBe(false);
    });
});

describe('paired phones: removal revokes', () => {
    it('removes the phone, refuses its id and its re-registration', () => {
        const { rows, sent, service } = harness({ now: ticking() });
        service.registerDevice({ token: TOKEN_A, deviceName: 'iPhone', deviceId: ID_1 });
        service.registerDevice({ token: TOKEN_B, deviceName: 'iPad', deviceId: ID_2 });
        const target = service.listPairedPhones().find(r => r.name === 'iPhone')!;
        expect(target.revocable).toBe(true);

        expect(service.revokePairedPhone(target.id)).toEqual({ removed: true, revocable: true });
        expect([...rows.keys()]).toEqual([TOKEN_B]);
        expect(service.isRevoked(ID_1)).toBe(true);
        expect(service.isRevoked(ID_2)).toBe(false);
        expect(() => service.registerDevice({ token: TOKEN_C, deviceName: 'iPhone', deviceId: ID_1 })).toThrow(MobileDeviceRevokedError);

        // Notifications go only to the phone that is still paired.
        service.notify({ threadId: 't', title: 'x', body: 'y', kind: 'reply' });
        expect(sent.at(-1)!.notifications.map(n => n.token)).toEqual([TOKEN_B]);
    });

    it('a phone that re-pairs (fresh id) is welcome again', () => {
        const { service } = harness({ now: ticking() });
        service.registerDevice({ token: TOKEN_A, deviceName: 'iPhone', deviceId: ID_1 });
        service.revokePairedPhone(service.listPairedPhones()[0].id);
        expect(() => service.registerDevice({ token: TOKEN_A, deviceName: 'iPhone', deviceId: ID_2 })).not.toThrow();
        expect(service.listPairedPhones()).toHaveLength(1);
    });

    it('a legacy phone loses its whole duplicate group and cannot re-register those tokens', () => {
        const { rows, revoked, service } = harness();
        rows.set(TOKEN_A, legacyRow(TOKEN_A, 'iPhone', '2026-09-01T00:00:00.000Z'));
        rows.set(TOKEN_B, legacyRow(TOKEN_B, 'iPhone', '2026-09-10T00:00:00.000Z'));
        const [row] = service.listPairedPhones();
        expect(service.revokePairedPhone(row.id)).toEqual({ removed: true, revocable: false });
        expect(rows.size).toBe(0);
        expect([...revoked].sort()).toEqual([`token:${TOKEN_A}`, `token:${TOKEN_B}`]);
        expect(() => service.registerDevice({ token: TOKEN_B, deviceName: 'iPhone' })).toThrow(MobileDeviceRevokedError);
    });

    it('an unknown id removes nothing', () => {
        const { rows, service } = harness();
        service.registerDevice({ token: TOKEN_A, deviceId: ID_1 });
        expect(service.revokePairedPhone('0000000000000000')).toEqual({ removed: false, revocable: false });
        expect(rows.size).toBe(1);
        expect(service.isRevoked(undefined)).toBe(false);
        expect(service.isRevoked('../etc')).toBe(false);
    });
});

describe('Android phones (FCM)', () => {
    it('registers an FCM token as-is (case kept) under platform android', () => {
        const { rows, service } = harness();
        const d = service.registerDevice({ token: FCM_TOKEN, platform: 'android', deviceName: 'Pixel 9', deviceId: '9b2c7f0e-1c1d-4e7a-9a43-0d6f3b1c2e11' });
        expect(d.platform).toBe('android');
        expect(d.token).toBe(FCM_TOKEN);
        expect(rows.get(FCM_TOKEN)?.platform).toBe('android');
        expect(service.listPairedPhones()[0].platform).toBe('android');
    });

    it('sends Android phones a data-only FCM payload beside the APNs one', () => {
        const { sent, service } = harness({ pairingKey: 'abcd1234abcd1234' });
        service.registerDevice({ token: TOKEN_A, platform: 'ios' });
        service.registerDevice({ token: FCM_TOKEN, platform: 'android' });
        service.notify({ threadId: 'herdr:w1:p1', title: 'leader', body: 'Finished', kind: 'agent', category: 'herdr.done', data: { paneId: 'w1:p1' } });
        const [ios, android] = sent[0].notifications;
        expect(ios.platform).toBeUndefined();
        expect((ios.payload.aps as { category: string }).category).toBe('herdr.done');
        expect(android.platform).toBe('android');
        expect(android.token).toBe(FCM_TOKEN);
        expect(android.collapseId).toBe(ios.collapseId);
        expect(android.payload).toEqual({
            data: {
                title: 'leader',
                body: 'Finished',
                category: 'herdr.done',
                kind: 'agent',
                threadId: 'herdr:w1:p1',
                mac: 'abcd1234abcd1234',
                paneId: 'w1:p1',
            },
        });
    });

    it('forgets an FCM token FCM reports as unregistered, and unregisters by token', () => {
        const { rows, service } = harness();
        service.registerDevice({ token: FCM_TOKEN, platform: 'android' });
        service.handleResult({ t: 'pushed', id: 'p1', results: [{ token: FCM_TOKEN, status: 503, reason: 'UNAVAILABLE' }] });
        expect(rows.size).toBe(1);
        service.handleResult({ t: 'pushed', id: 'p2', results: [{ token: FCM_TOKEN, status: 404, reason: 'UNREGISTERED' }] });
        expect(rows.size).toBe(0);
        service.registerDevice({ token: FCM_TOKEN, platform: 'android' });
        expect(service.unregisterDevice(FCM_TOKEN)).toBe(true);
        expect(rows.size).toBe(0);
    });
});
