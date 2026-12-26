import { parseIsoOr, randomUuid } from './Bytes';
import { Backend, DirectBackend, RelayBackend } from './Backend';
import { RelayError, errorMessage, isRelayError } from './Errors';
import { J } from './Json';
import { BackendIdentity, DeviceIdentity, MacIdentity, Pairing, PairingLink, PairingStore } from './Pairing';
import { Store } from './Store';
import { MacScope, SendOutbox } from './Support';
import { AlmaAPI, AppSettings, ContextUsage } from './AlmaAPI';
import { ChatMessage, ChatThread, MessageRole, ModelInfo, ThreadLabel, Workspace, collapseWhitespace } from './Models';
import { LocalNotify } from './LocalNotify';
import { ThreadEvent, ThreadSocket } from './ThreadSocket';
import { ThreadHost, ThreadModel } from './ThreadModel';
import { VoiceNotePlayer } from './VoicePlayer';
import { VoiceRecorder } from './VoiceRecorder';

export class ConnectionStatus {
  kind: string = 'unpaired';
  detail: string = '';

  constructor(kind: string, detail: string) {
    this.kind = kind;
    this.detail = detail;
  }

  isOnline(): boolean {
    return this.kind === 'online';
  }

  label(): string {
    if (this.kind === 'online') {
      return 'Connected';
    }
    if (this.kind === 'connecting') {
      return 'Connecting…';
    }
    if (this.kind === 'offline') {
      return this.detail.length > 0 ? this.detail : 'Offline';
    }
    return 'Not paired';
  }
}

export class AppModel implements ThreadHost {
  private static instance: AppModel | null = null;

  static shared(): AppModel {
    if (AppModel.instance === null) {
      AppModel.instance = new AppModel();
    }
    return AppModel.instance;
  }

  pairings: Pairing[] = [];
  pairing: Pairing | null = null;
  backend: Backend | null = null;
  api: AlmaAPI | null = null;
  socket: ThreadSocket | null = null;
  status: ConnectionStatus = new ConnectionStatus('unpaired', '');

  settings: AppSettings = new AppSettings(null);
  settingsFresh: boolean = false;
  models: ModelInfo[] = [];
  threads: ChatThread[] = [];
  workspaces: Workspace[] = [];
  threadLabels: ThreadLabel[] = [];
  threadsLoaded: boolean = false;
  generatingIds: Set<string> = new Set<string>();
  generatingIdsCurrent: boolean = false;
  generatingSeenAt: Map<string, number> = new Map<string, number>();

  selectedModel: string | null = null;
  reasoningEffort: string | null = null;
  fastMode: boolean | null = null;
  ultrafast: boolean = false;

  openThreadId: string | null = null;
  settingsOpen: boolean = false;
  pairingNotice: string | null = null;
  generalNotice: string | null = null;
  systemDark: boolean = false;
  themeMode: string = 'system';
  deletedTick: number = 0;
  tick: number = 0;
  connectionEpoch: number = 0;
  lightboxUrl: string | null = null;
  tableMarkdown: string | null = null;
  browserUrl: string | null = null;
  foreground: boolean = true;
  notificationsEnabled: boolean | null = null;
  private pendingThreadId: string | null = null;

  private threadModels: Map<string, ThreadModel> = new Map<string, ThreadModel>();
  private listeners: Map<string, () => void> = new Map<string, () => void>();
  private pendingFavorites: Map<string, boolean> = new Map<string, boolean>();
  private heldActivity: Map<string, number> = new Map<string, number>();

  private threadsFetchSeq: number = 0;
  private settingsFetchSeq: number = 0;
  private workspacesFetchSeq: number = 0;
  private modelsFetchSeq: number = 0;

  private bootstrapRetryTimer: number = -1;
  private bootstrapRetryDelay: number = 2;
  private offlineTimer: number = -1;

  private constructor() {
    this.init();
  }

  // MARK: Listeners

  addListener(id: string, fn: () => void): void {
    this.listeners.set(id, fn);
  }

  removeListener(id: string): void {
    this.listeners.delete(id);
  }

  notify(): void {
    this.tick++;
    const fns: (() => void)[] = [];
    this.listeners.forEach((fn: () => void) => {
      fns.push(fn);
    });
    for (const fn of fns) {
      try {
        fn();
      } catch (e) {
      }
    }
  }

  // MARK: Init and pairing

  private init(): void {
    const savedTheme = Store.kv.get('ui.theme');
    if (savedTheme === 'light' || savedTheme === 'dark' || savedTheme === 'system') {
      this.themeMode = savedTheme;
    }
    this.pairings = PairingStore.loadAll();
    let activeId = PairingStore.activeId();
    let active = this.findPairing(activeId);
    if (active === null && this.pairings.length > 0) {
      active = this.pairings[0];
    }
    if (active !== null) {
      const drop = PairingStore.duplicates(this.pairings, active.id);
      if (drop.length > 0) {
        for (const id of drop) {
          PairingStore.remove(id);
          this.clearMacPrefs(id);
        }
        this.pairings = PairingStore.loadAll();
        active = this.findPairing(active.id);
        if (active === null && this.pairings.length > 0) {
          active = this.pairings[0];
        }
      }
    }
    this.pairing = active;
    if (active !== null) {
      PairingStore.setActiveId(active.id);
    }
    this.loadMacPrefs();
    if (this.pairing !== null) {
      this.connect();
    }
  }

  private findPairing(id: string | null): Pairing | null {
    if (id === null) {
      return null;
    }
    for (const p of this.pairings) {
      if (p.id === id) {
        return p;
      }
    }
    return null;
  }

  setSystemDark(dark: boolean): void {
    if (this.systemDark !== dark) {
      this.systemDark = dark;
      this.notify();
    }
  }

  setThemeMode(mode: string): void {
    if (mode !== 'light' && mode !== 'dark' && mode !== 'system') {
      return;
    }
    this.themeMode = mode;
    Store.kv.set('ui.theme', mode);
    this.notify();
  }

  darkTheme(): boolean {
    const mode = this.themeMode;
    if (mode === 'dark') {
      return true;
    }
    if (mode === 'light') {
      return false;
    }
    if (this.settings.theme === 'dark') {
      return true;
    }
    if (this.settings.theme === 'light') {
      return false;
    }
    return this.systemDark;
  }

