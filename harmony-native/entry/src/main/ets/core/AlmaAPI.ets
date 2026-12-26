import { utf8Encode, hexEncode } from './Bytes';
import { Backend, HTTPResponse } from './Backend';
import { APIError } from './Errors';
import { J } from './Json';
import {
  ChatMessage,
  ChatThread,
  ModelInfo,
  ThreadLabel,
  ThreadListing,
  Workspace
} from './Models';
import { MacIdentity } from './Pairing';

export function encodeQueryComponent(s: string): string {
  const bytes = utf8Encode(s);
  let out = '';
  for (let i = 0; i < bytes.length; i++) {
    const b = bytes[i];
    const isAlnum = (b >= 48 && b <= 57) || (b >= 65 && b <= 90) || (b >= 97 && b <= 122);
    const isMark = b === 45 || b === 46 || b === 95 || b === 126;
    if (isAlnum || isMark) {
      out += String.fromCharCode(b);
    } else {
      out += '%' + hexEncode(new Uint8Array([b])).toUpperCase();
    }
  }
  return out;
}

export class SidebarSpace {
  id: string = '';
  name: string = '';
  projects: string[] = [];

  static decode(json: J | null): SidebarSpace[] {
    const out: SidebarSpace[] = [];
    if (json === null) {
      return out;
    }
    const arr = json.asArray();
    if (arr === null) {
      return out;
    }
    for (const v of arr) {
      if (!v.isObj()) {
        continue;
      }
      const id = v.str('id');
      if (id === null || id.length === 0) {
        continue;
      }
      const s = new SidebarSpace();
      s.id = id;
      s.name = v.str('name') ?? '';
      const projects = v.arr('projects');
      if (projects !== null) {
        for (const p of projects) {
          const str = p.asString();
          if (str !== null && str.length > 0) {
            s.projects.push(str);
          }
        }
      }
      out.push(s);
    }
    return out;
  }
}

export class AppSettings {
  defaultModel: string | null = null;
  theme: string = 'system';
  language: string = 'en';
  darkTheme: string | null = null;
  lightTheme: string | null = null;
  projectOrder: string[] = [];
  projectThreadOrder: Map<string, string[]> = new Map<string, string[]>();
  projectThreadSort: string = 'recent';
  showLeadChildrenInUnread: boolean = false;
  foldLeadThreads: boolean = false;
  muteLeadChildNotifications: boolean = true;
  notifyLeadChildNeedsYou: boolean = true;
  favoriteModels: string[] = [];
  autoCollapseReasoning: boolean = false;
  spaces: SidebarSpace[] = [];
  companion: boolean = true;
  almaEnabled: boolean = true;
  herdrEnabled: boolean = true;
  hiddenFeatures: string[] = [];
  toolModel: string | null = null;
  translationModel: string | null = null;

  constructor(json: J | null) {
    const chat = json === null ? null : json.get('chat');
    const general = json === null ? null : json.get('general');
    const themeConfig = json === null ? null : json.get('themeConfig');
    const ui = json === null ? null : json.get('ui');
    this.defaultModel = chat === null ? null : chat.str('defaultModel');
    this.theme = (general === null ? null : general.str('theme')) ?? 'system';
    this.language = (general === null ? null : general.str('language')) ?? 'en';
    this.darkTheme = themeConfig === null ? null : themeConfig.str('darkTheme');
    this.lightTheme = themeConfig === null ? null : themeConfig.str('lightTheme');
    const order = ui === null ? null : ui.arr('projectSidebarOrder');
    if (order !== null) {
      for (const it of order) {
        const s = it.asString();
        if (s !== null) {
          this.projectOrder.push(s);
        }
      }
    }
    const tOrder = ui === null ? null : ui.obj('projectThreadOrder');
    if (tOrder !== null) {
      tOrder.forEach((v: J, k: string) => {
        const ids: string[] = [];
        const arr = v.asArray();
        if (arr !== null) {
          for (const it of arr) {
            const s = it.asString();
            if (s !== null) {
              ids.push(s);
            }
          }
        }
        if (ids.length > 0) {
          this.projectThreadOrder.set(k, ids);
        }
      });
    }
    this.projectThreadSort = ui !== null && ui.str('projectThreadSort') === 'manual' ? 'manual' : 'recent';
    this.showLeadChildrenInUnread = ui !== null && ui.bool('showLeadChildrenInUnread') === true;
    this.foldLeadThreads = ui !== null && ui.bool('foldLeadThreads') === true;
    this.muteLeadChildNotifications = ui === null || ui.bool('muteLeadChildNotifications') !== false;
    this.notifyLeadChildNeedsYou = ui === null || ui.bool('notifyLeadChildNeedsYou') !== false;
    const fav = json === null ? null : json.arr('favoriteModels');
    if (fav !== null) {
      for (const it of fav) {
        const s = it.asString();
        if (s !== null) {
          this.favoriteModels.push(s);
        }
      }
    }
    this.autoCollapseReasoning = chat !== null && chat.bool('autoCollapseReasoning') === true;
    this.spaces = SidebarSpace.decode(ui === null ? null : ui.get('sidebarSpaces'));
    this.companion = chat === null || chat.bool('companionEnabled') !== false;
    this.herdrEnabled = general === null || general.bool('herdrEnabled') !== false;
    this.almaEnabled = (general === null || general.bool('almaEnabled') !== false) || !this.herdrEnabled;
    const hidden = general === null ? null : general.arr('hiddenFeatures');
    if (hidden !== null) {
      for (const it of hidden) {
        const s = it.asString();
        if (s !== null) {
          this.hiddenFeatures.push(s);
        }
      }
    }
    const toolGroup = json === null ? null : json.get('toolModel');
    const toolVal = toolGroup === null ? null : toolGroup.str('model');
    this.toolModel = toolVal !== null && toolVal.length > 0 ? toolVal : null;
    const trGroup = json === null ? null : json.get('liveTranslation');
    const trVal = trGroup === null ? null : trGroup.str('model');
    this.translationModel = trVal !== null && trVal.length > 0 ? trVal : null;
  }

