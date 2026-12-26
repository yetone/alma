import { randomUuid, sleep } from './Bytes';
import { AlmaAPI, ContextUsage, TurnMark } from './AlmaAPI';
import { DeltaAccumulator, GapResync, MessageDelta, MissedTurn } from './DeltaAccumulator';
import { APIError, RelayError, errorMessage } from './Errors';
import { J } from './Json';
import {
  ChatMessage,
  ChatThread,
  Cite,
  MessageReaction,
  MessageRole,
  ModelInfo,
  OutgoingFile,
  ReplyTo,
  VoiceNote
} from './Models';
import { ThreadLedger } from './ThreadLedger';
import { SendOutbox, SendSettle, SendSettleDecision, StreamPacer, RetryStatus, RetryParseResult } from './Support';
import { GenerateRequest, ThreadEvent, ThreadSocket } from './ThreadSocket';
import { VoiceNoteFiles } from './VoiceNotes';

export interface ThreadHost {
  notify(): void;
  pairingIdNow(): string | null;
  apiNow(): AlmaAPI | null;
  socketNow(): ThreadSocket | null;
  selectedModelNow(): string | null;
  modelsNow(): ModelInfo[];
  effortNow(): string | null;
  fastNow(): boolean | null;
  generatingIdsCurrentNow(): boolean;
  generatingIdsNow(): Set<string>;
  createThreadNow(title: string, workspaceId: string | null, noProject: boolean): Promise<ChatThread>;
  adoptDraftNow(m: ThreadModel, id: string): void;
  openThreadNow(id: string): void;
  threadSummaryNow(id: string): ChatThread | null;
}

export class EditTarget {
  id: string = '';
  text: string = '';
  replyTo: ReplyTo | null = null;

  constructor(id: string, text: string, replyTo: ReplyTo | null) {
    this.id = id;
    this.text = text;
    this.replyTo = replyTo;
  }
}

export class ComposerFile {
  mediaType: string = '';
  dataURL: string = '';
  filename: string = '';

  constructor(mediaType: string, dataURL: string, filename: string) {
    this.mediaType = mediaType;
    this.dataURL = dataURL;
    this.filename = filename;
  }
}

export class Refill {
  text: string = '';
  files: ComposerFile[] = [];
  token: number = 0;

  constructor(text: string, files: ComposerFile[], token: number) {
    this.text = text;
    this.files = files;
    this.token = token;
  }
}

class PendingSend {
  optimisticId: string = '';
  text: string = '';
  files: OutgoingFile[] = [];
  attempt: number = 0;
  replyTo: ReplyTo | null = null;
  voice: VoiceNote | null = null;
  sentOn: SentOn | null = null;
  checks: number = 0;

  constructor(optimisticId: string, text: string, files: OutgoingFile[], attempt: number, replyTo: ReplyTo | null, voice: VoiceNote | null) {
    this.optimisticId = optimisticId;
    this.text = text;
    this.files = files;
    this.attempt = attempt;
    this.replyTo = replyTo;
    this.voice = voice;
  }
}

class SentOn {
  socket: ThreadSocket;
  session: number;
  at: number;

  constructor(socket: ThreadSocket, session: number, at: number) {
    this.socket = socket;
    this.session = session;
    this.at = at;
  }
}

export class QueuedSend {
  id: string = '';
  text: string = '';
  files: OutgoingFile[] = [];

  constructor(id: string, text: string, files: OutgoingFile[]) {
    this.id = id;
    this.text = text;
    this.files = files;
  }
}

export class ThreadModel {
  static readonly tailPage: number = 60;
  static readonly earlierPage: number = 200;
  static readonly staleLoadMs: number = 10000;
  static readonly refreshRetryLimit: number = 3;
  static readonly stopReconcileMs: number = 4000;
  static readonly streamStallMs: number = 25000;
  static readonly maxAutoResends: number = 2;
  static readonly uploadRetryDelays: number[] = [500, 2000];
  static readonly structuralDeltaTypes: Set<string> = new Set<string>(
    ['part_add', 'part_update', 'text_done', 'tool_output_set', 'metadata_update']);

  readonly host: ThreadHost;
  readonly mac: string | null;
  readonly draftId: string | null;

  threadId: string;
  private draftWorkspaceId: string | null = null;
  private draftNoProject: boolean = false;
  private draftTitle: string = ChatThread.untitled;
  startsLead: boolean = false;

  thread: ChatThread | null = null;
  messages: ChatMessage[] = [];
  loaded: boolean = false;
  loadError: string | null = null;
  lastError: string | null = null;
  stoppedUnprocessedSteerCount: number = 0;
  retryStatus: RetryStatus | null = null;
  streamTick: number = 0;
  turnEndTick: number = 0;
  sendTick: number = 0;
  isGenerating: boolean = false;

  editing: EditTarget | null = null;
  replying: ReplyTo | null = null;
  replyFocusToken: number = 0;
  earlierCount: number = 0;
  loadingEarlier: boolean = false;
  prependedCount: number = 0;
  allTurns: TurnMark[] | null = null;
  private turnsKey: string | null = null;
  refill: Refill | null = null;
  branching: boolean = false;
  fromCache: boolean = false;

  compaction: string = '';
  compactionSavedTokens: number = 0;
  compactionError: string | null = null;
  private compactionTimer: number = -1;

  contextUsage: ContextUsage | null = null;

  queued: QueuedSend[] = [];
  private holdQueue: boolean = false;

  private ledger: ThreadLedger = new ThreadLedger();
  private accumulators: Map<string, DeltaAccumulator> = new Map<string, DeltaAccumulator>();
  private earlyDeltas: Map<string, MessageDelta[]> = new Map<string, MessageDelta[]>();
  private gapResync: GapResync = new GapResync();
  private missedTurn: MissedTurn = new MissedTurn();
  private gapResyncTimer: number = -1;
  private dirtyStreamingIds: Set<string> = new Set<string>();
  private lastDeltaFlush: number = 0;
  private deltaFlushTimer: number = -1;
  private activePath: string[] = [];
  private pathKnown: boolean = false;

  private generatingChangedAt: number | null = null;
  private generatingSince: number | null = null;
  private lastStreamActivityAt: number = 0;
  private livenessTimer: number = -1;
  private stopReconcileTimer: number = -1;
  private lastErrorClear: boolean = false;

  private loadGeneration: number = 0;
  private loadStartedAt: number | null = null;
  private loadAskedAt: number | null = null;
  private followUp: boolean = false;
  private freshAt: number | null = null;
  private refreshFailed: boolean = false;
  private refreshRetries: number = 0;
  private refreshTimer: number = -1;
  private creation: Promise<boolean> | null = null;

  private sendsInFlight: number = 0;
  private pendingSend: PendingSend | null = null;
  private unacked: Map<string, PendingSend> = new Map<string, PendingSend>();
  private ackWatches: Map<string, number> = new Map<string, number>();

  constructor(
    host: ThreadHost,
    threadId: string,
    draftId: string | null,
    workspaceId: string | null,
    noProject: boolean,
    title: string,
    lazy: boolean
  ) {
    this.host = host;
    this.mac = host.pairingIdNow();
    this.threadId = threadId;
    this.draftId = draftId;
    this.draftWorkspaceId = workspaceId;
    this.draftNoProject = noProject;
    this.draftTitle = title;
    if (draftId === null) {
      this.thread = this.lookupThread(threadId);
      if (this.thread !== null && this.thread.isGenerating) {
        this.isGenerating = true;
      }
      this.load();
    } else {
      this.loaded = true;
      if (!lazy) {
        const p = this.createOnServer();
        this.creation = p;
      }
    }
  }