  openLink(url: string): boolean {
    return this.pair(url);
  }

  openLightbox(url: string): void {
    if (url.length === 0) {
      return;
    }
    this.lightboxUrl = url;
    this.notify();
  }

  closeLightbox(): void {
    if (this.lightboxUrl === null) {
      return;
    }
    this.lightboxUrl = null;
    this.notify();
  }

  openTable(markdown: string): void {
    if (markdown.trim().length === 0) {
      return;
    }
    this.tableMarkdown = markdown;
    this.notify();
  }

  closeTable(): void {
    if (this.tableMarkdown === null) {
      return;
    }
    this.tableMarkdown = null;
    this.notify();
  }

  openBrowser(url: string): boolean {
    const lower = url.trim().toLowerCase();
    if (!lower.startsWith('http://') && !lower.startsWith('https://')) {
      return false;
    }
    this.browserUrl = url.trim();
    this.notify();
    return true;
  }

  closeBrowser(): void {
    if (this.browserUrl === null) {
      return;
    }
    this.browserUrl = null;
    this.notify();
  }

  pair(rawLink: string): boolean {
    const link = PairingLink.parse(rawLink);
    if (link === null) {
      this.pairingNotice = 'This pairing link is not valid.';
      this.notify();
      return false;
    }
    const p = PairingStore.save(link);
    this.pairingNotice = null;
    this.pairings = PairingStore.loadAll();
    this.switchTo(p.id, true);
    return true;
  }

  pairWithLink(link: PairingLink): Pairing {
    const p = PairingStore.save(link);
    this.pairingNotice = null;
    this.pairings = PairingStore.loadAll();
    this.switchTo(p.id, true);
    return p;
  }

  switchTo(id: string, force: boolean = false): void {
    const p = this.findPairing(id);
    if (p === null) {
      return;
    }
    if (!force && this.pairing !== null && this.pairing.id === id) {
      return;
    }
    PairingStore.setActiveId(id);
    this.disconnect();
    this.resetMacState();
    this.pairing = p;
    this.loadMacPrefs();
    this.connect();
    this.notify();
  }

  unpair(): void {
    if (this.pairing !== null) {
      this.forget(this.pairing.id);
    }
  }

  forget(id: string): void {
    const target = this.findPairing(id);
    if (target === null) {
      return;
    }
    const isActive = this.pairing !== null && this.pairing.id === id;
    DeviceIdentity.forget(target.link);
    PairingStore.remove(id);
    this.clearMacPrefs(id);
    this.pairings = PairingStore.loadAll();
    if (!isActive) {
      if (this.pairing !== null) {
        const refreshed = this.findPairing(this.pairing.id);
        if (refreshed !== null) {
          this.pairing = refreshed;
        }
      }
      this.notify();
      return;
    }
    if (this.pairings.length > 0) {
      this.switchTo(this.pairings[0].id, true);
      return;
    }
    this.disconnect();
    this.resetMacState();
    this.pairing = null;
    PairingStore.setActiveId(null);
    this.loadMacPrefs();
    this.notify();
  }

  private removedByMacNow(id: string): void {
    const p = this.findPairing(id);
    if (p === null) {
      return;
    }
    DeviceIdentity.forget(p.link);
    this.forget(id);
  }

  private resetMacState(): void {
    this.cancelBootstrapRetry();
    this.cancelOfflineTimer();
    const models = this.openThreadModels();
    for (const m of models) {
      m.dispose();
    }
    this.threadModels.clear();
    this.threads = [];
    this.workspaces = [];
    this.threadLabels = [];
    this.threadsLoaded = false;
    this.pendingThreadId = null;
    this.models = [];
    this.settings = new AppSettings(null);
    this.settingsFresh = false;
    this.generatingIds = new Set<string>();
    this.generatingIdsCurrent = false;
    this.generatingSeenAt = new Map<string, number>();
    this.pendingFavorites = new Map<string, boolean>();
    this.heldActivity = new Map<string, number>();
    this.openThreadId = null;
    this.settingsOpen = false;
    this.threadsFetchSeq++;
    this.settingsFetchSeq++;
    this.workspacesFetchSeq++;
    this.modelsFetchSeq++;
    this.status = new ConnectionStatus('unpaired', '');
  }

  private loadMacPrefs(): void {
    if (this.pairing === null) {
      this.selectedModel = null;
      this.reasoningEffort = null;
      this.fastMode = null;
      this.ultrafast = false;
      return;
    }
    const id = this.pairing.id;
    this.selectedModel = Store.kv.get(MacScope.key('composer.model', id));
    const effort = Store.kv.get(MacScope.key('composer.effort', id));
    this.reasoningEffort = effort !== null && effort.length > 0 ? effort : null;
    const fast = Store.kv.get(MacScope.key('composer.fast', id));
    this.fastMode = fast === null ? null : fast === 'on';
    this.ultrafast = Store.kv.get(MacScope.key('composer.ultrafast', id)) === 'on';
  }

  private saveMacPref(value: string | null, base: string): void {
    if (this.pairing === null) {
      return;
    }
    const key = MacScope.key(base, this.pairing.id);
    if (value === null) {
      Store.kv.del(key);
    } else {
      Store.kv.set(key, value);
    }
  }

  private clearMacPrefs(id: string): void {
    Store.kv.del(MacScope.key('composer.model', id));
    Store.kv.del(MacScope.key('composer.effort', id));
    Store.kv.del(MacScope.key('composer.fast', id));
    Store.kv.del(MacScope.key('composer.ultrafast', id));
    Store.kv.del(MacScope.key(SendOutbox.base, id));
  }

  setSelectedModel(model: string | null): void {
    this.selectedModel = model;
    this.saveMacPref(model, 'composer.model');
    this.notify();
  }

  setReasoningEffort(effort: string | null): void {
    this.reasoningEffort = effort;
    this.saveMacPref(effort, 'composer.effort');
    this.notify();
  }

  setFastMode(fast: boolean | null): void {
    this.fastMode = fast;
    this.saveMacPref(fast === null ? null : (fast ? 'on' : 'off'), 'composer.fast');
    this.notify();
  }

  setUltrafast(on: boolean): void {
    this.ultrafast = on;
    this.saveMacPref(on ? 'on' : null, 'composer.ultrafast');
    this.notify();
  }

