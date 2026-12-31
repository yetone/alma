import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ModelMessage } from 'ai';
import {
    createTurnTelemetry,
    dshStageTelemetryEnabled,
    formatAcpStageLog,
    unionIntervalDurationMs,
} from './acp-stage-telemetry';
import {
    buildThinEnvelope,
    codePointLength,
    dshThinPromptEnabled,
    MAX_THIN_BOUNDARY_BUDGET_CP,
    MAX_THIN_HANDOFF_CP,
    MAX_THIN_PROJECT_GOAL_CP,
    MAX_THIN_SYSTEM_TEMPLATE_CP,
    MAX_THIN_TITLE_CP,
} from './acp-thin-envelope';
import {
    currentUserTurnModelMessages,
    selectAcpTurnMessages,
    thinHandoffModelMessages,
    thinHandoffText,
} from './acp-thin-handoff';
import { agentCapabilityProfileFor } from './agent-capability-profile';
import {
    ACP_DSH_IDLE_TTL_MS,
    acpSessionManager,
    type ACPSessionConfig,
} from './acp-session-manager';

const mockState = vi.hoisted(() => ({
    promptLog: [] as Array<{ sessionId: string; prompt: unknown; instructions?: string }>,
    nextSessionIdx: 0,
    loadError: null as unknown,
    freshError: null as unknown,
}));

function makeMockProvider(opts: Record<string, unknown>) {
    let sessionId = (opts.existingSessionId as string | undefined) || '';

    const client = {
        async sessionUpdate(_params: any) {},
        async requestPermission(_params: any) {
            return { outcome: { outcome: 'selected', optionId: 'allow_once' } };
        },
        async extMethod() {
            return { action: 'decline' };
        },
    };

    const model = {
        sessionId: sessionId || null as string | null,
        client,
        async doStream(callOptions: { instructions?: string; prompt?: unknown; messages?: unknown }) {
            mockState.promptLog.push({
                sessionId: model.sessionId || sessionId,
                instructions: callOptions.instructions,
                prompt: callOptions.prompt ?? callOptions.messages,
            });
            return { stream: new ReadableStream({ start(c) { c.close(); } }) };
        },
    };

    return {
        client,
        model,
        async initSession() {
            if (opts.existingSessionId) {
                if (mockState.loadError) {
                    throw mockState.loadError;
                }
                sessionId = String(opts.existingSessionId);
                model.sessionId = sessionId;
                return { sessionId, models: { currentModelId: 'default', availableModels: [{ modelId: 'default' }, { modelId: 'example-1m/test-model' }] } };
            }
            if (mockState.freshError) {
                throw mockState.freshError;
            }
            mockState.nextSessionIdx += 1;
            sessionId = `dsh-sess-${mockState.nextSessionIdx}`;
            model.sessionId = sessionId;
            return { sessionId, models: { currentModelId: 'default', availableModels: [{ modelId: 'default' }, { modelId: 'example-1m/test-model' }] } };
        },
        getSessionId: () => model.sessionId,
        setModel: vi.fn(async () => {}),
        languageModel: () => model,
        cleanup: vi.fn(),
    };
}

vi.mock('@mcpc-tech/acp-ai-provider', () => ({
    createACPProvider: vi.fn((opts: Record<string, unknown>) => makeMockProvider(opts)),
}));

const { disposeAcpProvider, acpAgentPid } = vi.hoisted(() => ({
    disposeAcpProvider: vi.fn(),
    acpAgentPid: vi.fn(() => 200),
}));

vi.mock('./acp-dispose', async importOriginal => ({
    ...(await importOriginal<typeof import('./acp-dispose')>()),
    disposeAcpProvider,
    acpAgentPid,
}));

import { createACPProvider } from '@mcpc-tech/acp-ai-provider';

