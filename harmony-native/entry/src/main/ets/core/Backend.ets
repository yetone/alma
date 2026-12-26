import { webSocket, http } from '@kit.NetworkKit';
import { BusinessError } from '@kit.BasicServicesKit';
import { copyBytes, sleep, utf8Encode } from './Bytes';
import { cryptoRandomUuid } from './Crypto';
import { DeliveryUnknown, RelayError, errorMessage } from './Errors';
import { J } from './Json';
import { BackendIdentity, urlHost, urlScheme } from './Pairing';
import { RelayTunnel, SocketChannel, SocketMessage } from './RelayTunnel';

export class HTTPResponse {
  status: number = 0;
  headers: Map<string, string> = new Map<string, string>();
  body: Uint8Array = new Uint8Array(0);
  interrupted: boolean = false;

  constructor(status: number, headers: Map<string, string>, body: Uint8Array) {
    this.status = status;
    this.headers = headers;
    this.body = body;
  }

  json(): J | null {
    return J.parseBytes(this.body);
  }

  isOK(): boolean {
    return this.status >= 200 && this.status < 300;
  }

  header(name: string): string | null {
    const v = this.headers.get(name.toLowerCase());
    return v === undefined ? null : v;
  }
}

export class Idempotency {
  static readonly header: string = 'X-Alma-Idempotency-Key';

  static newKey(): string {
    return cryptoRandomUuid();
  }
}

function copyHeaders(headers: Map<string, string>): Map<string, string> {
  const out = new Map<string, string>();
  headers.forEach((v: string, k: string) => {
    out.set(k, v);
  });
  return out;
}

function jsonBytes(json: J): Uint8Array {
  return utf8Encode(json.text());
}

export class Backend {
  displayName(): string {
    return '';
  }

  isEncrypted(): boolean {
    return false;
  }

  async request(method: string, path: string, headers: Map<string, string>, body: Uint8Array | null): Promise<HTTPResponse> {
    throw new Error('Backend.request is not implemented');
  }

  async socket(path: string): Promise<SocketChannel> {
    throw new Error('Backend.socket is not implemented');
  }

  async shutdown(): Promise<void> {
  }

  async get(path: string): Promise<HTTPResponse> {
    return this.request('GET', path, new Map<string, string>(), null);
  }

  async post(path: string, json: J): Promise<HTTPResponse> {
    const h = new Map<string, string>();
    h.set('content-type', 'application/json');
    return this.request('POST', path, h, jsonBytes(json));
  }

  async postIdempotent(path: string, json: J, key: string): Promise<HTTPResponse> {
    const h = new Map<string, string>();
    h.set('content-type', 'application/json');
    h.set(Idempotency.header, key);
    return this.request('POST', path, h, jsonBytes(json));
  }

  async put(path: string, json: J): Promise<HTTPResponse> {
    const h = new Map<string, string>();
    h.set('content-type', 'application/json');
    return this.request('PUT', path, h, jsonBytes(json));
  }

  async del(path: string): Promise<HTTPResponse> {
    return this.request('DELETE', path, new Map<string, string>(), null);
  }
}

function toArrayBuffer(data: Uint8Array): ArrayBuffer {
  const buf = new ArrayBuffer(data.length);
  const view = new Uint8Array(buf);
  view.set(data);
  return buf;
}

function httpMethod(method: string): http.RequestMethod {
  const upper = method.toUpperCase();
  if (upper === 'POST') {
    return http.RequestMethod.POST;
  }
  if (upper === 'PUT') {
    return http.RequestMethod.PUT;
  }
  if (upper === 'DELETE') {
    return http.RequestMethod.DELETE;
  }
  if (upper === 'HEAD') {
    return http.RequestMethod.HEAD;
  }
  if (upper === 'OPTIONS') {
    return http.RequestMethod.OPTIONS;
  }
  return http.RequestMethod.GET;
}

export class DirectBackend extends Backend {
  private baseUrl: string;
  private identity: BackendIdentity | null;
  private display: string;
  private encrypted: boolean;
  private closed: boolean = false;

  constructor(base: string, identity: BackendIdentity | null) {
    super();
    let b = base;
    while (b.endsWith('/')) {
      b = b.substring(0, b.length - 1);
    }
    this.baseUrl = b;
    this.identity = identity;
    const host = urlHost(base);
    this.display = host.length > 0 ? host : base;
    this.encrypted = urlScheme(base) === 'https';
  }

  displayName(): string {
    return this.display;
  }

  isEncrypted(): boolean {
    return this.encrypted;
  }

