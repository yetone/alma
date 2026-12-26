import { webSocket } from '@kit.NetworkKit';
import { BusinessError } from '@kit.BasicServicesKit';
import {
  base64UrlDecode,
  base64UrlEncode,
  sleep,
  subBytes,
  timingSafeEqual
} from './Bytes';
import {
  AeadStream,
  EccKey,
  SessionKeys,
  deriveSessionKeys,
  pairingReplacedProof,
  randomBytes,
  routingToken
} from './Crypto';
import { RelayError, errorMessage } from './Errors';
import { InnerFrame } from './InnerFrame';
import { J } from './Json';
import { urlAuthority, urlPath, urlScheme } from './Pairing';

const RELAY_HANDSHAKE_MS: number = 20000;
const RELAY_HEDGE_DELAY_MS: number = 2000;
const RELAY_DIAL_ATTEMPTS: number = 2;
const DIAL_DEADLINE_SLACK_MS: number = 2000;
const DIAL_RETRY_DELAYS_MS: number[] = [500, 700, 1000, 1000, 2000, 3000];
const BULK_FRAME_BYTES: number = 64 * 1024;
const HEAD_TIMEOUT_MS: number = 45000;
const SLOW_UPLINK_BYTES_PER_SECOND: number = 16 * 1024;
const STREAM_BODY_THRESHOLD: number = 256 * 1024;
const BODY_CHUNK_BYTES: number = 64 * 1024;
const BODY_WINDOW_BYTES: number = 1024 * 1024;
const RESPONSE_ACK_STEP: number = 64 * 1024;

export class WsEvent {
  static readonly TEXT: number = 0;
  static readonly DATA: number = 1;
  static readonly CLOSED: number = 2;

  kind: number = 0;
  text: string = '';
  data: Uint8Array = new Uint8Array(0);
  reason: string = '';

  static textEvent(text: string): WsEvent {
    const ev = new WsEvent();
    ev.kind = WsEvent.TEXT;
    ev.text = text;
    return ev;
  }

  static dataEvent(data: Uint8Array): WsEvent {
    const ev = new WsEvent();
    ev.kind = WsEvent.DATA;
    ev.data = data;
    return ev;
  }

  static closedEvent(reason: string): WsEvent {
    const ev = new WsEvent();
    ev.kind = WsEvent.CLOSED;
    ev.reason = reason;
    return ev;
  }
}

class WsConn {
  private ws: webSocket.WebSocket = webSocket.createWebSocket();
  private opened: boolean = false;
  private closedEventSent: boolean = false;
  private closeReason: string = '';
  private openPromise: Promise<void>;
  private openResolve: (() => void) | null = null;
  private openReject: ((e: Error) => void) | null = null;
  private events: WsEvent[] = [];
  private eventWaiter: ((ev: WsEvent) => void) | null = null;

  constructor(url: string) {
    this.openPromise = new Promise<void>((resolve, reject) => {
      this.openResolve = () => {
        resolve();
      };
      this.openReject = (e: Error) => {
        reject(e);
      };
    });
    const ws = this.ws;
    ws.on('open', (err: BusinessError, value: Object) => {
      this.markOpen();
    });
    ws.on('message', (err: BusinessError, value: string | ArrayBuffer) => {
      if (this.closedEventSent) {
        return;
      }
      if (typeof value === 'string') {
        this.pushEvent(WsEvent.textEvent(value));
      } else if (value instanceof ArrayBuffer) {
        this.pushEvent(WsEvent.dataEvent(new Uint8Array(value)));
      }
    });
    ws.on('close', (err: BusinessError, value: webSocket.CloseResult) => {
      this.markClosed('Relay tunnel closed');
    });
    ws.on('error', (err: BusinessError) => {
      const msg = err !== null && err !== undefined && err.message !== undefined && err.message.length > 0
        ? err.message
        : 'WebSocket error';
      this.markClosed(msg);
    });
    const options: webSocket.WebSocketRequestOptions = {
      supportOriginPort: true
    };
    ws.connect(url, options).then((ok: boolean) => {
      if (!ok) {
        this.markClosed('WebSocket connect failed');
      }
    }).catch((e: Error) => {
      this.markClosed(errorMessage(e));
    });
  }

  private markOpen(): void {
    if (this.opened || this.closedEventSent) {
      return;
    }
    this.opened = true;
    const r = this.openResolve;
    this.openResolve = null;
    this.openReject = null;
    if (r !== null) {
      r();
    }
  }

  private markClosed(reason: string): void {
    if (this.closedEventSent) {
      return;
    }
    this.closedEventSent = true;
    this.closeReason = reason;
    const rj = this.openReject;
    this.openResolve = null;
    this.openReject = null;
    if (!this.opened && rj !== null) {
      rj(new Error(reason));
    }
    this.pushEvent(WsEvent.closedEvent(reason));
  }

  private pushEvent(ev: WsEvent): void {
    const w = this.eventWaiter;
    if (w !== null) {
      this.eventWaiter = null;
      w(ev);
    } else {
      this.events.push(ev);
    }
  }

  waitOpen(): Promise<void> {
    return this.openPromise;
  }

  next(): Promise<WsEvent> {
    if (this.events.length > 0) {
      return Promise.resolve(this.events.shift() as WsEvent);
    }
    if (this.closedEventSent) {
      return Promise.resolve(WsEvent.closedEvent(this.closeReason));
    }
    return new Promise<WsEvent>((resolve) => {
      this.eventWaiter = (ev: WsEvent) => {
        resolve(ev);
      };
    });
  }

