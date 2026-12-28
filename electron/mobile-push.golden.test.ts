import { describe, expect, it } from 'vitest';
import { mobilePairingKey } from './mobile-identity';
import { MobilePushService, replyCollapseId, type MobilePushDevice } from './mobile-push';

// The Go server builds the same pushes while Node is idle (G37b,
// server-go/internal/mobilepush/push.go). These goldens are the ones
// push_test.go TestNotifyMatchesNode checks Go against.
const TOKA = 'a'.repeat(64);
const FCM = 'cXyZ12_-:APA91b' + 'Ab9'.repeat(45);
const GOLDEN_QUESTION =
    '[{"token":"TOKA","environment":"production","collapseId":"question:t1","payload":{"aps":{"alert":{"title":"My thread","body":"Hello world"},"sound":"alma-chime.wav","thread-id":"t1"},"alma":{"kind":"question","threadId":"t1","mac":"abcd1234abcd1234","requestId":"r1"}}},' +
    '{"token":"FCM","environment":"development","platform":"android","collapseId":"question:t1","payload":{"data":{"title":"My thread","body":"Hello world","kind":"question","threadId":"t1","mac":"abcd1234abcd1234","requestId":"r1"}}}]';
const GOLDEN_AGENT =
    '[{"token":"TOKA","environment":"production","collapseId":"COLLAPSE","payload":{"aps":{"alert":{"title":"Alma","body":"BODY"},"sound":"alma-chime.wav","thread-id":"TID","category":"herdr.yn"},"alma":{"kind":"agent","threadId":"TID","paneId":"p1"}}}]';
const GOLDEN_REPLY =
    '[{"token":"TOKA","environment":"production","collapseId":"reply:t1:m1","payload":{"aps":{"alert":{"title":"Alma","body":"Reminder 1"},"sound":"alma-chime.wav","thread-id":"t1"},"alma":{"kind":"reply","threadId":"t1","messageId":"m1"}}},' +
    '{"token":"FCM","environment":"development","platform":"android","collapseId":"reply:t1:m1","payload":{"data":{"title":"Alma","body":"Reminder 1","kind":"reply","threadId":"t1","messageId":"m1"}}}]';

function device(token: string, platform: 'ios' | 'android', environment: 'production' | 'development'): MobilePushDevice {
    const at = '2026-01-01T00:00:00.000Z';
    return { token, platform, environment, deviceId: null, deviceName: null, appVersion: null, createdAt: at, updatedAt: at };
}

describe('MobilePushService.notify goldens shared with the Go server', () => {
    it('builds the frames push_test.go expects', () => {
        let devices = [device(TOKA, 'ios', 'production'), device(FCM, 'android', 'development')];
        let mac: string | null = 'abcd1234abcd1234';
        const store = {
            listMobilePushDevices: () => devices,
            upsertMobilePushDevice: () => {},
            deleteMobilePushDevice: () => {},
            listRevokedMobileDevices: () => [],
            addRevokedMobileDevice: () => {},
        };
        const service = new MobilePushService(store, { send: () => true, pairingKey: () => mac });

        const q = service.notify({ threadId: 't1', title: '  My\n thread  ', body: 'Hello   world', kind: 'question', data: { requestId: 'r1' } });
        expect(q?.id).toMatch(/^p1-[0-9a-z]+$/);
        expect(JSON.stringify(q?.notifications)).toBe(GOLDEN_QUESTION.replace('TOKA', TOKA).replace('FCM', FCM));

        devices = [device(TOKA, 'ios', 'production')];
        mac = null;
        const tid = 'herdr:' + 'p'.repeat(70);
        const a = service.notify({ threadId: tid, title: ' \n ', body: 'x'.repeat(200), kind: 'agent', category: 'herdr.yn', data: { paneId: 'p1' } });
        const want = GOLDEN_AGENT.replace('TOKA', TOKA)
            .replace('COLLAPSE', `agent:${tid}`.slice(0, 64))
            .replaceAll('TID', tid)
            .replace('BODY', 'x'.repeat(179) + '…');
        expect(JSON.stringify(a?.notifications)).toBe(want);

        const big = service.notify({ threadId: 't1', title: 'T', body: 'word '.repeat(30), kind: 'agent', data: { screen: 'y'.repeat(3600) } });
        const payload = big?.notifications[0].payload as { aps: { alert: { body: string } } };
        expect(payload.aps.alert.body).toBe('word '.repeat(19) + 'word…');

        devices = [device(TOKA, 'ios', 'production'), device(FCM, 'android', 'development')];
        const r = service.notify({ threadId: 't1', title: 'Alma', body: 'Reminder 1', kind: 'reply', data: { messageId: 'm1' } });
        expect(JSON.stringify(r?.notifications)).toBe(GOLDEN_REPLY.replace('TOKA', TOKA).replace('FCM', FCM));
        expect(replyCollapseId('550e8400-e29b-41d4-a716-446655440000', '6ba7b810-9dad-11d1-80b4-00c04fd430c8')).toBe('reply:h:a57d27f0aae4d977');
    });

    it('names the Mac as push_test.go TestPairingKey does', () => {
        expect(mobilePairingKey('  ABC-123\n')).toBe('4d156d7bc9c38c00');
    });
});