  private lookupThread(id: string): ChatThread | null {
    const t = this.host.threadSummaryNow(id);
    return t === null ? null : t.clone();
  }

  private notify(): void {
    this.host.notify();
  }

  private api(): AlmaAPI | null {
    if (this.host.pairingIdNow() !== this.mac) {
      return null;
    }
    return this.host.apiNow();
  }

  private socket(): ThreadSocket | null {
    if (this.host.pairingIdNow() !== this.mac) {
      return null;
    }
    return this.host.socketNow();
  }

  title(): string {
    return this.thread !== null ? this.thread.title : '';
  }

  workspaceId(): string | null {
    if (this.thread !== null && this.thread.workspaceId !== null) {
      return this.thread.workspaceId;
    }
    return this.draftWorkspaceId;
  }

  applyTitle(title: string): void {
    if (this.thread !== null) {
      this.thread.title = title;
      this.notify();
    }
  }

  applyModel(id: string): void {
    if (this.thread !== null) {
      this.thread.model = id;
      this.notify();
    }
  }

  applyEffort(effort: string): void {
    if (this.thread !== null) {
      this.thread.reasoningEffort = effort;
      this.notify();
    }
  }

  applySpeed(speed: string): void {
    if (this.thread !== null) {
      this.thread.fastMode = speed !== 'standard';
      this.thread.ultrafast = speed === 'ultrafast';
      this.notify();
    }
  }

  applyProject(id: string | null): void {
    this.draftWorkspaceId = id;
    this.draftNoProject = id === null;
    if (this.thread !== null) {
      this.thread.workspaceId = id;
    }
    this.notify();
  }

  report(message: string): void {
    this.lastError = message;
    this.notify();
  }

  skillIds(): string[] {
    if (this.thread !== null) {
      return this.thread.skillIds.slice();
    }
    return [];
  }

  needsLoad(): boolean {
    return this.draftId === null && (!this.loaded || this.loadError !== null || this.refreshFailed);
  }

  hasUnsent(): boolean {
    return this.unacked.size > 0 || this.pendingSend !== null;
  }

  hasPendingWork(): boolean {
    return this.isGenerating || this.hasUnsent();
  }

  loadAsked(since: number): boolean {
    return this.loadAskedAt !== null && this.loadAskedAt >= since;
  }

  isFresh(since: number | null): boolean {
    if (since === null) {
      return true;
    }
    return this.freshAt !== null && this.freshAt >= since;
  }

  // MARK: Creation

  private async createOnServer(): Promise<boolean> {
    if (this.host.pairingIdNow() !== this.mac) {
      this.lastError = RelayError.notConnected().message;
      this.notify();
      return false;
    }
    try {
      const asked = this.draftWorkspaceId;
      const t = await this.host.createThreadNow(this.draftTitle, this.draftWorkspaceId, this.draftNoProject);
      this.thread = t;
      const from = this.threadId;
      this.threadId = t.id;
      SendOutbox.rename(from, t.id, this.mac);
      this.takeServerPath(t.activePath);
      this.host.adoptDraftNow(this, t.id);
      if (this.draftWorkspaceId !== asked) {
        this.draftWorkspaceId = asked;
      }
      this.lastError = null;
      this.notify();
      return true;
    } catch (e) {
      this.lastError = errorMessage(e);
      this.notify();
      return false;
    }
  }

  private async ensureCreated(): Promise<boolean> {
    if (this.draftId === null || this.thread !== null) {
      return true;
    }
    if (this.creation !== null) {
      const ok = await this.creation;
      if (ok) {
        return true;
      }
      this.creation = null;
    }
    const p = this.createOnServer();
    this.creation = p;
    const ok = await p;
    if (!ok) {
      this.creation = null;
    }
    return ok;
  }

  // MARK: Generation flag and timers

  private setGenerating(on: boolean): void {
    if (this.isGenerating === on) {
      return;
    }
    this.isGenerating = on;
    this.generatingChangedAt = Date.now();
    if (on) {
      this.generatingSince = this.generatingChangedAt;
      this.armLivenessWatchdog();
    } else {
      this.cancelLiveness();
      this.cancelStopReconcile();
    }
  }

  private cancelLiveness(): void {
    if (this.livenessTimer >= 0) {
      clearTimeout(this.livenessTimer);
      this.livenessTimer = -1;
    }
  }

  private cancelStopReconcile(): void {
    if (this.stopReconcileTimer >= 0) {
      clearTimeout(this.stopReconcileTimer);
      this.stopReconcileTimer = -1;
    }
  }

  private noteStreamActivity(): void {
    this.lastStreamActivityAt = Date.now();
  }

  private armLivenessWatchdog(): void {
    this.noteStreamActivity();
    this.cancelLiveness();
    this.livenessTimer = setTimeout(() => {
      this.livenessTick();
    }, ThreadModel.streamStallMs);
  }

  private livenessTick(): void {
    this.livenessTimer = -1;
    if (!this.isGenerating) {
      return;
    }
    if (Date.now() - this.lastStreamActivityAt >= ThreadModel.streamStallMs) {
      this.lastStreamActivityAt = Date.now();
      this.load();
    }
    this.livenessTimer = setTimeout(() => {
      this.livenessTick();
    }, ThreadModel.streamStallMs);
  }

  // MARK: Loading

  load(): void {
    if (this.draftId !== null && this.thread === null) {
      return;
    }
    this.loadAskedAt = Date.now();
    this.followUp = false;
    this.loadGeneration++;
    const gen = this.loadGeneration;
    this.loadStartedAt = Date.now();
    this.loadRun(gen);
  }

  private async loadRun(gen: number): Promise<void> {
    await this.fetch();
    if (this.loadGeneration !== gen) {
      return;
    }
    this.loadStartedAt = null;
    if (this.followUp) {
      this.followUp = false;
      this.load();
    }
  }

  resync(): void {
    if (this.loadStartedAt !== null && Date.now() - this.loadStartedAt < ThreadModel.staleLoadMs) {
      this.loadAskedAt = Date.now();
      this.followUp = true;
      return;
    }
    this.load();
  }

  private cancelRefreshTimer(): void {
    if (this.refreshTimer >= 0) {
      clearTimeout(this.refreshTimer);
      this.refreshTimer = -1;
    }
  }

  private retryRefresh(): void {
    if (this.refreshRetries >= ThreadModel.refreshRetryLimit) {
      return;
    }
    this.refreshRetries++;
    const delay = Math.pow(2, this.refreshRetries) * 1000;
    this.cancelRefreshTimer();
    this.refreshTimer = setTimeout(() => {
      this.refreshTimer = -1;
      if (this.refreshFailed) {
        this.load();
      }
    }, delay);
  }

  private takeServerPath(serverPath: string[], merged: string[] | null = null): void {
    if (serverPath.length === 0) {
      return;
    }
    this.pathKnown = true;
    this.activePath = merged !== null ? merged : serverPath.slice();
  }

  private mergeLive(m: ChatMessage): void {
    const before = this.messages.length;
    this.ledger.merge(m, this.messages);
    if (this.messages.length === before + 1 && this.pathKnown) {
      this.messages = ThreadLedger.placedByPath(this.messages, this.activePath);
    }
  }

