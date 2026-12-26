import { parseIsoOr, randomUuid } from './Bytes';
import { Backend } from './Backend';
import { RelayError } from './Errors';
import { J } from './Json';
import { OutgoingFile, ReplyTo, VoiceNote } from './Models';
import { SocketChannel, SocketMessage } from './RelayTunnel';

export class ThreadEvent {
  type: string = '';
  data: J = J.vObj(new Map<string, J>());
  timestamp: number = 0;

  static parse(json: J): ThreadEvent | null {
    if (!json.isObj()) {
      return null;
    }
    const type = json.str('type');
    if (type === null) {
      return null;
    }
    const e = new ThreadEvent();
    e.type = type;
    const data = json.get('data');
    e.data = data === null ? J.vObj(new Map<string, J>()) : data;
    const ts = parseIsoOr(json.str('timestamp'));
    e.timestamp = isNaN(ts) ? Date.now() : ts;
    return e;
  }

  static local(type: string): ThreadEvent {
    const e = new ThreadEvent();
    e.type = type;
    e.data = J.vObj(new Map<string, J>());
    e.timestamp = Date.now();
    return e;
  }

  threadId(): string | null {
    const a = this.data.str('threadId');
    if (a !== null) {
      return a;
    }
    return this.data.str('id');
  }
}

export class GenerateRequest {
  threadId: string = '';
  model: string | null = null;
  text: string | null = null;
  files: OutgoingFile[] = [];
  optimisticId: string | null = null;
  retryOfMessageId: string | null = null;
  replaceMessageId: string | null = null;
  regenerate: boolean = false;
  reasoningEffort: string | null = null;
  fastMode: boolean | null = null;
  steer: boolean = false;
  replyTo: ReplyTo | null = null;
  voice: VoiceNote | null = null;
}

export class ThreadSocket {
  static readonly healthySessionMs: number = 5000;
  static readonly sendWaitMs: number = 30000;

  private backend: Backend;
  private socket: SocketChannel | null = null;
  private stopped: boolean = true;
  private running: boolean = false;
  private runId: number = 0;
  private isConnected: boolean = false;
  private session: number = 0;
  private listeners: Map<string, (e: ThreadEvent) => void> = new Map<string, (e: ThreadEvent) => void>();
  private waiters: Map<string, (ok: boolean) => void> = new Map<string, (ok: boolean) => void>();
  private backoffResolve: (() => void) | null = null;

  constructor(backend: Backend) {
    this.backend = backend;
  }

  addListener(id: string, listener: (e: ThreadEvent) => void): void {
    this.listeners.set(id, listener);
  }

  removeListener(id: string): void {
    this.listeners.delete(id);
  }

  private publish(e: ThreadEvent): void {
    const list: ((e: ThreadEvent) => void)[] = [];
    this.listeners.forEach((fn: (e: ThreadEvent) => void) => {
      list.push(fn);
    });
    for (const fn of list) {
      fn(e);
    }
  }

  start(): void {
    if (this.running) {
      return;
    }
    this.stopped = false;
    this.running = true;
    this.runId++;
    const id = this.runId;
    this.run(id).catch((e: Error) => {
      if (this.runId === id) {
        this.running = false;
      }
    });
  }

  async stop(): Promise<void> {
    this.stopped = true;
    this.runId++;
    this.cancelBackoff();
    const s = this.socket;
    this.socket = null;
    if (s !== null) {
      try {
        await s.close();
      } catch (e) {
      }
    }
    this.setConnected(false);
    this.resumeWaiters(false);
    this.running = false;
  }

  redialNow(): void {
    this.cancelBackoff();
  }

  async kick(): Promise<void> {
    this.cancelBackoff();
    const s = this.socket;
    if (s !== null) {
      try {
        await s.close();
      } catch (e) {
      }
    }
  }

  private cancelBackoff(): void {
    const r = this.backoffResolve;
    this.backoffResolve = null;
    if (r !== null) {
      r();
    }
  }

  private backoffWait(ms: number): Promise<void> {
    return new Promise<void>((resolve) => {
      let timer: number = -1;
      let done = false;
      const finish = () => {
        if (done) {
          return;
        }
        done = true;
        if (this.backoffResolve === finish) {
          this.backoffResolve = null;
        }
        resolve();
      };
      timer = setTimeout(() => {
        finish();
      }, ms);
      this.backoffResolve = () => {
        clearTimeout(timer);
        finish();
      };
    });
  }

  private setConnected(v: boolean): void {
    if (this.isConnected === v) {
      return;
    }
    this.isConnected = v;
    this.publish(ThreadEvent.local(v ? 'sync_connected' : 'sync_disconnected'));
    if (v) {
      this.resumeWaiters(true);
    }
  }

  private resumeWaiters(ok: boolean): void {
    const entries: ((ok: boolean) => void)[] = [];
    this.waiters.forEach((fn: (ok: boolean) => void) => {
      entries.push(fn);
    });
    this.waiters.clear();
    for (const fn of entries) {
      fn(ok);
    }
  }

  private waitConnected(timeoutMs: number): Promise<boolean> {
    if (this.socket !== null) {
      return Promise.resolve(true);
    }
    const id = randomUuid();
    return new Promise<boolean>((resolve) => {
      const finish = (ok: boolean) => {
        if (this.waiters.has(id)) {
          this.waiters.delete(id);
          resolve(ok);
        }
      };
      this.waiters.set(id, finish);
      setTimeout(() => {
        finish(false);
      }, timeoutMs);
    });
  }