  async sendText(text: string): Promise<void> {
    if (this.closedEventSent) {
      throw new Error('Relay tunnel closed');
    }
    const ok = await this.ws.send(text);
    if (!ok) {
      throw new Error('WebSocket send failed');
    }
  }

  async sendBinary(data: Uint8Array): Promise<void> {
    if (this.closedEventSent) {
      throw new Error('Relay tunnel closed');
    }
    const buf = new ArrayBuffer(data.length);
    const view = new Uint8Array(buf);
    view.set(data);
    const ok = await this.ws.send(buf);
    if (!ok) {
      throw new Error('WebSocket send failed');
    }
  }

  close(): void {
    if (this.closedEventSent) {
      return;
    }
    try {
      this.ws.close().catch((e: Error) => {
      });
    } catch (e) {
    }
    this.markClosed('Relay tunnel closed');
  }
}

class DialError extends Error implements Error {
  kind: string = '';
  status: number = -1;

  constructor(kind: string, message: string, status: number) {
    super(message);
    this.name = 'DialError';
    this.kind = kind;
    this.status = status;
  }
}

class RelayLink {
  socket: WsConn;
  send: AeadStream;
  recv: AeadStream;
  binary: boolean;
  streamed: boolean;
  windowed: boolean;
  strict: boolean;

  constructor(socket: WsConn, send: AeadStream, recv: AeadStream, binary: boolean, streamed: boolean, windowed: boolean, strict: boolean) {
    this.socket = socket;
    this.send = send;
    this.recv = recv;
    this.binary = binary;
    this.streamed = streamed;
    this.windowed = windowed;
    this.strict = strict;
  }
}

class HandshakeControl {
  socket: WsConn | null = null;
  settled: boolean = false;
  onCancel: (() => void) | null = null;

  cancel(): void {
    if (this.settled) {
      return;
    }
    if (this.onCancel !== null) {
      this.onCancel();
    } else if (this.socket !== null) {
      this.socket.close();
    }
  }
}

class ReadyWaiter {
  settled: boolean = false;
  resolveFn: () => void;
  rejectFn: (e: Error) => void;

  constructor(resolveFn: () => void, rejectFn: (e: Error) => void) {
    this.resolveFn = resolveFn;
    this.rejectFn = rejectFn;
  }

  succeed(): void {
    if (this.settled) {
      return;
    }
    this.settled = true;
    this.resolveFn();
  }

  fail(e: Error): void {
    if (this.settled) {
      return;
    }
    this.settled = true;
    this.rejectFn(e);
  }
}

class RelayHead {
  status: number = 200;
  headers: Map<string, string> = new Map<string, string>();

  constructor(status: number, headers: Map<string, string>) {
    this.status = status;
    this.headers = headers;
  }
}

export class RelayBody {
  private chunks: Uint8Array[] = [];
  private done: boolean = false;
  private failure: Error | null = null;
  private waiter: ((chunk: Uint8Array | null, err: Error | null) => void) | null = null;

  push(chunk: Uint8Array): void {
    if (this.done) {
      return;
    }
    const w = this.waiter;
    if (w !== null) {
      this.waiter = null;
      w(chunk, null);
    } else {
      this.chunks.push(chunk);
    }
  }

  finish(err: Error | null): void {
    if (this.done) {
      return;
    }
    this.done = true;
    this.failure = err;
    const w = this.waiter;
    if (w !== null) {
      this.waiter = null;
      w(null, err);
    }
  }

  next(): Promise<Uint8Array | null> {
    if (this.chunks.length > 0) {
      return Promise.resolve(this.chunks.shift() as Uint8Array);
    }
    if (this.done) {
      if (this.failure !== null) {
        return Promise.reject<Uint8Array | null>(this.failure);
      }
      return Promise.resolve(null);
    }
    return new Promise<Uint8Array | null>((resolve, reject) => {
      this.waiter = (chunk: Uint8Array | null, err: Error | null) => {
        if (err !== null) {
          reject(err);
        } else {
          resolve(chunk);
        }
      };
    });
  }

  async readAll(): Promise<Uint8Array> {
    const parts: Uint8Array[] = [];
    let total = 0;
    while (true) {
      const chunk = await this.next();
      if (chunk === null) {
        break;
      }
      parts.push(chunk);
      total += chunk.length;
    }
    const out = new Uint8Array(total);
    let at = 0;
    for (const p of parts) {
      out.set(p, at);
      at += p.length;
    }
    return out;
  }
}

class HttpResult {
  status: number = 200;
  headers: Map<string, string> = new Map<string, string>();
  body: RelayBody;

  constructor(status: number, headers: Map<string, string>, body: RelayBody) {
    this.status = status;
    this.headers = headers;
    this.body = body;
  }
}

class HeadWaiter {
  settled: boolean = false;
  resolveFn: (head: RelayHead) => void;
  rejectFn: (e: Error) => void;

  constructor(resolveFn: (head: RelayHead) => void, rejectFn: (e: Error) => void) {
    this.resolveFn = resolveFn;
    this.rejectFn = rejectFn;
  }

  succeed(head: RelayHead): void {
    if (this.settled) {
      return;
    }
    this.settled = true;
    this.resolveFn(head);
  }

  fail(e: Error): void {
    if (this.settled) {
      return;
    }
    this.settled = true;
    this.rejectFn(e);
  }
}

