import { describe, expect, it } from 'vitest';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { _setAgentModelsTestHooks, agentLaunch } from './agent-models';

describe('agent models refresh and agy account cache', () => {
    it('supports refresh=true bypassing fresh cache/fast=1 and guards against out-of-order inflight races', async () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-agy-refresh-'));
        const home = path.join(dir, 'home');
        const cacheFile = path.join(dir, 'herdr', 'agent-models-cache.json');
        let clock = 1_700_000_000_000;
        let calls = 0;
        let reply = 'gemini-4-pro\tGemini 4 Pro\n';

        _setAgentModelsTestHooks({
            reset: true,
            now: () => clock,
            runner: async () => {
                calls++;
                return reply;
            },
        });
        try {
            const roots = { env: {}, home, managed: null, cacheFile };
            // Prime fresh cache.
            const first = await agentLaunch('agy', roots);
            expect(first.models.map(m => m.id)).toEqual(['gemini-4-pro']);
            expect(calls).toBe(1);

            // Non-refresh hits fresh cache.
            reply = 'gemini-4-ultra\tGemini 4 Ultra\n';
            const cached = await agentLaunch('agy', roots);
            expect(cached.models.map(m => m.id)).toEqual(['gemini-4-pro']);
            expect(calls).toBe(1);

            // refresh=true ignores fast=true, runs fresh CLI, returns synchronously, and updates disk cache.
            const refreshed = await agentLaunch('agy', { ...roots, fast: true, refresh: true });
            expect(refreshed.loading).toBeUndefined();
            expect(refreshed.models.map(m => m.id)).toEqual(['gemini-4-ultra']);
            expect(calls).toBe(2);

            // Simulated restart reads updated disk cache with 0 CLI calls.
            _setAgentModelsTestHooks({ reset: true });
            const reloaded = await agentLaunch('agy', roots);
            expect(reloaded.models.map(m => m.id)).toEqual(['gemini-4-ultra']);
            expect(calls).toBe(2);

            // Out-of-order inflight race: stale run finishing after newer refresh=true must not overwrite cache.
            let releaseStale!: () => void;
            const staleGate = new Promise<void>(r => {
                releaseStale = r;
            });
            let raceCalls = 0;
            _setAgentModelsTestHooks({
                reset: true,
                now: () => clock,
                runner: async () => {
                    raceCalls++;
                    if (raceCalls === 1) {
                        await staleGate;
                        return 'stale-old-model\tStale Old\n';
                    }
                    return 'fresh-new-model\tFresh New\n';
                },
            });
            const raceCache = path.join(dir, 'herdr', 'race-cache.json');
            const raceRoots = { env: {}, home, managed: null, cacheFile: raceCache };
            const staleP = agentLaunch('agy', raceRoots);
            const fresh = await agentLaunch('agy', { ...raceRoots, refresh: true });
            expect(fresh.models.map(m => m.id)).toEqual(['fresh-new-model']);
            expect(raceCalls).toBe(2);

            releaseStale();
            const staleRes = await staleP;
            expect(staleRes.models.map(m => m.id)).toEqual(['fresh-new-model']);
            const afterRace = await agentLaunch('agy', raceRoots);
            expect(afterRace.models.map(m => m.id)).toEqual(['fresh-new-model']);
            expect(raceCalls).toBe(2);

            _setAgentModelsTestHooks({ reset: true });
            const reloadedRace = await agentLaunch('agy', raceRoots);
            expect(reloadedRace.models.map(m => m.id)).toEqual(['fresh-new-model']);
            expect(raceCalls).toBe(2);

            // Concurrent forced refreshes coalesce into a single CLI invocation, and supersede an ordinary run once.
            let releaseForced!: () => void;
            const forcedGate = new Promise<void>(r => {
                releaseForced = r;
            });
            let sfCalls = 0;
            _setAgentModelsTestHooks({
                reset: true,
                now: () => clock,
                runner: async () => {
                    sfCalls++;
                    await forcedGate;
                    return 'coalesced-model\tCoalesced\n';
                },
            });
            const sfCache = path.join(dir, 'herdr', 'sf-cache.json');
            const sfRoots = { env: {}, home, managed: null, cacheFile: sfCache };
            const batch = Array.from({ length: 20 }, () => agentLaunch('agy', { ...sfRoots, refresh: true }));
            releaseForced();
            const batchRes = await Promise.all(batch);
            expect(sfCalls).toBe(1);
            for (const r of batchRes) {
                expect(r.models.map(m => m.id)).toEqual(['coalesced-model']);
            }

            // An ordinary run in-flight is superseded once by refresh:true, and additional refresh:true calls coalesce onto it;
            // when the ordinary run finishes before the forced run, its waiter follows the forced run.
            let releaseOrd!: () => void;
            const ordGate = new Promise<void>(r => {
                releaseOrd = r;
            });
            let releaseF2!: () => void;
            const f2Gate = new Promise<void>(r => {
                releaseF2 = r;
            });
            let supCalls = 0;
            _setAgentModelsTestHooks({
                reset: true,
                now: () => clock,
                runner: async () => {
                    const n = ++supCalls;
                    if (n === 1) {
                        await ordGate;
                        return 'ord-model\tOrd\n';
                    }
                    await f2Gate;
                    return 'forced-model\tForced\n';
                },
            });
            const supRoots = { env: {}, home, managed: null, cacheFile: path.join(dir, 'herdr', 'sup-cache.json') };
            const ordP = agentLaunch('agy', supRoots);
            const forcedBatch = Array.from({ length: 10 }, () => agentLaunch('agy', { ...supRoots, refresh: true }));
            releaseOrd();
            releaseF2();
            const [ordRes, ...forcedRes] = await Promise.all([ordP, ...forcedBatch]);
            expect(supCalls).toBe(2);
            expect(ordRes.models.map(m => m.id)).toEqual(['forced-model']);
            for (const r of forcedRes) {
                expect(r.models.map(m => m.id)).toEqual(['forced-model']);
            }
        } finally {
            _setAgentModelsTestHooks({ runner: null, now: null, reset: true });
            fs.rmSync(dir, { recursive: true, force: true });
        }
    });

    it('invalidates cached agy models automatically when antigravity-oauth-token changes (memory and disk)', async () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-agy-token-'));
        const home = path.join(dir, 'home');
        const agyDir = path.join(home, '.gemini', 'antigravity-cli');
        const tokenFile = path.join(agyDir, 'antigravity-oauth-token');
        const cacheFile = path.join(dir, 'herdr', 'agent-models-cache.json');
        fs.mkdirSync(agyDir, { recursive: true });

        const clock = 1_700_000_000_000;
        let calls = 0;
        let reply = 'gemini-keyring\tGemini Keyring\n';

        _setAgentModelsTestHooks({
            reset: true,
            now: () => clock,
            runner: async () => {
                calls++;
                return reply;
            },
        });
        try {
            const roots = { env: {} as Record<string, string>, home, managed: null, cacheFile };
            // 1. Missing token file (keyring-only host): no error and caches normally.
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-keyring']);
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-keyring']);
            expect(calls).toBe(1);

            // 2. Write token A (Pro): invalidates empty-fingerprint cache and caches under token A.
            fs.writeFileSync(tokenFile, JSON.stringify({ access_token: 'account-a-pro' }));
            fs.utimesSync(tokenFile, new Date('2026-12-30T10:00:00Z'), new Date('2026-12-30T10:00:00Z'));
            reply = 'gemini-4-pro\tGemini 4 Pro\n';
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-pro']);
            expect(calls).toBe(2);
            // Unchanged token A hits both memory and disk cache.
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-pro']);
            _setAgentModelsTestHooks({ reset: true });
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-pro']);
            expect(calls).toBe(2);

            // 3. Switch token to Account B (Ultra): fast=1 must miss (not SWR old Pro models), full returns Ultra.
            fs.writeFileSync(tokenFile, JSON.stringify({ access_token: 'account-b-ultra-tier' }));
            fs.utimesSync(tokenFile, new Date('2026-12-30T10:05:00Z'), new Date('2026-12-30T10:05:00Z'));
            let releaseB!: () => void;
            const gateB = new Promise<void>(r => {
                releaseB = r;
            });
            _setAgentModelsTestHooks({
                runner: async () => {
                    calls++;
                    await gateB;
                    return 'gemini-4-ultra\tGemini 4 Ultra\n';
                },
            });
            const fastSwitched = await agentLaunch('agy', { ...roots, fast: true });
            expect(fastSwitched.models).toEqual([]);
            expect(fastSwitched.loading).toBe(true);
            const fullBP = agentLaunch('agy', roots);
            releaseB();
            const fullB = await fullBP;
            expect(fullB.models.map(m => m.id)).toEqual(['gemini-4-ultra']);
            expect(calls).toBe(3);

            // 4. Across restart: token changes to Account C before reload -> invalidates disk cache immediately.
            fs.writeFileSync(tokenFile, JSON.stringify({ access_token: 'account-c' }));
            fs.utimesSync(tokenFile, new Date('2026-12-30T10:10:00Z'), new Date('2026-12-30T10:10:00Z'));
            _setAgentModelsTestHooks({
                reset: true,
                runner: async () => {
                    calls++;
                    return 'gemini-4-neon-c\tGemini 4 Neon C\n';
                },
            });
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-neon-c']);
            expect(calls).toBe(4);

            // 5. ANTIGRAVITY_APP_DATA_DIR takes precedence over ~/.gemini/antigravity-cli.
            const customDir = path.join(dir, 'custom-agy');
            fs.mkdirSync(customDir, { recursive: true });
            const customToken = path.join(customDir, 'antigravity-oauth-token');
            fs.writeFileSync(customToken, JSON.stringify({ access_token: 'custom-dir' }));
            fs.utimesSync(customToken, new Date('2026-12-30T10:15:00Z'), new Date('2026-12-30T10:15:00Z'));
            _setAgentModelsTestHooks({
                runner: async () => {
                    calls++;
                    return 'gemini-custom-dir\tGemini Custom Dir\n';
                },
            });
            expect((await agentLaunch('agy', { ...roots, env: { ANTIGRAVITY_APP_DATA_DIR: customDir } })).models.map(m => m.id)).toEqual([
                'gemini-custom-dir',
            ]);
            expect(calls).toBe(5);

            // 6. Distinct dirs with identical mtime + size still produce distinct fingerprints without persisting raw paths.
            const customDir2 = path.join(dir, 'custom-agy-2');
            fs.mkdirSync(customDir2, { recursive: true });
            const customToken2 = path.join(customDir2, 'antigravity-oauth-token');
            fs.writeFileSync(customToken2, JSON.stringify({ access_token: 'custom-dir' }));
            fs.utimesSync(customToken2, new Date('2026-12-30T10:15:00Z'), new Date('2026-12-30T10:15:00Z'));
            _setAgentModelsTestHooks({
                runner: async () => {
                    calls++;
                    return 'gemini-custom-dir-2\tGemini Custom Dir 2\n';
                },
            });
            expect((await agentLaunch('agy', { ...roots, env: { ANTIGRAVITY_APP_DATA_DIR: customDir2 } })).models.map(m => m.id)).toEqual([
                'gemini-custom-dir-2',
            ]);
            expect(calls).toBe(6);
            expect(fs.readFileSync(cacheFile, 'utf8')).not.toContain('custom-agy-2');
        } finally {
            _setAgentModelsTestHooks({ runner: null, now: null, reset: true });
            fs.rmSync(dir, { recursive: true, force: true });
        }
    });

    it('caches agy models per stable account across switches, access_token refreshes, unified tokens, and LRU cap', async () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-agy-per-acct-'));
        const home = path.join(dir, 'home');
        const agyDir = path.join(home, '.gemini', 'antigravity-cli');
        const legacyFile = path.join(agyDir, 'antigravity-oauth-token');
        const unifiedFile = path.join(agyDir, 'antigravity-oauth-token-unified');
        const cacheFile = path.join(dir, 'herdr', 'agent-models-cache.json');
        fs.mkdirSync(agyDir, { recursive: true });

        const writeToken = (filePath: string, email: string, refresh: string, access: string, ms: number) => {
            fs.writeFileSync(
                filePath,
                JSON.stringify({ auth_method: 'consumer', id_token_email: email, token: { access_token: access, refresh_token: refresh } })
            );
            const dt = new Date(ms);
            fs.utimesSync(filePath, dt, dt);
        };

        let clock = 1_798_700_000_000;
        let calls = 0;
        let reply = 'gemini-4-neon-high\tGemini Neon (High)\n';

        _setAgentModelsTestHooks({
            reset: true,
            now: () => clock,
            runner: async () => {
                calls++;
                return reply;
            },
        });
        try {
            const roots = { env: {} as Record<string, string>, home, managed: null, cacheFile };

            // 1. Account A initial fetch.
            writeToken(legacyFile, 'Ultra@Example.com', 'rt-ultra', 'acc-1', clock);
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-neon-high']);
            expect(calls).toBe(1);

            // 2. Hourly access_token refresh (new mtime/size/access_token, same email+refresh_token) stays warm -> 0 CLI calls.
            clock += 30 * 60_000;
            writeToken(legacyFile, 'ultra@example.com', 'rt-ultra', 'acc-2-refreshed-longer-token', clock);
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-neon-high']);
            expect(calls).toBe(1);

            // 3. Switch to Account B (Free) -> 1 CLI call, keeps Account A slot intact.
            clock += 60_000;
            writeToken(legacyFile, 'free@example.com', 'rt-free', 'acc-b1', clock);
            reply = 'gemini-helium-high\tGemini Helium (High)\n';
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-helium-high']);
            expect(calls).toBe(2);

            // 4. Switch BACK to Account A -> 0 CLI calls in memory AND across disk reload!
            clock += 60_000;
            writeToken(legacyFile, 'ultra@example.com', 'rt-ultra', 'acc-3-switched-back', clock);
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-neon-high']);
            expect(calls).toBe(2);
            _setAgentModelsTestHooks({ reset: true });
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-neon-high']);
            expect(calls).toBe(2);

            // 5. Switch BACK to B across restart -> 0 CLI calls; explicit refresh=true bypasses cache.
            clock += 60_000;
            writeToken(legacyFile, 'free@example.com', 'rt-free', 'acc-b2', clock);
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-helium-high']);
            expect(calls).toBe(2);
            reply = 'gemini-helium-high\tGemini Helium (High)\ngemini-4-hydrogen-high\tGemini Hydrogen (High)\n';
            expect((await agentLaunch('agy', { ...roots, refresh: true })).models.map(m => m.id)).toEqual([
                'gemini-helium-high',
                'gemini-4-hydrogen-high',
            ]);
            expect(calls).toBe(3);

            // 6. Newer antigravity-oauth-token-unified takes precedence over older legacy token.
            clock += 60_000;
            writeToken(unifiedFile, 'unified@example.com', 'rt-unified', 'acc-u', clock);
            reply = 'gemini-4-unified\tGemini Unified\n';
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-unified']);
            expect(calls).toBe(4);

            // Empty/whitespace id_token_email and nested token.refresh_token fall back to email and top-level refresh_token (parity with Go).
            clock += 60_000;
            fs.writeFileSync(
                unifiedFile,
                JSON.stringify({ id_token_email: '   ', email: 'Unified@Example.com', refresh_token: 'rt-unified', token: { access_token: 'acc-u2', refresh_token: '' } })
            );
            fs.utimesSync(unifiedFile, new Date(clock), new Date(clock));
            expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual(['gemini-4-unified']);
            expect(calls).toBe(4);

            // Zero plaintext email or refresh_token on disk.
            const diskText = fs.readFileSync(cacheFile, 'utf8').toLowerCase();
            for (const s of ['ultra@example.com', 'free@example.com', 'unified@example.com', 'rt-ultra', 'rt-free', 'rt-unified']) {
                expect(diskText).not.toContain(s);
            }

            // 7. Same-account inflight coalescing: refresh=true joins already-running live fetch.
            clock += 60_000;
            writeToken(unifiedFile, 'coal@example.com', 'rt-coal', 'acc-c', clock);
            let releaseCoal!: () => void;
            const coalGate = new Promise<void>(r => {
                releaseCoal = r;
            });
            let coalCalls = 0;
            _setAgentModelsTestHooks({
                runner: async () => {
                    coalCalls++;
                    await coalGate;
                    return 'gemini-coalesced\tGemini Coalesced\n';
                },
            });
            const p1 = agentLaunch('agy', roots);
            const p2 = agentLaunch('agy', { ...roots, refresh: true });
            releaseCoal();
            const [res1, res2] = await Promise.all([p1, p2]);
            expect(coalCalls).toBe(1);
            expect(res1.models.map(m => m.id)).toEqual(['gemini-coalesced']);
            expect(res2.models.map(m => m.id)).toEqual(['gemini-coalesced']);

            // 8. LRU cap keeps <= 8 slotted entries.
            _setAgentModelsTestHooks({
                runner: async () => {
                    calls++;
                    return reply;
                },
            });
            for (let i = 0; i < 10; i++) {
                clock += 60_000;
                writeToken(unifiedFile, `lru${i}@example.com`, `rt-lru-${i}`, 'acc', clock);
                reply = `model-lru-${i}\tLRU ${i}\n`;
                expect((await agentLaunch('agy', roots)).models.map(m => m.id)).toEqual([`model-lru-${i}`]);
            }
            const parsed = JSON.parse(fs.readFileSync(cacheFile, 'utf8')) as { entries: Record<string, unknown> };
            const slotted = Object.keys(parsed.entries).filter(k => k.startsWith('agy models@'));
            expect(slotted.length).toBe(8);
        } finally {
            _setAgentModelsTestHooks({ runner: null, now: null, reset: true });
            fs.rmSync(dir, { recursive: true, force: true });
        }
    });
});