  private async run(id: number): Promise<void> {
    let delay = 1;
    while (!this.stopped && this.runId === id) {
      try {
        const s = await this.backend.socket('/ws/threads');
        if (this.stopped || this.runId !== id) {
          try {
            await s.close();
          } catch (e) {
          }
          break;
        }
        this.socket = s;
        this.session++;
        this.setConnected(true);
        const opened = Date.now();
        while (!this.stopped && this.runId === id) {
          const m = await s.next();
          if (m.kind === SocketMessage.TEXT) {
            const json = J.parse(m.text);
            if (json !== null) {
              const ev = ThreadEvent.parse(json);
              if (ev !== null) {
                this.publish(ev);
              }
            }
          } else if (m.kind === SocketMessage.CLOSED) {
            break;
          }
        }
        if (this.socket === s) {
          this.socket = null;
        }
        this.setConnected(false);
        if (Date.now() - opened >= ThreadSocket.healthySessionMs) {
          delay = 0;
        }
      } catch (e) {
        this.socket = null;
        this.setConnected(false);
      }
      if (this.stopped || this.runId !== id) {
        break;
      }
      if (delay > 0) {
        await this.backoffWait(delay * 1000);
      }
      if (this.stopped || this.runId !== id) {
        break;
      }
      delay = delay === 0 ? 1 : Math.min(delay * 2, 8);
    }
    if (this.runId === id) {
      this.running = false;
    }
  }

  carries(session: number): boolean {
    return this.socket !== null && this.session === session;
  }

  isOpen(): boolean {
    return this.socket !== null;
  }

  private async send(type: string, data: J): Promise<number> {
    if (this.socket === null) {
      await this.waitConnected(ThreadSocket.sendWaitMs);
    }
    const s = this.socket;
    if (s === null) {
      throw RelayError.notConnected();
    }
    const map = new Map<string, J>();
    map.set('type', J.vStr(type));
    map.set('data', data);
    const on = this.session;
    await s.send(J.vObj(map).text());
    return on;
  }

  async generate(r: GenerateRequest): Promise<number> {
    const data = new Map<string, J>();
    data.set('threadId', J.vStr(r.threadId));
    const tools: J[] = [];
    tools.push(J.vStr('__auto__'));
    data.set('tools', J.vArr(tools));
    data.set('enabledMCPServerIds', J.vArr([]));
    if (r.model !== null) {
      data.set('model', J.vStr(r.model));
    }
    if (r.text !== null || r.files.length > 0) {
      const parts: J[] = [];
      for (const f of r.files) {
        const fp = new Map<string, J>();
        fp.set('type', J.vStr('file'));
        fp.set('mediaType', J.vStr(f.mediaType));
        fp.set('url', J.vStr(f.dataURL));
        fp.set('filename', J.vStr(f.filename));
        parts.push(J.vObj(fp));
      }
      if (r.text !== null) {
        const tp = new Map<string, J>();
        tp.set('type', J.vStr('text'));
        tp.set('text', J.vStr(r.text));
        parts.push(J.vObj(tp));
      }
      const um = new Map<string, J>();
      um.set('role', J.vStr('user'));
      um.set('parts', J.vArr(parts));
      data.set('userMessage', J.vObj(um));
    } else {
      data.set('userMessage', J.vNull());
    }
    data.set('retryOfMessageId', r.retryOfMessageId === null ? J.vNull() : J.vStr(r.retryOfMessageId));
    data.set('replaceMessageId', r.replaceMessageId === null ? J.vNull() : J.vStr(r.replaceMessageId));
    if (r.regenerate) {
      data.set('regenerate', J.vBool(true));
    }
    if (r.reasoningEffort !== null) {
      data.set('reasoningEffort', J.vStr(r.reasoningEffort));
    }
    if (r.fastMode !== null) {
      data.set('fastMode', J.vBool(r.fastMode));
    }
    const meta = new Map<string, J>();
    meta.set('sentAtTimeZone', J.vStr(deviceTimeZone()));
    if (r.optimisticId !== null && r.replaceMessageId === null) {
      meta.set('optimisticId', J.vStr(r.optimisticId));
    }
    if (r.replyTo !== null) {
      meta.set('replyTo', r.replyTo.json());
      if (r.replyTo.cite !== null) {
        meta.set('cite', r.replyTo.cite.json());
      }
    }
    if (r.voice !== null) {
      meta.set('voice', r.voice.json());
    }
    data.set('userMessageMetadata', J.vObj(meta));
    data.set('fromQuickChat', J.vBool(false));
    return this.send(r.steer ? 'steer_generation' : 'generate_response', J.vObj(data));
  }

  async stopGeneration(threadId: string): Promise<void> {
    const data = new Map<string, J>();
    data.set('threadId', J.vStr(threadId));
    await this.send('stop_generation', J.vObj(data));
  }
}

function deviceTimeZone(): string {
  const offset = -new Date().getTimezoneOffset();
  const sign = offset >= 0 ? '+' : '-';
  const abs = Math.abs(offset);
  const h = Math.floor(abs / 60);
  const m = abs % 60;
  const hh = h < 10 ? '0' + String(h) : String(h);
  const mm = m < 10 ? '0' + String(m) : String(m);
  if (offset === 0) {
    return 'UTC';
  }
  return 'UTC' + sign + hh + ':' + mm;
}
