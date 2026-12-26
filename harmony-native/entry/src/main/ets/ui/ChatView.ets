import { AppModel } from '../core/AppModel';
import { Attachments, PickResult } from '../core/Attachments';
import { ChatMessage, MessageRole, ModelInfo, OutgoingFile, VoiceNote, Workspace } from '../core/Models';
import { RowKeys } from '../core/ThreadLedger';
import { ComposerFile, QueuedSend, ThreadModel } from '../core/ThreadModel';
import { VoiceNotePlayer } from '../core/VoicePlayer';
import { VoiceRecorder } from '../core/VoiceRecorder';
import { fileKind } from './FileCard';
import { MessageRow, MessageRowState } from './MessageRow';
import { formatTokens, Palette, Theme } from './Theme';

function messageSignature(m: ChatMessage): string {
  let s = m.id + '|' + m.role + '|' + String(m.metadata.versionIndex ?? -1) + '|' +
    String(m.metadata.versionCount ?? -1) + '|' +
    String(m.metadata.reactions.length) + '|' + (m.isOptimistic() ? '1' : '0') + '|' +
    (m.metadata.isCompactionIndicator ? '1' : '0') + '|' +
    (m.metadata.isCompactionSummary ? '1' : '0') + '|' +
    (m.metadata.replyTo === null ? '' : m.metadata.replyTo.excerpt);
  for (const p of m.parts) {
    const len = p.text.length;
    const edge = len > 0 ? String(p.text.charCodeAt(0)) + ',' + String(p.text.charCodeAt(len - 1)) : '';
    s += '|' + p.kind + ':' + String(len) + ':' + edge + ':' + (p.state ?? '') + ':' +
      String(p.errorText === null ? -1 : p.errorText.length) + ':' + (p.output.isNull() ? 'o0' : 'o1') + ':' +
      (p.input.isNull() ? 'i0' : 'i1') + ':' +
      String((p.url ?? '').length) + ':' + (p.filename ?? '') + ':' + (p.mediaType ?? '');
    if (p.streamingOutput !== null) {
      s += ':' + String(p.streamingOutput.stdout.length) + ':' + String(p.streamingOutput.stderr.length);
    }
  }
  const voiceJson = m.metadata.raw.get('voice');
  s += '|v:' + (voiceJson === null ? '' : voiceJson.text());
  return s;
}

@Component
export struct ChatView {
  private app: AppModel = AppModel.shared();
  private listener: () => void = () => {};
  @State tick: number = 0;
  @State rows: MessageRowState[] = [];
  @State draft: string = '';
  @State attachments: ComposerFile[] = [];
  @State attachMenu: boolean = false;
  @State sheet: string = '';
  @State renameText: string = '';
  @State clock: number = 0;
  @State voiceTick: number = 0;

  private model: ThreadModel | null = null;
  private rowCache: Map<string, MessageRowState> = new Map<string, MessageRowState>();
  private lastModel: ThreadModel | null = null;
  private lastRefillToken: number = -1;
  private lastEditId: string | null = null;
  private initialScrolled: boolean = false;
  private followBottom: boolean = true;
  private followTimer: number = -1;
  private lastUsageAt: number = 0;
  private usageTag: string = '';
  private retryTimer: number = -1;
  private scroller: Scroller = new Scroller();
  private recListener: () => void = () => {};
  private lastRecErrorSerial: number = 0;
  private finishingVoice: boolean = false;

  aboutToAppear(): void {
    this.listener = () => {
      this.tick = this.app.tick;
      this.sync();
    };
    this.app.addListener('chat-view', this.listener);
    this.lastRecErrorSerial = this.rec().errorSerial;
    this.recListener = () => {
      this.onRecorderUpdate();
    };
    this.rec().addListener('chat-view-recorder', this.recListener);
    this.sync();
  }

  aboutToDisappear(): void {
    this.app.removeListener('chat-view');
    this.rec().removeListener('chat-view-recorder');
    this.finishingVoice = false;
    this.rec().cancel();
    this.player().stop();
    this.stopRetryTimer();
    this.stopFollowTimer();
  }

  private rec(): VoiceRecorder {
    return VoiceRecorder.shared();
  }

  private player(): VoiceNotePlayer {
    return VoiceNotePlayer.shared();
  }

  private onRecorderUpdate(): void {
    this.voiceTick = this.voiceTick + 1;
    const r = this.rec();
    if (r.errorSerial !== this.lastRecErrorSerial) {
      this.lastRecErrorSerial = r.errorSerial;
      const message = r.lastError === null || r.lastError.length === 0 ? 'The recording stopped.' : r.lastError;
      this.alert('Voice message', message);
    }
    if (r.phase === 'recording' && r.elapsed() >= VoiceRecorder.maxDurationMs && !this.finishingVoice) {
      this.finishVoice(true);
    }
  }

  private stopVoiceForSwitch(): void {
    this.finishingVoice = false;
    this.rec().cancel();
    this.player().stop();
  }

  private p(): Palette {
    const dark = this.tick >= 0 ? this.app.darkTheme() : false;
    return Theme.palette(dark);
  }

  private ticked(): boolean {
    return this.tick >= 0;
  }

  private m(): ThreadModel {
    if (!this.ticked()) {
      return this.model as ThreadModel;
    }
    return this.model as ThreadModel;
  }

  private hasModel(): boolean {
    return this.ticked() && this.model !== null;
  }

  private models(): ModelInfo[] {
    if (!this.ticked()) {
      return [];
    }
    return this.app.models;
  }

  private workspaces(): Workspace[] {
    if (!this.ticked()) {
      return [];
    }
    return this.app.workspaces;
  }

  private showOfflineBanner(): boolean {
    return this.ticked() && !this.app.status.isOnline() && this.app.status.kind !== 'unpaired';
  }

  private statusLabel(): string {
    return this.ticked() ? this.app.status.label() : '';
  }

  private generalNoticeText(): string {
    if (!this.ticked()) {
      return '';
    }
    const n = this.app.generalNotice;
    return n === null ? '' : n;
  }

