/**
 * Main-process dispatcher for interactive AskUserQuestion cards.
 *
 * Mirrors `tool-approval.ts`: the main process asks the renderer to show a
 * question card and awaits the user's answers over IPC. Unlike tool approval
 * (a single boolean serialized through one queue), questions are keyed by
 * requestId and can be pending concurrently (e.g. a subagent and the main agent
 * both asking, in different threads).
 *
 * IPC channels:
 *   - `user-question-dialog-show`      main → renderer (present the card)
 *   - `user-question-dialog-respond`   renderer → main (submit / decline / cancel)
 *   - `user-question-dialog-resolved`  main → renderer (dismiss on all windows)
 */
import { BrowserWindow, ipcMain } from './headless/electron-shim';
import { channelMappingService } from './channels/channel-mapping';
import { isChannelSource } from './channels/silent-reply';
import { databaseService } from './database-sqlite';
import { beginUserWait } from './user-wait';
import type { AskUserQuestionAnswer, AskUserQuestionItem, AskUserQuestionSource } from './acp-ask-user-question';

export type UserQuestionAction = 'accept' | 'decline' | 'cancel';
export type UserQuestionReason = 'answered' | 'declined' | 'cancelled' | 'timeout' | 'no-window';

export interface UserQuestionRequestInput {
    source: AskUserQuestionSource;
    questions: AskUserQuestionItem[];
    threadId?: string;
    metadata?: Record<string, unknown>;
    timeoutMs?: number;
    /** When aborted (e.g. the agent turn is cancelled), the pending card is dismissed as cancelled. */
    signal?: AbortSignal;
}

export interface UserQuestionDialogRequest {
    requestId: string;
    source: AskUserQuestionSource;
    questions: AskUserQuestionItem[];
    threadId?: string;
    metadata?: Record<string, unknown>;
}

export interface UserQuestionDialogResponse {
    action: UserQuestionAction;
    answers?: AskUserQuestionAnswer[];
}

export interface UserQuestionDialogResolution {
    requestId: string;
    action: UserQuestionAction;
    reason: UserQuestionReason;
}

export interface UserQuestionResult {
    requestId: string;
    action: UserQuestionAction;
    answers: AskUserQuestionAnswer[];
    reason: UserQuestionReason;
}

interface PendingQuestion {
    request: UserQuestionDialogRequest;
    resolve: (result: UserQuestionResult) => void;
    timeoutHandle: ReturnType<typeof setTimeout> | null;
    abortCleanup: (() => void) | null;
}

// A question waits as long as an approval does: the user finds it in the inbox
// when they next look. The cap keeps a forgotten card from pinning an agent turn
// open forever. On timeout we decline (user skipped).
const DEFAULT_QUESTION_TIMEOUT_MS = 24 * 60 * 60_000;
const MAX_QUESTION_TIMEOUT_MS = DEFAULT_QUESTION_TIMEOUT_MS;

const pending = new Map<string, PendingQuestion>();
export type UserQuestionEvent = { type: 'show'; request: UserQuestionDialogRequest } | { type: 'resolved'; decision: UserQuestionDialogResolution };
const transportListeners = new Set<(event: UserQuestionEvent) => void>();

export function getPendingUserQuestions(): UserQuestionDialogRequest[] {
    return Array.from(pending.values(), entry => structuredClone(entry.request));
}

export function respondToPendingUserQuestion(requestId: string, response: UserQuestionDialogResponse): boolean {
    const entry = pending.get(requestId);
    if (!entry) return false;
    const normalized = normalizeDialogResponse(response, entry.request.questions.length);
    finalize(requestId, normalized.action, normalized.answers);
    return true;
}

export function subscribeUserQuestions(listener: (event: UserQuestionEvent) => void): () => void {
    transportListeners.add(listener);
    return () => {
        transportListeners.delete(listener);
    };
}

function notifyTransports(event: UserQuestionEvent): void {
    for (const listener of transportListeners) {
        try {
            listener(structuredClone(event));
        } catch (error) {
            console.warn('[UserQuestion] Transport listener failed:', error);
        }
    }
}
let handlerRegistered = false;

// Go mode (go-bridge user-questions): the Go server holds the pending cards and
// serves /api/handoff/user-questions and its WebSocket; a Node turn asks there.
let goServer: { base: string; secret: string } | null = null;

export function useGoServer(base: string, secret: string): void {
    goServer = base && secret ? { base, secret } : null;
}

/** Where the pending questions live when Go holds them (see goToolApprovalBase); null while they are this process's. */
export function goUserQuestionBase(): string | null {
    return goServer?.base ?? null;
}