  private async fetch(): Promise<void> {
    const api = this.api();
    if (api === null) {
      return;
    }
    const ticket = this.ledger.beginFetch();
    const requestedAt = ticket.requestedAt;
    try {
      const page = await api.threadPage(this.threadId, ThreadModel.tailPage);
      const t = page.thread;
      this.flushPendingDeltas(true);
      const w = this.ledger.withHeldPrefix(
        this.loaded ? this.messages : [],
        page.messages,
        page.offset,
        t.activePath,
        requestedAt
      );
      const snapshot = w.snapshot;
      const earlier = w.earlier;
      const applied = this.ledger.applyFetch(ticket, this.messages, snapshot, t.activePath, this.activePath);
      if (applied === null) {
        return;
      }
      const merged = applied.messages;
      this.thread = t;
      const serverSays = t.isGenerating || (this.host.generatingIdsCurrentNow() && this.host.generatingIdsNow().has(this.threadId));
      this.messages = merged;
      this.earlierCount = earlier;
      this.takeServerPath(t.activePath, applied.activePath);
      const rawById = new Map<string, ChatMessage>();
      for (const s of snapshot) {
        rawById.set(s.id, s);
      }
      for (const m of merged) {
        const acc = this.accumulators.get(m.id);
        if (acc === undefined) {
          continue;
        }
        const raw = rawById.get(m.id);
        const hadGap = acc.hasGap();
        let hasWatermark = false;
        if (raw !== undefined) {
          const wm = DeltaAccumulator.watermark(raw);
          hasWatermark = wm.epoch !== null || wm.hasSeq;
        }
        if (raw !== undefined && (hadGap || hasWatermark)) {
          acc.reconcile(raw, true);
        } else {
          acc.reconcile(m, this.ledger.snapshotIsCurrent(m.id, requestedAt));
        }
        this.replace(acc.message);
        if (acc.hasGap()) {
          this.scheduleGapResync(m.id);
        } else {
          this.gapResync.reset(m.id);
        }
      }
      for (const m of merged) {
        if (this.accumulators.has(m.id)) {
          continue;
        }
        const early = this.earlyDeltas.get(m.id);
        if (early === undefined) {
          continue;
        }
        this.earlyDeltas.delete(m.id);
        const source = rawById.get(m.id) ?? m;
        const acc = new DeltaAccumulator(source);
        acc.adopt(early, source);
        this.accumulators.set(m.id, acc);
        this.replace(acc.message);
        if (acc.hasGap()) {
          this.scheduleGapResync(m.id);
        } else {
          this.gapResync.reset(m.id);
        }
      }
      if (this.generatingChangedAt !== null && this.generatingChangedAt > requestedAt) {
        // A live event or a send moved the flag while this was in flight.
      } else if (serverSays) {
        this.setGenerating(true);
      } else if (this.isGenerating && !this.ownSendInFlight()) {
        this.endTurnFromSync();
      }
      const firstLoad = !this.loaded;
      this.loaded = true;
      this.fromCache = false;
      this.loadError = null;
      this.freshAt = requestedAt;
      this.refreshFailed = false;
      this.refreshRetries = 0;
      this.cancelRefreshTimer();
      if (firstLoad) {
        this.restoreOutbox(snapshot);
      }
      this.notify();
      await this.settleUnacked(snapshot, requestedAt);
    } catch (e) {
      const status = e instanceof APIError ? e.status : -1;
      if (status === 404) {
        if (this.fromCache && !this.hasPendingWork()) {
          this.fromCache = false;
          this.messages = [];
        }
      }
      if (!this.loaded) {
        this.loadError = errorMessage(e);
      } else if (status !== 404) {
        this.refreshFailed = true;
        this.retryRefresh();
      }
      this.notify();
    }
  }

  async fetchTurns(): Promise<void> {
    if (this.earlierCount <= 0) {
      return;
    }
    const api = this.api();
    if (api === null) {
      return;
    }
    let key = '';
    for (let i = this.messages.length - 1; i >= 0; i--) {
      if (this.messages[i].role === MessageRole.USER) {
        key = this.messages[i].id;
        break;
      }
    }
    if (key === this.turnsKey) {
      return;
    }
    try {
      const turns = await api.threadTurns(this.threadId);
      if (turns !== null) {
        this.allTurns = turns;
        this.turnsKey = key;
        this.notify();
      }
    } catch (e) {
    }
  }

  async loadEarlier(): Promise<number> {
    if (this.earlierCount <= 0 || this.loadingEarlier || this.messages.length === 0) {
      return 0;
    }
    const api = this.api();
    if (api === null) {
      return 0;
    }
    const anchor = this.messages[0].id;
    this.loadingEarlier = true;
    this.notify();
    try {
      const page = await api.threadPage(this.threadId, 0, anchor, ThreadModel.earlierPage);
      if (this.messages.length === 0 || this.messages[0].id !== anchor || page.offset === null) {
        return 0;
      }
      const held = new Set<string>();
      for (const m of this.messages) {
        held.add(m.id);
      }
      const add: ChatMessage[] = [];
      for (const m of page.messages) {
        if (!held.has(m.id) && !this.ledger.isTombstoned(m.id)) {
          add.push(m);
        }
      }
      const next: ChatMessage[] = [];
      for (const m of add) {
        next.push(m);
      }
      for (const m of this.messages) {
        next.push(m);
      }
      this.messages = next;
      this.prependedCount += add.length;
      this.earlierCount = page.offset;
      this.notify();
      return add.length;
    } catch (e) {
      if (e instanceof APIError && e.status === 409) {
        this.load();
      }
      return 0;
    } finally {
      this.loadingEarlier = false;
      this.notify();
    }
  }

  // MARK: Sending

  private ownSendInFlight(): boolean {
    return this.sendsInFlight > 0 || this.unacked.size > 0;
  }