  private sync(): void {
    const m = this.app.currentThreadModel();
    this.model = m;
    this.syncRetryTimer(m);
    if (m === null) {
      if (this.lastModel !== null) {
        this.stopVoiceForSwitch();
      }
      this.rowCache.clear();
      this.lastModel = null;
      if (this.rows.length > 0) {
        this.rows = [];
      }
      return;
    }
    if (m !== this.lastModel) {
      if (this.lastModel !== null) {
        this.stopVoiceForSwitch();
      }
      this.rowCache.clear();
      this.rows = [];
      this.lastModel = m;
      this.initialScrolled = false;
      this.followBottom = true;
      this.stopFollowTimer();
      this.draft = '';
      this.attachments = [];
      this.attachMenu = false;
      this.lastRefillToken = -1;
      this.lastEditId = null;
      this.sheet = '';
      this.lastUsageAt = 0;
      this.usageTag = '';
    }
    const dark = this.app.darkTheme();
    const keyed = RowKeys.keyed(m.messages);
    const tag = m.draftId !== null ? m.draftId : m.threadId;
    const next: MessageRowState[] = [];
    const seen = new Set<string>();
    let contentChanged = false;
    for (let i = 0; i < keyed.length; i++) {
      const row = keyed[i];
      const k = tag + '|' + row.id;
      seen.add(k);
      const streaming = m.isGenerating && i === keyed.length - 1 && row.message.role !== MessageRole.USER;
      const sig = messageSignature(row.message) + (streaming ? '|s' : '|n');
      let st = this.rowCache.get(k);
      if (st === undefined) {
        st = new MessageRowState(k, row.message, dark);
        st.streaming = streaming;
        st.sig = sig;
        st.rev = this.app.tick;
        this.rowCache.set(k, st);
        contentChanged = true;
      } else {
        if (st.message !== row.message) {
          st.message = row.message;
        }
        if (st.dark !== dark) {
          st.dark = dark;
        }
        if (st.streaming !== streaming) {
          st.streaming = streaming;
        }
        if (st.sig !== sig) {
          st.sig = sig;
          st.rev = this.app.tick;
          contentChanged = true;
        }
      }
      next.push(st);
    }
    const drop: string[] = [];
    this.rowCache.forEach((_v: MessageRowState, key: string) => {
      if (!seen.has(key)) {
        drop.push(key);
      }
    });
    for (const key of drop) {
      this.rowCache.delete(key);
    }
    let rowsChanged = this.rows.length !== next.length;
    if (!rowsChanged) {
      for (let i = 0; i < next.length; i++) {
        if (this.rows[i] !== next[i]) {
          rowsChanged = true;
          break;
        }
      }
    }
    if (rowsChanged) {
      this.rows = next;
      contentChanged = true;
    }
    if (m.refill !== null && m.refill.token !== this.lastRefillToken) {
      this.lastRefillToken = m.refill.token;
      this.draft = m.refill.text;
      this.attachments = m.refill.files.slice();
      m.refill = null;
    }
    if (m.editing !== null) {
      if (m.editing.id !== this.lastEditId) {
        this.lastEditId = m.editing.id;
        this.draft = m.editing.text;
        this.attachments = [];
        if (this.rec().phase !== 'idle' || this.finishingVoice) {
          this.stopVoiceForSwitch();
        }
      }
    } else {
      this.lastEditId = null;
    }
    if (!this.initialScrolled && m.loaded && next.length > 0) {
      this.initialScrolled = true;
      this.followBottom = true;
      setTimeout(() => {
        this.scrollLatest();
      }, 100);
    } else if (this.initialScrolled && contentChanged && this.followBottom) {
      this.scheduleFollow();
    }
    this.maybeFetchUsage(m);
  }

  private scheduleFollow(): void {
    if (this.followTimer >= 0) {
      return;
    }
    this.followTimer = setTimeout(() => {
      this.followTimer = -1;
      this.scrollLatest();
    }, 40);
  }

  private stopFollowTimer(): void {
    if (this.followTimer >= 0) {
      clearTimeout(this.followTimer);
      this.followTimer = -1;
    }
  }

  private scrollLatest(): void {
    try {
      this.scroller.scrollEdge(Edge.Bottom);
    } catch (e) {
    }
  }

  private stopRetryTimer(): void {
    if (this.retryTimer >= 0) {
      clearInterval(this.retryTimer);
      this.retryTimer = -1;
    }
  }

  private syncRetryTimer(m: ThreadModel | null): void {
    const need = m !== null && m.retryStatus !== null;
    if (need && this.retryTimer < 0) {
      this.retryTimer = setInterval(() => {
        this.clock = Date.now();
      }, 1000);
    } else if (!need) {
      this.stopRetryTimer();
    }
  }

  private maybeFetchUsage(m: ThreadModel): void {
    if (!m.loaded || m.isGenerating || m.messages.length === 0 || m.contextUsage !== null) {
      return;
    }
    const now = Date.now();
    if (this.usageTag === m.threadId && now - this.lastUsageAt < 15000) {
      return;
    }
    let model = this.app.selectedModel;
    if (m.thread !== null && m.thread.model !== null && m.thread.model.length > 0) {
      model = m.thread.model;
    }
    if (model === null || model.length === 0) {
      return;
    }
    this.usageTag = m.threadId;
    this.lastUsageAt = now;
    m.fetchContextUsage(model).catch((e: Error) => {
    });
  }

  private title(): string {
    if (!this.ticked()) {
      return 'Chat';
    }
    const m = this.model;
    if (m === null) {
      return 'Chat';
    }
    if (m.thread !== null) {
      return m.thread.displayTitle();
    }
    return 'New Chat';
  }

  private headerSubtitle(): string {
    if (!this.ticked()) {
      return '';
    }
    const m = this.model;
    if (m === null) {
      return '';
    }
    if (m.isGenerating) {
      return 'Working…';
    }
    if (!this.app.status.isOnline()) {
      return this.app.status.label();
    }
    if (m.contextUsage !== null) {
      return 'Context ' + String(m.contextUsage.shown()) + '%';
    }
    return '';
  }

  private currentModelId(): string {
    if (!this.ticked()) {
      return '';
    }
    const m = this.model;
    if (m !== null && m.thread !== null && m.thread.model !== null && m.thread.model.length > 0) {
      return m.thread.model;
    }
    return this.app.selectedModel ?? '';
  }

  private infoFor(id: string): ModelInfo | null {
    if (!this.ticked()) {
      return null;
    }
    for (const info of this.app.models) {
      if (info.id() === id) {
        return info;
      }
    }
    return null;
  }

  private currentInfo(): ModelInfo | null {
    return this.infoFor(this.currentModelId());
  }

  private hasReasoning(): boolean {
    const info = this.currentInfo();
    return info !== null && info.reasoning;
  }

  private hasFast(): boolean {
    const info = this.currentInfo();
    return info !== null && info.fast;
  }

  private modelLabel(): string {
    const info = this.currentInfo();
    if (info !== null) {
      return info.name;
    }
    const id = this.currentModelId();
    if (id.length === 0) {
      return 'Model';
    }
    return id.includes(':') ? id.substring(id.indexOf(':') + 1) : id;
  }

  private modelChipLabel(): string {
    const label = this.modelLabel();
    return label.length > 18 ? label.substring(0, 17) + '…' : label;
  }

  private effortValue(): string {
    if (!this.ticked()) {
      return '';
    }
    const m = this.model;
    if (m !== null && m.thread !== null && m.thread.reasoningEffort !== null && m.thread.reasoningEffort.length > 0) {
      return m.thread.reasoningEffort;
    }
    return this.app.reasoningEffort ?? '';
  }

  private effortOptions(): string[] {
    const info = this.currentInfo();
    if (info !== null && info.reasoningLevels.length > 0) {
      return info.reasoningLevels;
    }
    return ['low', 'medium', 'high'];
  }

  private effortLabel(): string {
    const v = this.effortValue();
    if (v.length > 0) {
      return v;
    }
    const opts = this.effortOptions();
    return opts.length > 0 ? opts[0] : 'medium';
  }