  composerSpeed(): string {
    if (this.fastMode === null) {
      return 'standard';
    }
    if (!this.fastMode) {
      return 'standard';
    }
    return this.ultrafast ? 'ultrafast' : 'fast';
  }

  setComposerSpeed(speed: string): void {
    const fast = speed !== 'standard';
    this.fastMode = fast;
    this.ultrafast = speed === 'ultrafast';
    this.saveMacPref(fast ? 'on' : 'off', 'composer.fast');
    this.saveMacPref(this.ultrafast ? 'on' : null, 'composer.ultrafast');
    this.notify();
  }

  // MARK: Connection

  private disconnect(): void {
    const sock = this.socket;
    const be = this.backend;
    this.socket = null;
    this.backend = null;
    this.api = null;
    this.cancelBootstrapRetry();
    this.cancelOfflineTimer();
    this.generatingIdsCurrent = false;
    if (sock !== null) {
      sock.removeListener('app');
      sock.stop().catch((e: Error) => {
      });
    }
    if (be !== null) {
      be.shutdown().catch((e: Error) => {
      });
    }
  }

  private connect(): void {
    const p = this.pairing;
    if (p === null || this.backend !== null) {
      return;
    }
    const pairingId = p.id;
    const identity = new BackendIdentity(DeviceIdentity.id(p.link), () => {
      setTimeout(() => {
        this.removedByMacNow(pairingId);
      }, 0);
    });
    const b: Backend = p.link.e2e
      ? new RelayBackend(p.link.target, p.link.code, identity)
      : new DirectBackend(p.link.target, identity);
    const s = new ThreadSocket(b);
    this.backend = b;
    this.api = new AlmaAPI(b, pairingId);
    this.socket = s;
    this.status = new ConnectionStatus('connecting', '');
    this.cancelOfflineTimer();
    s.addListener('app', (e: ThreadEvent) => {
      this.handle(e);
    });
    s.start();
    const api = this.api;
    this.bootstrap(api, b).catch((e: Error) => {
    });
  }

  private async bootstrap(api: AlmaAPI, backend: Backend): Promise<void> {
    if (this.api !== api) {
      return;
    }
    try {
      const wsP = api.workspaces().catch((e: Error): Workspace[] => []);
      const lbP = api.threadLabels().catch((e: Error): ThreadLabel[] => []);
      const settings = await api.settings();
      const models = await api.models();
      const threads = await api.threads();
      const workspaces = await wsP;
      const labels = await lbP;
      if (this.api !== api || this.backend !== backend) {
        return;
      }
      this.adoptSettings(settings);
      this.models = models;
      this.threads = AppModel.listed(threads);
      this.workspaces = workspaces;
      this.threadLabels = labels;
      this.threadsLoaded = true;
      this.lookupPendingThread(true);
      if (this.selectedModel === null || !AppModel.hasModel(models, this.selectedModel)) {
        let pick: string | null = null;
        if (settings.defaultModel !== null && AppModel.hasModel(models, settings.defaultModel)) {
          pick = settings.defaultModel;
        } else if (models.length > 0) {
          pick = models[0].id();
        }
        this.selectedModel = pick;
        this.saveMacPref(pick, 'composer.model');
      }
      this.status = new ConnectionStatus('online', '');
      this.connectionEpoch++;
      this.bootstrapRetryDelay = 2;
      this.cancelBootstrapRetry();
      this.cancelOfflineTimer();
      this.learnMacName(api);
      this.refreshContextUsage();
      this.notify();
      this.refreshNotificationStatus().catch((e: Error) => {
      });
      this.askForNotificationsOnce();
    } catch (e) {
      if (this.api !== api || this.backend !== backend) {
        return;
      }
      if (isRelayError(e, 'pairingReplaced')) {
        this.status = new ConnectionStatus('offline', errorMessage(e));
        this.notify();
        return;
      }
      const sock = this.socket;
      const socketUp = sock !== null && sock.isOpen();
      if (socketUp) {
        if (this.status.kind !== 'online') {
          this.status = new ConnectionStatus('online', '');
          this.connectionEpoch++;
        }
        this.scheduleBootstrapRetry(api, backend);
      } else if (this.status.kind === 'online') {
        this.scheduleOfflineBanner();
      } else {
        this.status = new ConnectionStatus('offline', errorMessage(e));
      }
      this.notify();
    }
  }

  private static hasModel(list: ModelInfo[], id: string): boolean {
    for (const m of list) {
      if (m.id() === id) {
        return true;
      }
    }
    return false;
  }

  private scheduleBootstrapRetry(api: AlmaAPI, backend: Backend): void {
    if (this.bootstrapRetryTimer >= 0) {
      return;
    }
    const delay = this.bootstrapRetryDelay;
    this.bootstrapRetryDelay = Math.min(delay * 2, 30);
    this.bootstrapRetryTimer = setTimeout(() => {
      this.bootstrapRetryTimer = -1;
      if (this.api !== api || this.backend !== backend) {
        return;
      }
      this.bootstrap(api, backend).catch((e: Error) => {
      });
    }, delay * 1000);
  }

  private cancelBootstrapRetry(): void {
    if (this.bootstrapRetryTimer >= 0) {
      clearTimeout(this.bootstrapRetryTimer);
      this.bootstrapRetryTimer = -1;
    }
  }

  private scheduleOfflineBanner(): void {
    if (this.offlineTimer >= 0) {
      return;
    }
    const b = this.backend;
    this.offlineTimer = setTimeout(() => {
      this.offlineTimer = -1;
      if (this.backend !== b || b === null) {
        return;
      }
      const s = this.socket;
      if (this.status.kind === 'online' && (s === null || !s.isOpen())) {
        this.status = new ConnectionStatus('offline', 'Reconnecting…');
        this.notify();
      }
    }, 4500);
  }

  private cancelOfflineTimer(): void {
    if (this.offlineTimer >= 0) {
      clearTimeout(this.offlineTimer);
      this.offlineTimer = -1;
    }
  }

  resume(): void {
    this.retryConnection();
  }