class HttpCall {
  waiter: HeadWaiter | null = null;
  body: RelayBody = new RelayBody();
  wrote: boolean = false;
}

class PendingOpen {
  settled: boolean = false;
  resolveFn: () => void;
  rejectFn: (e: Error) => void;

  constructor(resolveFn: () => void, rejectFn: (e: Error) => void) {
    this.resolveFn = resolveFn;
    this.rejectFn = rejectFn;
  }

  succeed(): void {
    if (this.settled) {
      return;
    }
    this.settled = true;
    this.resolveFn();
  }

  fail(e: Error): void {
    if (this.settled) {
      return;
    }
    this.settled = true;
    this.rejectFn(e);
  }
}

export class SocketMessage {
  static readonly TEXT: number = 0;
  static readonly DATA: number = 1;
  static readonly CLOSED: number = 2;

  kind: number = 0;
  text: string = '';
  data: Uint8Array = new Uint8Array(0);

  static textMessage(text: string): SocketMessage {
    const m = new SocketMessage();
    m.kind = SocketMessage.TEXT;
    m.text = text;
    return m;
  }

  static dataMessage(data: Uint8Array): SocketMessage {
    const m = new SocketMessage();
    m.kind = SocketMessage.DATA;
    m.data = data;
    return m;
  }

  static closedMessage(): SocketMessage {
    const m = new SocketMessage();
    m.kind = SocketMessage.CLOSED;
    return m;
  }
}

export interface SocketChannel {
  next(): Promise<SocketMessage>;
  send(text: string): Promise<void>;
  close(): Promise<void>;
}

export class TunneledSocket implements SocketChannel {
  id: string;
  private tunnel: RelayTunnel;
  private events: SocketMessage[] = [];
  private waiter: ((m: SocketMessage) => void) | null = null;
  private finished: boolean = false;

  constructor(id: string, tunnel: RelayTunnel) {
    this.id = id;
    this.tunnel = tunnel;
  }

  async send(text: string): Promise<void> {
    const frame = new Map<string, J>();
    frame.set('t', J.vStr('wmsg'));
    frame.set('id', J.vStr(this.id));
    frame.set('s', J.vStr(text));
    await this.tunnel.sendFrame(frame);
  }

  async sendBinary(data: Uint8Array): Promise<void> {
    const frame = new Map<string, J>();
    frame.set('t', J.vStr('wmsg'));
    frame.set('id', J.vStr(this.id));
    frame.set('b', J.vBytes(data));
    await this.tunnel.sendFrame(frame);
  }

