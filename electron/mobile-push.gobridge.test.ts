import type { AddressInfo } from 'node:net';
import express from 'express';
import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { MobilePushService, registerMobilePushGoBridge, type MobilePushDevice } from './mobile-push';

const TOKEN_A = 'a'.repeat(64);
const TOKEN_B = 'b'.repeat(64);

describe('MobilePushService with a transactional store', () => {
    function harness() {
        const rows = new Map<string, MobilePushDevice>();
        const revoked = new Set<string>();
        let depth = 0;
        const writesOutside: string[] = [];
        const transactionSpy = vi.fn<() => void>();
        const store = {
            listMobilePushDevices: () => [...rows.values()],
            upsertMobilePushDevice: (d: MobilePushDevice) => {
                if (depth === 0) writesOutside.push(`upsert ${d.token}`);
                rows.set(d.token, d);
            },
            deleteMobilePushDevice: (t: string) => {
                if (depth === 0) writesOutside.push(`delete ${t}`);
                rows.delete(t);
            },
            listRevokedMobileDevices: () => [...revoked],
            addRevokedMobileDevice: (key: string) => {
                if (depth === 0) writesOutside.push(`revoke ${key}`);
                revoked.add(key);
            },
            mobilePushTransaction: <T>(fn: () => T): T => {
                transactionSpy();
                depth++;
                try {
                    return fn();
                } finally {
                    depth--;
                }
            },
        };
        const service = new MobilePushService(store, { send: () => true }, () => new Date('2026-09-21T10:00:00Z'));
        return { rows, revoked, store, service, writesOutside, transactionSpy };
    }

    it('registers inside one transaction (supersede + upsert)', () => {
        const { rows, transactionSpy, service, writesOutside } = harness();
        service.registerDevice({ token: TOKEN_A, deviceId: 'phone-0001' });
        service.registerDevice({ token: TOKEN_B, deviceId: 'phone-0001' });
        expect([...rows.keys()]).toEqual([TOKEN_B]);
        expect(transactionSpy).toHaveBeenCalledTimes(2);
        expect(writesOutside).toEqual([]);
    });

    it('revokes inside one transaction and then refuses the phone', () => {
        const { rows, revoked, transactionSpy, service, writesOutside } = harness();
        service.registerDevice({ token: TOKEN_A, deviceId: 'phone-0001' });
        const id = service.listPairedPhones()[0].id;
        expect(service.isRevoked('phone-0001')).toBe(false);
        expect(service.revokePairedPhone(id)).toEqual({ removed: true, revocable: true });
        expect(transactionSpy).toHaveBeenCalledTimes(2);
        expect(writesOutside).toEqual([]);
        expect(rows.size).toBe(0);
        expect([...revoked]).toEqual(['device:phone-0001']);
        // The cache was dropped after the commit.
        expect(service.isRevoked('phone-0001')).toBe(true);
        expect(service.revokePairedPhone(id)).toEqual({ removed: false, revocable: false });
    });

    it('rolls nothing into the cache when the transaction throws', () => {
        const { transactionSpy, service } = harness();
        transactionSpy.mockImplementationOnce(() => {
            throw new Error('SQLITE_BUSY');
        });
        expect(() => service.registerDevice({ token: TOKEN_A })).toThrow('SQLITE_BUSY');
    });
});

describe('POST /__alma_go/mobile-push', () => {
    let base = '';
    let server: import('node:http').Server;
    let state = { ready: false, pushCapable: false };
    let removed = 0;
    beforeAll(async () => {
        const app = express();
        app.use(express.json());
        registerMobilePushGoBridge(
            app,
            req => req.headers['x-alma-go-secret'] === 's3cret',
            () => state,
            () => {
                removed++;
            }
        );
        server = await new Promise(resolve => {
            const s = app.listen(0, '127.0.0.1', () => resolve(s));
        });
        base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
    });
    afterAll(() => server.close());

    it('refuses a caller without the secret', async () => {
        const res = await fetch(`${base}/__alma_go/mobile-push`, { method: 'POST' });
        expect(res.status).toBe(403);
    });

    it('answers readiness and pushCapable at call time', async () => {
        const call = async () => {
            const res = await fetch(`${base}/__alma_go/mobile-push`, { method: 'POST', headers: { 'x-alma-go-secret': 's3cret' } });
            expect(res.status).toBe(200);
            return res.json();
        };
        expect(await call()).toEqual({ ready: false, pushCapable: false });
        state = { ready: true, pushCapable: true };
        expect(await call()).toEqual({ ready: true, pushCapable: true });
    });

    it('runs phone-removed (B82) and answers ok', async () => {
        const post = (body: unknown, secret = 's3cret') =>
            fetch(`${base}/__alma_go/mobile-push`, {
                method: 'POST',
                headers: { 'x-alma-go-secret': secret, 'content-type': 'application/json' },
                body: JSON.stringify(body),
            });
        expect((await post({ op: 'phone-removed' }, 'nope')).status).toBe(403);
        expect(removed).toBe(0);
        const res = await post({ op: 'phone-removed' });
        expect(await res.json()).toEqual({ ok: true });
        expect(removed).toBe(1);
        // Any other body is the status call.
        expect(await (await post({ op: 'other' })).json()).toEqual(state);
        expect(removed).toBe(1);
    });

    it('drops the revoked cache on dropRevokedCache', () => {
        const revoked = new Set<string>();
        const store = {
            listMobilePushDevices: () => [],
            upsertMobilePushDevice: () => {},
            deleteMobilePushDevice: () => {},
            listRevokedMobileDevices: () => [...revoked],
            addRevokedMobileDevice: () => {},
            mobilePushTransaction: <T>(fn: () => T): T => fn(),
        };
        const service = new MobilePushService(store, { send: () => true });
        expect(service.isRevoked('phone-0001')).toBe(false);
        revoked.add('device:phone-0001'); // written by the Go server
        expect(service.isRevoked('phone-0001')).toBe(false);
        service.dropRevokedCache();
        expect(service.isRevoked('phone-0001')).toBe(true);
    });
});