  retryConnection(): void {
    if (this.pairing === null) {
      return;
    }
    if (this.backend === null) {
      this.connect();
      return;
    }
    const s = this.socket;
    if (s !== null) {
      s.redialNow();
      s.kick().catch((e: Error) => {
      });
    }
    const api = this.api;
    const b = this.backend;
    if (api !== null && b !== null) {
      this.bootstrap(api, b).catch((e: Error) => {
      });
    }
    const models = this.openThreadModels();
    for (const m of models) {
      if (m.needsLoad() || m.isGenerating) {
        m.load();
      }
    }
    this.notify();
  }

  // MARK: Mac identity

  private learnMacName(api: AlmaAPI): void {
    if (this.pairing === null) {
      return;
    }
    const id = this.pairing.id;
    api.macIdentity().then((identity: MacIdentity) => {
      if (this.api !== api) {
        return;
      }
      this.learnIdentity(identity, id);
    }).catch((e: Error) => {
    });
  }

  private learnIdentity(identity: MacIdentity, id: string): void {
    let at = -1;
    for (let i = 0; i < this.pairings.length; i++) {
      if (this.pairings[i].id === id) {
        at = i;
        break;
      }
    }
    if (at < 0) {
      return;
    }
    const cur = this.pairings[at];
    const name = identity.name !== null ? identity.name : cur.name;
    const deviceId = identity.deviceId !== null ? identity.deviceId : cur.deviceId;
    const noDisplay = identity.noDisplay;
    if (cur.name !== name || cur.deviceId !== deviceId || cur.noDisplay !== noDisplay) {
      PairingStore.setIdentity(name, deviceId, noDisplay, id);
      cur.name = name;
      cur.deviceId = deviceId;
      cur.noDisplay = noDisplay;
      if (this.pairing !== null && this.pairing.id === id) {
        this.pairing.name = name;
        this.pairing.deviceId = deviceId;
        this.pairing.noDisplay = noDisplay;
      }
    }
    this.foldSameComputers();
    this.notify();
  }

  private foldSameComputers(): void {
    const activeId = this.pairing !== null ? this.pairing.id : null;
    const drop = PairingStore.duplicates(this.pairings, activeId);
    if (drop.length === 0) {
      return;
    }
    for (const id of drop) {
      PairingStore.remove(id);
      this.clearMacPrefs(id);
    }
    this.pairings = PairingStore.loadAll();
    if (activeId !== null) {
      const refreshed = this.findPairing(activeId);
      if (refreshed !== null) {
        this.pairing = refreshed;
      }
    }
    this.notify();
  }

  // MARK: ThreadHost

  pairingIdNow(): string | null {
    return this.pairing !== null ? this.pairing.id : null;
  }

  apiNow(): AlmaAPI | null {
    return this.api;
  }

  socketNow(): ThreadSocket | null {
    return this.socket;
  }

  selectedModelNow(): string | null {
    return this.selectedModel;
  }

  modelsNow(): ModelInfo[] {
    return this.models;
  }

  effortNow(): string | null {
    return this.reasoningEffort;
  }

  fastNow(): boolean | null {
    return this.fastMode;
  }

  generatingIdsCurrentNow(): boolean {
    return this.generatingIdsCurrent;
  }

  generatingIdsNow(): Set<string> {
    return this.generatingIds;
  }

  threadSummaryNow(id: string): ChatThread | null {
    for (const t of this.threads) {
      if (t.id === id) {
        return t;
      }
    }
    const m = this.threadModels.get(id);
    if (m !== undefined && m.thread !== null) {
      return m.thread;
    }
    return null;
  }

  async createThreadNow(title: string, workspaceId: string | null, noProject: boolean): Promise<ChatThread> {
    const api = this.api;
    if (api === null) {
      throw RelayError.notConnected();
    }
    let t = await api.createThread(title, this.selectedModel, this.reasoningEffort, workspaceId, noProject);
    if (this.api !== api) {
      throw RelayError.notConnected();
    }
    if (noProject && workspaceId === null && t.workspaceId !== null) {
      try {
        const fields = new Map<string, J>();
        fields.set('workspaceId', J.vNull());
        fields.set('skipUpdatedAt', J.vBool(true));
        await api.updateThread(t.id, J.vObj(fields));
        t.workspaceId = null;
      } catch (e) {
      }
    }
    if (this.fastMode === true && this.ultrafast && this.selectedModel !== null) {
      let supportsUltrafast = false;
      for (const info of this.models) {
        if (info.id() === this.selectedModel) {
          supportsUltrafast = info.ultrafast;
          break;
        }
      }
      if (supportsUltrafast) {
        try {
          await api.updateThread(t.id, AppModel.speedFields('ultrafast'));
          t.fastMode = true;
          t.ultrafast = true;
        } catch (e) {
        }
      }
    }
    if (this.api !== api) {
      throw RelayError.notConnected();
    }
    this.upsert(t);
    this.notify();
    return t;
  }

  adoptDraftNow(m: ThreadModel, id: string): void {
    this.threadModels.set(id, m);
    if (m.draftId !== null) {
      this.threadModels.set(m.draftId, m);
    }
    if (this.openThreadId === m.draftId || this.openThreadId === id) {
      this.openThreadId = id;
    }
    this.notify();
  }

  openThreadNow(id: string): void {
    this.openThreadId = id;
    this.openThreadModel(id);
    LocalNotify.cancel(id).catch((e: Error) => {
    });
    this.notify();
  }

  openThreadFromNotification(id: string): void {
    if (id.length === 0) {
      return;
    }
    this.pendingThreadId = id;
    this.settingsOpen = false;
    this.lookupPendingThread(false);
    this.notify();
  }

  private lookupPendingThread(fullList: boolean): boolean {
    const id = this.pendingThreadId;
    if (id === null) {
      return false;
    }
    if (this.threadModels.get(id) !== undefined || this.threadSummaryNow(id) !== null) {
      this.pendingThreadId = null;
      this.openThread(id);
      return true;
    }
    if (fullList) {
      this.pendingThreadId = null;
      this.generalNotice = 'That chat isn’t available anymore.';
    }
    return false;
  }

  // MARK: Threads registry

  private openThreadModels(): ThreadModel[] {
    const out: ThreadModel[] = [];
    this.threadModels.forEach((m: ThreadModel) => {
      let seen = false;
      for (const x of out) {
        if (x === m) {
          seen = true;
          break;
        }
      }
      if (!seen) {
        out.push(m);
      }
    });
    return out;
  }