  async send(
    text: string,
    files: OutgoingFile[],
    attempt: number = 0,
    replyTo: ReplyTo | null = null,
    voice: VoiceNote | null = null,
    resendOf: string | null = null
  ): Promise<void> {
    this.sendsInFlight++;
    const replacing = this.editing !== null ? this.editing.id : null;
    const editReply = this.editing !== null ? this.editing.replyTo : null;
    let voiceNote: VoiceNote | null = replacing === null ? voice : null;
    const reply = replacing === null ? replyTo : (replyTo !== null ? replyTo : editReply);
    this.editing = null;
    let optimisticId: string | null = null;
    if (replacing === null) {
      optimisticId = resendOf !== null ? resendOf : 'optimistic-' + String(Date.now());
    }
    const steer = this.isGenerating && replacing === null;
    if (!steer) {
      this.holdQueue = false;
    }
    if (optimisticId !== null) {
      const opt = ChatMessage.optimistic(optimisticId, this.threadId, text, files, reply, voiceNote);
      this.ledger.merge(opt, this.messages);
      SendOutbox.put(this.threadId, optimisticId, text, voiceNote, this.mac);
    }
    this.stoppedUnprocessedSteerCount = 0;
    this.setGenerating(true);
    this.lastError = null;
    this.pendingSend = null;
    this.sendTick++;
    this.notify();

    const fail = (reason: string): void => {
      if (optimisticId !== null) {
        const p = new PendingSend(optimisticId, text, files, attempt, reply, voiceNote);
        this.pendingSend = p;
      }
      if (replacing !== null && this.editing === null) {
        this.editing = new EditTarget(replacing, text, reply);
      }
      if (!steer) {
        this.setGenerating(false);
      }
      this.lastError = reason;
      this.notify();
    };

    const created = await this.ensureCreated();
    if (!created) {
      fail(this.lastError !== null ? this.lastError : "Couldn't create the chat");
      this.sendsInFlight = Math.max(0, this.sendsInFlight - 1);
      return;
    }
    if (voiceNote !== null && voiceNote.localFile() !== null) {
      try {
        voiceNote = await this.uploadVoice(voiceNote);
      } catch (e) {
        if (e instanceof APIError && e.status === 404) {
          if (text.trim().length === 0 && files.length === 0) {
            if (optimisticId !== null) {
              this.removeMessage(optimisticId);
              SendOutbox.remove(this.threadId, optimisticId, this.mac);
            }
            if (!steer) {
              this.setGenerating(false);
            }
            this.lastError = "This computer doesn't support voice messages.";
            this.notify();
            this.sendsInFlight = Math.max(0, this.sendsInFlight - 1);
            return;
          }
          voiceNote = null;
          if (optimisticId !== null && this.hasMessage(optimisticId)) {
            const opt = ChatMessage.optimistic(optimisticId, this.threadId, text, files, reply, null);
            this.ledger.merge(opt, this.messages);
          }
        } else {
          fail("Couldn't send the voice message to your computer: " + errorMessage(e));
          this.sendsInFlight = Math.max(0, this.sendsInFlight - 1);
          return;
        }
      }
    }
    const sent = files.slice();
    if (optimisticId !== null) {
      SendOutbox.put(this.threadId, optimisticId, text, voiceNote, this.mac);
    }
    const socket = this.socket();
    if (socket === null) {
      fail(RelayError.notConnected().message);
      this.sendsInFlight = Math.max(0, this.sendsInFlight - 1);
      return;
    }
    const model = this.thread !== null && this.thread.model !== null ? this.thread.model : this.host.selectedModelNow();
    let effort: string | null = null;
    let fast: boolean | null = null;
    for (const info of this.host.modelsNow()) {
      if (info.id() === model) {
        if (info.reasoning) {
          effort = this.thread !== null && this.thread.reasoningEffort !== null
            ? this.thread.reasoningEffort
            : this.host.effortNow();
        }
        if (info.fast) {
          fast = this.thread !== null && this.thread.fastMode !== null
            ? this.thread.fastMode
            : this.host.fastNow();
        }
        break;
      }
    }
    const req = new GenerateRequest();
    req.threadId = this.threadId;
    req.model = model;
    req.text = text;
    req.files = sent;
    req.optimisticId = optimisticId;
    req.replaceMessageId = replacing;
    req.reasoningEffort = effort;
    req.fastMode = fast;
    req.steer = steer;
    req.replyTo = reply;
    req.voice = voiceNote;
    try {
      const session = await socket.generate(req);
      if (optimisticId !== null) {
        const pending = new PendingSend(optimisticId, text, sent, attempt, reply, voiceNote);
        pending.sentOn = new SentOn(socket, session, Date.now());
        this.unacked.set(optimisticId, pending);
        this.watchAck(optimisticId, SendSettle.watchMs);
      }
      this.notify();
    } catch (e) {
      fail(errorMessage(e));
    } finally {
      this.sendsInFlight = Math.max(0, this.sendsInFlight - 1);
    }
  }

  private acknowledge(optimisticId: string): void {
    SendOutbox.remove(this.threadId, optimisticId, this.mac);
    if (!this.unacked.has(optimisticId)) {
      return;
    }
    this.unacked.delete(optimisticId);
    this.cancelAckWatch(optimisticId);
  }

  private hasMessage(id: string): boolean {
    for (const m of this.messages) {
      if (m.id === id) {
        return true;
      }
    }
    return false;
  }

  private static isTunnelDrop(e: Object | null | undefined): boolean {
    if (e instanceof RelayError) {
      return e.kind === 'notConnected' || e.kind === 'timeout' || e.kind === 'closed' || e.kind === 'unsent';
    }
    if (e instanceof APIError) {
      return false;
    }
    return true;
  }

  private async uploadVoice(v: VoiceNote): Promise<VoiceNote> {
    const api = this.api();
    if (api === null) {
      throw RelayError.notConnected();
    }
    const path = v.localFile();
    const data = path === null ? null : VoiceNoteFiles.read(path);
    if (path === null || data === null || data.length === 0) {
      throw new APIError(0, 'The recording is gone');
    }
    let attempt = 0;
    while (true) {
      try {
        const up = await api.uploadVoiceNote(data, v.mediaType);
        VoiceNoteFiles.seed(up.url, up.mediaType, path);
        return new VoiceNote(up.url, up.mediaType, v.durationMs, v.waveform);
      } catch (e) {
        if (attempt < ThreadModel.uploadRetryDelays.length && ThreadModel.isTunnelDrop(e)) {
          await sleep(ThreadModel.uploadRetryDelays[attempt]);
          attempt++;
        } else if (e instanceof APIError) {
          throw new APIError(e.status, e.message);
        } else if (e instanceof RelayError) {
          throw new RelayError(e.kind, e.message);
        } else {
          throw new Error(errorMessage(e));
        }
      }
    }
  }

  private cancelAckWatch(optimisticId: string): void {
    const timer = this.ackWatches.get(optimisticId);
    if (timer !== undefined) {
      clearTimeout(timer);
      this.ackWatches.delete(optimisticId);
    }
  }

  private watchAck(optimisticId: string, afterMs: number = SendSettle.watchMs): void {
    this.cancelAckWatch(optimisticId);
    const timer = setTimeout(() => {
      this.ackWatches.delete(optimisticId);
      if (this.unacked.has(optimisticId)) {
        this.fetch();
      }
    }, afterMs);
    this.ackWatches.set(optimisticId, timer);
  }

  private restoreOutbox(snapshot: ChatMessage[]): void {
    const landed = new Set<string>();
    for (const s of snapshot) {
      if (s.metadata.optimisticId !== null) {
        landed.add(s.metadata.optimisticId);
      }
    }
    for (const e of SendOutbox.entries(this.threadId, this.mac)) {
      if (landed.has(e.id)) {
        SendOutbox.remove(this.threadId, e.id, this.mac);
        continue;
      }
      if (this.unacked.has(e.id) || (this.pendingSend !== null && this.pendingSend.optimisticId === e.id)) {
        continue;
      }
      let found = false;
      for (const m of this.messages) {
        if (m.id === e.id) {
          found = true;
          break;
        }
      }
      if (found) {
        continue;
      }
      const voice = VoiceNoteFiles.resolveLocal(e.voice);
      if (e.voice !== null && voice === null && e.text.trim().length === 0) {
        SendOutbox.remove(this.threadId, e.id, this.mac);
        continue;
      }
      const opt = ChatMessage.optimistic(e.id, this.threadId, e.text, [], null, voice);
      this.ledger.merge(opt, this.messages);
      this.pendingSend = new PendingSend(e.id, e.text, [], ThreadModel.maxAutoResends, null, voice);
      this.lastError = "Your message didn't reach your computer.";
    }
  }