/** go-bridge(turns): the Go server holds the dispatcher, so a Go turn may run AskUserQuestion itself. */
export function usesGoServer(): boolean {
    return goServer !== null;
}

async function goQuestionPost(body: unknown, signal?: AbortSignal): Promise<unknown> {
    const server = goServer!;
    const res = await fetch(server.base + '/__alma_go/user-questions-node', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret },
        body: JSON.stringify(body),
        signal,
    });
    if (!res.ok) throw new Error(`Go bridge user-questions: HTTP ${res.status}`);
    // The answer follows the spaces written while the card waits.
    const out = JSON.parse(await res.text()) as { value?: unknown; error?: unknown };
    if (out.error !== undefined) throw new Error(String(out.error));
    return out.value;
}

async function requestFromGo(input: UserQuestionRequestInput): Promise<UserQuestionResult> {
    const { signal, ...rest } = input;
    if (signal?.aborted) return { requestId: createRequestId(), action: 'cancel', answers: [], reason: 'cancelled' };
    try {
        return (await goQuestionPost({ op: 'request', input: rest }, signal)) as UserQuestionResult;
    } catch (error) {
        if (signal?.aborted) return { requestId: createRequestId(), action: 'cancel', answers: [], reason: 'cancelled' };
        console.warn('[UserQuestion] Go dispatcher failed:', error);
        return declined('no-window');
    }
}