  openThreadModel(id: string): ThreadModel | null {
    const existing = this.threadModels.get(id);
    if (existing !== undefined) {
      if (existing.needsLoad() && existing.draftId === null) {
        existing.load();
      }
      return existing;
    }
    const seed = this.threadSummaryNow(id);
    if (seed === null) {
      return null;
    }
    const m = new ThreadModel(this, id, null, null, false, '', true);
    this.threadModels.set(id, m);
    return m;
  }

  newDraftThread(workspaceId: string | null = null, noProject: boolean = false, lazy: boolean = false): ThreadModel {
    const draftId = 'draft-' + randomUuid();
    const m = new ThreadModel(this, draftId, draftId, workspaceId, noProject, ChatThread.untitled, lazy);
    this.threadModels.set(draftId, m);
    return m;
  }

  openThread(id: string): ThreadModel | null {
    this.settingsOpen = false;
    this.openThreadId = id;
    this.pendingThreadId = null;
    const m = this.openThreadModel(id);
    if (m !== null && m.needsLoad()) {
      m.load();
    }
    LocalNotify.cancel(id).catch((e: Error) => {
    });
    this.notify();
    return m;
  }

  currentThreadModel(): ThreadModel | null {
    if (this.openThreadId === null) {
      return null;
    }
    const m = this.threadModels.get(this.openThreadId);
    return m === undefined ? null : m;
  }

  openNewChat(workspaceId: string | null = null, noProject: boolean = false): ThreadModel {
    const m = this.newDraftThread(workspaceId, noProject, false);
    this.openThreadId = m.threadId;
    this.settingsOpen = false;
    this.notify();
    return m;
  }

  closeThread(): void {
    this.openThreadId = null;
    this.settingsOpen = false;
    this.notify();
  }

  openSettings(): void {
    this.settingsOpen = true;
    this.notify();
  }

  closeSettings(): void {
    this.settingsOpen = false;
    this.notify();
  }

  dismissPairingNotice(): void {
    this.pairingNotice = null;
    this.notify();
  }

  dismissGeneralNotice(): void {
    this.generalNotice = null;
    this.notify();
  }

  isThreadWorking(t: ChatThread): boolean {
    return t.isGenerating || this.generatingIds.has(t.id);
  }

  isFavorited(t: ChatThread): boolean {
    const pending = this.pendingFavorites.get(t.id);
    return pending !== undefined ? pending : t.isFavorited;
  }

  private static listed(list: ChatThread[]): ChatThread[] {
    const out: ChatThread[] = [];
    for (const t of list) {
      if (!t.isHidden) {
        out.push(t);
      }
    }
    out.sort((a: ChatThread, b: ChatThread): number => b.updatedAt - a.updatedAt);
    return out;
  }

  private upsert(t: ChatThread): void {
    if (t.isHidden) {
      for (let i = this.threads.length - 1; i >= 0; i--) {
        if (this.threads[i].id === t.id) {
          this.threads.splice(i, 1);
        }
      }
      return;
    }
    let found = false;
    for (let i = 0; i < this.threads.length; i++) {
      if (this.threads[i].id === t.id) {
        this.threads[i] = t;
        found = true;
        break;
      }
    }
    if (!found) {
      this.threads.unshift(t);
    }
    this.threads.sort((a: ChatThread, b: ChatThread): number => b.updatedAt - a.updatedAt);
  }

  private bumpThreadActivity(id: string, given: number, coalesce: boolean): void {
    let at = -1;
    for (let i = 0; i < this.threads.length; i++) {
      if (this.threads[i].id === id) {
        at = i;
        break;
      }
    }
    if (at < 0) {
      return;
    }
    const held = this.heldActivity.get(id) ?? 0;
    const date = Math.max(given, held);
    if (date <= this.threads[at].updatedAt) {
      return;
    }
    let to = at;
    for (let i = 0; i < at; i++) {
      if (this.threads[i].updatedAt < date) {
        to = i;
        break;
      }
    }
    if (coalesce && to === at && date - this.threads[at].updatedAt < 20000) {
      this.heldActivity.set(id, date);
      return;
    }
    this.heldActivity.delete(id);
    const t = this.threads[at].clone();
    t.updatedAt = date;
    if (to === at) {
      this.threads[at] = t;
    } else {
      this.threads.splice(at, 1);
      this.threads.splice(to, 0, t);
    }
  }

  async refreshThreads(): Promise<void> {
    const api = this.api;
    if (api === null) {
      return;
    }
    this.threadsFetchSeq++;
    const tSeq = this.threadsFetchSeq;
    this.settingsFetchSeq++;
    const sSeq = this.settingsFetchSeq;
    this.workspacesFetchSeq++;
    const wSeq = this.workspacesFetchSeq;
    const wsP = api.workspaces().catch((e: Error): Workspace[] => []);
    const stP = api.settings().catch((e: Error): AppSettings | null => null);
    const lbP = api.threadLabels().catch((e: Error): ThreadLabel[] | null => null);
    let fetched: ChatThread[] | null = null;
    try {
      fetched = await api.threads();
    } catch (e) {
    }
    if (this.api !== api) {
      return;
    }
    if (fetched !== null && this.threadsFetchSeq === tSeq) {
      this.threads = AppModel.listed(fetched);
      this.lookupPendingThread(true);
    }
    const ws = await wsP;
    if (this.api === api && this.workspacesFetchSeq === wSeq) {
      this.workspaces = ws;
    }
    const labels = await lbP;
    if (this.api === api && this.threadsFetchSeq === tSeq && labels !== null) {
      this.threadLabels = labels;
    }
    const settings = await stP;
    if (this.api === api && this.settingsFetchSeq === sSeq && settings !== null) {
      this.adoptSettings(settings);
    }
    this.notify();
  }

  private adoptSettings(s: AppSettings): void {
    this.settings = s;
    this.settingsFresh = true;
  }

  async refreshSettings(): Promise<void> {
    const api = this.api;
    if (api === null) {
      return;
    }
    this.settingsFetchSeq++;
    const seq = this.settingsFetchSeq;
    try {
      const s = await api.settings();
      if (this.api !== api || this.settingsFetchSeq !== seq) {
        return;
      }
      this.adoptSettings(s);
      this.notify();
    } catch (e) {
    }
  }