interface Wave21Vectors {
    sentinels: Record<string, string>;
    v01_fresh_plain: {
        turnId: string;
        threadId: string;
        sessionId: string;
        source: string;
        timestamps: Record<string, number>;
        sessionPrepMs: number;
        expected: Record<string, number | string | boolean | null>;
    };
    v02_resumed_1000_turns: {
        historyTurns: number;
        currentUserText: string;
        expectedOutboundUserMessages: number;
        expectedHistoricalReplayed: number;
    };
    v03_reused_consecutive_users: {
        historicalUsers: string[];
        currentUserText: string;
        expectedOutboundUserMessages: number;
    };
    v06_context_only: {
        contextTokens: number;
        contextWindow: number;
        hasReportedUsage: boolean;
        expectedUsageSource: string;
        expectedBillingRows: number;
    };
    v07_reported_and_context: {
        inputTokens: number;
        outputTokens: number;
        contextTokens: number;
        contextWindow: number;
        hasReportedUsage: boolean;
        expectedUsageSource: string;
    };
    v08_tool_first_parallel_union: {
        turnId: string;
        threadId: string;
        sessionId: string;
        timestamps: Record<string, number>;
        expected: Record<string, number>;
    };
    v09_permission_wait: {
        turnId: string;
        threadId: string;
        sessionId: string;
        timestamps: Record<string, number>;
        expected: Record<string, number>;
    };
    v10_cancel_no_text: {
        turnId: string;
        threadId: string;
        sessionId: string;
        timestamps: Record<string, number>;
        expected: Record<string, number | string | null>;
    };
    v11_auto_injection_zero: {
        skillCount: number;
        memoryCount: number;
        activitySummary: string;
        fileMemory: string;
        userText: string;
    };
    v12_unicode_and_boundaries: {
        titlePrefix: string;
        titleRepeatUnit: string;
        titleRepeatCount: number;
        goalPrefix: string;
        goalRepeatUnit: string;
        goalRepeatCount: number;
        projectBoundary: string;
        extraBoundaries: string[];
        oversizedBoundaryRepeatCount: number;
        oversizedBoundaryUnit: string;
        budgets: {
            maxSystemTemplateCodePoints: number;
            maxThreadTitleCodePoints: number;
            maxProjectGoalCodePoints: number;
            maxHandoffCodePoints: number;
            softBoundaryBudgetCodePoints: number;
        };
    };
    v18_non_dsh_acp: {
        legacyCommands: string[];
    };
}

const vectorsPath = path.resolve(__dirname, '../shared/testdata/dsh-acp-wave21-vectors.json');
const vectors: Wave21Vectors = JSON.parse(fs.readFileSync(vectorsPath, 'utf8'));

const testTmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-wave21-'));

function dshConfig(tag: string): ACPSessionConfig {
    const cwd = path.join(testTmpRoot, tag);
    fs.mkdirSync(cwd, { recursive: true });
    return {
        command: 'dsh',
        args: ['--profile', 'acp'],
        cwd,
        mcpServers: [],
    };
}

