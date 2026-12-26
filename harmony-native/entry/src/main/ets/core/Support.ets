import { J } from './Json';
import { Part, PartKind, VoiceNote } from './Models';
import { Store } from './Store';

export class MacScope {
  static key(base: string, mac: string | null): string {
    if (mac === null || mac.length === 0) {
      return base;
    }
    return base + '.' + mac;
  }
}

export class OutboxEntry {
  id: string = '';
  text: string = '';
  at: number = 0;
  voice: VoiceNote | null = null;
}

export class SendOutbox {
  static readonly base: string = 'chat.outbox';
  static readonly maxAgeMs: number = 7 * 24 * 3600 * 1000;

  private static load(mac: string | null): Map<string, OutboxEntry[]> {
    const out = new Map<string, OutboxEntry[]>();
    const raw = Store.kv.get(MacScope.key(SendOutbox.base, mac));
    if (raw === null) {
      return out;
    }
    const json = J.parse(raw);
    if (json === null || !json.isObj()) {
      return out;
    }
    json.o.forEach((v: J, threadId: string) => {
      const arr = v.asArray();
      if (arr === null) {
        return;
      }
      const list: OutboxEntry[] = [];
      for (const item of arr) {
        if (!item.isObj()) {
          continue;
        }
        const id = item.str('id');
        if (id === null) {
          continue;
        }
        const e = new OutboxEntry();
        e.id = id;
        e.text = item.str('text') ?? '';
        e.at = item.num('at') ?? 0;
        e.voice = VoiceNote.parse(item.get('voice'));
        list.push(e);
      }
      if (list.length > 0) {
        out.set(threadId, list);
      }
    });
    return out;
  }

  private static store(all: Map<string, OutboxEntry[]>, mac: string | null): void {
    const map = new Map<string, J>();
    all.forEach((list: OutboxEntry[], threadId: string) => {
      const arr: J[] = [];
      for (const e of list) {
        const row = new Map<string, J>();
        row.set('id', J.vStr(e.id));
        row.set('text', J.vStr(e.text));
        row.set('at', J.vNum(e.at));
        if (e.voice !== null) {
          row.set('voice', e.voice.json());
        }
        arr.push(J.vObj(row));
      }
      map.set(threadId, J.vArr(arr));
    });
    Store.kv.set(MacScope.key(SendOutbox.base, mac), J.vObj(map).text());
  }

  static entries(threadId: string, mac: string | null): OutboxEntry[] {
    const cutoff = Date.now() - SendOutbox.maxAgeMs;
    const list = SendOutbox.load(mac).get(threadId);
    if (list === undefined) {
      return [];
    }
    const out: OutboxEntry[] = [];
    for (const e of list) {
      if (e.at > cutoff) {
        out.push(e);
      }
    }
    return out;
  }

  static put(threadId: string, id: string, text: string, voice: VoiceNote | null, mac: string | null): void {
    if (text.trim().length === 0 && voice === null) {
      return;
    }
    const all = SendOutbox.load(mac);
    const existing = all.get(threadId) ?? [];
    const list: OutboxEntry[] = [];
    for (const e of existing) {
      if (e.id !== id) {
        list.push(e);
      }
    }
    const entry = new OutboxEntry();
    entry.id = id;
    entry.text = text;
    entry.at = Date.now();
    entry.voice = voice;
    list.push(entry);
    all.set(threadId, list);
    SendOutbox.store(all, mac);
  }

  static remove(threadId: string, id: string, mac: string | null): void {
    const all = SendOutbox.load(mac);
    const list = all.get(threadId);
    if (list === undefined) {
      return;
    }
    let found = false;
    const kept: OutboxEntry[] = [];
    for (const e of list) {
      if (e.id === id) {
        found = true;
      } else {
        kept.push(e);
      }
    }
    if (!found) {
      return;
    }
    if (kept.length === 0) {
      all.delete(threadId);
    } else {
      all.set(threadId, kept);
    }
    SendOutbox.store(all, mac);
  }

  static rename(from: string, to: string, mac: string | null): void {
    if (from === to) {
      return;
    }
    const all = SendOutbox.load(mac);
    const moved = all.get(from);
    if (moved === undefined) {
      return;
    }
    all.delete(from);
    const there = all.get(to) ?? [];
    const out = there.slice();
    for (const m of moved) {
      let exists = false;
      for (const t of there) {
        if (t.id === m.id) {
          exists = true;
          break;
        }
      }
      if (!exists) {
        out.push(m);
      }
    }
    all.set(to, out);
    SendOutbox.store(all, mac);
  }
}