  async request(method: string, path: string, headers: Map<string, string>, body: Uint8Array | null): Promise<HTTPResponse> {
    if (this.closed) {
      throw new RelayError('closed', 'Client disconnected');
    }
    const hdrs = this.identity !== null ? this.identity.headers(headers) : copyHeaders(headers);
    const record: Record<string, string> = {};
    hdrs.forEach((v: string, k: string) => {
      record[k] = v;
    });
    const upper = method.toUpperCase();
    const options: http.HttpRequestOptions = {
      method: httpMethod(upper),
      header: record,
      expectDataType: http.HttpDataType.ARRAY_BUFFER,
      connectTimeout: 30000,
      readTimeout: 600000,
      usingCache: false
    };
    if (body !== null && upper !== 'GET' && upper !== 'HEAD') {
      options.extraData = toArrayBuffer(body);
    }
    const req = http.createHttp();
    try {
      const resp: http.HttpResponse = await req.request(this.baseUrl + path, options);
      const outHeaders = new Map<string, string>();
      const raw = resp.header as Record<string, string>;
      if (raw !== null && raw !== undefined) {
        Object.keys(raw).forEach((k: string) => {
          outHeaders.set(k.toLowerCase(), String(raw[k]));
        });
      }
      let bytes = new Uint8Array(0);
      const result = resp.result;
      if (result instanceof ArrayBuffer) {
        bytes = copyBytes(new Uint8Array(result));
      } else if (typeof result === 'string') {
        bytes = utf8Encode(result);
      }
      const response = new HTTPResponse(Number(resp.responseCode), outHeaders, bytes);
      if (this.identity !== null) {
        this.identity.inspect(response.status, response.json());
      }
      return response;
    } finally {
      req.destroy();
    }
  }

  async socket(path: string): Promise<SocketChannel> {
    if (this.closed) {
      throw new RelayError('closed', 'Client disconnected');
    }
    const scheme = urlScheme(this.baseUrl);
    const wsScheme = scheme === 'https' ? 'wss' : 'ws';
    const rest = this.baseUrl.substring(scheme.length + 3);
    const hdrs = this.identity !== null ? this.identity.headers(new Map<string, string>()) : new Map<string, string>();
    hdrs.set('x-alma-client', 'harmony/0.4.0');
    const sock = new DirectSocket(wsScheme + '://' + rest + path, hdrs);
    try {
      await sock.waitOpen();
    } catch (e) {
      await sock.close();
      throw new RelayError('unsent', errorMessage(e));
    }
    return sock;
  }

  async shutdown(): Promise<void> {
    this.closed = true;
  }
}

export class DirectSocket implements SocketChannel {
  private ws: webSocket.WebSocket = webSocket.createWebSocket();
  private openPromise: Promise<void>;
  private openDone: boolean = false;
  private openResolve: (() => void) | null = null;
  private openReject: ((e: Error) => void) | null = null;
  private events: SocketMessage[] = [];
  private waiter: ((m: SocketMessage) => void) | null = null;
  private finished: boolean = false;

  constructor(url: string, headers: Map<string, string>) {
    this.openPromise = new Promise<void>((resolve, reject) => {
      this.openResolve = () => {
        resolve();
      };
      this.openReject = (e: Error) => {
        reject(e);
      };
    });
    const ws = this.ws;
    const headerObj: Record<string, string> = {};
    headers.forEach((v: string, k: string) => {
      headerObj[k] = v;
    });
    const options: webSocket.WebSocketRequestOptions = {
      header: headerObj,
      supportOriginPort: true
    };
    ws.on('open', (err: BusinessError, value: Object) => {
      if (this.openDone) {
        return;
      }
      this.openDone = true;
      const r = this.openResolve;
      this.openResolve = null;
      this.openReject = null;
      if (r !== null) {
        r();
      }
    });
    ws.on('message', (err: BusinessError, value: string | ArrayBuffer) => {
      if (this.finished) {
        return;
      }
      if (typeof value === 'string') {
        this.push(SocketMessage.textMessage(value));
      } else if (value instanceof ArrayBuffer) {
        this.push(SocketMessage.dataMessage(new Uint8Array(value)));
      }
    });
    ws.on('close', (err: BusinessError, value: webSocket.CloseResult) => {
      this.markClosed('Direct connection closed');
    });
    ws.on('error', (err: BusinessError) => {
      const msg = err !== null && err !== undefined && err.message !== undefined && err.message.length > 0
        ? err.message
        : 'WebSocket error';
      this.markClosed(msg);
    });
    ws.connect(url, options).then((ok: boolean) => {
      if (!ok) {
        this.markClosed('WebSocket connect failed');
      }
    }).catch((e: Error) => {
      this.markClosed(errorMessage(e));
    });
  }