  private speedValue(): string {
    if (!this.ticked()) {
      return 'standard';
    }
    const m = this.model;
    if (m !== null && m.thread !== null && m.thread.fastMode !== null) {
      if (!m.thread.fastMode) {
        return 'standard';
      }
      return m.thread.ultrafast ? 'ultrafast' : 'fast';
    }
    return this.app.composerSpeed();
  }

  private speedOptions(): string[] {
    const out: string[] = ['standard', 'fast'];
    const info = this.currentInfo();
    if (info !== null && info.ultrafast) {
      out.push('ultrafast');
    }
    return out;
  }

  private speedLabel(): string {
    const v = this.speedValue();
    if (v === 'ultrafast') {
      return 'Ultrafast';
    }
    if (v === 'fast') {
      return 'Fast';
    }
    return 'Standard';
  }

  private projectLabel(): string {
    if (!this.ticked()) {
      return 'No project';
    }
    const m = this.model;
    if (m !== null) {
      const wid = m.workspaceId();
      if (wid !== null) {
        for (const w of this.app.workspaces) {
          if (w.id === wid) {
            return w.displayName();
          }
        }
      }
    }
    return 'No project';
  }

  private replyBanner(): string {
    if (!this.ticked()) {
      return '';
    }
    const m = this.model;
    if (m === null || m.replying === null) {
      return '';
    }
    const who = m.replying.role === MessageRole.USER ? 'You' : 'Alma';
    return 'Replying to ' + who + ': ' + m.replying.excerpt;
  }

  private retryLabel(): string {
    if (!this.ticked()) {
      return '';
    }
    const m = this.model;
    if (m === null || m.retryStatus === null) {
      return '';
    }
    const now = this.clock > 0 ? this.clock : Date.now();
    return m.retryStatus.formattedLabel(now);
  }

  private compactionLabel(): string {
    if (!this.ticked()) {
      return '';
    }
    const m = this.model;
    if (m === null) {
      return '';
    }
    if (m.compaction === 'running') {
      return 'Compacting context…';
    }
    if (m.compaction === 'done') {
      return m.compactionSavedTokens > 0
        ? 'Context compacted · saved ' + formatTokens(m.compactionSavedTokens) + ' tokens'
        : 'Context compacted';
    }
    if (m.compaction === 'nothing') {
      return 'Nothing to compact yet';
    }
    if (m.compaction === 'failed') {
      return m.compactionError !== null ? m.compactionError : 'Couldn’t compact context';
    }
    return '';
  }

  private contextLine(): string {
    if (!this.ticked()) {
      return '';
    }
    const m = this.model;
    if (m === null || m.contextUsage === null) {
      return '';
    }
    const u = m.contextUsage;
    let line = String(u.shown()) + '% used';
    if (u.contextWindow > 0) {
      line += ' · ' + formatTokens(u.totalTokens) + ' / ' + formatTokens(u.contextWindow) + ' tokens';
    }
    return line;
  }

  private openSheet(name: string): void {
    if (name === 'options') {
      const m = this.model;
      if (m !== null && m.thread !== null) {
        const t = m.thread.displayTitle();
        this.renameText = t === 'New Chat' ? '' : t;
      } else {
        this.renameText = '';
      }
    }
    this.sheet = name;
  }

  private sheetTitle(): string {
    if (this.sheet === 'model') {
      return 'Model';
    }
    if (this.sheet === 'effort') {
      return 'Reasoning effort';
    }
    if (this.sheet === 'speed') {
      return 'Response speed';
    }
    if (this.sheet === 'project') {
      return 'Project';
    }
    return 'Chat options';
  }