  private async settleUnacked(snapshot: ChatMessage[], requestedAt: number): Promise<void> {
    if (this.unacked.size === 0) {
      return;
    }
    const landed = new Set<string>();
    for (const s of snapshot) {
      if (s.metadata.optimisticId !== null) {
        landed.add(s.metadata.optimisticId);
      }
    }
    const ids: string[] = [];
    this.unacked.forEach((p: PendingSend, id: string) => {
      ids.push(id);
    });
    for (const id of ids) {
      const p = this.unacked.get(id);
      if (p === undefined) {
        continue;
      }
      let hasBubble = false;
      for (const m of this.messages) {
        if (m.id === id && m.isOptimistic()) {
          hasBubble = true;
          break;
        }
      }
      if (landed.has(id) || !hasBubble) {
        this.acknowledge(id);
        continue;
      }
      let linkUp = false;
      const socket = this.socket();
      if (p.sentOn !== null && socket !== null && p.sentOn.socket === socket) {
        linkUp = socket.carries(p.sentOn.session);
      }
      const writtenAt = p.sentOn !== null ? p.sentOn.at : 0;
      const decision: SendSettleDecision = SendSettle.decide(writtenAt, requestedAt, Date.now(), linkUp, p.checks);
      if (decision.action === SendSettle.keep) {
        continue;
      }
      if (decision.action === SendSettle.recheck) {
        if (linkUp) {
          p.checks++;
        }
        this.watchAck(id, Math.max(100, decision.afterSeconds * 1000));
        continue;
      }
      if (decision.action === SendSettle.stopWatching) {
        this.cancelAckWatch(id);
        continue;
      }
      if (!this.unacked.has(id)) {
        continue;
      }
      this.unacked.delete(id);
      this.cancelAckWatch(id);
      if (p.attempt >= ThreadModel.maxAutoResends) {
        this.pendingSend = p;
        this.setGenerating(false);
        this.lastError = "Your message didn't reach your computer.";
        this.notify();
        continue;
      }
      this.removeMessage(id);
      SendOutbox.remove(this.threadId, id, this.mac);
      await this.send(p.text, p.files, p.attempt + 1, p.replyTo, p.voice, id);
    }
  }

  async retry(assistantMessageId: string): Promise<void> {
    const socket = this.socket();
    if (socket === null) {
      return;
    }
    this.stoppedUnprocessedSteerCount = 0;
    this.setGenerating(true);
    this.lastError = null;
    this.notify();
    const req = new GenerateRequest();
    req.threadId = this.threadId;
    req.model = this.thread !== null && this.thread.model !== null ? this.thread.model : this.host.selectedModelNow();
    req.retryOfMessageId = assistantMessageId;
    try {
      await socket.generate(req);
    } catch (e) {
    }
  }

  async branch(atMessageId: string): Promise<void> {
    const api = this.api();
    if (api === null || this.branching) {
      return;
    }
    this.branching = true;
    this.notify();
    try {
      const t = await api.branchThread(this.threadId, atMessageId);
      this.host.openThreadNow(t.id);
    } catch (e) {
      this.lastError = errorMessage(e);
      this.notify();
    } finally {
      this.branching = false;
      this.notify();
    }
  }

  async retryAfterUser(messageId: string): Promise<void> {
    let at = -1;
    for (let i = 0; i < this.messages.length; i++) {
      if (this.messages[i].id === messageId) {
        at = i;
        break;
      }
    }
    if (at < 0) {
      return;
    }
    let nextId: string | null = null;
    for (let i = at + 1; i < this.messages.length; i++) {
      const m = this.messages[i];
      if (m.role === MessageRole.ASSISTANT && !m.isOptimistic()) {
        nextId = m.id;
        break;
      }
    }
    if (nextId !== null) {
      await this.retry(nextId);
    } else {
      await this.retryLast();
    }
  }

  unsentId(): string | null {
    return this.pendingSend !== null ? this.pendingSend.optimisticId : null;
  }

  editUnsent(): void {
    const p = this.pendingSend;
    if (p === null) {
      return;
    }
    this.discardUnsent();
    if (p.replyTo !== null) {
      this.replying = p.replyTo;
      this.replyFocusToken++;
    }
    const files: ComposerFile[] = [];
    for (const f of p.files) {
      files.push(new ComposerFile(f.mediaType, f.dataURL, f.filename));
    }
    const token = this.refill !== null ? this.refill.token + 1 : 1;
    this.refill = new Refill(p.text, files, token);
    this.notify();
  }

  discardUnsent(): void {
    const p = this.pendingSend;
    if (p === null) {
      return;
    }
    this.pendingSend = null;
    this.lastError = null;
    this.ledger.addTombstone(p.optimisticId);
    this.removeMessage(p.optimisticId);
    SendOutbox.remove(this.threadId, p.optimisticId, this.mac);
    this.notify();
  }

  async retryLast(): Promise<void> {
    this.stoppedUnprocessedSteerCount = 0;
    this.lastError = null;
    if (this.pendingSend !== null) {
      const p = this.pendingSend;
      this.pendingSend = null;
      this.removeMessage(p.optimisticId);
      SendOutbox.remove(this.threadId, p.optimisticId, this.mac);
      await this.send(p.text, p.files, 0, p.replyTo, p.voice, p.optimisticId);
      return;
    }
    if (this.draftId !== null && this.thread === null) {
      await this.ensureCreated();
      return;
    }
    let last: ChatMessage | null = null;
    for (const m of this.messages) {
      if (!m.isOptimistic() && (m.role === MessageRole.USER || m.role === MessageRole.ASSISTANT)) {
        last = m;
      }
    }
    if (last !== null && last.role === MessageRole.USER) {
      await this.regenerateFromEnd();
    } else if (last !== null) {
      await this.retry(last.id);
    }
  }

  async regenerateFromEnd(): Promise<void> {
    const socket = this.socket();
    if (socket === null) {
      return;
    }
    this.stoppedUnprocessedSteerCount = 0;
    this.setGenerating(true);
    this.lastError = null;
    this.notify();
    const req = new GenerateRequest();
    req.threadId = this.threadId;
    req.model = this.thread !== null && this.thread.model !== null ? this.thread.model : this.host.selectedModelNow();
    req.regenerate = true;
    try {
      await socket.generate(req);
    } catch (e) {
    }
  }

  dismissStoppedSteerNotice(): void {
    this.stoppedUnprocessedSteerCount = 0;
    this.notify();
  }

  // MARK: Editing and replies

  beginEdit(m: ChatMessage): void {
    this.replying = null;
    this.editing = new EditTarget(m.id, m.plainText(), m.metadata.replyTo);
    this.notify();
  }

  cancelEdit(): void {
    this.editing = null;
    this.notify();
  }

  beginReply(m: ChatMessage, text: string): void {
    if (this.editing !== null) {
      return;
    }
    const reply = ReplyTo.replyingTo(m, text);
    if (reply === null) {
      return;
    }
    this.replying = reply;
    this.replyFocusToken++;
    this.notify();
  }

  beginQuote(m: ChatMessage, text: string, shown: string): void {
    if (this.editing !== null) {
      return;
    }
    const reply = ReplyTo.replyingTo(m, text);
    if (reply === null) {
      return;
    }
    reply.cite = Cite.quotingFirst(text, shown, m.id, m.threadId);
    this.replying = reply;
    this.replyFocusToken++;
    this.notify();
  }

  cancelReply(): void {
    this.replying = null;
    this.notify();
  }

  takeReply(): ReplyTo | null {
    const r = this.replying;
    this.replying = null;
    return r;
  }