  private push(m: SocketMessage): void {
    if (this.finished) {
      return;
    }
    const w = this.waiter;
    if (w !== null) {
      this.waiter = null;
      w(m);
    } else {
      this.events.push(m);
    }
  }

  private markClosed(reason: string): void {
    if (this.finished) {
      return;
    }
    this.finished = true;
    if (!this.openDone) {
      this.openDone = true;
      const rj = this.openReject;
      this.openResolve = null;
      this.openReject = null;
      if (rj !== null) {
        rj(new Error(reason));
      }
    }
    const m = SocketMessage.closedMessage();
    const w = this.waiter;
    if (w !== null) {
      this.waiter = null;
      w(m);
    } else {
      this.events.push(m);
    }
  }

  waitOpen(): Promise<void> {
    return this.openPromise;
  }

  next(): Promise<SocketMessage> {
    if (this.events.length > 0) {
      return Promise.resolve(this.events.shift() as SocketMessage);
    }
    if (this.finished) {
      return Promise.resolve(SocketMessage.closedMessage());
    }
    return new Promise<SocketMessage>((resolve) => {
      this.waiter = (m: SocketMessage) => {
        resolve(m);
      };
    });
  }

  async send(text: string): Promise<void> {
    if (this.finished) {
      throw RelayError.notConnected();
    }
    try {
      const ok = await this.ws.send(text);
      if (!ok) {
        throw new Error('WebSocket send failed');
      }
    } catch (e) {
      throw RelayError.closed(errorMessage(e));
    }
  }

  async close(): Promise<void> {
    if (!this.finished) {
      try {
        this.ws.close().catch((e: Error) => {
        });
      } catch (e) {
      }
      this.markClosed('Direct connection closed');
    }
  }
}

class EtagEntry {
  etag: string;
  headers: Map<string, string>;
  body: Uint8Array;
  seq: number;

  constructor(etag: string, headers: Map<string, string>, body: Uint8Array, seq: number) {
    this.etag = etag;
    this.headers = headers;
    this.body = body;
    this.seq = seq;
  }
}

class EtagCache {
  private maxEntries: number = 64;
  private maxBytes: number = 16 * 1024 * 1024;
  private maxEntryBytes: number = 2 * 1024 * 1024;
  private items: Map<string, EtagEntry> = new Map<string, EtagEntry>();
  private totalBytes: number = 0;
  private seq: number = 0;

  get(key: string): EtagEntry | null {
    const e = this.items.get(key);
    if (e === undefined) {
      return null;
    }
    this.seq++;
    e.seq = this.seq;
    this.items.set(key, e);
    return e;
  }

  put(key: string, etag: string, headers: Map<string, string>, body: Uint8Array): void {
    if (etag.length === 0 || body.length > this.maxEntryBytes) {
      return;
    }
    const old = this.items.get(key);
    if (old !== undefined) {
      this.totalBytes -= old.body.length;
      this.items.delete(key);
    }
    this.seq++;
    const h = copyHeaders(headers);
    this.items.set(key, new EtagEntry(etag, h, body, this.seq));
    this.totalBytes += body.length;
    while (this.items.size > this.maxEntries || this.totalBytes > this.maxBytes) {
      let victimKey: string | null = null;
      let victimSeq = 0;
      this.items.forEach((e: EtagEntry, k: string) => {
        if (victimKey === null || e.seq < victimSeq) {
          victimKey = k;
          victimSeq = e.seq;
        }
      });
      if (victimKey === null) {
        break;
      }
      const victim = this.items.get(victimKey);
      if (victim !== undefined) {
        this.totalBytes -= victim.body.length;
      }
      this.items.delete(victimKey);
    }
  }
}

export class RelayBackend extends Backend {
  static readonly resendWindowMs: number = 30000;
  static readonly etagHeader: string = 'x-alma-etag';

  private tunnel: RelayTunnel;
  private host: string;
  private identity: BackendIdentity | null;
  private shutDown: boolean = false;
  private etagCache: EtagCache = new EtagCache();

  constructor(origin: string, code: string, identity: BackendIdentity | null) {
    super();
    this.tunnel = new RelayTunnel(origin, code);
    const h = urlHost(origin);
    this.host = h.length > 0 ? h : origin;
    this.identity = identity;
  }

  displayName(): string {
    return this.host;
  }