  backgroundModel(group: string): string | null {
    return group === 'tool' ? this.toolModel : this.translationModel;
  }
}

export class ContextUsage {
  percent: number = 0;
  totalTokens: number = 0;
  contextWindow: number = 0;

  static parse(json: J | null): ContextUsage | null {
    if (json === null || !json.isObj()) {
      return null;
    }
    const percent = json.num('usagePercent');
    if (percent === null) {
      return null;
    }
    const u = new ContextUsage();
    u.percent = percent;
    u.totalTokens = json.int('totalTokens') ?? 0;
    u.contextWindow = json.int('contextWindow') ?? 0;
    return u;
  }

  shown(): number {
    return Math.floor(this.percent + 0.5);
  }
}

export class CompactResult {
  success: boolean = false;
  compactedCount: number = 0;
  savedTokens: number = 0;
  code: string | null = null;
  error: string | null = null;

  static parse(json: J | null): CompactResult {
    const r = new CompactResult();
    if (json === null) {
      return r;
    }
    r.success = json.bool('success') ?? false;
    r.compactedCount = json.int('compactedCount') ?? 0;
    r.savedTokens = json.int('savedTokens') ?? 0;
    r.code = json.str('code');
    r.error = json.str('error');
    return r;
  }
}

export class ThreadPage {
  thread: ChatThread = new ChatThread();
  messages: ChatMessage[] = [];
  offset: number | null = null;
  total: number | null = null;
}

export class ThreadDetail {
  thread: ChatThread = new ChatThread();
  messages: ChatMessage[] = [];
}

export class TurnMark {
  id: string = '';
  text: string = '';

  constructor(id: string, text: string) {
    this.id = id;
    this.text = text;
  }
}

export class AlmaAPI {
  static readonly threadListPath: string = '/api/threads?fields=list&delta=1';

  backend: Backend;
  private threadList: ThreadListing | null = null;
  private settingsEtag: string | null = null;
  private settingsValue: AppSettings | null = null;
  private modelsEtag: string | null = null;
  private modelsValue: ModelInfo[] | null = null;

  constructor(backend: Backend) {
    this.backend = backend;
  }

  check(r: HTTPResponse): HTTPResponse {
    if (!r.isOK()) {
      const j = r.json();
      const msg = j !== null && j.str('error') !== null ? (j.str('error') as string) : 'HTTP ' + String(r.status);
      throw new APIError(r.status, msg);
    }
    return r;
  }

  async health(): Promise<boolean> {
    const r = await this.backend.get('/api/health');
    const j = r.json();
    return r.isOK() && j !== null && j.str('status') === 'ok';
  }

  async macIdentity(): Promise<MacIdentity> {
    const r = this.check(await this.backend.get('/api/health'));
    return MacIdentity.fromHealth(r.json());
  }

  async desktopUpdateStatus(): Promise<J | null> {
    const r = this.check(await this.backend.get('/api/update/status'));
    return r.json();
  }

