import { ChatMessage } from './Models';

export class FetchTicket {
  seq: number = 0;
  requestedAt: number = 0;

  constructor(seq: number, requestedAt: number) {
    this.seq = seq;
    this.requestedAt = requestedAt;
  }
}

export class Applied {
  messages: ChatMessage[] = [];
  activePath: string[] = [];
  dropped: string[] = [];

  constructor(messages: ChatMessage[], activePath: string[], dropped: string[]) {
    this.messages = messages;
    this.activePath = activePath;
    this.dropped = dropped;
  }
}

export class Windowed {
  snapshot: ChatMessage[] = [];
  earlier: number = 0;

  constructor(snapshot: ChatMessage[], earlier: number) {
    this.snapshot = snapshot;
    this.earlier = earlier;
  }
}

export class ReconcileResult {
  messages: ChatMessage[] = [];
  dropped: string[] = [];

  constructor(messages: ChatMessage[], dropped: string[]) {
    this.messages = messages;
    this.dropped = dropped;
  }
}

function removeFrom(list: ChatMessage[], start: number): void {
  while (list.length > start) {
    list.pop();
  }
}

export class ThreadLedger {
  private liveWrites: Map<string, number> = new Map<string, number>();
  private tombstones: Map<string, number> = new Map<string, number>();
  private pathDropped: Map<string, number> = new Map<string, number>();
  private fetchSeq: number = 0;
  private appliedSeq: number = 0;
  private static readonly bound: number = 1000;

  markLiveWrite(id: string, at: number = Date.now()): void {
    this.liveWrites.set(id, at);
    this.pathDropped.delete(id);
    this.trim(this.liveWrites);
  }

  addTombstone(id: string, at: number = Date.now()): void {
    this.tombstones.set(id, at);
    this.trim(this.tombstones);
  }

  markPathDropped(id: string, at: number = Date.now()): void {
    this.pathDropped.set(id, at);
    this.trim(this.pathDropped);
  }

  isTombstoned(id: string): boolean {
    return this.tombstones.has(id);
  }

  lastLiveWrite(id: string): number | null {
    const v = this.liveWrites.get(id);
    return v === undefined ? null : v;
  }

  private trim(dict: Map<string, number>): void {
    if (dict.size <= ThreadLedger.bound) {
      return;
    }
    const entries: string[] = [];
    dict.forEach((v: number, k: string) => {
      entries.push(k);
    });
    entries.sort((a: string, b: string): number => {
      const va = dict.get(a) ?? 0;
      const vb = dict.get(b) ?? 0;
      return va - vb;
    });
    const drop = dict.size - ThreadLedger.bound;
    for (let i = 0; i < drop && i < entries.length; i++) {
      dict.delete(entries[i]);
    }
  }

  merge(incoming: ChatMessage, list: ChatMessage[]): void {
    const m = incoming;
    let found = -1;
    for (let i = 0; i < list.length; i++) {
      if (list[i].id === m.id) {
        found = i;
        break;
      }
    }
    if (found >= 0) {
      if (m.metadata.slotId === null) {
        m.metadata.slotId = list[found].metadata.slotId;
      }
      list[found] = m;
      return;
    }
    const opt = m.metadata.optimisticId;
    if (opt !== null) {
      for (let i = 0; i < list.length; i++) {
        if (list[i].id === opt && list[i].isOptimistic()) {
          if (m.metadata.slotId === null) {
            m.metadata.slotId = list[i].metadata.slotId;
          }
          list[i] = m;
          return;
        }
      }
    }
    const depth = m.metadata.depth;
    if (depth !== null) {
      for (let i = 0; i < list.length; i++) {
        if (list[i].isOptimistic() && list[i].metadata.depth === depth && list[i].role === m.role) {
          if (m.metadata.slotId === null) {
            m.metadata.slotId = list[i].metadata.slotId;
          }
          list[i] = m;
          return;
        }
      }
    }
    const slot = m.metadata.slotId;
    if (slot !== null && slot.length > 0) {
      for (let i = 0; i < list.length; i++) {
        if (list[i].slotId() === slot && list[i].id !== m.id) {
          for (let j = i; j < list.length; j++) {
            this.markPathDropped(list[j].id);
          }
          removeFrom(list, i);
          list.push(m);
          return;
        }
      }
    }
    list.push(m);
  }