export class SendSettleDecision {
  action: string = 'keep';
  afterSeconds: number = 0;

  constructor(action: string, afterSeconds: number) {
    this.action = action;
    this.afterSeconds = afterSeconds;
  }
}

export class SendSettle {
  static readonly keep: string = 'keep';
  static readonly recheck: string = 'recheck';
  static readonly stopWatching: string = 'stopWatching';
  static readonly resend: string = 'resend';

  static readonly graceMs: number = 5000;
  static readonly watchMs: number = 15000;
  static readonly maxChecks: number = 4;

  static decide(writtenAt: number, requestedAt: number, now: number, linkUp: boolean, checks: number): SendSettleDecision {
    const provable = writtenAt + SendSettle.graceMs;
    if (requestedAt < provable) {
      if (linkUp) {
        return new SendSettleDecision(SendSettle.keep, 0);
      }
      const after = Math.max(0.5, (provable - now) / 1000);
      return new SendSettleDecision(SendSettle.recheck, after);
    }
    if (linkUp) {
      if (checks + 1 < SendSettle.maxChecks) {
        return new SendSettleDecision(SendSettle.recheck, SendSettle.watchMs / 1000);
      }
      return new SendSettleDecision(SendSettle.stopWatching, 0);
    }
    return new SendSettleDecision(SendSettle.resend, 0);
  }
}

export class StreamPacer {
  static readonly normalMs: number = 33;
  static readonly flowingMs: number = 100;
  static readonly heldMs: number = 250;
  static readonly typingWindowMs: number = 1200;
  private static typedAt: number = -1000000000;

  static noteTyping(): void {
    StreamPacer.typedAt = Date.now();
  }

  static holding(): boolean {
    return Date.now() - StreamPacer.typedAt < StreamPacer.typingWindowMs;
  }

  static intervalMs(): number {
    return StreamPacer.holding() ? StreamPacer.heldMs : StreamPacer.normalMs;
  }
}

export class RetryParseResult {
  kind: string = '';
  status: RetryStatus | null = null;

  constructor(kind: string, status: RetryStatus | null) {
    this.kind = kind;
    this.status = status;
  }
}

export class RetryStatus {
  attempt: number = 1;
  maxAttempts: number = 1;
  statusCode: number | null = null;
  message: string | null = null;
  retryAt: number = 0;
  model: string | null = null;

  static readonly detailMaxChars: number = 48;

  private static genericHTTPText(code: number): string | null {
    if (code === 408) {
      return 'request timeout';
    }
    if (code === 409) {
      return 'conflict';
    }
    if (code === 429) {
      return 'too many requests';
    }
    if (code === 499) {
      return 'client closed request';
    }
    if (code === 500) {
      return 'internal server error';
    }
    if (code === 502) {
      return 'bad gateway';
    }
    if (code === 503) {
      return 'service unavailable';
    }
    if (code === 504) {
      return 'gateway timeout';
    }
    if (code === 529) {
      return 'overloaded';
    }
    return null;
  }

  static parse(data: J, now: number): RetryParseResult | null {
    if (!data.isObj()) {
      return null;
    }
    if (data.bool('clear') === true) {
      return new RetryParseResult('clear', null);
    }
    const r = new RetryStatus();
    const a = data.int('attempt') ?? 1;
    r.attempt = Math.max(1, a);
    const ma = data.int('maxAttempts') ?? r.attempt;
    r.maxAttempts = Math.max(r.attempt, ma);
    const code = data.int('statusCode');
    r.statusCode = code !== null && code > 0 ? code : null;
    const msg = data.str('message');
    if (msg !== null) {
      const t = msg.trim();
      r.message = t.length > 0 ? t : null;
    }
    const retryInMs = data.num('retryInMs');
    const retryAtMs = data.num('retryAtMs');
    if (retryInMs !== null && retryInMs > 0) {
      r.retryAt = now + retryInMs;
    } else if (retryAtMs !== null && retryAtMs > 0) {
      r.retryAt = retryAtMs;
    } else {
      r.retryAt = now;
    }
    const model = data.str('model');
    r.model = model !== null && model.length > 0 ? model : null;
    return new RetryParseResult('set', r);
  }

  staysWhenStarting(started: string | null): boolean {
    return this.model !== null && this.model === started;
  }

  remainingSeconds(now: number): number {
    const diff = this.retryAt - now;
    if (diff <= 0) {
      return 0;
    }
    const secs = Math.ceil(diff / 1000);
    return secs < 1 ? 1 : secs;
  }