  async settings(): Promise<AppSettings> {
    const h = new Map<string, string>();
    if (this.settingsEtag !== null) {
      h.set('If-None-Match', this.settingsEtag);
    }
    const r = await this.backend.request('GET', '/api/settings', h, null);
    if (r.status === 304 && this.settingsValue !== null) {
      return this.settingsValue;
    }
    const ok = this.check(r);
    const value = new AppSettings(ok.json());
    const etag = ok.header('etag');
    if (etag !== null) {
      this.settingsEtag = etag;
      this.settingsValue = value;
    }
    return value;
  }

  async models(): Promise<ModelInfo[]> {
    const h = new Map<string, string>();
    if (this.modelsEtag !== null) {
      h.set('If-None-Match', this.modelsEtag);
    }
    const r = await this.backend.request('GET', '/api/models', h, null);
    if (r.status === 304 && this.modelsValue !== null) {
      return this.modelsValue;
    }
    const ok = this.check(r);
    const json = ok.json();
    const list: ModelInfo[] = [];
    const data = json === null ? null : json.arr('data');
    if (data !== null) {
      for (const item of data) {
        const m = ModelInfo.parse(item);
        if (m !== null) {
          list.push(m);
        }
      }
    }
    const etag = ok.header('etag');
    if (etag !== null) {
      this.modelsEtag = etag;
      this.modelsValue = list;
    }
    return list;
  }

  get listing(): ThreadListing | null {
    return this.threadList;
  }

  async threads(): Promise<ChatThread[]> {
    const held = this.threadList;
    const h = new Map<string, string>();
    if (held !== null && held.etag !== null) {
      h.set('If-None-Match', held.etag);
    }
    const r = await this.backend.request('GET', AlmaAPI.threadListPath, h, null);
    if (r.status === 304 && held !== null) {
      return held.threads;
    }
    const json = this.check(r).json();
    const etag = r.header('etag');
    let next: ThreadListing;
    if (json !== null && json.isArr()) {
      next = ThreadListing.fromJson(json, etag);
    } else if (json !== null && held !== null) {
      const changed = held.withDelta(json, etag);
      if (changed !== null) {
        next = changed;
      } else {
        next = await this.fetchWholeThreads();
      }
    } else {
      next = await this.fetchWholeThreads();
    }
    this.threadList = next;
    return next.threads;
  }

  private async fetchWholeThreads(): Promise<ThreadListing> {
    const whole = this.check(await this.backend.request('GET', AlmaAPI.threadListPath, new Map<string, string>(), null));
    return ThreadListing.fromJson(whole.json(), whole.header('etag'));
  }

  async workspaces(): Promise<Workspace[]> {
    const r = this.check(await this.backend.get('/api/workspaces?includeWorktrees=true'));
    const json = r.json();
    const out: Workspace[] = [];
    const arr = json === null ? null : json.asArray();
    if (arr !== null) {
      for (const item of arr) {
        const w = Workspace.parse(item);
        if (w !== null) {
          out.push(w);
        }
      }
    }
    return out;
  }

  async threadLabels(): Promise<ThreadLabel[]> {
    const r = this.check(await this.backend.get('/api/thread-labels'));
    const json = r.json();
    const out: ThreadLabel[] = [];
    const arr = json === null ? null : json.asArray();
    if (arr !== null) {
      for (const item of arr) {
        const l = ThreadLabel.parse(item);
        if (l !== null) {
          out.push(l);
        }
      }
    }
    return out;
  }

  async thread(id: string): Promise<ThreadDetail> {
    const r = this.check(await this.backend.get('/api/threads/' + encodeQueryComponent(id)));
    const json = r.json();
    const t = json === null ? null : ChatThread.parse(json);
    if (json === null || t === null) {
      throw new APIError(r.status, 'Bad thread payload');
    }
    const d = new ThreadDetail();
    d.thread = t;
    const msgs = json.arr('messages');
    if (msgs !== null) {
      for (const m of msgs) {
        const parsed = ChatMessage.parse(m);
        if (parsed !== null) {
          d.messages.push(parsed);
        }
      }
    }
    return d;
  }

  async threadPage(id: string, tail: number = 0, before: string | null = null, limit: number = 200): Promise<ThreadPage> {
    const q = before !== null
      ? 'before=' + encodeQueryComponent(before) + '&limit=' + String(limit)
      : 'tail=' + String(tail);
    const r = this.check(await this.backend.get('/api/threads/' + encodeQueryComponent(id) + '?' + q));
    const json = r.json();
    const t = json === null ? null : ChatThread.parse(json);
    if (json === null || t === null) {
      throw new APIError(r.status, 'Bad thread payload');
    }
    const page = new ThreadPage();
    page.thread = t;
    const msgs = json.arr('messages');
    if (msgs !== null) {
      for (const m of msgs) {
        const parsed = ChatMessage.parse(m);
        if (parsed !== null) {
          page.messages.push(parsed);
        }
      }
    }
    const off = json.num('messagesOffset');
    page.offset = off === null ? null : Math.trunc(off);
    const tot = json.num('messagesTotal');
    page.total = tot === null ? null : Math.trunc(tot);
    return page;
  }