  beginFetch(at: number = Date.now()): FetchTicket {
    this.fetchSeq += 1;
    return new FetchTicket(this.fetchSeq, at);
  }

  snapshotIsCurrent(id: string, requestedAt: number): boolean {
    const w = this.liveWrites.get(id);
    if (w === undefined) {
      return true;
    }
    return w <= requestedAt;
  }

  applyFetch(
    ticket: FetchTicket,
    prev: ChatMessage[],
    snapshot: ChatMessage[],
    snapshotPath: string[],
    livePath: string[]
  ): Applied | null {
    if (ticket.seq <= this.appliedSeq) {
      return null;
    }
    this.appliedSeq = ticket.seq;
    const r = this.reconcile(prev, snapshot, ticket.requestedAt);
    if (snapshotPath.length === 0) {
      return new Applied(r.messages, snapshotPath, r.dropped);
    }
    const ids = new Set<string>();
    for (const m of r.messages) {
      ids.add(m.id);
    }
    const known = new Set<string>();
    for (const id of snapshotPath) {
      known.add(id);
    }
    const live = new Set<string>();
    for (const id of livePath) {
      if (!known.has(id) && ids.has(id)) {
        live.add(id);
      }
    }
    const path = ThreadLedger.withLiveIds(snapshotPath, livePath, live);
    return new Applied(ThreadLedger.orderedKeepingExtras(r.messages, path), path, r.dropped);
  }

  withHeldPrefix(
    held: ChatMessage[],
    window: ChatMessage[],
    offset: number | null,
    serverPath: string[],
    requestedAt: number
  ): Windowed {
    if (offset === null) {
      return new Windowed(window, 0);
    }
    if (offset <= 0 || held.length === 0) {
      return new Windowed(window, Math.max(0, offset));
    }
    const inWindow = new Set<string>();
    for (const m of window) {
      inWindow.add(m.id);
    }
    let k = -1;
    for (let i = 0; i < held.length; i++) {
      if (inWindow.has(held[i].id)) {
        k = i;
        break;
      }
    }
    if (k <= 0) {
      return new Windowed(window, offset);
    }
    const windowFirst = window.length > 0 ? window[0].id : null;
    if (offset >= serverPath.length || serverPath[offset] !== windowFirst) {
      const prefix: ChatMessage[] = [];
      for (let i = 0; i < k; i++) {
        if (!this.isTombstoned(held[i].id)) {
          prefix.push(held[i]);
        }
      }
      const merged: ChatMessage[] = [];
      for (const m of prefix) {
        merged.push(m);
      }
      for (const m of window) {
        merged.push(m);
      }
      return new Windowed(merged, Math.max(0, offset - prefix.length));
    }
    const prefix: ChatMessage[] = [];
    let j = offset - 1;
    for (let i = k - 1; i >= 0; i--) {
      const m = held[i];
      if (this.isTombstoned(m.id)) {
        continue;
      }
      if (j >= 0 && serverPath[j] === m.id) {
        prefix.push(m);
        j--;
      } else if (!this.snapshotIsCurrent(m.id, requestedAt)) {
        prefix.push(m);
      } else {
        break;
      }
    }
    prefix.reverse();
    const merged: ChatMessage[] = [];
    for (const m of prefix) {
      merged.push(m);
    }
    for (const m of window) {
      merged.push(m);
    }
    return new Windowed(merged, j + 1);
  }