  isListed(messageId: string): boolean {
    for (const m of this.messages) {
      if (m.id === messageId) {
        return true;
      }
    }
    return false;
  }

  // MARK: Deleting, versions, reactions

  private removeMessage(id: string): void {
    const kept: ChatMessage[] = [];
    for (const m of this.messages) {
      if (m.id !== id) {
        kept.push(m);
      }
    }
    this.messages = kept;
  }

  async deleteMessage(m: ChatMessage): Promise<string | null> {
    if (m.isOptimistic()) {
      return null;
    }
    const api = this.api();
    if (api === null) {
      return RelayError.notConnected().message;
    }
    try {
      await api.deleteMessage(m.id);
    } catch (e) {
      return errorMessage(e);
    }
    this.ledger.addTombstone(m.id);
    this.removeMessage(m.id);
    this.accumulators.delete(m.id);
    if (this.replying !== null && this.replying.messageId === m.id) {
      this.replying = null;
    }
    if (this.editing !== null && this.editing.id === m.id) {
      this.editing = null;
    }
    this.notify();
    return null;
  }

  async switchVersion(messageId: string, direction: string): Promise<void> {
    const api = this.api();
    if (api === null) {
      return;
    }
    try {
      const path = await api.switchVersion(messageId, direction);
      this.takeServerPath(path);
      await this.fetch();
    } catch (e) {
      this.lastError = errorMessage(e);
      this.notify();
    }
  }

  async toggleReaction(messageId: string, emoji: string): Promise<void> {
    const api = this.api();
    if (api === null) {
      return;
    }
    let current: ChatMessage | null = null;
    for (const m of this.messages) {
      if (m.id === messageId) {
        current = m;
        break;
      }
    }
    if (current === null) {
      return;
    }
    const before = current.metadata.reactions.slice();
    let has = false;
    for (const r of before) {
      if (r.emoji === emoji) {
        has = true;
        break;
      }
    }
    const add = !has;
    if (add && before.length >= MessageReaction.maxPerMessage) {
      return;
    }
    const next: MessageReaction[] = [];
    if (add) {
      for (const r of before) {
        next.push(r);
      }
      next.push(new MessageReaction(emoji, new Date().toISOString()));
    } else {
      for (const r of before) {
        if (r.emoji !== emoji) {
          next.push(r);
        }
      }
    }
    this.setReactions(next, messageId);
    this.notify();
    try {
      const row = await api.setReaction(messageId, emoji, add);
      if (row !== null) {
        this.setReactions(row.metadata.reactions, messageId);
        this.notify();
      }
    } catch (e) {
      this.setReactions(before, messageId);
      this.lastError = errorMessage(e);
      this.notify();
    }
  }

  private setReactions(list: MessageReaction[], messageId: string): void {
    let at = -1;
    for (let i = 0; i < this.messages.length; i++) {
      if (this.messages[i].id === messageId) {
        at = i;
        break;
      }
    }
    if (at < 0) {
      return;
    }
    const arr: J[] = [];
    for (const r of list) {
      arr.push(r.json());
    }
    const patch = new Map<string, J>();
    patch.set('reactions', J.vArr(arr));
    this.messages[at].metadata = this.messages[at].metadata.merged(J.vObj(patch));
  }

  // MARK: Compaction and context usage

  private setCompaction(kind: string, savedTokens: number = 0, err: string | null = null): void {
    if (this.compactionTimer >= 0) {
      clearTimeout(this.compactionTimer);
      this.compactionTimer = -1;
    }
    this.compaction = kind;
    this.compactionSavedTokens = savedTokens;
    this.compactionError = err;
    if (kind.length > 0 && kind !== 'running') {
      this.compactionTimer = setTimeout(() => {
        this.compactionTimer = -1;
        this.compaction = '';
        this.compactionError = null;
        this.notify();
      }, 4000);
    }
    this.notify();
  }

  joinCompaction(): void {
    if (this.compaction.length === 0) {
      this.setCompaction('running');
    }
  }

  async compact(): Promise<void> {
    const api = this.api();
    if (api === null || (this.draftId !== null && this.thread === null) || this.messages.length <= 1) {
      this.setCompaction('nothing');
      return;
    }
    this.setCompaction('running');
    const model = this.thread !== null && this.thread.model !== null ? this.thread.model : this.host.selectedModelNow();
    try {
      const r = await api.compactThread(this.threadId, model);
      if (r.success) {
        this.setCompaction('done', r.savedTokens, null);
      } else if (r.code === 'nothing_to_compact') {
        this.setCompaction('nothing');
      } else {
        this.setCompaction('failed', 0, r.error !== null ? r.error : "Couldn't compact");
      }
    } catch (e) {
      if (this.compaction === 'running') {
        this.setCompaction('failed', 0, errorMessage(e));
      }
    }
    this.load();
  }

  async fetchContextUsage(modelID: string): Promise<void> {
    const api = this.api();
    if (api === null || this.thread === null || this.messages.length === 0) {
      return;
    }
    try {
      const u = await api.contextUsage(this.threadId, modelID);
      this.contextUsage = u;
      this.notify();
    } catch (e) {
    }
  }

  // MARK: Queue

  enqueue(text: string, files: OutgoingFile[]): void {
    if (!this.isGenerating) {
      this.send(text, files);
      return;
    }
    this.queued.push(new QueuedSend(randomUuid(), text, files));
    this.notify();
  }

  unqueue(id: string): void {
    const kept: QueuedSend[] = [];
    for (const q of this.queued) {
      if (q.id !== id) {
        kept.push(q);
      }
    }
    this.queued = kept;
    this.notify();
  }

  async sendQueued(id: string): Promise<void> {
    let found: QueuedSend | null = null;
    const kept: QueuedSend[] = [];
    for (const q of this.queued) {
      if (q.id === id && found === null) {
        found = q;
      } else {
        kept.push(q);
      }
    }
    if (found === null) {
      return;
    }
    this.queued = kept;
    await this.send(found.text, found.files);
  }

  private drainQueue(): void {
    if (this.holdQueue) {
      this.holdQueue = false;
      return;
    }
    if (this.queued.length === 0) {
      return;
    }
    const next = this.queued[0];
    this.sendQueued(next.id);
  }

  // MARK: Deltas and streaming

  private flushPendingDeltas(structural: boolean): void {
    if (this.deltaFlushTimer >= 0) {
      clearTimeout(this.deltaFlushTimer);
      this.deltaFlushTimer = -1;
    }
    if (this.dirtyStreamingIds.size === 0) {
      return;
    }
    const ids: string[] = [];
    this.dirtyStreamingIds.forEach((id: string) => {
      ids.push(id);
    });
    this.dirtyStreamingIds.clear();
    this.lastDeltaFlush = Date.now();
    for (const id of ids) {
      const acc = this.accumulators.get(id);
      if (acc === undefined) {
        continue;
      }
      this.replace(acc.message);
    }
    this.streamTick++;
    this.notify();
  }

