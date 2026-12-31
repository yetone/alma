/**
 * Wave 3.2 P1-2 & Probe E: REAL behavioral tests executing electron/server.ts
 * production methods directly (APIServer.prototype) — zero source-text grep!
 *
 * - Kills M12' (mutating server.ts:30275 autoCompact gating): executes real
 *   APIServer.prototype.prepareTurnRequestInSession for DSH vs legacy ACP.
 * - Kills M15' (mutating server.ts:35101 idle trigger gate): executes real
 *   APIServer.prototype.generateChatResponseInSession with DSH enforce DEFER.
 * - Verifies Probe E (Node side): non-DSH, shadow, and off modes NEVER sign
 *   owner:'node' bridge stamps in evaluateDshTriggerGate.
 */
import { describe, it, expect, vi, beforeEach, afterEach, afterAll } from 'vitest';
import { DatabaseSync } from 'node:sqlite';

const origBridgeSecret = vi.hoisted(() => {
    const prev = process.env.ALMA_GO_BRIDGE_SECRET;
    process.env.ALMA_GO_BRIDGE_SECRET = 'test-wave32-bridge-secret';
    return prev;
});

const mockState = vi.hoisted(() => ({
    settingsJson: JSON.stringify({
        chat: {
            dshTriggerIsolation: 'enforce',
            dshTriggerDigestWindowSeconds: 120,
            dshTriggerMaxDelaySeconds: 600,
            autoCompact: { enabled: true, threshold: 80, keepRecentMessages: 4 },
        },
    }),
    providers: new Map<string, any>(),
    threads: new Map<string, any>(),
    sqlite: null as any,
}));

vi.mock('./database-sqlite', () => {
    const dbStub: Record<string, any> = {
        getSettings: () => ({ settingsData: mockState.settingsJson }),
        getProviderByIdFromDatabaseOnly: (id: string) => mockState.providers.get(id) ?? null,
        getThreadById: (id: string) => mockState.threads.get(id) ?? null,
        getSqlite: () => mockState.sqlite,
        getLatestCompactionIndicatorId: () => null,
        getProjectById: () => null,
        getThreadProject: () => null,
        getWorkspaceById: () => null,
        getMemoryConfig: () => ({ enabled: false }),
        getMemories: () => [],
        getSkills: () => [],
        getTools: () => [],
        getMcpServers: () => [],
        getTurnContexts: () => new Map(),
        saveTurnContext: () => undefined,
        getAllModelCapabilities: () => [],
        getCustomAgents: () => [],
        getSystemPrompts: () => [],
        getMessagesByThreadId: () => [],
        getActivePathMessages: () => [],
        getMessageMetadataByThreadId: () => [],
        getMessageById: () => null,
        getBotById: () => null,
        getBots: () => [],
        getUsageMigrationStatus: () => null,
        isUsageMigrationComplete: () => true,
        getResumableHarnessMissionForThread: () => null,
    };
    const proxy = new Proxy(dbStub, {
        get(target, prop: string) {
            if (prop in target) return target[prop];
            return () => null;
        },
    });
    return {
        databaseService: proxy,
        default: proxy,
    };
});

vi.mock('./model-capabilities', async () => {
    const actual = await vi.importActual<Record<string, unknown>>('./model-capabilities');
    const stubCaps = {
        contextWindow: 128_000,
        maxOutputTokens: 4096,
        supportsReasoning: false,
        supportsVision: false,
        supportsToolCall: true,
    };
    return {
        ...actual,
        // The real helpers read the remote model catalog through a module-local binding.
        supportsImageOutput: async () => false,
        supportsReasoning: async () => stubCaps.supportsReasoning,
        getModelCapabilities: async () => stubCaps,
        getModelCapabilitiesSync: () => stubCaps,
        getModelCapabilitiesWithOverrides: async () => stubCaps,
        resolveModelCapabilities: async () => stubCaps,
        resolveModelCapabilitiesFromString: async () => stubCaps,
        resolveModelCapabilitiesSync: () => stubCaps,
    };
});

vi.mock('./acp-session-manager', () => {
    const fakeProvider = {
        languageModel: (id: string) => ({
            specificationVersion: 'v2',
            provider: 'synthetic-acp',
            modelId: id,
        }),
    };
    return {
        acpSessionManager: {
            useSettings: () => undefined,
            useCompactionMark: () => undefined,
            useSecrets: () => undefined,
            getSession: () => undefined,
            getOrCreateSession: async () => ({
                provider: fakeProvider,
                reused: false,
                resumed: false,
                resumeFallback: false,
                sessionState: 'fresh',
            }),
            startSession: async () => ({
                provider: fakeProvider,
                reused: false,
                resumed: false,
                resumeFallback: false,
                sessionState: 'fresh',
            }),
            destroySession: async () => undefined,
            cleanupAll: async () => undefined,
        },
        agentLaunch: (cmd: string, args?: string[]) => ({ command: cmd, args: args ?? [] }),
        convertMcpServersToACPFormat: () => [],
    };
});