  static orderedByPath(list: ChatMessage[], path: string[]): ChatMessage[] {
    if (path.length === 0 || list.length < 2) {
      return list;
    }
    const rank = new Map<string, number>();
    for (let i = 0; i < path.length; i++) {
      const id = path[i];
      if (!rank.has(id)) {
        rank.set(id, i);
      }
    }
    const onPath = list.filter((m: ChatMessage): boolean => rank.has(m.id));
    onPath.sort((a: ChatMessage, b: ChatMessage): number => {
      const ra = rank.get(a.id) ?? 0;
      const rb = rank.get(b.id) ?? 0;
      return ra - rb;
    });
    const extras = list.filter((m: ChatMessage): boolean => !rank.has(m.id));
    const ordered: ChatMessage[] = [];
    for (const m of onPath) {
      ordered.push(m);
    }
    for (const m of extras) {
      ordered.push(m);
    }
    let same = true;
    for (let i = 0; i < list.length; i++) {
      if (ordered[i].id !== list[i].id) {
        same = false;
        break;
      }
    }
    return same ? list : ordered;
  }

  static withLiveIds(path: string[], livePath: string[], live: Set<string>): string[] {
    if (live.size === 0) {
      return path;
    }
    const out = path.slice();
    const outSet = new Set<string>();
    for (const id of out) {
      outSet.add(id);
    }
    for (let k = 0; k < livePath.length; k++) {
      const id = livePath[k];
      if (!live.has(id)) {
        continue;
      }
      let next: string | null = null;
      for (let j = k + 1; j < livePath.length; j++) {
        if (outSet.has(livePath[j])) {
          next = livePath[j];
          break;
        }
      }
      if (next !== null) {
        const at = out.indexOf(next);
        if (at >= 0) {
          out.splice(at, 0, id);
        } else {
          out.push(id);
        }
      } else {
        out.push(id);
      }
      outSet.add(id);
    }
    return out;
  }

  static orderedKeepingExtras(list: ChatMessage[], path: string[]): ChatMessage[] {
    const ordered = ThreadLedger.orderedByPath(list, path);
    if (ordered.length === list.length) {
      let same = true;
      for (let i = 0; i < ordered.length; i++) {
        if (ordered[i].id !== list[i].id) {
          same = false;
          break;
        }
      }
      if (same) {
        return list;
      }
    }
    const rank = new Set<string>();
    for (const id of path) {
      rank.add(id);
    }
    const out: ChatMessage[] = [];
    for (const m of ordered) {
      if (rank.has(m.id)) {
        out.push(m);
      }
    }
    for (let i = 0; i < list.length; i++) {
      const m = list[i];
      if (rank.has(m.id)) {
        continue;
      }
      let next: string | null = null;
      for (let j = i + 1; j < list.length; j++) {
        if (rank.has(list[j].id)) {
          next = list[j].id;
          break;
        }
      }
      if (next !== null) {
        let at = -1;
        for (let k = 0; k < out.length; k++) {
          if (out[k].id === next) {
            at = k;
            break;
          }
        }
        if (at >= 0) {
          out.splice(at, 0, m);
        } else {
          out.push(m);
        }
      } else {
        out.push(m);
      }
    }
    return out;
  }

  static placedByPath(list: ChatMessage[], path: string[]): ChatMessage[] {
    if (path.length === 0 || list.length < 2) {
      return list;
    }
    const last = list[list.length - 1];
    const r = path.indexOf(last.id);
    if (r < 0) {
      return list;
    }
    const rank = new Map<string, number>();
    for (let i = 0; i < path.length; i++) {
      const id = path[i];
      if (!rank.has(id)) {
        rank.set(id, i);
      }
    }
    let at = -1;
    for (let i = 0; i < list.length - 1; i++) {
      const ri = rank.get(list[i].id);
      if (ri !== undefined && ri > r) {
        at = i;
        break;
      }
    }
    if (at < 0) {
      return list;
    }
    const out = list.slice();
    const moved = out.pop() as ChatMessage;
    out.splice(at, 0, moved);
    return out;
  }