  isEncrypted(): boolean {
    return true;
  }

  private async tunnelRequest(method: string, path: string, headers: Map<string, string>, body: Uint8Array | null): Promise<HTTPResponse> {
    const res = await this.tunnel.request(method, path, headers, body);
    const bytes = await res.body.readAll();
    return new HTTPResponse(res.status, res.headers, bytes);
  }

  async request(method: string, path: string, headers: Map<string, string>, body: Uint8Array | null): Promise<HTTPResponse> {
    const hdrs = this.identity !== null ? this.identity.headers(headers) : copyHeaders(headers);
    const upper = method.toUpperCase();
    let hasCallerConditional = false;
    headers.forEach((v: string, k: string) => {
      const lower = k.toLowerCase();
      if (lower === 'if-none-match' || lower === 'range' || lower === 'authorization') {
        hasCallerConditional = true;
      }
    });
    const useETag = upper === 'GET' && path !== '/__alma_lan__' && !hasCallerConditional;
    let cached: EtagEntry | null = null;
    if (useETag) {
      hdrs.set(RelayBackend.etagHeader, '1');
      cached = this.etagCache.get(path);
      if (cached !== null) {
        hdrs.set('If-None-Match', cached.etag);
      }
    }
    const keyed = hdrs.has(Idempotency.header);
    const safe = upper === 'GET' || upper === 'HEAD';
    const tunnel = this.tunnel;
    const response = await this.deliver(keyed, safe, RelayBackend.resendWindowMs, async (): Promise<void> => {
      await tunnel.connect();
    }, async (): Promise<HTTPResponse> => {
      return this.tunnelRequest(method, path, hdrs, body);
    });
    if (useETag && response.status === 304 && cached !== null) {
      const merged = copyHeaders(cached.headers);
      const et = response.header('etag');
      if (et !== null && et.length > 0) {
        merged.set('etag', et);
      }
      const hit = new HTTPResponse(200, merged, cached.body);
      if (this.identity !== null) {
        this.identity.inspect(hit.status, hit.json());
      }
      return hit;
    }
    if (useETag && response.status === 200 && !response.interrupted) {
      const et = response.header('etag');
      const ct = (response.header('content-type') ?? '').toLowerCase();
      const cc = (response.header('cache-control') ?? '').toLowerCase();
      if (et !== null && et.length > 0 && !ct.includes('text/event-stream') && !cc.includes('no-store')) {
        this.etagCache.put(path, et, response.headers, response.body);
      }
    }
    if (this.identity !== null) {
      this.identity.inspect(response.status, response.json());
    }
    return response;
  }

  private async deliver(
    keyed: boolean,
    safe: boolean,
    windowMs: number,
    connect: () => Promise<void>,
    attempt: () => Promise<HTTPResponse>
  ): Promise<HTTPResponse> {
    const deadline = Date.now() + windowMs;
    let mayHaveArrived = false;
    let tries = 0;
    let closedReadRetries = 0;
    while (true) {
      tries++;
      try {
        await connect();
      } catch (e) {
        if (!mayHaveArrived) {
          throw e as Error;
        }
        const wait = Math.min(250 * Math.pow(2, Math.min(tries - 1, 3)), 2000);
        if (this.shutDown || Date.now() + wait >= deadline) {
          throw new DeliveryUnknown(errorMessage(e as Error));
        }
        await sleep(wait);
        continue;
      }
      let failure: RelayError | null = null;
      try {
        const response = await attempt();
        response.interrupted = mayHaveArrived;
        return response;
      } catch (e) {
        if (e instanceof RelayError) {
          failure = e as RelayError;
        } else {
          throw e as Error;
        }
      }
      let resend = false;
      if (failure.kind === 'unsent') {
        resend = true;
      } else if (failure.kind === 'closed') {
        if (keyed) {
          resend = true;
          mayHaveArrived = true;
        } else if (safe && closedReadRetries < 2) {
          closedReadRetries++;
          resend = true;
        }
      }
      const wait = Math.min(250 * Math.pow(2, Math.min(tries - 1, 3)), 2000);
      if (!resend || this.shutDown || Date.now() + wait >= deadline) {
        if (mayHaveArrived) {
          throw new DeliveryUnknown(failure.message);
        }
        throw failure;
      }
      await sleep(wait);
    }
  }

  async socket(path: string): Promise<SocketChannel> {
    return this.tunnel.openSocket(path);
  }

  async shutdown(): Promise<void> {
    this.shutDown = true;
    await this.tunnel.close();
  }
}