  async refreshModels(): Promise<void> {
    const api = this.api;
    if (api === null) {
      return;
    }
    this.modelsFetchSeq++;
    const seq = this.modelsFetchSeq;
    try {
      const m = await api.models();
      if (m.length === 0 || this.api !== api || this.modelsFetchSeq !== seq) {
        return;
      }
      this.models = m;
      if (this.selectedModel === null || !AppModel.hasModel(m, this.selectedModel)) {
        let pick: string | null = null;
        if (this.settings.defaultModel !== null && AppModel.hasModel(m, this.settings.defaultModel)) {
          pick = this.settings.defaultModel;
        } else {
          pick = m[0].id();
        }
        this.selectedModel = pick;
        this.saveMacPref(pick, 'composer.model');
      }
      this.notify();
    } catch (e) {
    }
  }

  async refreshWorkspaces(): Promise<void> {
    const api = this.api;
    if (api === null) {
      return;
    }
    this.workspacesFetchSeq++;
    const seq = this.workspacesFetchSeq;
    try {
      const w = await api.workspaces();
      if (this.api !== api || this.workspacesFetchSeq !== seq) {
        return;
      }
      this.workspaces = w;
      this.notify();
    } catch (e) {
    }
  }

  private refreshContextUsage(): void {
    const models = this.openThreadModels();
    for (const m of models) {
      if (m.contextUsage === null || m.isGenerating) {
        continue;
      }
      let model = this.selectedModel;
      if (m.thread !== null && m.thread.model !== null && m.thread.model.length > 0) {
        model = m.thread.model;
      }
      if (model === null || model.length === 0) {
        continue;
      }
      m.fetchContextUsage(model).catch((e: Error) => {
      });
    }
  }

  // MARK: Thread mutations

  private static speedFields(speed: string): J {
    const fields = new Map<string, J>();
    fields.set('fastMode', J.vBool(speed !== 'standard'));
    fields.set('skipUpdatedAt', J.vBool(true));
    if (speed === 'ultrafast') {
      const meta = new Map<string, J>();
      meta.set('ultrafast', J.vBool(true));
      fields.set('metadata', J.vObj(meta));
    }
    return J.vObj(fields);
  }

  async deleteThread(id: string): Promise<void> {
    const api = this.api;
    if (api === null) {
      return;
    }
    let previous: ChatThread | null = null;
    for (const t of this.threads) {
      if (t.id === id) {
        previous = t;
        break;
      }
    }
    const previousModel = this.threadModels.get(id);
    this.threadsFetchSeq++;
    for (let i = this.threads.length - 1; i >= 0; i--) {
      if (this.threads[i].id === id) {
        this.threads.splice(i, 1);
      }
    }
    this.threadModels.delete(id);
    if (previousModel !== undefined && previousModel.draftId !== null) {
      this.threadModels.delete(previousModel.draftId);
    }
    if (this.openThreadId === id) {
      this.openThreadId = null;
    }
    this.notify();
    try {
      await api.deleteThread(id);
      this.deletedTick++;
      if (previousModel !== undefined) {
        previousModel.dispose();
      }
      this.notify();
    } catch (e) {
      if (this.api === api && previous !== null) {
        let exists = false;
        for (const t of this.threads) {
          if (t.id === id) {
            exists = true;
            break;
          }
        }
        if (!exists) {
          this.upsert(previous);
        }
      }
      if (this.api === api && previousModel !== undefined && !this.threadModels.has(id)) {
        this.threadModels.set(id, previousModel);
      }
      this.notify();
    }
  }

  async renameThread(id: string, title: string): Promise<void> {
    const api = this.api;
    const name = title.trim();
    if (api === null || name.length === 0) {
      return;
    }
    let oldTitle: string | null = null;
    for (const t of this.threads) {
      if (t.id === id) {
        oldTitle = t.title;
        break;
      }
    }
    this.threadsFetchSeq++;
    for (const t of this.threads) {
      if (t.id === id) {
        t.title = name;
      }
    }
    const model = this.threadModels.get(id);
    if (model !== undefined) {
      model.applyTitle(name);
    }
    this.notify();
    try {
      const fields = new Map<string, J>();
      fields.set('title', J.vStr(name));
      fields.set('skipUpdatedAt', J.vBool(true));
      await api.updateThread(id, J.vObj(fields));
    } catch (e) {
      if (this.api === api && oldTitle !== null) {
        for (const t of this.threads) {
          if (t.id === id && t.title === name) {
            t.title = oldTitle;
          }
        }
        const m = this.threadModels.get(id);
        if (m !== undefined) {
          m.applyTitle(oldTitle);
        }
      }
      this.notify();
    }
  }

  async setThreadModel(id: string, model: string): Promise<void> {
    const api = this.api;
    for (const t of this.threads) {
      if (t.id === id) {
        t.model = model;
      }
    }
    const m = this.threadModels.get(id);
    if (m !== undefined) {
      m.applyModel(model);
    }
    this.notify();
    if (api === null) {
      return;
    }
    try {
      const fields = new Map<string, J>();
      fields.set('model', J.vStr(model));
      fields.set('skipUpdatedAt', J.vBool(true));
      await api.updateThread(id, J.vObj(fields));
    } catch (e) {
    }
  }

  async setThreadEffort(id: string, effort: string): Promise<void> {
    const api = this.api;
    for (const t of this.threads) {
      if (t.id === id) {
        t.reasoningEffort = effort;
      }
    }
    const m = this.threadModels.get(id);
    if (m !== undefined) {
      m.applyEffort(effort);
    }
    this.notify();
    if (api === null) {
      return;
    }
    try {
      const fields = new Map<string, J>();
      fields.set('reasoningEffort', J.vStr(effort));
      fields.set('skipUpdatedAt', J.vBool(true));
      await api.updateThread(id, J.vObj(fields));
    } catch (e) {
    }
  }

  async setThreadSpeed(id: string, speed: string): Promise<void> {
    const api = this.api;
    for (const t of this.threads) {
      if (t.id === id) {
        t.fastMode = speed !== 'standard';
        t.ultrafast = speed === 'ultrafast';
      }
    }
    const m = this.threadModels.get(id);
    if (m !== undefined) {
      m.applySpeed(speed);
    }
    this.notify();
    if (api === null) {
      return;
    }
    try {
      await api.updateThread(id, AppModel.speedFields(speed));
    } catch (e) {
    }
  }