  reconcile(prev: ChatMessage[] | null, snapshot: ChatMessage[], requestedAt: number): ReconcileResult {
    if (prev === null) {
      const kept: ChatMessage[] = [];
      for (const s of snapshot) {
        if (!this.isTombstoned(s.id)) {
          kept.push(s);
        }
      }
      return new ReconcileResult(kept, []);
    }
    const prevById = new Map<string, ChatMessage>();
    for (const p of prev) {
      prevById.set(p.id, p);
    }
    const base: ChatMessage[] = [];
    for (const s of snapshot) {
      if (this.isTombstoned(s.id)) {
        continue;
      }
      const live = prevById.get(s.id);
      if (live !== undefined) {
        const lw = this.liveWrites.get(s.id);
        const fromLive = lw !== undefined && lw > requestedAt;
        let chosen = fromLive ? live.clone() : s;
        const slot = live.metadata.slotId;
        if (slot !== null) {
          chosen = chosen.clone();
          chosen.metadata.slotId = slot;
        }
        base.push(chosen);
      } else {
        base.push(s);
      }
    }
    const dropped: string[] = [];
    const baseIds = new Set<string>();
    const baseOptimisticIds = new Set<string>();
    const baseSlots = new Set<string>();
    for (const b of base) {
      baseIds.add(b.id);
      if (b.metadata.optimisticId !== null) {
        baseOptimisticIds.add(b.metadata.optimisticId);
      }
      baseSlots.add(b.slotId());
    }
    for (let k = 0; k < prev.length; k++) {
      const p = prev[k];
      if (baseIds.has(p.id) || this.isTombstoned(p.id)) {
        continue;
      }
      if (p.isOptimistic()) {
        if (baseOptimisticIds.has(p.id) || baseSlots.has(p.slotId())) {
          continue;
        }
        this.mergeHeld(p, k, prev, base);
        continue;
      }
      const w = this.liveWrites.get(p.id);
      if (w !== undefined && w > requestedAt) {
        this.mergeHeld(p, k, prev, base);
      } else {
        dropped.push(p.id);
        this.markPathDropped(p.id);
      }
    }
    return new ReconcileResult(base, dropped);
  }

  private mergeHeld(m: ChatMessage, k: number, prev: ChatMessage[], list: ChatMessage[]): void {
    const n = list.length;
    this.merge(m, list);
    if (list.length !== n + 1) {
      return;
    }
    const last = list[list.length - 1];
    if (last.id !== m.id) {
      return;
    }
    for (let j = k + 1; j < prev.length; j++) {
      const after = prev[j];
      let at = -1;
      for (let i = 0; i < list.length - 1; i++) {
        const cur = list[i];
        if (cur.id === after.id || (after.isOptimistic() && cur.metadata.optimisticId === after.id)) {
          at = i;
          break;
        }
      }
      if (at >= 0) {
        const moved = list.pop() as ChatMessage;
        list.splice(at, 0, moved);
        return;
      }
    }
  }
}

export class KeyedMessage {
  id: string = '';
  message: ChatMessage;

  constructor(id: string, message: ChatMessage) {
    this.id = id;
    this.message = message;
  }
}

export class RowKeys {
  static keyed(messages: ChatMessage[]): KeyedMessage[] {
    const seen = new Set<string>();
    const out: KeyedMessage[] = [];
    for (let i = 0; i < messages.length; i++) {
      const m = messages[i];
      let k = m.sendKey();
      if (seen.has(k)) {
        k = m.id;
        if (seen.has(k)) {
          k = m.id + '#' + i;
        }
      }
      seen.add(k);
      out.push(new KeyedMessage(k, m));
    }
    return out;
  }

  static key(of: string, messages: ChatMessage[]): string {
    const rows = RowKeys.keyed(messages);
    for (const row of rows) {
      if (row.message.id === of) {
        return row.id;
      }
    }
    return of;
  }
}