  private scheduleGapResync(id: string): void {
    const acc = this.accumulators.get(id);
    const stalled = acc !== undefined && acc.isStalled();
    if (stalled && this.gapResync.due(id)) {
      this.cancelGapTimer();
      this.resync();
      return;
    }
    const early = this.earlyDeltas.get(id);
    if (early !== undefined && early.length >= 20 && this.gapResync.due(id)) {
      this.cancelGapTimer();
      this.resync();
      return;
    }
    if (this.gapResyncTimer >= 0) {
      return;
    }
    this.gapResyncTimer = setTimeout(() => {
      this.gapResyncTimer = -1;
      const stalledIds: string[] = [];
      this.accumulators.forEach((a: DeltaAccumulator, key: string) => {
        if (a.hasGap()) {
          stalledIds.push(key);
        }
      });
      const orphanIds: string[] = [];
      this.earlyDeltas.forEach((list: MessageDelta[], key: string) => {
        if (list.length > 0) {
          orphanIds.push(key);
        }
      });
      const targets: string[] = [];
      for (const s of stalledIds) {
        targets.push(s);
      }
      for (const s of orphanIds) {
        targets.push(s);
      }
      for (const t of targets) {
        if (this.gapResync.due(t)) {
          this.resync();
          break;
        }
      }
    }, GapResync.debounceMs);
  }

  private cancelGapTimer(): void {
    if (this.gapResyncTimer >= 0) {
      clearTimeout(this.gapResyncTimer);
      this.gapResyncTimer = -1;
    }
  }

  private noteTurnOutput(): void {
    if (this.missedTurn.due(this.isGenerating, Date.now())) {
      this.resync();
    }
  }

  private finalizeStreaming(id: string): void {
    this.flushPendingDeltas(true);
    this.dirtyStreamingIds.delete(id);
    const acc = this.accumulators.get(id);
    if (acc === undefined) {
      return;
    }
    const m = acc.message.clone();
    for (const p of m.parts) {
      if (p.state === 'streaming') {
        p.state = 'done';
      }
    }
    this.accumulators.delete(id);
    this.replace(m);
  }

  private replace(m: ChatMessage): void {
    let at = -1;
    for (let i = this.messages.length - 1; i >= 0; i--) {
      if (this.messages[i].id === m.id) {
        at = i;
        break;
      }
    }
    if (at >= 0) {
      if (m.metadata.slotId === null && this.messages[at].metadata.slotId !== null) {
        m.metadata.slotId = this.messages[at].metadata.slotId;
      }
      this.messages[at] = m;
    } else {
      this.ledger.merge(m, this.messages);
    }
  }

  private endTurnFromSync(): void {
    this.flushPendingDeltas(true);
    this.setGenerating(false);
    this.retryStatus = null;
    const ids: string[] = [];
    this.accumulators.forEach((a: DeltaAccumulator, id: string) => {
      ids.push(id);
    });
    for (const id of ids) {
      this.finalizeStreaming(id);
    }
    this.earlyDeltas.clear();
    this.cancelGapTimer();
    this.gapResync.resetAll();
    this.notify();
    this.drainQueue();
  }

  replyFinished(at: number): void {
    const since = this.generatingSince !== null ? this.generatingSince : 0;
    if (!this.isGenerating || this.ownSendInFlight() || since >= at) {
      return;
    }
    this.endTurnFromSync();
  }

  applyGeneratingSnapshot(data: J): void {
    const ids = data.arr('ids');
    if (ids === null) {
      return;
    }
    let on = false;
    for (const v of ids) {
      const s = v.asString();
      if (s === this.threadId) {
        on = true;
        break;
      }
    }
    if (on) {
      this.setGenerating(true);
    } else if (this.isGenerating) {
      if (!this.ownSendInFlight()) {
        this.endTurnFromSync();
      }
    } else {
      this.retryStatus = null;
    }
    const compacting = data.arr('compacting');
    if (compacting !== null) {
      let isCompacting = false;
      for (const v of compacting) {
        const s = v.asString();
        if (s === this.threadId) {
          isCompacting = true;
          break;
        }
      }
      if (isCompacting) {
        if (this.compaction !== 'running') {
          this.setCompaction('running');
        }
      } else if (this.compaction === 'running') {
        this.setCompaction('');
      }
    }
    this.notify();
  }

  async stop(): Promise<void> {
    const socket = this.socket();
    if (socket === null) {
      return;
    }
    if (this.queued.length > 0) {
      this.holdQueue = true;
    }
    try {
      await socket.stopGeneration(this.threadId);
    } catch (e) {
    }
    this.cancelStopReconcile();
    this.stopReconcileTimer = setTimeout(() => {
      this.stopReconcileTimer = -1;
      if (this.isGenerating) {
        this.load();
      }
    }, ThreadModel.stopReconcileMs);
  }

  // MARK: Events

  handle(e: ThreadEvent): void {
    try {
      this.apply(e);
    } catch (err) {
      this.lastError = errorMessage(err);
    }
    this.notify();
  }