  async close(): Promise<void> {
    const frame = new Map<string, J>();
    frame.set('t', J.vStr('wclose'));
    frame.set('id', J.vStr(this.id));
    frame.set('code', J.vNum(1000));
    frame.set('reason', J.vStr(''));
    try {
      await this.tunnel.sendFrame(frame);
    } catch (e) {
    }
    this.tunnel.forgetSocket(this.id);
    this._finish();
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

  _deliver(m: SocketMessage): void {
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

  _finish(): void {
    if (this.finished) {
      return;
    }
    this.finished = true;
    const m = SocketMessage.closedMessage();
    const w = this.waiter;
    if (w !== null) {
      this.waiter = null;
      w(m);
    } else {
      this.events.push(m);
    }
  }
}

function dialFailureReason(status: number, message: string): string {
  if (status === 502 || status === 503) {
    return "Your computer isn't connected to the relay right now. Make sure it's awake with Alma running, then try again.";
  }
  if (status > 0) {
    return 'The relay refused the connection (HTTP ' + String(status) + ').';
  }
  return "Couldn't reach the relay: " + message;
}

export class RelayTunnel {
  private origin: string;
  private code: string;
  private stateName: string = 'idle';
  private closedReason: string = '';
  private pairingReplaced: boolean = false;
  private epoch: number = 0;
  private socket: WsConn | null = null;
  private sendStream: AeadStream | null = null;
  private recvStream: AeadStream | null = null;
  private binaryFrames: boolean = false;
  private streamedBodies: boolean = false;
  private responseWindow: boolean = false;
  private strictOrder: boolean = false;
  private responsePending: number = 0;
  private counter: number = 0;
  private httpCalls: Map<string, HttpCall> = new Map<string, HttpCall>();
  private sockets: Map<string, TunneledSocket> = new Map<string, TunneledSocket>();
  private pendingOpens: Map<string, PendingOpen> = new Map<string, PendingOpen>();
  private uploads: Map<string, number> = new Map<string, number>();
  private uploadWaiters: Map<string, (() => void)[]> = new Map<string, (() => void)[]>();
  private readyWaiters: ReadyWaiter[] = [];
  private activeDialCancel: (() => void) | null = null;
  private lastBulkSend: number = 0;

  constructor(origin: string, code: string) {
    this.origin = origin;
    this.code = code;
  }

  currentState(): string {
    return this.stateName;
  }

  private relayURL(): string {
    const scheme = urlScheme(this.origin);
    if (scheme !== 'http' && scheme !== 'https') {
      return '';
    }
    const auth = urlAuthority(this.origin);
    if (auth.length === 0) {
      return '';
    }
    const wsScheme = scheme === 'http' ? 'ws' : 'wss';
    let base = urlPath(this.origin);
    while (base.endsWith('/')) {
      base = base.substring(0, base.length - 1);
    }
    const token = routingToken(this.code);
    return wsScheme + '://' + auth + base + '/c/' + token + '/__alma_e2e__';
  }

  private waitReady(): Promise<void> {
    if (this.stateName === 'ready') {
      return Promise.resolve();
    }
    if (this.stateName === 'closed') {
      return Promise.reject<void>(RelayError.closed(this.closedReason));
    }
    return new Promise<void>((resolve, reject) => {
      this.readyWaiters.push(new ReadyWaiter(() => {
        resolve();
      }, (e: Error) => {
        reject(e);
      }));
    });
  }

  private resolveReady(): void {
    const waiters = this.readyWaiters;
    this.readyWaiters = [];
    for (const w of waiters) {
      w.succeed();
    }
  }

  async connect(): Promise<void> {
    if (this.stateName === 'ready') {
      return;
    }
    if (this.stateName === 'connecting') {
      await this.waitReady();
      return;
    }
    if (this.pairingReplaced) {
      throw RelayError.pairingReplaced();
    }
    this.epoch++;
    const myEpoch = this.epoch;
    this.stateName = 'connecting';
    let link: RelayLink;
    try {
      link = await this.dialRelay(myEpoch);
    } catch (e) {
      if (this.epoch !== myEpoch) {
        throw RelayError.closed('Client disconnected');
      }
      throw this.relayFailed(e as Error);
    }
    if (this.epoch !== myEpoch) {
      link.socket.close();
      throw RelayError.closed('Client disconnected');
    }
    this.install(link);
  }

  private async dialRelay(myEpoch: number): Promise<RelayLink> {
    const url = this.relayURL();
    if (url.length === 0) {
      throw new DialError('invalid', 'Invalid pairing', -1);
    }
    let attempt = 0;
    while (true) {
      try {
        return await this.dialHedged(url);
      } catch (e) {
        if (this.epoch !== myEpoch) {
          throw new DialError('cancelled', 'Client disconnected', -1);
        }
        const de = e instanceof DialError ? e as DialError : null;
        if (de !== null && de.kind === 'unreachable') {
          if (attempt < DIAL_RETRY_DELAYS_MS.length) {
            await sleep(DIAL_RETRY_DELAYS_MS[attempt]);
            attempt++;
            if (this.epoch !== myEpoch) {
              throw new DialError('cancelled', 'Client disconnected', -1);
            }
            continue;
          }
          throw new DialError('down', dialFailureReason(de.status, de.message), -1);
        }
        if (de !== null && de.kind === 'replaced') {
          throw de;
        }
        if (de !== null && de.kind === 'failed') {
          throw new DialError('down', de.message, -1);
        }
        throw new DialError('cancelled', 'Client disconnected', -1);
      }
    }
  }

  private relayFailed(error: Error): Error {
    if (error instanceof DialError) {
      const de = error as DialError;
      if (de.kind === 'invalid') {
        this.fail('Invalid pairing');
        return RelayError.invalidPairing();
      }
      if (de.kind === 'replaced') {
        this.pairingReplaced = true;
        const replaced = RelayError.pairingReplaced();
        this.fail(replaced.message);
        return replaced;
      }
      if (de.kind === 'down') {
        this.teardown(de.message);
        return RelayError.closed(de.message);
      }
    }
    if (this.stateName === 'connecting') {
      this.teardown('Encrypted relay connection was interrupted');
    }
    return RelayError.closed('Client disconnected');
  }

  private dialHedged(url: string): Promise<RelayLink> {
    return new Promise<RelayLink>((resolve, reject) => {
      let settled = false;
      let running = 0;
      const controls: HandshakeControl[] = [];
      let staggerTimer = -1;
      let deadlineTimer = -1;
      const settle = (link: RelayLink | null, err: Error | null) => {
        if (settled) {
          return;
        }
        settled = true;
        if (staggerTimer >= 0) {
          clearTimeout(staggerTimer);
          staggerTimer = -1;
        }
        if (deadlineTimer >= 0) {
          clearTimeout(deadlineTimer);
          deadlineTimer = -1;
        }
        this.activeDialCancel = null;
        for (const c of controls) {
          c.cancel();
        }
        if (link !== null) {
          resolve(link);
        } else {
          reject(err !== null ? err : new DialError('failed', 'Encrypted relay connection timed out', -1));
        }
      };
      this.activeDialCancel = () => {
        settle(null, new DialError('cancelled', 'Client disconnected', -1));
      };
      const launch = () => {
        if (settled) {
          return;
        }
        running++;
        const ctrl = new HandshakeControl();
        controls.push(ctrl);
        this.handshakeAttempt(url, ctrl).then((link: RelayLink) => {
          if (settled) {
            link.socket.close();
            return;
          }
          ctrl.settled = true;
          settle(link, null);
        }).catch((e: Error) => {
          running--;
          if (settled) {
            return;
          }
          if (running <= 0) {
            settle(null, e);
          }
        });
      };
      launch();
      if (RELAY_DIAL_ATTEMPTS > 1) {
        staggerTimer = setTimeout(() => {
          staggerTimer = -1;
          if (!settled) {
            launch();
          }
        }, RELAY_HEDGE_DELAY_MS);
      }
      deadlineTimer = setTimeout(() => {
        deadlineTimer = -1;
        settle(null, new DialError('failed', 'Encrypted relay connection timed out', -1));
      }, RELAY_HANDSHAKE_MS + DIAL_DEADLINE_SLACK_MS);
    });
  }

  private handshakeAttempt(url: string, ctrl: HandshakeControl): Promise<RelayLink> {
    return new Promise<RelayLink>((resolve, reject) => {
      const socket = new WsConn(url);
      ctrl.socket = socket;
      let settled = false;
      let timedOut = false;
      let watchdog = -1;
      const done = (link: RelayLink | null, err: Error | null) => {
        if (settled) {
          return;
        }
        settled = true;
        ctrl.settled = true;
        if (watchdog >= 0) {
          clearTimeout(watchdog);
          watchdog = -1;
        }
        if (link !== null) {
          resolve(link);
          return;
        }
        socket.close();
        reject(err !== null ? err : new DialError('failed', 'Relay tunnel closed', -1));
      };
      ctrl.onCancel = () => {
        done(null, new DialError('cancelled', 'Client disconnected', -1));
      };
      watchdog = setTimeout(() => {
        watchdog = -1;
        timedOut = true;
        done(null, new DialError('failed', 'Encrypted relay connection timed out', -1));
      }, RELAY_HANDSHAKE_MS);
      this.runHandshake(socket, this.code).then((link: RelayLink) => {
        done(link, null);
      }).catch((e: Error) => {
        if (timedOut) {
          done(null, new DialError('failed', 'Encrypted relay connection timed out', -1));
        } else if (e instanceof DialError) {
          done(null, e as DialError);
        } else {
          done(null, new DialError('failed', errorMessage(e), -1));
        }
      });
    });
  }

  private async runHandshake(socket: WsConn, code: string): Promise<RelayLink> {
    try {
      await socket.waitOpen();
    } catch (e) {
      throw new DialError('unreachable', errorMessage(e), -1);
    }
    const eph = EccKey.generate();
    const myNonce = randomBytes(16);
    const hi = new Map<string, J>();
    hi.set('t', J.vStr('hi'));
    hi.set('epk', J.vStr(base64UrlEncode(eph.pubRaw)));
    hi.set('n', J.vStr(base64UrlEncode(myNonce)));
    hi.set('bin', J.vNum(1));
    hi.set('sb', J.vNum(1));
    hi.set('rw', J.vNum(1));
    hi.set('so', J.vNum(1));
    try {
      await socket.sendText(J.vObj(hi).text());
    } catch (e) {
      throw new DialError('unreachable', errorMessage(e), -1);
    }
    while (true) {
      const ev = await socket.next();
      if (ev.kind === WsEvent.CLOSED) {
        throw new DialError('failed', 'Relay tunnel closed', -1);
      }
      if (ev.kind !== WsEvent.TEXT) {
        continue;
      }
      const obj = J.parse(ev.text);
      if (obj === null || !obj.isObj()) {
        continue;
      }
      const t = obj.str('t');
      if (t === null) {
        continue;
      }
      if (t === 'hi') {
        const epkText = obj.str('epk');
        const nText = obj.str('n');
        const crText = obj.str('cr');
        const epk = epkText === null ? null : base64UrlDecode(epkText);
        const n = nText === null ? null : base64UrlDecode(nText);
        const cr = crText === null ? null : base64UrlDecode(crText);
        if (epk === null || n === null || cr === null) {
          throw new DialError('failed', 'Malformed handshake', -1);
        }
        let keys: SessionKeys;
        try {
          keys = deriveSessionKeys(eph, epk, code, eph.pubRaw, epk, myNonce, n);
        } catch (e) {
          throw new DialError('failed', 'Handshake failed: ' + errorMessage(e), -1);
        }
        if (!timingSafeEqual(cr, keys.confirmResponder)) {
          const errFrame = new Map<string, J>();
          errFrame.set('t', J.vStr('err'));
          errFrame.set('message', J.vStr('auth-failed'));
          try {
            await socket.sendText(J.vObj(errFrame).text());
          } catch (e) {
          }
          throw new DialError('failed', 'Handshake authentication failed (wrong code or man-in-the-middle)', -1);
        }
        const ok = new Map<string, J>();
        ok.set('t', J.vStr('ok'));
        ok.set('ci', J.vStr(base64UrlEncode(keys.confirmInitiator)));
        try {
          await socket.sendText(J.vObj(ok).text());
        } catch (e) {
          throw new DialError('failed', 'Relay tunnel closed', -1);
        }
        const binary = obj.int('bin') === 1;
        const streamed = obj.int('sb') === 1;
        const windowed = obj.int('rw') === 1;
        const strict = obj.int('so') === 1;
        return new RelayLink(
          socket,
          new AeadStream(keys.c2s),
          new AeadStream(keys.s2c),
          binary,
          streamed,
          windowed,
          strict
        );
      }
      if (t === 'err') {
        const msg = obj.str('message') ?? 'unknown';
        if (msg === 'pairing-replaced') {
          const proofText = obj.str('proof');
          const proof = proofText === null ? null : base64UrlDecode(proofText);
          if (proof !== null && timingSafeEqual(proof, pairingReplacedProof(code, myNonce))) {
            throw new DialError('replaced', 'pairing replaced', -1);
          }
        }
        throw new DialError('failed', 'Peer rejected handshake: ' + msg, -1);
      }
    }
  }

  private install(link: RelayLink): void {
    this.socket = link.socket;
    this.sendStream = link.send;
    this.recvStream = link.recv;
    this.binaryFrames = link.binary;
    this.streamedBodies = link.streamed;
    this.responseWindow = link.windowed;
    this.strictOrder = link.strict;
    this.responsePending = 0;
    this.lastBulkSend = 0;
    this.stateName = 'ready';
    const myEpoch = this.epoch;
    this.resolveReady();
    const sock = link.socket;
    this.receiveLoop(sock, myEpoch).catch((e: Error) => {
    });
  }

  private async receiveLoop(socket: WsConn, myEpoch: number): Promise<void> {
    while (true) {
      const ev = await socket.next();
      if (this.epoch !== myEpoch) {
        return;
      }
      if (ev.kind === WsEvent.CLOSED) {
        this.fail('Relay tunnel closed');
        return;
      }
      if (ev.kind === WsEvent.TEXT) {
        const obj = J.parse(ev.text);
        if (obj !== null && obj.isObj() && obj.str('t') === 'err') {
          this.fail('Peer rejected handshake: ' + (obj.str('message') ?? 'unknown'));
          return;
        }
        continue;
      }
      const stream = this.recvStream;
      if (stream === null) {
        continue;
      }
      let plaintext: Uint8Array | null;
      try {
        plaintext = this.strictOrder ? stream.openInOrder(ev.data) : stream.open(ev.data);
      } catch (e) {
        this.fail('E2E session failed: ' + errorMessage(e));
        return;
      }
      if (plaintext === null) {
        continue;
      }
      let frame: Map<string, J>;
      try {
        frame = InnerFrame.decode(plaintext);
      } catch (e) {
        this.fail('E2E session failed: ' + errorMessage(e));
        return;
      }
      this.dispatch(frame);
    }
  }

  private fail(reason: string): void {
    this.teardown(reason);
  }

  private teardown(reason: string): void {
    this.epoch++;
    const cancel = this.activeDialCancel;
    this.activeDialCancel = null;
    if (cancel !== null) {
      cancel();
    }
    const sock = this.socket;
    this.socket = null;
    if (sock !== null) {
      sock.close();
    }
    this.sendStream = null;
    this.recvStream = null;
    this.binaryFrames = false;
    this.streamedBodies = false;
    this.responseWindow = false;
    this.strictOrder = false;
    this.responsePending = 0;
    this.uploads.clear();
    this.wakeAllUploads();
    const calls: HttpCall[] = [];
    this.httpCalls.forEach((call: HttpCall, id: string) => {
      calls.push(call);
    });
    this.httpCalls.clear();
    for (const call of calls) {
      const err: Error = call.wrote ? RelayError.closed(reason) : RelayError.unsent(reason);
      if (call.waiter !== null) {
        const w = call.waiter;
        call.waiter = null;
        w.fail(err);
      }
      call.body.finish(err);
    }
    const opens: PendingOpen[] = [];
    this.pendingOpens.forEach((p: PendingOpen, id: string) => {
      opens.push(p);
    });
    this.pendingOpens.clear();
    for (const p of opens) {
      p.fail(RelayError.closed(reason));
    }
    const socks: TunneledSocket[] = [];
    this.sockets.forEach((s: TunneledSocket, id: string) => {
      socks.push(s);
    });
    this.sockets.clear();
    for (const s of socks) {
      s._finish();
    }
    this.closedReason = reason;
    this.stateName = 'closed';
    const waiters = this.readyWaiters;
    this.readyWaiters = [];
    for (const w of waiters) {
      w.fail(RelayError.closed(reason));
    }
  }

  async close(): Promise<void> {
    this.teardown('Client disconnected');
  }

  private responseReceived(n: number): number {
    this.responsePending += n;
    if (this.responsePending >= RESPONSE_ACK_STEP) {
      return this.responseFlush();
    }
    return 0;
  }

  private responseFlush(): number {
    const n = this.responsePending;
    this.responsePending = 0;
    return n;
  }

  private acknowledge(n: number): void {
    if (n <= 0) {
      return;
    }
    const frame = new Map<string, J>();
    frame.set('t', J.vStr('hrack'));
    frame.set('n', J.vNum(n));
    this.sendFrame(frame).catch((e: Error) => {
    });
  }

  private wakeUpload(id: string): void {
    const list = this.uploadWaiters.get(id);
    if (list === undefined) {
      return;
    }
    this.uploadWaiters.delete(id);
    for (const r of list) {
      r();
    }
  }

  private wakeAllUploads(): void {
    const keys: string[] = [];
    this.uploadWaiters.forEach((list: (() => void)[], id: string) => {
      keys.push(id);
    });
    for (const k of keys) {
      this.wakeUpload(k);
    }
  }

  private waitUpload(id: string): Promise<void> {
    return new Promise<void>((resolve) => {
      const done = () => {
        resolve();
      };
      const list = this.uploadWaiters.get(id);
      if (list === undefined) {
        const arr: (() => void)[] = [];
        arr.push(done);
        this.uploadWaiters.set(id, arr);
      } else {
        list.push(done);
      }
    });
  }

  private dispatch(frame: Map<string, J>): void {
    const tJ = frame.get('t');
    const t = tJ === undefined ? '' : (tJ.asString() ?? '');
    if (t === 'sync') {
      const reply = new Map<string, J>();
      reply.set('t', J.vStr('synced'));
      this.sendFrame(reply).catch((e: Error) => {
      });
      return;
    }
    const idJ = frame.get('id');
    const id = idJ === undefined ? '' : (idJ.asString() ?? '');
    if (t.length === 0 || id.length === 0) {
      return;
    }
    if (t === 'hres') {
      const call = this.httpCalls.get(id);
      if (call === undefined || call.waiter === null) {
        return;
      }
      const statusJ = frame.get('status');
      const status = statusJ === undefined ? 200 : (statusJ.asInt() ?? 200);
      const headers = new Map<string, string>();
      const hj = frame.get('headers');
      if (hj !== undefined && hj.isObj()) {
        const hm = hj.asObject();
        if (hm !== null) {
          hm.forEach((v: J, k: string) => {
            const s = v.asString();
            headers.set(k.toLowerCase(), s !== null ? s : v.text());
          });
        }
      }
      const w = call.waiter;
      call.waiter = null;
      w.succeed(new RelayHead(status, headers));
      return;
    }
    if (t === 'hchunk') {
      const bj = frame.get('b');
      const bytes = bj === undefined ? null : bj.asBytes();
      if (bytes === null) {
        return;
      }
      if (this.responseWindow) {
        this.acknowledge(this.responseReceived(bytes.length));
      }
      const call = this.httpCalls.get(id);
      if (call !== undefined) {
        call.body.push(bytes);
      }
      return;
    }
    if (t === 'hack') {
      const acked = this.uploads.get(id);
      const nj = frame.get('n');
      const n = nj === undefined ? 0 : (nj.asInt() ?? 0);
      if (acked === undefined || n <= 0) {
        return;
      }
      this.uploads.set(id, acked + n);
      this.wakeUpload(id);
      return;
    }
    if (t === 'hend') {
      this.wakeUpload(id);
      if (this.responseWindow) {
        this.acknowledge(this.responseFlush());
      }
      const call = this.httpCalls.get(id);
      if (call === undefined) {
        return;
      }
      this.httpCalls.delete(id);
      if (call.waiter !== null) {
        const w = call.waiter;
        call.waiter = null;
        w.fail(RelayError.upstream('Upstream ended before response head'));
      }
      call.body.finish(null);
      return;
    }
    if (t === 'herr') {
      this.wakeUpload(id);
      if (this.responseWindow) {
        this.acknowledge(this.responseFlush());
      }
      const call = this.httpCalls.get(id);
      if (call === undefined) {
        return;
      }
      this.httpCalls.delete(id);
      const mj = frame.get('message');
      const msg = mj === undefined ? 'Upstream error' : (mj.asString() ?? 'Upstream error');
      const err = RelayError.upstream(msg);
      if (call.waiter !== null) {
        const w = call.waiter;
        call.waiter = null;
        w.fail(err);
      }
      call.body.finish(err);
      return;
    }
    if (t === 'wopened') {
      const p = this.pendingOpens.get(id);
      if (p !== undefined) {
        this.pendingOpens.delete(id);
        p.succeed();
      }
      return;
    }
    if (t === 'werr') {
      const mj = frame.get('message');
      const msg = mj === undefined ? 'Desktop could not open the socket' : (mj.asString() ?? 'Desktop could not open the socket');
      const p = this.pendingOpens.get(id);
      if (p !== undefined) {
        this.pendingOpens.delete(id);
        p.fail(RelayError.upstream(msg));
      }
      const s = this.sockets.get(id);
      if (s !== undefined) {
        this.sockets.delete(id);
        s._finish();
      }
      return;
    }
    if (t === 'wmsg') {
      const s = this.sockets.get(id);
      if (s === undefined) {
        return;
      }
      const sj = frame.get('s');
      if (sj !== undefined && sj.isStr()) {
        s._deliver(SocketMessage.textMessage(sj.asString() ?? ''));
        return;
      }
      const bj = frame.get('b');
      const bytes = bj === undefined ? null : bj.asBytes();
      if (bytes !== null) {
        s._deliver(SocketMessage.dataMessage(bytes));
      }
      return;
    }
    if (t === 'wclose') {
      const p = this.pendingOpens.get(id);
      if (p !== undefined) {
        this.pendingOpens.delete(id);
        p.fail(RelayError.closed('Socket closed'));
      }
      const s = this.sockets.get(id);
      if (s !== undefined) {
        this.sockets.delete(id);
        s._finish();
      }
      return;
    }
  }

  async sendEncoded(plaintext: Uint8Array): Promise<void> {
    if (this.stateName !== 'ready' || this.sendStream === null || this.socket === null) {
      throw RelayError.notConnected();
    }
    const sealed = this.sendStream.seal(plaintext);
    if (sealed.length >= BULK_FRAME_BYTES) {
      this.lastBulkSend = Date.now();
    }
    await this.socket.sendBinary(sealed);
  }

  async sendFrame(frame: Map<string, J>): Promise<void> {
    const encoded = InnerFrame.encode(frame, this.binaryFrames);
    await this.sendEncoded(encoded);
  }

  private async sendRequestFrame(id: string, plaintext: Uint8Array): Promise<void> {
    if (this.stateName !== 'ready' || this.sendStream === null || this.socket === null) {
      throw new RelayError('unsent', 'Not connected to your computer.');
    }
    const call = this.httpCalls.get(id);
    if (call !== undefined) {
      call.wrote = true;
    }
    try {
      await this.sendEncoded(plaintext);
    } catch (e) {
      if (e instanceof RelayError) {
        throw e as RelayError;
      }
      throw new RelayError('closed', errorMessage(e));
    }
  }

  private async upload(id: string, body: Uint8Array): Promise<void> {
    this.uploads.set(id, 0);
    try {
      let offset = 0;
      while (offset < body.length) {
        const end = Math.min(offset + BODY_CHUNK_BYTES, body.length);
        while (true) {
          const acked = this.uploads.get(id);
          if (acked === undefined) {
            return;
          }
          if (end - acked <= BODY_WINDOW_BYTES) {
            break;
          }
          if (!this.httpCalls.has(id)) {
            return;
          }
          await this.waitUpload(id);
        }
        if (!this.httpCalls.has(id) || !this.uploads.has(id)) {
          return;
        }
        const chunk = subBytes(body, offset, end);
        const frame = new Map<string, J>();
        frame.set('t', J.vStr('hbody'));
        frame.set('id', J.vStr(id));
        frame.set('b', J.vBytes(chunk));
        await this.sendEncoded(InnerFrame.encode(frame, this.binaryFrames));
        offset = end;
      }
      if (!this.httpCalls.has(id)) {
        return;
      }
      const frame = new Map<string, J>();
      frame.set('t', J.vStr('hreqend'));
      frame.set('id', J.vStr(id));
      await this.sendFrame(frame);
    } finally {
      if (this.uploads.has(id)) {
        this.uploads.delete(id);
      }
      this.wakeUpload(id);
    }
  }

  private async sendRequestAndBody(id: string, encoded: Uint8Array, streamed: Uint8Array | null): Promise<void> {
    await this.sendRequestFrame(id, encoded);
    if (streamed !== null) {
      await this.upload(id, streamed);
    }
  }

  private timeOutHead(id: string): void {
    const call = this.httpCalls.get(id);
    if (call === undefined || call.waiter === null) {
      return;
    }
    this.failCall(id, RelayError.upstream('The computer did not respond in time'));
  }

  private failCall(id: string, error: Error): void {
    const call = this.httpCalls.get(id);
    if (call === undefined) {
      return;
    }
    this.httpCalls.delete(id);
    this.wakeUpload(id);
    if (call.waiter !== null) {
      const w = call.waiter;
      call.waiter = null;
      w.fail(error);
    }
    call.body.finish(error);
  }

  async request(method: string, path: string, headers: Map<string, string>, body: Uint8Array | null): Promise<HttpResult> {
    await this.connect();
    this.counter++;
    const id = 'h' + String(this.counter);
    const upper = method.toUpperCase();
    const frame = new Map<string, J>();
    frame.set('t', J.vStr('hreq'));
    frame.set('id', J.vStr(id));
    frame.set('method', J.vStr(upper));
    frame.set('path', J.vStr(path));
    const hmap = new Map<string, J>();
    headers.forEach((v: string, k: string) => {
      hmap.set(k, J.vStr(v));
    });
    frame.set('headers', J.vObj(hmap));
    let streamed: Uint8Array | null = null;
    if (body !== null && upper !== 'GET' && upper !== 'HEAD') {
      if (this.streamedBodies && body.length > STREAM_BODY_THRESHOLD) {
        frame.set('stream', J.vBool(true));
        streamed = body;
      } else {
        frame.set('b', J.vBytes(body));
      }
    }
    const call = new HttpCall();
    this.httpCalls.set(id, call);
    const encoded = InnerFrame.encode(frame, this.binaryFrames);
    const headPromise = new Promise<RelayHead>((resolve, reject) => {
      call.waiter = new HeadWaiter((head: RelayHead) => {
        resolve(head);
      }, (e: Error) => {
        reject(e);
      });
    });
    this.sendRequestAndBody(id, encoded, streamed).catch((e: Error) => {
      this.failCall(id, e);
    });
    const totalBytes = encoded.length + (streamed !== null ? streamed.length : 0);
    const timeoutMs = HEAD_TIMEOUT_MS + Math.floor(totalBytes * 1000 / SLOW_UPLINK_BYTES_PER_SECOND);
    setTimeout(() => {
      this.timeOutHead(id);
    }, timeoutMs);
    const head = await headPromise;
    return new HttpResult(head.status, head.headers, call.body);
  }

  async openSocket(path: string): Promise<TunneledSocket> {
    await this.connect();
    this.counter++;
    const id = 'w' + String(this.counter);
    const sock = new TunneledSocket(id, this);
    this.sockets.set(id, sock);
    const openPromise = new Promise<void>((resolve, reject) => {
      this.pendingOpens.set(id, new PendingOpen(() => {
        resolve();
      }, (e: Error) => {
        reject(e);
      }));
    });
    const frame = new Map<string, J>();
    frame.set('t', J.vStr('wopen'));
    frame.set('id', J.vStr(id));
    frame.set('path', J.vStr(path));
    this.sendFrame(frame).catch((e: Error) => {
      this.failOpen(id, e);
    });
    setTimeout(() => {
      if (this.pendingOpens.has(id)) {
        this.failOpen(id, RelayError.upstream('The computer did not open the socket in time'));
      }
    }, HEAD_TIMEOUT_MS);
    await openPromise;
    return sock;
  }

  private failOpen(id: string, error: Error): void {
    const p = this.pendingOpens.get(id);
    if (p !== undefined) {
      this.pendingOpens.delete(id);
      p.fail(error);
    }
    const s = this.sockets.get(id);
    if (s !== undefined) {
      this.sockets.delete(id);
      s._finish();
    }
  }

  forgetSocket(id: string): void {
    this.sockets.delete(id);
  }
}