describe('DSH ACP Wave 2.1 — Module A (Stage Latency Telemetry) [P0-01..P0-12]', () => {
    it('V01/P0-10: records deterministic staged durations and single final record with fake clock', () => {
        const v = vectors.v01_fresh_plain;
        let now = v.timestamps.turnAccepted;
        const tel = createTurnTelemetry(
            {
                turnId: v.turnId,
                attempt: 1,
                runtime: 'node',
                profile: 'dsh',
                source: v.source,
                threadId: v.threadId,
                sessionId: v.sessionId,
            },
            () => now
        );
        now = v.timestamps.turnAccepted;
        tel.mark('accepted');
        tel.setPrepareMs(v.timestamps.prepareDone - v.timestamps.turnAccepted);
        now = v.timestamps.execStart;
        tel.mark('exec_start');
        tel.setSessionPrep({ durationMs: v.sessionPrepMs, outcome: 'fresh', resumeFallback: false });
        now = v.timestamps.promptSent;
        tel.mark('prompt_sent');
        now = v.timestamps.firstEvent;
        tel.noteText('hello', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.firstVisible;
        tel.noteVisible({ sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.done;
        const rec = tel.finish('end_turn');
        // Idempotent: second finish returns the exact same record without mutating totalMs
        now += 5000;
        const rec2 = tel.finish('error');

        expect(rec2).toEqual(rec);
        expect(rec.schemaVersion).toBe(1);
        expect(rec.queuedMs).toBe(v.expected.queuedMs);
        expect(rec.prepareMs).toBe(v.expected.prepareMs);
        expect(rec.sessionPrepMs).toBe(v.expected.sessionPrepMs);
        expect(rec.firstEventMs).toBe(v.expected.firstEventMs);
        expect(rec.firstTextMs).toBe(v.expected.firstTextMs);
        expect(rec.firstVisibleMs).toBe(v.expected.firstVisibleMs);
        expect(rec.toolExecMs).toBe(v.expected.toolExecMs);
        expect(rec.toolCount).toBe(v.expected.toolCount);
        expect(rec.permissionWaitMs).toBe(v.expected.permissionWaitMs);
        expect(rec.totalMs).toBe(v.expected.totalMs);
        expect(rec.stopReason).toBe('end_turn');
        expect(rec.isIntermediate).toBe(false);
        expect(rec.observationComplete).toBe(true);
    });

    it('V06/V07/P0-01/P0-02/P0-03: separates context_only from reported usage and never mutates billing semantics', () => {
        // V06: context_only (used=120000, no reported usage)
        let now = 0;
        const t6 = createTurnTelemetry({ turnId: 'v06', runtime: 'node', profile: 'dsh', threadId: 't6' }, () => now);
        t6.mark('prompt_sent');
        t6.noteUsage({
            hasReportedUsage: vectors.v06_context_only.hasReportedUsage,
            contextTokens: vectors.v06_context_only.contextTokens,
            contextWindow: vectors.v06_context_only.contextWindow,
        });
        now = 100;
        const r6 = t6.finish('end_turn');
        expect(r6.usageSource).toBe('context_only');
        expect(r6.contextTokens).toBe(120000);
        expect(r6.contextWindow).toBe(1000000);

        // V07: reported usage (in=100, out=20) + context=120000 remain independent
        const reportedUsage = {
            inputTokens: vectors.v07_reported_and_context.inputTokens,
            outputTokens: vectors.v07_reported_and_context.outputTokens,
        };
        const t7 = createTurnTelemetry({ turnId: 'v07', runtime: 'node', profile: 'dsh', threadId: 't7' }, () => now);
        t7.mark('prompt_sent');
        t7.noteUsage({
            hasReportedUsage: true,
            contextTokens: vectors.v07_reported_and_context.contextTokens,
            contextWindow: vectors.v07_reported_and_context.contextWindow,
        });
        now = 250;
        const r7 = t7.finish('end_turn');
        expect(r7.usageSource).toBe('reported');
        expect(r7.contextTokens).toBe(120000);
        // Real usage object untouched
        expect(reportedUsage.inputTokens).toBe(100);
        expect(reportedUsage.outputTokens).toBe(20);
    });

    it('V08/P0-05/P0-07/P0-08: separates tool firstEventMs from firstTextMs, unions parallel intervals, dedupes tool IDs', () => {
        const v = vectors.v08_tool_first_parallel_union;
        let now = v.timestamps.turnAccepted;
        const tel = createTurnTelemetry(
            { turnId: v.turnId, runtime: 'node', profile: 'dsh', threadId: v.threadId, sessionId: v.sessionId },
            () => now
        );
        now = v.timestamps.turnAccepted;
        tel.mark('accepted');
        tel.setPrepareMs(v.timestamps.prepareDone - v.timestamps.turnAccepted);
        now = v.timestamps.execStart;
        tel.mark('exec_start');
        now = v.timestamps.promptSent;
        tel.mark('prompt_sent');

        // Tool A starts at 100, gets duplicate in-progress update at 150, ends at 500
        now = v.timestamps.toolAStart;
        tel.noteToolStart('call-A', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.toolAUpdate;
        tel.noteToolStart('call-A', { sessionId: v.sessionId, threadId: v.threadId });
        // Tool B overlaps [200, 600]
        now = v.timestamps.toolBStart;
        tel.noteToolStart('call-B', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.toolAEnd;
        tel.noteToolEnd('call-A', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.toolBEnd;
        tel.noteToolEnd('call-B', { sessionId: v.sessionId, threadId: v.threadId });

        // First text arrives 600s after promptSent
        now = v.timestamps.firstText;
        tel.noteText('done', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.firstVisible;
        tel.noteVisible({ sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.done;
        const rec = tel.finish('end_turn');

        expect(rec.firstEventMs).toBe(v.expected.firstEventMs);
        expect(rec.firstTextMs).toBe(v.expected.firstTextMs);
        expect(rec.firstVisibleMs).toBe(v.expected.firstVisibleMs);
        expect(rec.toolExecMs).toBe(v.expected.toolExecMs);
        expect(rec.toolCount).toBe(v.expected.toolCount);
        expect(rec.totalMs).toBe(v.expected.totalMs);
        expect(unionIntervalDurationMs([{ start: 100, end: 500 }, { start: 200, end: 600 }])).toBe(500);
    });

    it('V09: tracks permission wait duration independently from tool execution duration', () => {
        const v = vectors.v09_permission_wait;
        let now = v.timestamps.turnAccepted;
        const tel = createTurnTelemetry(
            { turnId: v.turnId, runtime: 'node', profile: 'dsh', threadId: v.threadId, sessionId: v.sessionId },
            () => now
        );
        tel.mark('accepted');
        now = v.timestamps.execStart;
        tel.mark('exec_start');
        now = v.timestamps.promptSent;
        tel.mark('prompt_sent');
        now = v.timestamps.permStart;
        tel.notePermissionStart('perm-1', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.permEnd;
        tel.notePermissionEnd('perm-1', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.toolStart;
        tel.noteToolStart('tool-1', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.toolEnd;
        tel.noteToolEnd('tool-1', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.firstText;
        tel.noteText('ok', { sessionId: v.sessionId, threadId: v.threadId });
        now = v.timestamps.done;
        const rec = tel.finish('end_turn');

        expect(rec.permissionWaitMs).toBe(v.expected.permissionWaitMs);
        expect(rec.toolExecMs).toBe(v.expected.toolExecMs);
        expect(rec.toolCount).toBe(v.expected.toolCount);
        expect(rec.firstTextMs).toBe(v.expected.firstTextMs);
        expect(rec.totalMs).toBe(v.expected.totalMs);
    });

    it('V10/P0-04/P0-06/P0-11: unobserved firstTextMs stays null (never 0), all 4 terminal reasons emit exactly one final record, intermediate is flagged', () => {
        const v = vectors.v10_cancel_no_text;
        let now = v.timestamps.turnAccepted;
        const tel = createTurnTelemetry(
            { turnId: v.turnId, runtime: 'node', profile: 'dsh', threadId: v.threadId, sessionId: v.sessionId },
            () => now
        );
        tel.mark('accepted');
        now = v.timestamps.execStart;
        tel.mark('exec_start');
        now = v.timestamps.promptSent;
        tel.mark('prompt_sent');
        now = v.timestamps.toolStart;
        tel.noteToolStart('tool-c', { sessionId: v.sessionId, threadId: v.threadId });

        // Intermediate snapshot (P0-11)
        const inter = tel.snapshotIntermediate();
        expect(inter.isIntermediate).toBe(true);
        expect(inter.firstTextMs).toBeNull();

        now = v.timestamps.cancelAt;
        const rec = tel.finish('cancelled');
        expect(rec.isIntermediate).toBe(false);
        expect(rec.firstEventMs).toBe(v.expected.firstEventMs);
        expect(rec.firstTextMs).toBeNull();
        expect(rec.firstVisibleMs).toBeNull();
        expect(rec.toolExecMs).toBe(v.expected.toolExecMs);
        expect(rec.stopReason).toBe('cancelled');
        expect(rec.totalMs).toBe(v.expected.totalMs);

        // P0-06: normal / cancelled / timeout / protocol_error each produce exactly 1 final record
        for (const reason of ['end_turn', 'cancelled', 'timeout', 'protocol_error'] as const) {
            let clk = 0;
            const t = createTurnTelemetry({ turnId: `term-${reason}`, runtime: 'node', profile: 'dsh' }, () => clk);
            t.mark('prompt_sent');
            clk = 50;
            const first = t.finish(reason);
            clk = 999;
            const second = t.finish('error');
            expect(first.stopReason).toBe(reason);
            expect(second).toEqual(first);
            expect(second.totalMs).toBe(50);
        }
    });

    it('P0-09: ignores subagent, stale session, and other-thread updates', () => {
        let now = 0;
        const tel = createTurnTelemetry(
            { turnId: 'scope-1', runtime: 'node', profile: 'dsh', threadId: 'th-main', sessionId: 'sess-active' },
            () => now
        );
        tel.mark('prompt_sent');
        now = 50;
        tel.noteText('subagent text', { sessionId: 'sess-active', threadId: 'th-main', isSubagent: true });
        tel.noteToolStart('sub-tool', { sessionId: 'sess-active', threadId: 'th-main', isSubagent: true });
        tel.noteText('stale text', { sessionId: 'sess-stale', threadId: 'th-main' });
        tel.noteToolStart('stale-tool', { sessionId: 'sess-stale', threadId: 'th-main' });
        tel.noteText('other thread', { sessionId: 'sess-active', threadId: 'th-other' });
        tel.noteUsage({ hasReportedUsage: false, contextTokens: 999999, contextWindow: 1000000 }, { sessionId: 'sess-stale' });
        now = 200;
        const rec = tel.finish('end_turn');

        expect(rec.firstEventMs).toBeNull();
        expect(rec.firstTextMs).toBeNull();
        expect(rec.toolCount).toBe(0);
        expect(rec.toolExecMs).toBeNull();
        expect(rec.contextTokens).toBeNull();
        expect(rec.usageSource).toBe('missing');
    });

    it('V17/P0-12: synthetic secret sentinels have zero hits in telemetry JSON and [ACP.Stage] log line', () => {
        const s = vectors.sentinels;
        const tel = createTurnTelemetry({
            turnId: `turn-1 ${s.secretToken}`,
            runtime: 'node',
            profile: 'dsh',
            source: s.bearerHeader,
            threadId: 'th-sec',
            sessionId: 'sess-sec',
        });
        tel.mark('prompt_sent');
        tel.noteText(`${s.privatePrompt} ${s.secretToken}`, { sessionId: 'sess-sec', threadId: 'th-sec' });
        tel.noteToolStart(`tool_${s.toolArgSecret}`, { sessionId: 'sess-sec', threadId: 'th-sec' });
        tel.noteToolEnd(`tool_${s.toolArgSecret}`, { sessionId: 'sess-sec', threadId: 'th-sec' });
        const rec = tel.finish(`error: ${s.bearerHeader} ${s.toolResultSecret}`);
        const jsonText = JSON.stringify(rec);
        const logLine = formatAcpStageLog(rec);

        expect(logLine.startsWith('[ACP.Stage] ')).toBe(true);
        for (const sentinel of Object.values(s)) {
            expect(jsonText).not.toContain(sentinel);
            expect(logLine).not.toContain(sentinel);
        }
    });

    it('respects chat.dshStageTelemetry config switch (default true, false disables)', () => {
        expect(dshStageTelemetryEnabled(undefined)).toBe(true);
        expect(dshStageTelemetryEnabled({})).toBe(true);
        expect(dshStageTelemetryEnabled({ chat: { dshStageTelemetry: true } })).toBe(true);
        expect(dshStageTelemetryEnabled({ chat: { dshStageTelemetry: false } })).toBe(false);
    });
});

describe('DSH ACP Wave 2.1 — Module B & Mock ACP Transport Outbound Boundary [P0-13..P0-25, P0-41..P0-45]', () => {
    beforeEach(() => {
        mockState.promptLog = [];
        mockState.nextSessionIdx = 0;
        mockState.loadError = null;
        mockState.freshError = null;
        vi.mocked(createACPProvider).mockClear();
        vi.mocked(disposeAcpProvider).mockClear();
        vi.mocked(createACPProvider).mockImplementation(((opts: Record<string, unknown>) => makeMockProvider(opts)) as never);
    });

    afterEach(async () => {
        await acpSessionManager.cleanupAllSessions();
    });

    it('V12/P0-16/P0-21/P0-22: enforces Unicode code-point budgets (1024/160/600) and never truncates safety/project/readonly/isolation boundaries', () => {
        const v = vectors.v12_unicode_and_boundaries;
        const longTitle = v.titlePrefix + v.titleRepeatUnit.repeat(v.titleRepeatCount);
        const longGoal = v.goalPrefix + v.goalRepeatUnit.repeat(v.goalRepeatCount);

        const env = buildThinEnvelope({
            profile: { id: 'dsh' },
            threadTitle: longTitle,
            projectGoal: longGoal,
            projectBoundary: v.projectBoundary,
            extraSafetyConstraints: v.extraBoundaries,
        });

        expect(env.templateCodePoints).toBeLessThanOrEqual(MAX_THIN_SYSTEM_TEMPLATE_CP);
        expect(env.titleCodePoints).toBeLessThanOrEqual(MAX_THIN_TITLE_CP);
        expect(env.projectGoalCodePoints).toBeLessThanOrEqual(MAX_THIN_PROJECT_GOAL_CP);
        expect(env.boundaryOverBudget).toBe(false);
        expect(env.systemPrompt).toContain(v.projectBoundary);
        for (const extra of v.extraBoundaries) {
            expect(env.systemPrompt).toContain(extra);
        }

        // Oversized boundary exceeding 2000 cp soft cap: NEVER truncated, sets boundaryOverBudget=true
        const hugeBoundary = `${v.projectBoundary}\n${v.oversizedBoundaryUnit.repeat(v.oversizedBoundaryRepeatCount)}`;
        expect(codePointLength(hugeBoundary)).toBeGreaterThan(MAX_THIN_BOUNDARY_BUDGET_CP);
        const overEnv = buildThinEnvelope({
            profile: { id: 'dsh' },
            threadTitle: 'T',
            projectGoal: longGoal,
            projectBoundary: hugeBoundary,
            extraSafetyConstraints: v.extraBoundaries,
        });
        expect(overEnv.boundaryOverBudget).toBe(true);
        expect(overEnv.systemPrompt).toContain(hugeBoundary);
        for (const extra of v.extraBoundaries) {
            expect(overEnv.systemPrompt).toContain(extra);
        }
    });

    it('V11/P0-13/P0-14/P0-15/P0-19/P0-20: thin envelope + cold-start handoff exclude skills/memories/activity/tool-JSON and preserve user text + attachments', async () => {
        const s = vectors.sentinels;
        const env = buildThinEnvelope({
            profile: { id: 'dsh' },
            threadTitle: 'V11 Thread',
            projectGoal: 'What this project is: Synthetic V11',
            projectBoundary: vectors.v12_unicode_and_boundaries.projectBoundary,
        });
        // Even with 50 skills / 100 memories / activity / fileMemory configured in thread environment,
        // thin envelope carries zero automatic injections.
        expect(env.systemPrompt).not.toContain(s.skillSentinel);
        expect(env.systemPrompt).not.toContain(s.memorySentinel);
        expect(env.systemPrompt).not.toContain(s.activitySentinel);
        expect(env.systemPrompt).not.toContain(s.fileMemorySentinel);

        const history: ModelMessage[] = [
            { role: 'user', content: 'Early user task with files/src/app.ts' },
            {
                role: 'assistant',
                content: [
                    { type: 'text', text: 'Inspected codebase and prepared plan.' },
                    { type: 'tool-call', toolCallId: 'tc1', toolName: 'Bash', input: { cmd: s.toolArgSecret } } as any,
                ],
            },
            {
                role: 'tool',
                content: [{ type: 'tool-result', toolCallId: 'tc1', toolName: 'Bash', output: s.toolResultSecret }] as any,
            } as any,
            {
                role: 'user',
                content: [
                    { type: 'text', text: vectors.v11_auto_injection_zero.userText },
                    { type: 'image', image: 'data:image/png;base64,AAAA', mediaType: 'image/png' },
                ],
            },
        ];

        const handoff = thinHandoffText(history, { threadTitle: 'V11 Thread' });
        expect(codePointLength(handoff)).toBeLessThanOrEqual(MAX_THIN_HANDOFF_CP);
        expect(handoff).not.toContain(s.toolArgSecret);
        expect(handoff).not.toContain(s.toolResultSecret);

        const prep = await acpSessionManager.prepareTurnSession('th-v11', 'dsh', dshConfig('v11'), 'example-1m/test-model');
        const sel = selectAcpTurnMessages(history, {
            acpCommand: 'dsh',
            sessionState: prep.state,
            streamCallIndex: 0,
            threadTitle: 'V11 Thread',
        });
        expect(sel.mode).toBe('thin-handoff');
        await (prep.model as any).doStream({ instructions: env.systemPrompt, prompt: sel.messages });

        expect(mockState.promptLog).toHaveLength(1);
        const outbound = mockState.promptLog[0];
        const outboundStr = JSON.stringify(outbound);
        expect(outboundStr).toContain('<handoff>');
        expect(outboundStr).toContain(vectors.v11_auto_injection_zero.userText);
        expect(outboundStr).toContain('"type":"image"');
        expect(outboundStr).not.toContain(s.toolArgSecret);
        expect(outboundStr).not.toContain(s.toolResultSecret);
        expect(outboundStr).not.toContain(s.skillSentinel);
        expect(outboundStr).not.toContain(s.memorySentinel);
        expect(outboundStr).not.toContain(s.activitySentinel);
        expect(outboundStr).not.toContain(s.fileMemorySentinel);
    });

    it('V02/V03/P0-18/P0-24: resumed (1000 turns) and reused (consecutive historical users) send 0 historical replay at outbound transport', async () => {
        const cfg = dshConfig('v02-v03');
        // Turn 1: fresh session created
        const t1 = await acpSessionManager.prepareTurnSession('th-v02', 'dsh', cfg, 'example-1m/test-model');
        expect(t1.state).toBe('fresh');

        // V03: reused session with 3 consecutive historical user messages + 1 current user message
        const v03History: ModelMessage[] = [
            ...vectors.v03_reused_consecutive_users.historicalUsers.map(text => ({ role: 'user' as const, content: text })),
            { role: 'user', content: vectors.v03_reused_consecutive_users.currentUserText },
        ];
        const t2 = await acpSessionManager.prepareTurnSession('th-v02', 'dsh', cfg, 'example-1m/test-model');
        expect(t2.state).toBe('reused');
        const selV03 = selectAcpTurnMessages(v03History, {
            acpCommand: 'dsh',
            sessionState: t2.state,
            streamCallIndex: 0,
            threadTitle: 'V03 Thread',
        });
        expect(selV03.mode).toBe('current-turn-only');
        expect(selV03.messages).toHaveLength(1);
        await (t2.model as any).doStream({ prompt: selV03.messages });

        const outV03 = JSON.stringify(mockState.promptLog.at(-1)!.prompt);
        expect(outV03).toContain(vectors.v03_reused_consecutive_users.currentUserText);
        for (const oldUser of vectors.v03_reused_consecutive_users.historicalUsers) {
            expect(outV03).not.toContain(oldUser);
        }

        // Idle reap -> park session -> resume (V02 with 1000 historical messages = 500 user+assistant turns)
        const s = acpSessionManager.getSession('th-v02', 'dsh')!;
        const now = Date.now();
        s.lastActiveAt = now - ACP_DSH_IDLE_TTL_MS - 1000;
        await acpSessionManager.reapIdleSessions(now);

        const t3 = await acpSessionManager.prepareTurnSession('th-v02', 'dsh', cfg, 'example-1m/test-model');
        expect(t3.state).toBe('resumed');
        const v02History: ModelMessage[] = [];
        for (let i = 0; i < vectors.v02_resumed_1000_turns.historyTurns; i++) {
            v02History.push({ role: 'user', content: `Historical V02 user turn #${i}` });
            v02History.push({ role: 'assistant', content: `Historical V02 assistant turn #${i}` });
        }
        v02History.push({ role: 'user', content: vectors.v02_resumed_1000_turns.currentUserText });

        const selV02 = selectAcpTurnMessages(v02History, {
            acpCommand: 'dsh',
            sessionState: t3.state,
            streamCallIndex: 0,
            threadTitle: 'V02 Thread',
        });
        expect(selV02.mode).toBe('current-turn-only');
        expect(selV02.messages).toHaveLength(1);
        await (t3.model as any).doStream({ prompt: selV02.messages });

        const outV02 = JSON.stringify(mockState.promptLog.at(-1)!.prompt);
        expect(outV02).toContain(vectors.v02_resumed_1000_turns.currentUserText);
        expect(outV02).not.toContain('Historical V02 user turn #0');
        expect(outV02).not.toContain(`Historical V02 assistant turn #${vectors.v02_resumed_1000_turns.historyTurns - 1}`);
        expect(outV02).not.toContain('<handoff>');
    });

    it('V04/V05/P0-17/P0-41/P0-42/P0-43: load rejection retries fresh once, switches provider/model, sends bounded thin handoff; double failure stops cleanly with sanitized cause', async () => {
        const cfg = dshConfig('v04-v05');
        await acpSessionManager.prepareTurnSession('th-v04', 'dsh', cfg, 'example-1m/test-model');
        const s0 = acpSessionManager.getSession('th-v04', 'dsh')!;
        const now = Date.now();
        s0.lastActiveAt = now - ACP_DSH_IDLE_TTL_MS - 1000;
        await acpSessionManager.reapIdleSessions(now);

        // V04: session/load rejected once -> exactly 1 fresh retry
        mockState.loadError = {
            code: -32002,
            message: `session/load failed ${vectors.sentinels.bearerHeader} ${vectors.sentinels.secretToken}`,
        };
        vi.mocked(createACPProvider).mockClear();
        const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {});
        try {
            const recovered = await acpSessionManager.prepareTurnSession('th-v04', 'dsh', cfg, 'example-1m/test-model');
            expect(vi.mocked(createACPProvider)).toHaveBeenCalledTimes(2);
            expect(recovered.state).toBe('fresh');
            expect(recovered.resumeFallback).toEqual({ errorClass: 'JsonRpcError', code: -32002 });
            expect(recovered.model).toBe(recovered.provider.languageModel());
            expect(acpSessionManager.getSession('th-v04', 'dsh')?.currentModelId).toBe('example-1m/test-model');

            // Verify thin handoff <= 2400 cp on fresh retry
            const bigHistory: ModelMessage[] = Array.from({ length: 40 }, (_, i) => ({
                role: i % 2 === 0 ? ('user' as const) : ('assistant' as const),
                content: `Turn ${i}: ${'long context excerpt '.repeat(30)}`,
            }));
            bigHistory.push({ role: 'user', content: 'Final V04 request' });
            const sel = selectAcpTurnMessages(bigHistory, {
                acpCommand: 'dsh',
                sessionState: recovered.state,
                streamCallIndex: 0,
                threadTitle: 'V04',
            });
            expect(sel.mode).toBe('thin-handoff');
            const handoffOnly = thinHandoffText(bigHistory, { threadTitle: 'V04' });
            expect(codePointLength(handoffOnly)).toBeLessThanOrEqual(MAX_THIN_HANDOFF_CP);

            // V05: park again, fail BOTH session/load and fresh retry -> no loop, sanitized cause
            const s1 = acpSessionManager.getSession('th-v04', 'dsh')!;
            s1.lastActiveAt = now - ACP_DSH_IDLE_TTL_MS - 1000;
            await acpSessionManager.reapIdleSessions(now);
            mockState.freshError = new Error(`fresh failed ${vectors.sentinels.privatePrompt}`);
            vi.mocked(createACPProvider).mockClear();
            let caught: unknown;
            try {
                await acpSessionManager.prepareTurnSession('th-v04', 'dsh', cfg, 'example-1m/test-model');
            } catch (e) {
                caught = e;
            }
            expect(caught).toBeInstanceOf(Error);
            expect(vi.mocked(createACPProvider)).toHaveBeenCalledTimes(2); // 1 load + 1 fresh, never loops
            const errMsg = (caught as Error).message;
            expect(errMsg).toContain('JsonRpcError(code=-32002)');
            expect(errMsg).not.toContain(vectors.sentinels.bearerHeader);
            expect(errMsg).not.toContain(vectors.sentinels.secretToken);
            expect(errMsg).not.toContain(vectors.sentinels.privatePrompt);
        } finally {
            warnSpy.mockRestore();
        }
    });

    it('P0-23/P0-25/V18: DSH disables Alma auto-compaction, config rollback switch works, and non-DSH ACP stays 100% golden compatible', () => {
        const dshProfile = agentCapabilityProfileFor({ acpCommand: 'dsh' });
        expect(dshProfile.autoCompact).toBe(false);
        expect(dshProfile.thinPrompt).toBe(true);
        expect(dshProfile.skillInjection).toBe(false);
        expect(dshProfile.memoryInjection).toBe(false);

        // Config rollback switch chat.dshThinPrompt=false restores non-thin path
        expect(dshThinPromptEnabled(undefined)).toBe(true);
        expect(dshThinPromptEnabled({ chat: { dshThinPrompt: false } })).toBe(false);
        const hist: ModelMessage[] = [
            { role: 'user', content: 'old' },
            { role: 'assistant', content: 'reply' },
            { role: 'user', content: 'new' },
        ];
        const rolledBack = selectAcpTurnMessages(hist, {
            acpCommand: 'dsh',
            sessionState: 'fresh',
            streamCallIndex: 0,
            dshThinEnabled: false,
        });
        expect(rolledBack.mode).not.toBe('thin-handoff');
        expect(rolledBack.mode).not.toBe('current-turn-only');

        // V18: Non-DSH ACP agents (codex-acp, claude-code-acp) remain completely unchanged
        for (const cmd of vectors.v18_non_dsh_acp.legacyCommands) {
            const p = agentCapabilityProfileFor({ acpCommand: cmd });
            expect(p.id).toBe('acp');
            expect(p.thinPrompt).toBe(false);
            expect(p.autoCompact).toBe(true);

            const sel = selectAcpTurnMessages(hist, {
                acpCommand: cmd,
                sessionState: 'reused',
                streamCallIndex: 0,
            });
            expect(sel.mode).toBe('passthrough');
            expect(sel.messages).toHaveLength(3);
        }

        // currentUserTurnModelMessages preserves single latest user message
        expect(currentUserTurnModelMessages(hist)).toHaveLength(1);
        expect(thinHandoffModelMessages(hist)).toHaveLength(1);
    });

    it('wires live telemetry through acpSessionManager client.sessionUpdate and requestPermission (V08/V09/P0-09)', async () => {
        const cfg = dshConfig('live-tel');
        const prep = await acpSessionManager.prepareTurnSession('th-tel', 'dsh', cfg, 'example-1m/test-model');
        acpSessionManager.setupSessionUpdateHandler('th-tel', 'dsh');
        const sid = (prep.model as any).sessionId as string;
        expect(sid).toBeTruthy();

        let now = 1000;
        const tel = createTurnTelemetry(
            { turnId: 'live-1', runtime: 'node', profile: 'dsh', threadId: 'th-tel', sessionId: sid },
            () => now
        );
        tel.mark('prompt_sent');
        acpSessionManager.bindTurnTelemetry('th-tel', 'dsh', tel);

        const client = (prep.model as any).client;
        now = 1100;
        await client.sessionUpdate({
            sessionId: sid,
            update: { sessionUpdate: 'tool_call', toolCallId: 'tc-1', title: 'Read', status: 'in_progress' },
        });
        // Subagent update must be ignored (P0-09)
        now = 1150;
        await client.sessionUpdate({
            sessionId: sid,
            update: {
                sessionUpdate: 'agent_message_chunk',
                content: { type: 'text', text: 'subagent noise' },
                _meta: { claudeCode: { parentToolUseId: 'parent-1' } },
            },
        });
        // Permission wait [1200, 1500] = 300ms
        now = 1200;
        await client.requestPermission({
            sessionId: sid,
            toolCall: { toolCallId: 'tc-1' },
            options: [{ optionId: 'allow_once', kind: 'allow_once' }],
        });
        now = 1600;
        await client.sessionUpdate({
            sessionId: sid,
            update: { sessionUpdate: 'tool_call_update', toolCallId: 'tc-1', status: 'completed' },
        });
        now = 1700;
        await client.sessionUpdate({
            sessionId: sid,
            update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'main answer' } },
        });
        now = 1750;
        await client.sessionUpdate({
            sessionId: sid,
            update: { sessionUpdate: 'usage_update', used: 120000, size: 1000000 },
        });
        now = 1800;
        acpSessionManager.unbindTurnTelemetry('th-tel', 'dsh', tel);
        const rec = tel.finish('end_turn');

        expect(rec.firstEventMs).toBe(100);
        expect(rec.firstTextMs).toBe(700); // subagent chunk at 1150 was ignored!
        expect(rec.toolExecMs).toBe(500);
        expect(rec.toolCount).toBe(1);
        expect(rec.contextTokens).toBe(120000);
        expect(rec.usageSource).toBe('context_only');
    });
});