  private apply(e: ThreadEvent): void {
    if (e.type === 'thread_generating') {
      const on = e.data.bool('isGenerating') ?? false;
      const reason = e.data.str('reason');
      if (!on) {
        this.flushPendingDeltas(true);
      }
      this.setGenerating(on);
      if (on) {
        this.stoppedUnprocessedSteerCount = 0;
        if (this.retryStatus === null || !this.retryStatus.staysWhenStarting(e.data.str('model'))) {
          this.retryStatus = null;
        }
        this.noteStreamActivity();
      }
      if (!on && reason !== 'reset') {
        this.retryStatus = null;
        const ids: string[] = [];
        this.accumulators.forEach((a: DeltaAccumulator, id: string) => {
          ids.push(id);
        });
        for (const id of ids) {
          this.finalizeStreaming(id);
        }
        this.earlyDeltas.clear();
        this.cancelGapTimer();
        this.gapResync.resetAll();
        this.turnEndTick++;
        this.drainQueue();
      }
      return;
    }
    if (e.type === 'generation_retry') {
      this.noteStreamActivity();
      const parsed: RetryParseResult | null = RetryStatus.parse(e.data, Date.now());
      if (parsed !== null) {
        if (parsed.kind === 'clear') {
          this.retryStatus = null;
        } else {
          this.retryStatus = parsed.status;
        }
      }
      return;
    }
    if (e.type === 'message_added') {
      this.flushPendingDeltas(true);
      this.noteStreamActivity();
      const m = ChatMessage.parse(e.data);
      if (m === null) {
        return;
      }
      if (m.role === MessageRole.ASSISTANT && RetryStatus.hasOutputToClear(m.parts)) {
        this.retryStatus = null;
      }
      if (m.metadata.optimisticId !== null) {
        this.acknowledge(m.metadata.optimisticId);
      }
      this.ledger.markLiveWrite(m.id);
      if (this.activePath.indexOf(m.id) < 0) {
        this.activePath.push(m.id);
      }
      this.mergeLive(m);
      if (m.role === MessageRole.ASSISTANT) {
        const acc = new DeltaAccumulator(m);
        const early = this.earlyDeltas.get(m.id);
        if (early !== undefined) {
          this.earlyDeltas.delete(m.id);
          acc.apply(early);
        }
        this.accumulators.set(m.id, acc);
        this.replace(acc.message);
        if (acc.hasGap()) {
          this.scheduleGapResync(m.id);
        } else {
          this.gapResync.reset(m.id);
        }
      }
      return;
    }
    if (e.type === 'message_delta') {
      this.noteStreamActivity();
      this.retryStatus = null;
      const id = e.data.str('messageId');
      if (id === null) {
        return;
      }
      const deltas: MessageDelta[] = [];
      const rawDeltas = e.data.arr('deltas');
      if (rawDeltas !== null) {
        for (const dj of rawDeltas) {
          const d = MessageDelta.parse(dj);
          if (d !== null) {
            deltas.push(d);
          }
        }
      }
      if (deltas.length === 0) {
        return;
      }
      let hasOutputType = false;
      for (const d of deltas) {
        for (const outType of MissedTurn.outputTypes) {
          if (d.type === outType) {
            hasOutputType = true;
            break;
          }
        }
      }
      if (hasOutputType) {
        this.noteTurnOutput();
      }
      this.ledger.markLiveWrite(id);
      let acc = this.accumulators.get(id);
      if (acc === undefined) {
        let existing: ChatMessage | null = null;
        for (const m of this.messages) {
          if (m.id === id) {
            existing = m;
            break;
          }
        }
        if (existing !== null) {
          acc = new DeltaAccumulator(existing);
          this.accumulators.set(id, acc);
        } else {
          const existingEarly = this.earlyDeltas.get(id);
          const cur = existingEarly !== undefined ? existingEarly.length : 0;
          const room = DeltaAccumulator.maxPendingDeltas - cur;
          if (room > 0) {
            const target = existingEarly !== undefined ? existingEarly : [];
            const take = Math.min(room, deltas.length);
            for (let i = 0; i < take; i++) {
              target.push(deltas[i]);
            }
            this.earlyDeltas.set(id, target);
          }
          this.scheduleGapResync(id);
          return;
        }
      }
      const changed = acc.apply(deltas);
      if (acc.hasGap()) {
        this.scheduleGapResync(id);
      } else {
        this.gapResync.reset(id);
      }
      if (changed) {
        this.dirtyStreamingIds.add(id);
        let isStructural = false;
        for (const d of deltas) {
          if (ThreadModel.structuralDeltaTypes.has(d.type)) {
            isStructural = true;
            break;
          }
        }
        const now = Date.now();
        const interval = StreamPacer.intervalMs();
        if (isStructural || now - this.lastDeltaFlush >= interval) {
          this.flushPendingDeltas(isStructural);
        } else if (this.deltaFlushTimer < 0) {
          const wait = Math.max(5, interval - (now - this.lastDeltaFlush));
          this.deltaFlushTimer = setTimeout(() => {
            this.deltaFlushTimer = -1;
            this.flushPendingDeltas(false);
          }, wait);
        }
      }
      return;
    }
    if (e.type === 'message_updated' || e.type === 'message_sync' || e.type === 'message_streaming') {
      this.flushPendingDeltas(true);
      const m = ChatMessage.parse(e.data);
      if (m === null) {
        return;
      }
      this.ledger.markLiveWrite(m.id);
      let hadVoice = false;
      for (const cur of this.messages) {
        if (cur.id === m.id) {
          hadVoice = cur.metadata.raw.get('voice') !== null;
          break;
        }
      }
      const acc = this.accumulators.get(m.id);
      if (acc !== undefined) {
        acc.reconcile(m, e.type === 'message_sync');
        this.replace(acc.message);
        if (acc.hasGap()) {
          this.scheduleGapResync(m.id);
        } else {
          this.gapResync.reset(m.id);
        }
      } else {
        this.mergeLive(m);
      }
      const hasVoice = m.metadata.raw.get('voice') !== null;
      if (!hadVoice && hasVoice && this.messages.length > 0 && this.messages[this.messages.length - 1].id === m.id) {
        this.streamTick++;
      }
      return;
    }
    if (e.type === 'message_deleted') {
      this.flushPendingDeltas(true);
      const id = e.data.str('id');
      if (id === null) {
        return;
      }
      this.ledger.addTombstone(id);
      this.removeMessage(id);
      this.accumulators.delete(id);
      this.earlyDeltas.delete(id);
      return;
    }
    if (e.type === 'message_rollback') {
      this.flushPendingDeltas(true);
      if (e.data.str('mode') === 'files-and-messages') {
        const ids = e.data.arr('deletedMessageIds');
        if (ids !== null) {
          for (const item of ids) {
            const id = item.asString();
            if (id === null) {
              continue;
            }
            this.ledger.addTombstone(id);
            this.removeMessage(id);
            this.accumulators.delete(id);
          }
        }
      }
      return;
    }
    if (e.type === 'thread_messages_reloaded') {
      this.load();
      return;
    }
    if (e.type === 'thread_updated') {
      const t = ChatThread.parse(e.data);
      if (t !== null) {
        this.thread = t;
        const live = new Set<string>();
        for (const m of this.messages) {
          live.add(m.id);
        }
        const mergedPath = t.activePath.slice();
        for (const id of this.activePath) {
          if (t.activePath.indexOf(id) < 0 && live.has(id)) {
            mergedPath.push(id);
          }
        }
        this.takeServerPath(t.activePath, mergedPath);
      }
      return;
    }
    if (e.type === 'thread_workspace_set') {
      const id = e.data.str('id');
      const ws = e.data.str('workspaceId');
      if (id === this.threadId && ws !== null && ws.length > 0 && this.thread !== null) {
        this.thread.workspaceId = ws;
      }
      return;
    }
    if (e.type === 'generation_error') {
      this.flushPendingDeltas(true);
      this.lastError = e.data.str('error');
      this.setGenerating(false);
      this.retryStatus = null;
      const ids: string[] = [];
      this.accumulators.forEach((a: DeltaAccumulator, id: string) => {
        ids.push(id);
      });
      for (const id of ids) {
        this.finalizeStreaming(id);
      }
      this.earlyDeltas.clear();
      this.cancelGapTimer();
      this.gapResync.resetAll();
      if (this.queued.length > 0) {
        this.holdQueue = true;
      }
      return;
    }
    if (e.type === 'generation_stopped') {
      this.flushPendingDeltas(true);
      this.retryStatus = null;
      const dropped = e.data.int('unprocessedSteerCount') ?? 0;
      if (dropped > 0) {
        this.stoppedUnprocessedSteerCount = dropped;
      }
      return;
    }
    if (e.type === 'generation_completed') {
      this.flushPendingDeltas(true);
      this.retryStatus = null;
      const id = e.data.str('assistantMessageId');
      if (id !== null) {
        this.finalizeStreaming(id);
      }
      this.turnEndTick++;
      return;
    }
    if (e.type === 'title_generated') {
      const title = e.data.str('title');
      if (title !== null && this.thread !== null) {
        this.thread.title = title;
      }
      return;
    }
    if (e.type === 'context_compaction_started') {
      this.noteTurnOutput();
      this.setCompaction('running');
      return;
    }
    if (e.type === 'context_compacted') {
      if (e.data.bool('success') === true) {
        const saved = (e.data.int('originalTokens') ?? 0) - (e.data.int('compactedTokens') ?? 0);
        this.setCompaction('done', Math.max(saved, 0), null);
        this.load();
      } else if (this.compaction === 'running') {
        this.setCompaction('nothing');
      }
      return;
    }
  }

  dispose(): void {
    this.cancelLiveness();
    this.cancelStopReconcile();
    this.cancelGapTimer();
    this.cancelRefreshTimer();
    if (this.deltaFlushTimer >= 0) {
      clearTimeout(this.deltaFlushTimer);
      this.deltaFlushTimer = -1;
    }
    if (this.compactionTimer >= 0) {
      clearTimeout(this.compactionTimer);
      this.compactionTimer = -1;
    }
    this.ackWatches.forEach((timer: number) => {
      clearTimeout(timer);
    });
    this.ackWatches.clear();
  }
}