function createRequestId(): string {
    return `user-question-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

function normalizeTimeoutMs(timeoutMs?: number): number {
    if (typeof timeoutMs !== 'number' || !Number.isFinite(timeoutMs) || timeoutMs <= 0) {
        return DEFAULT_QUESTION_TIMEOUT_MS;
    }
    return Math.min(timeoutMs, MAX_QUESTION_TIMEOUT_MS);
}

function sanitizeAnswers(answers: unknown, questionCount: number): AskUserQuestionAnswer[] {
    const result: AskUserQuestionAnswer[] = Array.from({ length: questionCount }, () => ({ selected: [] }));
    if (!Array.isArray(answers)) return result;
    for (let i = 0; i < questionCount; i++) {
        const raw = answers[i];
        if (!raw || typeof raw !== 'object') continue;
        const record = raw as Record<string, unknown>;
        const selected = Array.isArray(record.selected) ? record.selected.filter((s): s is string => typeof s === 'string') : [];
        const custom = typeof record.custom === 'string' ? record.custom : undefined;
        result[i] = { selected, ...(custom !== undefined ? { custom } : {}) };
    }
    return result;
}

function actionToReason(action: UserQuestionAction): UserQuestionReason {
    switch (action) {
        case 'accept':
            return 'answered';
        case 'decline':
            return 'declined';
        case 'cancel':
        default:
            return 'cancelled';
    }
}

function normalizeDialogResponse(raw: unknown, questionCount: number): { action: UserQuestionAction; answers: AskUserQuestionAnswer[] } {
    if (raw && typeof raw === 'object') {
        const action = (raw as { action?: unknown }).action;
        if (action === 'accept') {
            return { action: 'accept', answers: sanitizeAnswers((raw as { answers?: unknown }).answers, questionCount) };
        }
        if (action === 'decline') {
            return { action: 'decline', answers: [] };
        }
    }
    return { action: 'cancel', answers: [] };
}

function broadcastResolution(resolution: UserQuestionDialogResolution): void {
    notifyTransports({ type: 'resolved', decision: resolution });
    for (const window of BrowserWindow.getAllWindows()) {
        if (window.isDestroyed()) continue;
        try {
            window.webContents.send('user-question-dialog-resolved', resolution);
        } catch (error) {
            console.warn('[UserQuestion] Failed to broadcast resolution:', error);
        }
    }
}

function sendRequestToWindows(request: UserQuestionDialogRequest): boolean {
    const windows = BrowserWindow.getAllWindows().filter(window => !window.isDestroyed());
    let sent = transportListeners.size > 0;
    for (const window of windows) {
        try {
            window.webContents.send('user-question-dialog-show', request);
            sent = true;
        } catch (error) {
            console.warn('[UserQuestion] Failed to send request to window:', error);
        }
    }
    if (pending.has(request.requestId)) notifyTransports({ type: 'show', request });
    return sent;
}

function finalize(requestId: string, action: UserQuestionAction, answers: AskUserQuestionAnswer[], reason?: UserQuestionReason): void {
    const entry = pending.get(requestId);
    if (!entry) return;
    pending.delete(requestId);
    if (entry.timeoutHandle) clearTimeout(entry.timeoutHandle);
    entry.abortCleanup?.();

    const resolvedReason = reason ?? actionToReason(action);
    entry.resolve({ requestId, action, answers, reason: resolvedReason });
    broadcastResolution({ requestId, action, reason: resolvedReason });
}

function ensureHandler(): void {
    if (handlerRegistered) return;
    handlerRegistered = true;
    if (typeof ipcMain?.handle !== 'function') return;

    ipcMain.handle('user-question-dialog-respond', (_event, requestId: string, response: UserQuestionDialogResponse) => {
        return { ok: respondToPendingUserQuestion(requestId, response) };
    });
    ipcMain.handle('user-question-dialog-pending', getPendingUserQuestions);
}

/** Automated threads (channels, cron) have no interactive human to answer — decline. */
function isNonInteractiveThread(threadId?: string): boolean {
    if (!threadId) return false;
    try {
        const thread = databaseService.getThreadById(threadId);
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        if (thread && ((thread.metadata as any)?.isCron || thread.title?.startsWith('⏰ Cron:'))) {
            return true;
        }
        const mapping = channelMappingService.getAnyMappingByThreadId(threadId);
        if (mapping) {
            return mapping.platform === 'telegram' || mapping.platform === 'discord' || mapping.platform === 'feishu' || mapping.platform === 'lark';
        }
    } catch (error) {
        console.warn('[UserQuestion] Failed to inspect thread for interactivity:', error);
    }
    return false;
}

function declined(reason: UserQuestionReason): UserQuestionResult {
    return { requestId: createRequestId(), action: 'decline', answers: [], reason };
}

/**
 * Present a question card to the user and await their answers. Resolves with the
 * collected answers on submit, or a decline/cancel outcome when the user skips,
 * dismisses, times out, or no window is available to render the card.
 */
export async function requestUserQuestion(input: UserQuestionRequestInput): Promise<UserQuestionResult> {
    // The turn's clocks leave out the time the card waits (user-wait.ts).
    const endWait = beginUserWait(input.threadId);
    try {
        return await askUserQuestion(input);
    } finally {
        endWait();
    }
}

async function askUserQuestion(input: UserQuestionRequestInput): Promise<UserQuestionResult> {
    if (goServer) return requestFromGo(input);
    ensureHandler();

    if (input.metadata?.isSubagent === true) {
        // Subagents have no dedicated UI surface; treat as skipped rather than blocking.
        return declined('declined');
    }
    if (isNonInteractiveThread(input.threadId) || isChannelSource(input.metadata?.source as string | undefined)) {
        // A chat's turn on a desktop thread it follows by /continue has nobody at the window either.
        return declined('declined');
    }
    if (!Array.isArray(input.questions) || input.questions.length === 0) {
        return declined('declined');
    }

    const requestId = createRequestId();
    const request: UserQuestionDialogRequest = {
        requestId,
        source: input.source,
        questions: input.questions,
        threadId: input.threadId,
        metadata: input.metadata,
    };

    if (input.signal?.aborted) {
        return { requestId, action: 'cancel', answers: [], reason: 'cancelled' };
    }

    return new Promise<UserQuestionResult>(resolve => {
        const timeoutHandle = setTimeout(() => {
            finalize(requestId, 'decline', [], 'timeout');
        }, normalizeTimeoutMs(input.timeoutMs));
        const onAbort = () => finalize(requestId, 'cancel', [], 'cancelled');
        pending.set(requestId, {
            request,
            resolve,
            timeoutHandle,
            abortCleanup: input.signal ? () => input.signal?.removeEventListener('abort', onAbort) : null,
        });
        input.signal?.addEventListener('abort', onAbort, { once: true });
        if (input.signal?.aborted) onAbort();
        // The headless server has no windows: a connected phone answers, and
        // with no client at all the question is declined at once.
        else if (!sendRequestToWindows(request)) finalize(requestId, 'decline', [], 'no-window');
    });
}

/** Cancel any pending question for a thread (e.g. when its ACP session is torn down). */
export function cancelPendingQuestionsForThread(threadId: string): void {
    if (goServer) {
        goQuestionPost({ op: 'cancel-thread', threadId }).catch(error => console.warn('[UserQuestion] Go cancel-thread failed:', error));
        return;
    }
    for (const [requestId, entry] of pending) {
        if (entry.request.threadId === threadId) {
            finalize(requestId, 'cancel', [], 'cancelled');
        }
    }
}