  static conciseDetail(statusCode: number | null, raw: string | null): string | null {
    if (raw === null) {
      return null;
    }
    const collapsed = collapseSpaces(raw);
    if (collapsed.length === 0) {
      return null;
    }
    if (statusCode !== null && statusCode > 0) {
      const low = collapsed.toLowerCase();
      const cs = String(statusCode);
      if (low === cs || low === 'http ' + cs || low === 'status ' + cs) {
        return null;
      }
      const std = RetryStatus.genericHTTPText(statusCode);
      if (std !== null && (low === std || low === cs + ' ' + std || low === 'http ' + cs + ' ' + std)) {
        return null;
      }
    }
    if (collapsed.length > RetryStatus.detailMaxChars) {
      const prefix = collapsed.substring(0, RetryStatus.detailMaxChars - 1).trim();
      return prefix + '…';
    }
    return collapsed;
  }

  formattedLabel(now: number): string {
    if (this.model !== null) {
      const reason = RetryStatus.conciseDetail(this.statusCode, this.message)
        ?? (this.statusCode !== null ? 'HTTP ' + String(this.statusCode) : 'Upstream error');
      const colon = this.model.indexOf(':');
      const name = colon >= 0 ? this.model.substring(colon + 1) : this.model;
      return reason + ' · switching to ' + name + '…';
    }
    const sec = this.remainingSeconds(now);
    const att = Math.max(1, this.attempt);
    const maxAtt = Math.max(att, this.maxAttempts);
    if (this.statusCode !== null && this.statusCode > 0) {
      const code = String(this.statusCode);
      let base = '';
      if (sec > 0) {
        base = 'Upstream error (' + code + ') · retrying in ' + String(sec) + 's (' + String(att) + '/' + String(maxAtt) + ')…';
      } else {
        base = 'Upstream error (' + code + ') · retrying (' + String(att) + '/' + String(maxAtt) + ')…';
      }
      const detail = RetryStatus.conciseDetail(this.statusCode, this.message);
      return detail !== null ? base + ' · ' + detail : base;
    }
    const reason = RetryStatus.conciseDetail(null, this.message) ?? 'Upstream error';
    if (sec > 0) {
      return reason + ' · retrying in ' + String(sec) + 's (' + String(att) + '/' + String(maxAtt) + ')…';
    }
    return reason + ' · retrying (' + String(att) + '/' + String(maxAtt) + ')…';
  }

  static hasOutputToClear(parts: Part[]): boolean {
    for (const p of parts) {
      if (p.kind === PartKind.TEXT || p.kind === PartKind.REASONING) {
        if (p.text.trim().length > 0) {
          return true;
        }
      } else if (p.kind === PartKind.TOOL || p.kind === PartKind.FILE) {
        return true;
      }
    }
    return false;
  }
}

function collapseSpaces(s: string): string {
  const parts = s.trim().split(/\s+/);
  const out: string[] = [];
  for (const p of parts) {
    if (p.length > 0) {
      out.push(p);
    }
  }
  return out.join(' ');
}

class PacerEntry {
  last: number = 0;
  streak: number = 0;
}

export class FetchPacer {
  static readonly free: number = 6;
  static readonly quietMs: number = 2000;
  static readonly firstGapMs: number = 500;
  static readonly maxGapMs: number = 8000;
  private entries: Map<string, PacerEntry> = new Map<string, PacerEntry>();

  private static gapMs(streak: number): number {
    if (streak < FetchPacer.free) {
      return 0;
    }
    return Math.min(FetchPacer.maxGapMs, FetchPacer.firstGapMs * Math.pow(2, streak - FetchPacer.free));
  }

  claim(key: string, now: number): number {
    if (this.entries.size > 256) {
      const drop: string[] = [];
      this.entries.forEach((e: PacerEntry, k: string) => {
        if (now - e.last >= FetchPacer.quietMs + FetchPacer.maxGapMs) {
          drop.push(k);
        }
      });
      for (const k of drop) {
        this.entries.delete(k);
      }
    }
    const e = this.entries.get(key);
    if (e === undefined || now - e.last >= FetchPacer.quietMs + FetchPacer.gapMs(e.streak)) {
      const fresh = new PacerEntry();
      fresh.last = now;
      fresh.streak = 1;
      this.entries.set(key, fresh);
      return 0;
    }
    const wait = e.last + FetchPacer.gapMs(e.streak) - now;
    if (wait > 0) {
      return wait;
    }
    e.last = now;
    e.streak++;
    this.entries.set(key, e);
    return 0;
  }

  throttling(key: string): boolean {
    const e = this.entries.get(key);
    return e !== undefined && e.streak >= FetchPacer.free;
  }
}