  async setThreadProject(id: string, workspaceId: string | null): Promise<void> {
    const api = this.api;
    for (const t of this.threads) {
      if (t.id === id) {
        t.workspaceId = workspaceId;
      }
    }
    const m = this.threadModels.get(id);
    if (m !== undefined) {
      m.applyProject(workspaceId);
    }
    this.notify();
    if (api === null || id.startsWith('draft-')) {
      return;
    }
    try {
      const fields = new Map<string, J>();
      fields.set('workspaceId', workspaceId === null ? J.vNull() : J.vStr(workspaceId));
      fields.set('skipUpdatedAt', J.vBool(true));
      await api.updateThread(id, J.vObj(fields));
    } catch (e) {
    }
  }

  async toggleFavorite(t: ChatThread): Promise<void> {
    const api = this.api;
    if (api === null) {
      return;
    }
    const target = !this.isFavorited(t);
    this.pendingFavorites.set(t.id, target);
    this.notify();
    try {
      const fields = new Map<string, J>();
      fields.set('isFavorited', J.vBool(target));
      await api.updateThread(t.id, J.vObj(fields));
      for (const cur of this.threads) {
        if (cur.id === t.id) {
          cur.isFavorited = target;
        }
      }
    } catch (e) {
    }
    const pending = this.pendingFavorites.get(t.id);
    if (pending !== undefined && pending === target) {
      this.pendingFavorites.delete(t.id);
    }
    this.notify();
  }

  // MARK: Events

  private static isHerdrFollowUp(data: J): boolean {
    const meta = data.get('metadata');
    const run = meta === null ? null : meta.get('personalRun');
    if (run !== null && run.bool('herdrFollowUp') === true) {
      return true;
    }
    const title = data.str('title');
    if (run !== null && run.str('kind') === 'dispatch' && title !== null) {
      return title === 'herdr' || title.startsWith('herdr · ');
    }
    return false;
  }

  private static stringSet(data: J, field: string): Set<string> {
    const out = new Set<string>();
    const arr = data.arr(field);
    if (arr !== null) {
      for (const v of arr) {
        const s = v.asString();
        if (s !== null) {
          out.add(s);
        }
      }
    }
    return out;
  }

  private removeThreadLocally(id: string): void {
    for (let i = this.threads.length - 1; i >= 0; i--) {
      if (this.threads[i].id === id) {
        this.threads.splice(i, 1);
      }
    }
    const m = this.threadModels.get(id);
    this.threadModels.delete(id);
    if (m !== undefined) {
      if (m.draftId !== null) {
        this.threadModels.delete(m.draftId);
      }
      m.dispose();
    }
    if (this.openThreadId === id) {
      this.openThreadId = null;
    }
  }

  setForeground(on: boolean): void {
    this.foreground = on;
    if (!on) {
      VoiceRecorder.shared().cancel();
      VoiceNotePlayer.shared().stop();
    }
  }

  // MARK: Notifications

  notificationsAsked(): boolean {
    return LocalNotify.wasAsked();
  }

  async refreshNotificationStatus(): Promise<void> {
    const on = await LocalNotify.enabled();
    if (this.notificationsEnabled !== on) {
      this.notificationsEnabled = on;
      this.notify();
    }
  }

  async requestNotifications(): Promise<void> {
    LocalNotify.markAsked();
    const on = await LocalNotify.requestPermission();
    this.notificationsEnabled = on;
    this.notify();
  }

  async openNotificationSettings(): Promise<void> {
    await LocalNotify.openSettings();
  }

  private askForNotificationsOnce(): void {
    if (LocalNotify.wasAsked()) {
      return;
    }
    LocalNotify.markAsked();
    setTimeout(() => {
      if (!this.status.isOnline()) {
        return;
      }
      this.requestNotifications().catch((e: Error) => {
      });
    }, 1200);
  }

  private threadTitleFor(id: string): string {
    const t = this.threadSummaryNow(id);
    if (t !== null) {
      return t.displayTitle();
    }
    return 'Alma';
  }