  async contextUsage(id: string, model: string): Promise<ContextUsage | null> {
    const r = await this.backend.get('/api/threads/' + encodeQueryComponent(id) + '/context-usage?model=' + encodeQueryComponent(model));
    if (r.status === 404) {
      return null;
    }
    return ContextUsage.parse(this.check(r).json());
  }

  async threadTurns(id: string): Promise<TurnMark[] | null> {
    const r = await this.backend.get('/api/threads/' + encodeQueryComponent(id) + '/turns');
    if (r.status === 404) {
      return null;
    }
    const json = this.check(r).json();
    const out: TurnMark[] = [];
    const arr = json === null ? null : json.arr('turns');
    if (arr !== null) {
      for (const item of arr) {
        const tid = item.str('id');
        if (tid !== null && tid.length > 0) {
          out.push(new TurnMark(tid, item.str('text') ?? ''));
        }
      }
    }
    return out;
  }

  async createThread(
    title: string,
    model: string | null,
    reasoningEffort: string | null,
    workspaceId: string | null,
    noProject: boolean
  ): Promise<ChatThread> {
    const body = new Map<string, J>();
    body.set('title', J.vStr(title));
    if (model !== null) {
      body.set('model', J.vStr(model));
    }
    if (reasoningEffort !== null) {
      body.set('reasoningEffort', J.vStr(reasoningEffort));
    }
    if (workspaceId !== null) {
      body.set('workspaceId', J.vStr(workspaceId));
    }
    if (noProject && workspaceId === null) {
      body.set('noProject', J.vBool(true));
    }
    const r = this.check(await this.backend.post('/api/threads', J.vObj(body)));
    const json = r.json();
    const t = json === null ? null : ChatThread.parse(json);
    if (t === null) {
      throw new APIError(r.status, 'Bad thread payload');
    }
    return t;
  }

  async branchThread(id: string, messageId: string): Promise<ChatThread> {
    const body = new Map<string, J>();
    body.set('targetMessageId', J.vStr(messageId));
    const r = this.check(await this.backend.post('/api/threads/' + encodeQueryComponent(id) + '/branch', J.vObj(body)));
    const json = r.json();
    const t = json === null ? null : ChatThread.parse(json);
    if (t === null) {
      throw new APIError(r.status, 'Bad thread payload');
    }
    return t;
  }

  async deleteThread(id: string): Promise<void> {
    this.check(await this.backend.del('/api/threads/' + encodeQueryComponent(id)));
  }

  async updateThread(id: string, fields: J): Promise<void> {
    this.check(await this.backend.put('/api/threads/' + encodeQueryComponent(id), fields));
  }

  async deleteMessage(id: string): Promise<void> {
    this.check(await this.backend.del('/api/messages/' + encodeQueryComponent(id)));
  }

  async switchVersion(messageId: string, direction: string): Promise<string[]> {
    const body = new Map<string, J>();
    body.set('direction', J.vStr(direction));
    const r = this.check(await this.backend.post('/api/messages/' + encodeQueryComponent(messageId) + '/switch-version', J.vObj(body)));
    const json = r.json();
    const out: string[] = [];
    const arr = json === null ? null : json.arr('activePath');
    if (arr !== null) {
      for (const it of arr) {
        const s = it.asString();
        if (s !== null) {
          out.push(s);
        }
      }
    }
    return out;
  }

  async setReaction(messageId: string, emoji: string, add: boolean): Promise<ChatMessage | null> {
    const body = new Map<string, J>();
    body.set('emoji', J.vStr(emoji));
    body.set('op', J.vStr(add ? 'add' : 'remove'));
    const r = this.check(await this.backend.post('/api/messages/' + encodeQueryComponent(messageId) + '/reactions', J.vObj(body)));
    const json = r.json();
    return json === null ? null : ChatMessage.parse(json);
  }

  async compactThread(id: string, model: string | null): Promise<CompactResult> {
    const body = new Map<string, J>();
    if (model !== null) {
      body.set('model', J.vStr(model));
    }
    const r = this.check(await this.backend.post('/api/threads/' + encodeQueryComponent(id) + '/compact', J.vObj(body)));
    return CompactResult.parse(r.json());
  }
}