import { APIServer } from './server';
import {
    codePointLength,
    compactLeadRosterForThinPrompt,
    MAX_THIN_LEAD_ROSTER_CP,
    MAX_THIN_LEAD_ROSTER_LINES,
} from './acp-thin-envelope';

describe('Wave 3.2 Real APIServer Production Behavior (Kills M12\', M15\', Probe E)', () => {
    let memDb: DatabaseSync;

    beforeEach(() => {
        memDb = new DatabaseSync(':memory:');
        memDb.exec(`
            CREATE TABLE IF NOT EXISTS channel_mappings (
                id TEXT PRIMARY KEY,
                platform TEXT NOT NULL,
                external_chat_id TEXT NOT NULL,
                external_user_id TEXT NOT NULL,
                thread_id TEXT NOT NULL,
                is_active INTEGER DEFAULT 1,
                created_at TEXT NOT NULL,
                updated_at TEXT NOT NULL
            );
        `);
        mockState.sqlite = memDb;
        mockState.settingsJson = JSON.stringify({
            chat: {
                dshTriggerIsolation: 'enforce',
                dshTriggerDigestWindowSeconds: 120,
                dshTriggerMaxDelaySeconds: 600,
                autoCompact: { enabled: true, threshold: 80, keepRecentMessages: 4 },
            },
        });
        mockState.providers.clear();
        mockState.threads.clear();
        mockState.providers.set('prov-dsh', {
            id: 'prov-dsh',
            name: 'DeepSeek Harness',
            type: 'acp',
            acpCommand: 'dsh',
            acpArgs: [],
            enabled: true,
            models: ['m1'],
            availableModels: [{ id: 'm1', name: 'm1' }],
        });
        mockState.providers.set('prov-codex', {
            id: 'prov-codex',
            name: 'Codex ACP',
            type: 'acp',
            acpCommand: 'codex-acp',
            acpArgs: [],
            enabled: true,
            models: ['m1'],
            availableModels: [{ id: 'm1', name: 'm1' }],
        });
        mockState.threads.set('th-dsh', {
            id: 'th-dsh',
            title: 'DSH Thread',
            model: 'prov-dsh:m1',
            metadata: {},
        });
        mockState.threads.set('th-codex', {
            id: 'th-codex',
            title: 'Codex Thread',
            model: 'prov-codex:m1',
            metadata: {},
        });
    });

    afterEach(() => {
        try {
            memDb.close();
        } catch {
            // ignore
        }
        mockState.sqlite = null;
    });

    afterAll(() => {
        if (origBridgeSecret === undefined) {
            delete process.env.ALMA_GO_BRIDGE_SECRET;
        } else {
            process.env.ALMA_GO_BRIDGE_SECRET = origBridgeSecret;
        }
    });

    function createBareServer(): any {
        const srv = Object.create(APIServer.prototype);
        srv.triggerDeliveryQueue = null;
        srv.fixedOverheadByThread = new Map();
        srv.wireRatioByThread = new Map();
        srv.compactionThrashState = new Map();
        srv.compactionInFlight = new Map();
        srv.activeGenerations = new Map();
        srv.turnTelemetryByThread = new Map();
        srv.goBridgeSockets = new Set();
        srv.threadSyncClients = new Set();
        srv.broadcastThreadSync = vi.fn();
        srv.rememberFixedOverhead = vi.fn();
        srv.rememberWireRatio = vi.fn();
        srv.wireRatioFor = vi.fn(() => 1);
        srv.getAIModel = vi.fn(async (_provider: any, modelId: string) => ({
            specificationVersion: 'v2',
            provider: 'synthetic-acp',
            modelId,
        }));
        srv.acpSummaryModel = vi.fn((_provider: any, modelId: string) => ({
            specificationVersion: 'v2',
            provider: 'synthetic-acp-summary',
            modelId,
        }));
        return srv;
    }

    it('M15\': real generateChatResponseInSession isolates DSH enforce DEFER before prepareTurn', async () => {
        const srv = createBareServer();
        const prepareTurnSpy = vi.fn(async () => {
            throw new Error('prepareTurn MUST NOT be called when DSH trigger gate isolates DEFER');
        });
        srv.prepareTurn = prepareTurnSpy;

        const userMsg = {
            role: 'user' as const,
            parts: [{ type: 'text' as const, text: 'heartbeat progress update' }],
        };

        await (APIServer.prototype as any).generateChatResponseInSession.call(srv, 'th-dsh', 'prov-dsh:m1', userMsg, {
            source: 'lead-report',
            userMessageMetadata: {
                automated: true,
                triggerIntent: 'progress',
                triggerEventId: 'ev-m15-real-1',
            },
        });

        expect(prepareTurnSpy).toHaveBeenCalledTimes(0);
        const q = (APIServer.prototype as any).getTriggerDeliveryQueue.call(srv);
        const stored = q.inspectEvent('ev-m15-real-1');
        expect(stored).not.toBeNull();
        expect(stored.state).toBe('PENDING');
        expect(stored.action).toBe('DEFER');
    });

    it('Probe E (Node): evaluateDshTriggerGate signs owner:node stamp ONLY for DSH enforce; NEVER for non-DSH, shadow, or off', () => {
        const srv = createBareServer();
        const userMsg = {
            role: 'user' as const,
            parts: [{ type: 'text' as const, text: 'hello' }],
        };

        // 1) Non-DSH (codex-acp) in enforce mode -> NEVER signs a bridge stamp
        const nonDsh = (APIServer.prototype as any).evaluateDshTriggerGate.call(srv, {
            threadId: 'th-codex',
            model: 'prov-codex:m1',
            source: 'user',
            userMessage: userMsg,
            triggerMeta: { eventId: 'ev-pe-codex' },
        });
        expect(nonDsh.isolated).toBe(false);
        expect(nonDsh.bridgeStamp).toBeUndefined();

        // 2) DSH in shadow mode -> records observation, NEVER signs a bridge stamp
        mockState.settingsJson = JSON.stringify({
            chat: { dshTriggerIsolation: 'shadow', autoCompact: { enabled: true, threshold: 80 } },
        });
        const shadowRes = (APIServer.prototype as any).evaluateDshTriggerGate.call(srv, {
            threadId: 'th-dsh',
            model: 'prov-dsh:m1',
            source: 'lead-report',
            userMessage: userMsg,
            userMessageMetadata: { automated: true, triggerIntent: 'completion', triggerEventId: 'ev-pe-shadow' },
        });
        expect(shadowRes.isolated).toBe(false);
        expect(shadowRes.bridgeStamp).toBeUndefined();

        // 3) DSH in off mode -> NEVER signs a bridge stamp
        mockState.settingsJson = JSON.stringify({
            chat: { dshTriggerIsolation: 'off', autoCompact: { enabled: true, threshold: 80 } },
        });
        const offRes = (APIServer.prototype as any).evaluateDshTriggerGate.call(srv, {
            threadId: 'th-dsh',
            model: 'prov-dsh:m1',
            source: 'user',
            userMessage: userMsg,
            triggerMeta: { eventId: 'ev-pe-off' },
        });
        expect(offRes.isolated).toBe(false);
        expect(offRes.bridgeStamp).toBeUndefined();

        // 4) DSH in enforce mode (WAKE_NOW human input) -> DOES sign owner:'node' stamp
        mockState.settingsJson = JSON.stringify({
            chat: { dshTriggerIsolation: 'enforce', autoCompact: { enabled: true, threshold: 80 } },
        });
        const enforceRes = (APIServer.prototype as any).evaluateDshTriggerGate.call(srv, {
            threadId: 'th-dsh',
            model: 'prov-dsh:m1',
            source: 'user',
            userMessage: userMsg,
            triggerMeta: { eventId: 'ev-pe-enforce' },
        });
        expect(enforceRes.isolated).toBe(false);
        expect(enforceRes.bridgeStamp?.owner).toBe('node');
        expect(enforceRes.bridgeStamp?.eventId).toBe('ev-pe-enforce');
    });

    it('M12\': real prepareTurnRequestInSession disables autoCompact for DSH and keeps it enabled for legacy ACP', async () => {
        const srv = createBareServer();
        const makeTurn = (threadId: string, model: string): any => ({
            threadId,
            model,
            workspacePath: null,
            workspace: null,
            messages: [
                {
                    id: 'u1',
                    role: 'user',
                    parts: [{ type: 'text', text: 'check status' }],
                },
            ],
            analysisMessages: [
                {
                    id: 'u1',
                    role: 'user',
                    parts: [{ type: 'text', text: 'check status' }],
                },
            ],
            opts: { source: 'user' },
            abortController: new AbortController(),
            perf: { genStart: performance.now(), phaseMark: Date.now() },
            perfPhase: vi.fn(),
            refreshMessagesForRetry: vi.fn(),
        });

        // 1) DSH provider: server.ts:30275 MUST disable autoCompactSettings.enabled
        //    and return prepared.autoCompactSettings.enabled === false (no summary model).
        const dshPrepared = await (APIServer.prototype as any).prepareTurnRequestInSession.call(
            srv,
            makeTurn('th-dsh', 'prov-dsh:m1'),
            { sentImages: false, retryReplacementStorageId: null }
        );
        expect(dshPrepared).not.toBeNull();
        expect(dshPrepared.autoCompactSettings?.enabled).toBe(false);
        expect(dshPrepared.summaryAiModel).toBeUndefined();

        // 2) Legacy ACP (codex-acp): server.ts:30275 MUST keep autoCompactSettings.enabled === true
        //    and initialize the summary model (P0-25).
        const codexPrepared = await (APIServer.prototype as any).prepareTurnRequestInSession.call(
            srv,
            makeTurn('th-codex', 'prov-codex:m1'),
            { sentImages: false, retryReplacementStorageId: null }
        );
        expect(codexPrepared).not.toBeNull();
        expect(codexPrepared.autoCompactSettings?.enabled).toBe(true);
        expect(codexPrepared.summaryAiModel).toBeDefined();
    });

    it('Tweak A (Node): compactLeadRosterForThinPrompt keeps <=3 lines / <=300 cp <lead_roster> for DSH lead and strips How:/personal boilerplate; empty for non-lead', () => {
        expect(compactLeadRosterForThinPrompt(null)).toBe('');
        expect(compactLeadRosterForThinPrompt('')).toBe('');
        expect(compactLeadRosterForThinPrompt('   \n  ')).toBe('');

        const fullLead = `<lead-mode>
You are the lead of this conversation (alma:lead-1). You direct the work; threads do it.

Goal: Ship DSH ACP optimization cleanly with zero regressions

Threads:
  #1 Research spec — Alma, done
  #2 Implement telemetry — Codex, working
  #3 Review PR #60 — Claude, needs you
  #4 Package native build — Alma, idle

How:
- \`alma lead spawn --agent claude ...\` very long verbose manual instructions that must NEVER leak into thin DSH turns.
- \`alma lead wait ...\`
</lead-mode>`;

        const compact = compactLeadRosterForThinPrompt(fullLead);
        expect(compact.startsWith('<lead_roster>\n')).toBe(true);
        expect(compact.endsWith('\n</lead_roster>')).toBe(true);
        expect(codePointLength(compact)).toBeLessThanOrEqual(MAX_THIN_LEAD_ROSTER_CP);

        const inner = compact.slice('<lead_roster>\n'.length, -'\n</lead_roster>'.length);
        const lines = inner.split('\n');
        expect(lines.length).toBeLessThanOrEqual(MAX_THIN_LEAD_ROSTER_LINES);
        expect(compact).toContain('Goal: Ship DSH ACP optimization');
        expect(compact).toContain('#2 Implement telemetry [working]');
        expect(compact).toContain('#3 Review PR #60 [needs you]');
        expect(compact).toContain('(+2 more)');
        expect(compact).not.toContain('How:');
        expect(compact).not.toContain('alma lead spawn');
        expect(compact).not.toContain('You are the lead of this conversation');
        expect(compact).not.toContain('[Main conversation]');

        // Stress test with long Chinese + emoji goal and child titles
        const hugeLead = `<lead-mode>\nGoal: ${'中文目标🚀'.repeat(80)}\nThreads:\n  #10 ${'长标题🔥'.repeat(60)} — Codex, working\n  #11 ${'阻塞任务⚠️'.repeat(60)} — Claude, blocked\nHow:\n- secret manual\n</lead-mode>`;
        const compactHuge = compactLeadRosterForThinPrompt(hugeLead);
        expect(codePointLength(compactHuge)).toBeLessThanOrEqual(MAX_THIN_LEAD_ROSTER_CP);
        const innerHuge = compactHuge.slice('<lead_roster>\n'.length, -'\n</lead_roster>'.length);
        expect(innerHuge.split('\n').length).toBeLessThanOrEqual(MAX_THIN_LEAD_ROSTER_LINES);
        expect(compactHuge).not.toContain('secret manual');
    });
});