  private static plainPreview(markdown: string): string {
    let s = markdown.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
    s = s.replace(/```[^\n]*\n?/g, ' ');
    s = s.replace(/~~~[^\n]*\n?/g, ' ');
    s = s.replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1');
    s = s.replace(/\[([^\]]+)\]\([^)]*\)/g, '$1');
    s = s.replace(/<((?:https?:\/\/|mailto:)[^>]+)>/g, '$1');
    s = s.replace(/`([^`]*)`/g, '$1');
    s = s.replace(/^[ \t]{0,3}#{1,6}[ \t]+/gm, '');
    s = s.replace(/^[ \t]{0,3}>[ \t]?/gm, '');
    s = s.replace(/^[ \t]*([-*+]|\d+[.)])[ \t]+/gm, '');
    s = s.replace(/^[ \t]*(?:[-*_][ \t]*){3,}$/gm, ' ');
    s = s.replace(/\|/g, ' ');
    s = s.replace(/\*\*([^*]+)\*\*/g, '$1');
    s = s.replace(/__([^_]+)__/g, '$1');
    s = s.replace(/\*([^*\n]+)\*/g, '$1');
    s = s.replace(/_([^_\n]+)_/g, '$1');
    s = s.replace(/~~([^~]+)~~/g, '$1');
    return collapseWhitespace(s);
  }

  private static previewFromMessages(messages: ChatMessage[]): string {
    for (let i = messages.length - 1; i >= 0; i--) {
      const msg = messages[i];
      if (msg.role === MessageRole.ASSISTANT) {
        const text = AppModel.plainPreview(msg.plainText());
        if (text.length > 0) {
          return text.length > 170 ? text.substring(0, 169) + '…' : text;
        }
      }
    }
    return '';
  }

  private previewFromLoaded(id: string): string {
    const m = this.threadModels.get(id);
    if (m === undefined) {
      return '';
    }
    return AppModel.previewFromMessages(m.messages);
  }

  private announceGenerationEnd(threadId: string, errorText: string | null): void {
    if (this.foreground && this.openThreadId === threadId) {
      return;
    }
    if (errorText !== null) {
      const text = errorText.length > 150 ? errorText.substring(0, 149) + '…' : errorText;
      LocalNotify.publishReply(threadId, this.threadTitleFor(threadId), 'Couldn’t finish: ' + text, true)
        .catch((e: Error) => {
        });
      return;
    }
    const known = this.previewFromLoaded(threadId);
    if (known.length > 0) {
      LocalNotify.publishReply(threadId, this.threadTitleFor(threadId), known, false).catch((e: Error) => {
      });
      return;
    }
    const api = this.api;
    const title = this.threadTitleFor(threadId);
    if (api === null) {
      LocalNotify.publishReply(threadId, title, 'Reply ready', false).catch((e: Error) => {
      });
      return;
    }
    api.threadPage(threadId, 6).then((page) => {
      if (this.api !== api) {
        return;
      }
      if (this.foreground && this.openThreadId === threadId) {
        return;
      }
      let body = AppModel.previewFromMessages(page.messages);
      if (body.length === 0) {
        body = 'Reply ready';
      }
      const latestTitle = this.threadTitleFor(threadId);
      LocalNotify.publishReply(threadId, latestTitle !== 'Alma' ? latestTitle : title, body, false)
        .catch((e: Error) => {
        });
    }).catch((e: Error) => {
      LocalNotify.publishReply(threadId, title, 'Reply ready', false).catch((err: Error) => {
      });
    });
  }

  private handle(e: ThreadEvent): void {
    try {
      this.dispatch(e);
    } catch (err) {
      this.generalNotice = errorMessage(err);
    }
    this.notify();
  }

  private dispatch(e: ThreadEvent): void {
    const type = e.type;
    if (type === 'sync_connected') {
      this.cancelOfflineTimer();
      this.status = new ConnectionStatus('online', '');
      this.connectionEpoch++;
      if (this.threadsLoaded) {
        this.refreshThreads().catch((err: Error) => {
        });
      } else {
        const api = this.api;
        const b = this.backend;
        if (api !== null && b !== null) {
          this.bootstrap(api, b).catch((err: Error) => {
          });
        }
      }
      this.refreshContextUsage();
    } else if (type === 'sync_disconnected') {
      this.generatingIdsCurrent = false;
      if (this.status.kind === 'online') {
        this.scheduleOfflineBanner();
      }
    } else if (type === 'generating_snapshot') {
      const next = AppModel.stringSet(e.data, 'ids');
      this.generatingIds = next;
      this.generatingIdsCurrent = true;
      const now = Date.now();
      next.forEach((id: string) => {
        this.generatingSeenAt.set(id, now);
      });
      for (const t of this.threads) {
        const on = next.has(t.id);
        if (t.isGenerating !== on) {
          t.isGenerating = on;
        }
      }
      const models = this.openThreadModels();
      for (const m of models) {
        m.applyGeneratingSnapshot(e.data);
      }
    } else if (type === 'thread_generating') {
      const id = e.data.str('id');
      if (id !== null) {
        const on = e.data.bool('isGenerating') ?? false;
        const was = this.generatingIds.has(id);
        if (on) {
          this.generatingIds.add(id);
          this.generatingSeenAt.set(id, Date.now());
          LocalNotify.cancel(id).catch((e: Error) => {
          });
        } else {
          if (was) {
            this.generatingIds.delete(id);
          }
        }
        for (const t of this.threads) {
          if (t.id === id && t.isGenerating !== on) {
            t.isGenerating = on;
          }
        }
        const reason = e.data.str('reason');
        if (reason !== 'reset' && (on || was)) {
          this.bumpThreadActivity(id, e.timestamp, false);
        }
      }
    } else if (type === 'message_added' || type === 'message_updated') {
      const parent = e.data.str('parentToolCallId');
      const tid = e.threadId();
      if (parent === null && tid !== null) {
        let at = parseIsoOr(e.data.str('updatedAt'));
        if (isNaN(at)) {
          at = parseIsoOr(e.data.str('timestamp'));
        }
        if (isNaN(at)) {
          at = e.timestamp;
        }
        this.bumpThreadActivity(tid, at, true);
      }
    } else if (type === 'generation_completed') {
      const tid = e.threadId();
      if (tid !== null) {
        this.bumpThreadActivity(tid, e.timestamp, false);
        this.announceGenerationEnd(tid, null);
      }
    } else if (type === 'generation_error') {
      const tid = e.threadId();
      if (tid !== null) {
        this.announceGenerationEnd(tid, e.data.str('error') ?? 'Generation failed');
      }
    } else if (type === 'settings_changed') {
      this.refreshSettings().catch((err: Error) => {
      });
    } else if (type === 'providers_changed') {
      this.refreshModels().catch((err: Error) => {
      });
      this.refreshContextUsage();
    } else if (type === 'thread_created' || type === 'thread_updated') {
      const t = ChatThread.parse(e.data);
      if (t !== null && !AppModel.isHerdrFollowUp(e.data)) {
        this.upsert(t);
      }
    } else if (type === 'context_usage_update') {
      const id = e.data.str('threadId');
      const u = ContextUsage.parse(e.data);
      if (id !== null && u !== null) {
        const m = this.threadModels.get(id);
        if (m !== undefined) {
          m.contextUsage = u;
        }
      }
    } else if (type === 'thread_workspace_set') {
      const id = e.data.str('id');
      const ws = e.data.str('workspaceId');
      if (id !== null && ws !== null && ws.length > 0) {
        for (const t of this.threads) {
          if (t.id === id) {
            t.workspaceId = ws;
          }
        }
      }
    } else if (type === 'thread_deleted') {
      const id = e.data.str('id');
      if (id !== null) {
        this.removeThreadLocally(id);
      }
      this.deletedTick++;
    } else if (type === 'title_generated') {
      const id = e.data.str('id');
      const title = e.data.str('title');
      if (id !== null && title !== null) {
        for (const t of this.threads) {
          if (t.id === id) {
            t.title = title;
          }
        }
      }
    } else if (type === 'workspace_created' || type === 'workspace_updated' || type === 'workspace_deleted') {
      this.refreshWorkspaces().catch((err: Error) => {
      });
    }
    const tid = e.threadId();
    if (tid !== null) {
      const m = this.threadModels.get(tid);
      if (m !== undefined) {
        m.handle(e);
      }
    }
    if (type === 'sync_connected') {
      const models = this.openThreadModels();
      for (const m of models) {
        m.resync();
      }
    }
  }
}