  private pickModel(id: string): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    if (m.draftId !== null && m.thread === null) {
      this.app.setSelectedModel(id);
    } else {
      this.app.setThreadModel(m.threadId, id).catch((e: Error) => {
      });
    }
    this.sheet = '';
  }

  private pickEffort(effort: string): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    if (m.draftId !== null && m.thread === null) {
      this.app.setReasoningEffort(effort);
    } else {
      this.app.setThreadEffort(m.threadId, effort).catch((e: Error) => {
      });
    }
    this.sheet = '';
  }

  private pickSpeed(speed: string): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    if (m.draftId !== null && m.thread === null) {
      this.app.setComposerSpeed(speed);
    } else {
      this.app.setThreadSpeed(m.threadId, speed).catch((e: Error) => {
      });
    }
    this.sheet = '';
  }

  private pickProject(workspaceId: string | null): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    this.app.setThreadProject(m.threadId, workspaceId).catch((e: Error) => {
    });
    this.sheet = '';
  }

  private saveRename(): void {
    const m = this.model;
    const title = this.renameText.trim();
    if (m !== null && m.thread !== null && title.length > 0) {
      this.app.renameThread(m.threadId, title).catch((e: Error) => {
      });
    }
    this.sheet = '';
  }

  private compactChat(): void {
    const m = this.model;
    this.sheet = '';
    if (m !== null) {
      m.compact().catch((e: Error) => {
      });
    }
  }

  private confirmDeleteChat(): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    const id = m.threadId;
    this.sheet = '';
    AlertDialog.show({
      title: 'Delete chat?',
      message: 'This deletes the chat on your computer too.',
      primaryButton: {
        value: 'Cancel',
        action: () => {
        }
      },
      secondaryButton: {
        value: 'Delete',
        fontColor: this.p().destructive,
        action: () => {
          this.app.deleteThread(id).catch((e: Error) => {
          });
        }
      }
    });
  }

  private supportsAttachments(): boolean {
    const info = this.currentInfo();
    return info !== null && info.vision;
  }

  private alert(title: string, message: string): void {
    AlertDialog.show({
      title: title,
      message: message,
      confirm: {
        value: 'OK',
        action: () => {
        }
      }
    });
  }

  private attachBlocked(): boolean {
    if (this.supportsAttachments()) {
      return false;
    }
    this.attachMenu = false;
    this.alert('Vision not available', 'This model can’t read images or files. Pick a vision model first.');
    return true;
  }

  private appendPicked(res: PickResult): void {
    const next: ComposerFile[] = this.attachments.slice();
    let truncated = false;
    for (const f of res.files) {
      if (next.length >= Attachments.maxPicks) {
        truncated = true;
        break;
      }
      next.push(f);
    }
    if (next.length !== this.attachments.length) {
      this.attachments = next;
    }
    if (res.error !== null && res.error.length > 0) {
      this.alert('Couldn’t add attachment', res.error);
    } else if (truncated) {
      this.alert('Attachment limit', 'You can attach up to ' + String(Attachments.maxPicks) + ' files at a time.');
    }
  }

  private async addPhotos(): Promise<void> {
    this.attachMenu = false;
    if (this.attachBlocked()) {
      return;
    }
    const res = await Attachments.pickPhotos(this.attachments.length + 1);
    this.appendPicked(res);
  }

  private async takePhoto(): Promise<void> {
    this.attachMenu = false;
    if (this.attachBlocked()) {
      return;
    }
    const res = await Attachments.takePhoto(this.attachments.length + 1);
    this.appendPicked(res);
  }

  private async chooseFiles(): Promise<void> {
    this.attachMenu = false;
    if (this.attachBlocked()) {
      return;
    }
    const res = await Attachments.pickFiles();
    this.appendPicked(res);
  }

  private async pasteImage(): Promise<void> {
    this.attachMenu = false;
    if (this.attachBlocked()) {
      return;
    }
    const res = await Attachments.pasteImage(this.attachments.length + 1);
    this.appendPicked(res);
  }

  private removeAttachment(index: number): void {
    const next: ComposerFile[] = [];
    for (let i = 0; i < this.attachments.length; i++) {
      if (i !== index) {
        next.push(this.attachments[i]);
      }
    }
    this.attachments = next;
  }

  private isImageFile(f: ComposerFile): boolean {
    return f.mediaType.startsWith('image/') && f.mediaType !== 'image/svg+xml';
  }

  private attachmentLabel(f: ComposerFile): string {
    return f.filename.length > 0 ? f.filename : 'Attachment';
  }

  private attachmentKindLabel(f: ComposerFile): string {
    return fileKind(f.filename, f.mediaType, '');
  }

  private submit(queue: boolean): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    const text = this.draft.trim();
    if (text.length === 0 && this.attachments.length === 0) {
      return;
    }
    if (this.attachments.length > 0 && !this.supportsAttachments()) {
      this.alert('Vision not available', 'This model can’t read images or files. Pick a vision model first.');
      return;
    }
    const files: OutgoingFile[] = [];
    for (const f of this.attachments) {
      files.push(new OutgoingFile(f.mediaType, f.dataURL, f.filename));
    }
    if (queue) {
      if (m.isGenerating) {
        m.enqueue(text, files);
        this.draft = '';
        this.attachments = [];
        this.attachMenu = false;
        this.sheet = '';
      }
      return;
    }
    const reply = m.takeReply();
    this.draft = '';
    this.attachments = [];
    this.attachMenu = false;
    this.followBottom = true;
    m.send(text, files, 0, reply, null).catch((e: Error) => {
    });
    setTimeout(() => {
      this.scrollLatest();
    }, 80);
  }

  private recPhase(): string {
    return this.voiceTick >= 0 ? this.rec().phase : 'idle';
  }

  private recordingVisible(): boolean {
    if (this.finishingVoice) {
      return true;
    }
    return this.recPhase() !== 'idle';
  }

  private recElapsedSeconds(): number {
    return this.voiceTick >= 0 ? this.rec().elapsed() / 1000 : 0;
  }

  private recBars(): number[] {
    return this.voiceTick >= 0 ? this.rec().recentBars(20) : [];
  }

  private recBarHeight(value: number): number {
    const clean = Number.isFinite(value) ? Math.min(1, Math.max(0, value)) : 0;
    return Math.max(3, clean * 22);
  }

  private canRecord(): boolean {
    if (!this.hasModel()) {
      return false;
    }
    const m = this.model;
    if (m === null) {
      return false;
    }
    return m.loaded && m.editing === null && !m.isGenerating && this.recPhase() === 'idle';
  }

  private startRecording(): void {
    if (!this.canRecord() || this.finishingVoice) {
      return;
    }
    if (this.attachments.length > 0 && !this.supportsAttachments()) {
      this.alert('Vision not available', 'This model can’t read images or files. Pick a vision model first.');
      return;
    }
    this.attachMenu = false;
    this.sheet = '';
    this.player().stop();
    this.rec().start().then((_started: boolean) => {
    }).catch((e: Error) => {
    });
  }

  private async finishVoice(auto: boolean): Promise<void> {
    if (this.finishingVoice) {
      return;
    }
    const r = this.rec();
    if (r.phase !== 'recording') {
      return;
    }
    if (!auto && r.elapsed() < 200) {
      r.cancel();
      this.alert('Too short', 'Record a little longer to send a voice message.');
      return;
    }
    this.finishingVoice = true;
    const target = this.model;
    let note: VoiceNote | null = null;
    try {
      note = await r.finish();
    } catch (e) {
      note = null;
    }
    this.finishingVoice = false;
    this.voiceTick = this.voiceTick + 1;
    if (note === null) {
      return;
    }
    const m = this.model;
    if (m === null || target === null || m !== target || !this.hasModel()) {
      return;
    }
    const text = this.draft.trim();
    if (this.attachments.length > 0 && !this.supportsAttachments()) {
      this.alert('Vision not available', 'This model can’t read images or files. Pick a vision model first.');
      return;
    }
    const files: OutgoingFile[] = [];
    for (const f of this.attachments) {
      files.push(new OutgoingFile(f.mediaType, f.dataURL, f.filename));
    }
    const reply = m.takeReply();
    this.draft = '';
    this.attachments = [];
    this.attachMenu = false;
    this.followBottom = true;
    m.send(text, files, 0, reply, note).catch((e: Error) => {
    });
    setTimeout(() => {
      this.scrollLatest();
    }, 80);
  }

  private cancelRecording(): void {
    if (this.finishingVoice || this.rec().phase === 'finishing') {
      return;
    }
    this.rec().cancel();
  }

  private stopGeneration(): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    m.stop().catch((e: Error) => {
    });
  }

  private retryLast(): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    m.retryLast().catch((e: Error) => {
    });
  }

  private canSend(): boolean {
    return this.draft.trim().length > 0 || (this.attachments.length > 0 && this.supportsAttachments());
  }

  private modelSelected(id: string): boolean {
    return this.currentModelId() === id;
  }

  private effortSelected(effort: string): boolean {
    return this.effortValue() === effort;
  }

  private speedSelected(speed: string): boolean {
    return this.speedValue() === speed;
  }

  private projectSelected(id: string | null): boolean {
    if (!this.ticked()) {
      return false;
    }
    const m = this.model;
    const wid = m === null ? null : m.workspaceId();
    return wid === id;
  }

  build() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column() {
        Row() {
          Button('‹')
            .fontSize(24)
            .fontColor(this.p().foreground)
            .backgroundColor(Color.Transparent)
            .width(36)
            .height(38)
            .padding(0)
            .onClick(() => {
              this.stopVoiceForSwitch();
              this.app.closeThread();
            })
          Column() {
            Text(this.title())
              .fontSize(17)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().foreground)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .width('100%')
            if (this.headerSubtitle().length > 0) {
              Text(this.headerSubtitle())
                .fontSize(11)
                .fontColor(this.hasModel() && this.m().isGenerating ? this.p().statusWaiting : this.p().mutedForeground)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .width('100%')
                .margin({ top: 1 })
            }
          }
          .alignItems(HorizontalAlign.Start)
          .layoutWeight(1)
          .padding({ left: 2, right: 8 })
          .onClick(() => {
            this.openSheet('options');
          })
          if (this.hasModel() && this.m().loaded) {
            Button(this.modelChipLabel())
              .fontSize(12)
              .fontColor(this.p().foreground)
              .backgroundColor(this.p().secondary)
              .borderRadius(14)
              .height(32)
              .padding({ left: 10, right: 10 })
              .onClick(() => {
                this.openSheet('model');
              })
          }
          Button('⋯')
            .fontSize(18)
            .fontColor(this.p().foreground)
            .backgroundColor(Color.Transparent)
            .width(34)
            .height(38)
            .padding(0)
            .margin({ left: 2 })
            .onClick(() => {
              this.openSheet('options');
            })
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
        .padding({ left: 8, right: 8, top: 10, bottom: 8 })

        if (this.showOfflineBanner()) {
          Row() {
            Text(this.statusLabel())
              .fontSize(12)
              .fontColor(this.p().foreground)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
            Button('Retry')
              .fontSize(12)
              .fontColor(this.p().foreground)
              .backgroundColor(this.p().secondary)
              .height(28)
              .borderRadius(12)
              .onClick(() => {
                this.app.retryConnection();
              })
          }
          .width('100%')
          .padding({ left: 16, right: 12, top: 8, bottom: 8 })
          .backgroundColor(this.p().card)
          .border({ width: { top: 1, bottom: 1 }, color: this.p().border })
        }

        if (this.generalNoticeText().length > 0) {
          Row() {
            Text(this.generalNoticeText())
              .fontSize(12)
              .fontColor(this.p().destructive)
              .layoutWeight(1)
            Button('Dismiss')
              .fontSize(12)
              .fontColor(this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .height(28)
              .onClick(() => {
                this.app.dismissGeneralNotice();
              })
          }
          .width('100%')
          .padding({ left: 16, right: 12, top: 8, bottom: 8 })
          .backgroundColor(this.p().card)
        }

        if (!this.hasModel()) {
          Column() {
            LoadingProgress()
              .width(28)
              .height(28)
              .color(this.p().mutedForeground)
            Text('Opening chat…')
              .fontSize(13)
              .fontColor(this.p().mutedForeground)
              .margin({ top: 8 })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else if (!this.m().loaded && this.m().loadError === null) {
          Column() {
            LoadingProgress()
              .width(28)
              .height(28)
              .color(this.p().mutedForeground)
            Text('Loading messages…')
              .fontSize(13)
              .fontColor(this.p().mutedForeground)
              .margin({ top: 8 })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else if (!this.m().loaded && this.m().loadError !== null) {
          Column() {
            Text('Couldn’t load this chat')
              .fontSize(16)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().foreground)
            Text(this.m().loadError ?? '')
              .fontSize(13)
              .fontColor(this.p().mutedForeground)
              .textAlign(TextAlign.Center)
              .margin({ top: 6 })
            Button('Try again')
              .fontSize(14)
              .fontColor(this.p().primaryForeground)
              .backgroundColor(this.p().primary)
              .height(40)
              .borderRadius(14)
              .margin({ top: 14 })
              .onClick(() => {
                this.m().load();
              })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .padding({ left: 24, right: 24 })
        } else if (this.rows.length === 0) {
          Column() {
            Text('Say something to Alma')
              .fontSize(17)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().foreground)
            Text('Messages stay end-to-end encrypted on their way to your computer.')
              .fontSize(13)
              .lineHeight(19)
              .fontColor(this.p().mutedForeground)
              .textAlign(TextAlign.Center)
              .margin({ top: 8 })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
          .padding({ left: 32, right: 32 })
        } else {
          List({ space: 0, scroller: this.scroller }) {
            if (this.m().earlierCount > 0) {
              ListItem() {
                Row() {
                  Button(this.m().loadingEarlier ? 'Loading…' : 'Load earlier messages')
                    .fontSize(12)
                    .fontColor(this.p().foreground2)
                    .backgroundColor(this.p().secondary)
                    .height(32)
                    .borderRadius(14)
                    .enabled(!this.m().loadingEarlier)
                    .onClick(() => {
                      this.m().loadEarlier().catch((e: Error) => {
                      });
                    })
                }
                .width('100%')
                .justifyContent(FlexAlign.Center)
                .padding({ top: 8, bottom: 4 })
              }
            }
            ForEach(this.rows, (row: MessageRowState) => {
              ListItem() {
                MessageRow({ state: row, model: this.model })
              }
            }, (row: MessageRowState) => row.key)
            if (this.m().compaction === 'running') {
              ListItem() {
                Row() {
                  LoadingProgress()
                    .width(16)
                    .height(16)
                    .color(this.p().mutedForeground)
                  Text('Compacting context…')
                    .fontSize(12)
                    .fontColor(this.p().mutedForeground)
                    .margin({ left: 8 })
                }
                .width('100%')
                .justifyContent(FlexAlign.Center)
                .padding({ top: 8, bottom: 8 })
              }
            }
          }
          .width('100%')
          .layoutWeight(1)
          .scrollBar(BarState.Off)
          .edgeEffect(EdgeEffect.Spring)
          .onScrollStop(() => {
            this.followBottom = this.scroller.isAtEnd();
          })
        }

        Column({ space: 6 }) {
          if (this.hasModel() && this.m().lastError !== null) {
            Column() {
              Text(this.m().lastError ?? '')
                .fontSize(12)
                .fontColor(this.p().destructive)
                .width('100%')
              Row({ space: 6 }) {
                if (this.m().hasUnsent()) {
                  Button('Retry')
                    .fontSize(12)
                    .fontColor(this.p().primaryForeground)
                    .backgroundColor(this.p().primary)
                    .height(30)
                    .borderRadius(12)
                    .onClick(() => {
                      this.retryLast();
                    })
                  Button('Edit')
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(30)
                    .borderRadius(12)
                    .onClick(() => {
                      this.m().editUnsent();
                    })
                  Button('Discard')
                    .fontSize(12)
                    .fontColor(this.p().destructive)
                    .backgroundColor(this.p().secondary)
                    .height(30)
                    .borderRadius(12)
                    .onClick(() => {
                      this.m().discardUnsent();
                    })
                } else {
                  Button('Retry')
                    .fontSize(12)
                    .fontColor(this.p().primaryForeground)
                    .backgroundColor(this.p().primary)
                    .height(30)
                    .borderRadius(12)
                    .onClick(() => {
                      this.retryLast();
                    })
                }
              }
              .width('100%')
              .margin({ top: 6 })
            }
            .width('100%')
            .padding({ left: 16, right: 16, top: 8, bottom: 8 })
            .backgroundColor(this.p().card)
            .border({ width: { top: 1 }, color: this.p().border })
          }

          if (this.hasModel() && this.m().retryStatus !== null) {
            Text(this.retryLabel())
              .fontSize(12)
              .fontColor(this.p().statusWaiting)
              .width('100%')
              .padding({ left: 16, right: 16, top: 6, bottom: 2 })
          }

          if (this.hasModel() && this.m().stoppedUnprocessedSteerCount > 0) {
            Row() {
              Text('A steering message wasn’t processed.')
                .fontSize(12)
                .fontColor(this.p().foreground2)
                .layoutWeight(1)
              Button('Dismiss')
                .fontSize(12)
                .fontColor(this.p().mutedForeground)
                .backgroundColor(Color.Transparent)
                .height(28)
                .onClick(() => {
                  this.m().dismissStoppedSteerNotice();
                })
            }
            .width('100%')
            .padding({ left: 16, right: 12, top: 4, bottom: 4 })
          }

          if (this.hasModel() && this.m().compaction.length > 0 && this.m().compaction !== 'running') {
            Text(this.compactionLabel())
              .fontSize(12)
              .fontColor(this.m().compaction === 'failed' ? this.p().destructive : this.p().statusDone)
              .width('100%')
              .padding({ left: 16, right: 16, top: 4, bottom: 2 })
          }

          if (this.hasModel() && this.m().editing !== null) {
            Row() {
              Text('Editing message')
                .fontSize(12)
                .fontColor(this.p().foreground2)
                .layoutWeight(1)
              Button('Cancel')
                .fontSize(12)
                .fontColor(this.p().mutedForeground)
                .backgroundColor(Color.Transparent)
                .height(28)
                .onClick(() => {
                  this.m().cancelEdit();
                })
            }
            .width('100%')
            .padding({ left: 16, right: 12, top: 2, bottom: 2 })
          }

          if (this.hasModel() && this.m().replying !== null) {
            Row() {
              Text(this.replyBanner())
                .fontSize(12)
                .fontColor(this.p().foreground2)
                .maxLines(2)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .layoutWeight(1)
              Button('Cancel')
                .fontSize(12)
                .fontColor(this.p().mutedForeground)
                .backgroundColor(Color.Transparent)
                .height(28)
                .onClick(() => {
                  this.m().cancelReply();
                })
            }
            .width('100%')
            .padding({ left: 16, right: 12, top: 2, bottom: 2 })
          }

          if (this.hasModel() && this.m().queued.length > 0) {
            Column({ space: 4 }) {
              ForEach(this.m().queued, (q: QueuedSend) => {
                Row() {
                  Column({ space: 1 }) {
                    Text(q.text.length > 0 ? q.text : 'Attachment')
                      .fontSize(12)
                      .fontColor(this.p().foreground2)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .width('100%')
                    if (q.files.length > 0) {
                      Text(String(q.files.length) + (q.files.length === 1 ? ' file' : ' files') + ' attached')
                        .fontSize(10)
                        .fontColor(this.p().mutedForeground)
                        .maxLines(1)
                        .width('100%')
                    }
                  }
                  .alignItems(HorizontalAlign.Start)
                  .layoutWeight(1)
                  Button('Send now')
                    .fontSize(11)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(26)
                    .borderRadius(12)
                    .onClick(() => {
                      this.m().sendQueued(q.id).catch((e: Error) => {
                      });
                    })
                  Button('×')
                    .fontSize(13)
                    .fontColor(this.p().mutedForeground)
                    .backgroundColor(Color.Transparent)
                    .height(26)
                    .width(28)
                    .onClick(() => {
                      this.m().unqueue(q.id);
                    })
                }
                .width('100%')
              }, (q: QueuedSend) => q.id + '|' + q.text + '|' + String(q.files.length))
            }
            .width('100%')
            .padding({ left: 16, right: 12, top: 2, bottom: 2 })
          }

          if (this.hasModel() && this.m().loaded) {
            Scroll() {
              Row({ space: 6 }) {
                Button(this.modelChipLabel())
                  .fontSize(12)
                  .fontColor(this.p().foreground)
                  .backgroundColor(this.p().secondary)
                  .height(28)
                  .borderRadius(14)
                  .padding({ left: 10, right: 10 })
                  .onClick(() => {
                    this.openSheet('model');
                  })
                if (this.hasReasoning()) {
                  Button('Effort: ' + this.effortLabel())
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(28)
                    .borderRadius(14)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.openSheet('effort');
                    })
                }
                if (this.hasFast()) {
                  Button(this.speedLabel())
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(28)
                    .borderRadius(14)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.openSheet('speed');
                    })
                }
                if (this.workspaces().length > 0 || this.m().workspaceId() !== null) {
                  Button('Project: ' + this.projectLabel())
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(28)
                    .borderRadius(14)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.openSheet('project');
                    })
                }
              }
            }
            .scrollable(ScrollDirection.Horizontal)
            .scrollBar(BarState.Off)
            .width('100%')
            .padding({ left: 12, right: 12 })
          }

          Column({ space: 6 }) {
            if (this.attachments.length > 0) {
              Scroll() {
                Row({ space: 8 }) {
                  ForEach(this.attachments, (f: ComposerFile, index: number) => {
                    Row({ space: 6 }) {
                      if (this.isImageFile(f)) {
                        Image(f.dataURL)
                          .width(42)
                          .height(42)
                          .objectFit(ImageFit.Cover)
                          .borderRadius(8)
                      } else {
                        Stack() {
                          Text(this.attachmentKindLabel(f))
                            .fontSize(this.attachmentKindLabel(f).length > 4 ? 8 : 10)
                            .fontWeight(FontWeight.Bold)
                            .fontColor(this.p().primaryForeground)
                            .maxLines(1)
                        }
                        .width(42)
                        .height(42)
                        .backgroundColor(this.p().primary)
                        .borderRadius(8)
                      }
                      Column({ space: 2 }) {
                        Text(this.attachmentLabel(f))
                          .fontSize(11)
                          .fontColor(this.p().foreground)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                          .width(104)
                        Text(this.attachmentKindLabel(f))
                          .fontSize(9)
                          .fontColor(this.p().mutedForeground)
                          .maxLines(1)
                          .width(104)
                      }
                      .alignItems(HorizontalAlign.Start)
                      Button('×')
                        .fontSize(14)
                        .fontColor(this.p().mutedForeground)
                        .backgroundColor(Color.Transparent)
                        .width(22)
                        .height(26)
                        .padding(0)
                        .onClick(() => {
                          this.removeAttachment(index);
                        })
                    }
                    .padding({ left: 6, right: 2, top: 5, bottom: 5 })
                    .backgroundColor(this.p().card)
                    .border({ width: 1, color: this.p().border })
                    .borderRadius(12)
                    .alignItems(VerticalAlign.Center)
                  }, (f: ComposerFile, index: number) => String(index) + '|' + f.filename + '|' + String(f.dataURL.length))
                }
              }
              .scrollable(ScrollDirection.Horizontal)
              .scrollBar(BarState.Off)
              .width('100%')
              .padding({ left: 4, right: 4 })
            }
            if (this.attachMenu) {
              Scroll() {
                Row({ space: 6 }) {
                  Button('Photos')
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(30)
                    .borderRadius(15)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.addPhotos();
                    })
                  Button('Take Photo')
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(30)
                    .borderRadius(15)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.takePhoto();
                    })
                  Button('Choose File')
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(30)
                    .borderRadius(15)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.chooseFiles();
                    })
                  Button('Paste Image')
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(30)
                    .borderRadius(15)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.pasteImage();
                    })
                }
              }
              .scrollable(ScrollDirection.Horizontal)
              .scrollBar(BarState.Off)
              .width('100%')
              .padding({ left: 4, right: 4 })
            }
            if (this.recordingVisible()) {
              if (this.recPhase() === 'requesting' || this.recPhase() === 'starting') {
                Row({ space: 8 }) {
                  LoadingProgress()
                    .width(16)
                    .height(16)
                    .color(this.p().mutedForeground)
                  Text('Starting…')
                    .fontSize(13)
                    .fontColor(this.p().mutedForeground)
                    .layoutWeight(1)
                    .maxLines(1)
                  Button('Cancel')
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(32)
                    .borderRadius(16)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.cancelRecording();
                    })
                }
                .width('100%')
                .height(40)
                .alignItems(VerticalAlign.Center)
              } else if (this.recPhase() === 'finishing' || this.finishingVoice) {
                Row({ space: 8 }) {
                  LoadingProgress()
                    .width(16)
                    .height(16)
                    .color(this.p().mutedForeground)
                  Text('Finishing…')
                    .fontSize(13)
                    .fontColor(this.p().mutedForeground)
                    .layoutWeight(1)
                    .maxLines(1)
                }
                .width('100%')
                .height(40)
                .alignItems(VerticalAlign.Center)
              } else {
                Row({ space: 6 }) {
                  Column()
                    .width(8)
                    .height(8)
                    .borderRadius(4)
                    .backgroundColor(this.p().destructive)
                  Row({ space: 2 }) {
                    ForEach(this.recBars(), (v: number, i: number) => {
                      Column()
                        .width(2.5)
                        .height(this.recBarHeight(v))
                        .borderRadius(1.25)
                        .backgroundColor(this.p().destructive)
                    }, (v: number, i: number) => String(i) + ':' + String(v))
                  }
                  .width(88)
                  .height(22)
                  .alignItems(VerticalAlign.Center)
                  Text(VoiceNote.clock(this.recElapsedSeconds()))
                    .fontSize(13)
                    .fontColor(this.p().foreground)
                    .layoutWeight(1)
                    .maxLines(1)
                  Button('Cancel')
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(32)
                    .borderRadius(16)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.cancelRecording();
                    })
                  Button('Send')
                    .fontSize(12)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.p().primaryForeground)
                    .backgroundColor(this.p().primary)
                    .height(32)
                    .borderRadius(16)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.finishVoice(false);
                    })
                }
                .width('100%')
                .height(40)
                .alignItems(VerticalAlign.Center)
              }
            } else {
              Row() {
                Button('+')
                  .fontSize(20)
                  .fontColor(this.p().foreground)
                  .backgroundColor(Color.Transparent)
                  .width(32)
                  .height(36)
                  .padding(0)
                  .enabled(this.hasModel() && this.m().loaded)
                  .onClick(() => {
                    if (this.attachBlocked()) {
                      return;
                    }
                    this.attachMenu = !this.attachMenu;
                  })
                TextArea({ text: this.draft, placeholder: 'Message Alma…' })
                  .layoutWeight(1)
                  .fontSize(15)
                  .fontColor(this.p().foreground)
                  .placeholderColor(this.p().mutedForeground)
                  .backgroundColor(Color.Transparent)
                  .borderRadius(18)
                  .padding({ left: 4, right: 8, top: 9, bottom: 9 })
                  .constraintSize({ minHeight: 40, maxHeight: 120 })
                  .onChange((value: string) => {
                    this.draft = value;
                  })
                if (this.canRecord()) {
                  Button('Mic')
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(36)
                    .borderRadius(18)
                    .padding({ left: 10, right: 10 })
                    .margin({ left: 4 })
                    .onClick(() => {
                      this.startRecording();
                    })
                }
                if (this.hasModel() && this.m().isGenerating) {
                  Button('Stop')
                    .fontSize(12)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .height(36)
                    .borderRadius(18)
                    .padding({ left: 10, right: 10 })
                    .onClick(() => {
                      this.stopGeneration();
                    })
                  if (this.canSend()) {
                    Button('Queue')
                      .fontSize(12)
                      .fontColor(this.p().foreground)
                      .backgroundColor(this.p().secondary)
                      .height(36)
                      .borderRadius(18)
                      .padding({ left: 10, right: 10 })
                      .margin({ left: 4 })
                      .onClick(() => {
                        this.submit(true);
                      })
                    Button('Steer')
                      .fontSize(12)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.p().primaryForeground)
                      .backgroundColor(this.p().primary)
                      .height(36)
                      .borderRadius(18)
                      .padding({ left: 10, right: 10 })
                      .margin({ left: 4 })
                      .onClick(() => {
                        this.submit(false);
                      })
                  }
                } else {
                  Button('Send')
                    .fontSize(13)
                    .fontWeight(FontWeight.Medium)
                    .fontColor(this.canSend() ? this.p().primaryForeground : this.p().mutedForeground)
                    .backgroundColor(this.canSend() ? this.p().primary : this.p().secondary)
                    .height(36)
                    .borderRadius(18)
                    .padding({ left: 12, right: 12 })
                    .enabled(this.canSend())
                    .onClick(() => {
                      this.submit(false);
                    })
                }
              }
              .width('100%')
              .alignItems(VerticalAlign.Bottom)
            }
          }
          .width('100%')
          .padding({ left: 6, right: 6, top: 6, bottom: 6 })
          .backgroundColor(this.p().composer)
          .borderRadius(Theme.composerRadius)
          .margin({ left: 12, right: 12, bottom: 10 })
        }
        .width('100%')
      }
      .width('100%')
      .height('100%')
      .backgroundColor(this.p().background)

      if (this.sheet.length > 0) {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor(this.p().overlay)
          .onClick(() => {
            this.sheet = '';
          })
        Column() {
          Row() {
            Text(this.sheetTitle())
              .fontSize(18)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().foreground)
              .layoutWeight(1)
            Button('Close')
              .fontSize(13)
              .fontColor(this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .height(30)
              .onClick(() => {
                this.sheet = '';
              })
          }
          .width('100%')
          .margin({ bottom: 10 })

          Scroll() {
            Column({ space: 6 }) {
              if (this.sheet === 'model') {
                if (this.models().length === 0) {
                  Text('No models are available from this computer yet.')
                    .fontSize(13)
                    .fontColor(this.p().mutedForeground)
                    .width('100%')
                    .padding(12)
                }
                ForEach(this.models(), (info: ModelInfo) => {
                  Row() {
                    Column() {
                      Text(info.name)
                        .fontSize(15)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.p().foreground)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .width('100%')
                      Text(info.providerName + (info.reasoning ? ' · reasoning' : '') + (info.fast ? ' · fast' : '') + (info.vision ? ' · vision' : ''))
                        .fontSize(11)
                        .fontColor(this.p().mutedForeground)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .width('100%')
                        .margin({ top: 2 })
                    }
                    .alignItems(HorizontalAlign.Start)
                    .layoutWeight(1)
                    if (this.modelSelected(info.id())) {
                      Text('✓')
                        .fontSize(15)
                        .fontColor(this.p().statusDone)
                        .margin({ left: 8 })
                    }
                  }
                  .width('100%')
                  .padding({ left: 12, right: 12, top: 9, bottom: 9 })
                  .backgroundColor(this.modelSelected(info.id()) ? this.p().secondary : this.p().card)
                  .borderRadius(12)
                  .onClick(() => {
                    this.pickModel(info.id());
                  })
                }, (info: ModelInfo) => info.id() + '|' + info.name + '|' + (this.modelSelected(info.id()) ? '1' : '0'))
              } else if (this.sheet === 'effort') {
                ForEach(this.effortOptions(), (effort: string) => {
                  Row() {
                    Text(effort)
                      .fontSize(15)
                      .fontColor(this.p().foreground)
                      .layoutWeight(1)
                    if (this.effortSelected(effort)) {
                      Text('✓')
                        .fontSize(15)
                        .fontColor(this.p().statusDone)
                    }
                  }
                  .width('100%')
                  .padding({ left: 12, right: 12, top: 11, bottom: 11 })
                  .backgroundColor(this.effortSelected(effort) ? this.p().secondary : this.p().card)
                  .borderRadius(12)
                  .onClick(() => {
                    this.pickEffort(effort);
                  })
                }, (effort: string) => effort + '|' + (this.effortSelected(effort) ? '1' : '0'))
              } else if (this.sheet === 'speed') {
                ForEach(this.speedOptions(), (speed: string) => {
                  Row() {
                    Text(speed)
                      .fontSize(15)
                      .fontColor(this.p().foreground)
                      .layoutWeight(1)
                    if (this.speedSelected(speed)) {
                      Text('✓')
                        .fontSize(15)
                        .fontColor(this.p().statusDone)
                    }
                  }
                  .width('100%')
                  .padding({ left: 12, right: 12, top: 11, bottom: 11 })
                  .backgroundColor(this.speedSelected(speed) ? this.p().secondary : this.p().card)
                  .borderRadius(12)
                  .onClick(() => {
                    this.pickSpeed(speed);
                  })
                }, (speed: string) => speed + '|' + (this.speedSelected(speed) ? '1' : '0'))
              } else if (this.sheet === 'project') {
                Row() {
                  Text('No project')
                    .fontSize(15)
                    .fontColor(this.p().foreground)
                    .layoutWeight(1)
                  if (this.projectSelected(null)) {
                    Text('✓')
                      .fontSize(15)
                      .fontColor(this.p().statusDone)
                  }
                }
                .width('100%')
                .padding({ left: 12, right: 12, top: 11, bottom: 11 })
                .backgroundColor(this.projectSelected(null) ? this.p().secondary : this.p().card)
                .borderRadius(12)
                .onClick(() => {
                  this.pickProject(null);
                })
                ForEach(this.workspaces(), (w: Workspace) => {
                  Row() {
                    Column() {
                      Text(w.displayName())
                        .fontSize(15)
                        .fontColor(this.p().foreground)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .width('100%')
                      if (w.path.length > 0) {
                        Text(w.path)
                          .fontSize(11)
                          .fontColor(this.p().mutedForeground)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                          .width('100%')
                          .margin({ top: 2 })
                      }
                    }
                    .alignItems(HorizontalAlign.Start)
                    .layoutWeight(1)
                    if (this.projectSelected(w.id)) {
                      Text('✓')
                        .fontSize(15)
                        .fontColor(this.p().statusDone)
                        .margin({ left: 8 })
                    }
                  }
                  .width('100%')
                  .padding({ left: 12, right: 12, top: 9, bottom: 9 })
                  .backgroundColor(this.projectSelected(w.id) ? this.p().secondary : this.p().card)
                  .borderRadius(12)
                  .onClick(() => {
                    this.pickProject(w.id);
                  })
                }, (w: Workspace) => w.id + '|' + w.name + '|' + (this.projectSelected(w.id) ? '1' : '0'))
              } else {
                if (this.hasModel() && this.m().contextUsage !== null) {
                  Column() {
                    Text('Context window')
                      .fontSize(12)
                      .fontColor(this.p().mutedForeground)
                      .width('100%')
                    Text(this.contextLine())
                      .fontSize(14)
                      .fontColor(this.p().foreground)
                      .width('100%')
                      .margin({ top: 3 })
                  }
                  .width('100%')
                  .padding(12)
                  .backgroundColor(this.p().card)
                  .borderRadius(12)
                  .alignItems(HorizontalAlign.Start)
                }
                if (this.hasModel()) {
                  Button(this.m().compaction === 'running' ? 'Compacting…' : 'Compact context')
                    .width('100%')
                    .height(42)
                    .fontSize(14)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .borderRadius(12)
                    .enabled(this.m().compaction !== 'running' && this.m().messages.length > 1 && this.m().thread !== null)
                    .onClick(() => {
                      this.compactChat();
                    })
                  if (this.m().thread !== null) {
                    Text('Chat title')
                      .fontSize(12)
                      .fontColor(this.p().mutedForeground)
                      .width('100%')
                      .margin({ top: 6 })
                    TextInput({ text: this.renameText, placeholder: 'Chat title' })
                      .width('100%')
                      .height(42)
                      .fontSize(14)
                      .fontColor(this.p().foreground)
                      .placeholderColor(this.p().mutedForeground)
                      .backgroundColor(this.p().card)
                      .borderRadius(12)
                      .border({ width: 1, color: this.p().input })
                      .onChange((value: string) => {
                        this.renameText = value;
                      })
                    Button('Save title')
                      .width('100%')
                      .height(40)
                      .fontSize(14)
                      .fontColor(this.p().primaryForeground)
                      .backgroundColor(this.p().primary)
                      .borderRadius(12)
                      .margin({ top: 4 })
                      .enabled(this.renameText.trim().length > 0)
                      .onClick(() => {
                        this.saveRename();
                      })
                  }
                  Button('Retry last response')
                    .width('100%')
                    .height(42)
                    .fontSize(14)
                    .fontColor(this.p().foreground)
                    .backgroundColor(this.p().secondary)
                    .borderRadius(12)
                    .margin({ top: 6 })
                    .enabled(!this.m().isGenerating)
                    .onClick(() => {
                      this.sheet = '';
                      this.retryLast();
                    })
                  Button('Delete chat')
                    .width('100%')
                    .height(42)
                    .fontSize(14)
                    .fontColor(this.p().destructive)
                    .backgroundColor(this.p().secondary)
                    .borderRadius(12)
                    .margin({ top: 6 })
                    .onClick(() => {
                      this.confirmDeleteChat();
                    })
                }
              }
            }
            .width('100%')
          }
          .width('100%')
          .scrollBar(BarState.Off)
          .constraintSize({ maxHeight: 480 })
        }
        .width('100%')
        .padding({ left: 18, right: 18, top: 18, bottom: 24 })
        .backgroundColor(this.p().popover)
        .borderRadius({ topLeft: 22, topRight: 22 })
        .border({ width: { top: 1 }, color: this.p().border })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.p().background)
  }
}
