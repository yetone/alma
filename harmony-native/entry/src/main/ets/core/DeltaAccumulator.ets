import { J } from './Json';
import {
  ChatMessage,
  Part,
  PartKind,
  StreamingOutput,
  ToolOutputMarkers
} from './Models';

export class MessageDelta {
  type: string = '';
  seq: number = 0;
  streamEpoch: string | null = null;
  explicitPartIndex: number | null = null;
  json: J = J.vNull();

  static parse(json: J): MessageDelta | null {
    if (!json.isObj()) {
      return null;
    }
    const type = json.str('type');
    if (type === null) {
      return null;
    }
    const d = new MessageDelta();
    d.type = type;
    d.seq = json.int('seq') ?? 0;
    const ep = json.str('streamEpoch');
    d.streamEpoch = ep !== null && ep.length > 0 ? ep : null;
    d.explicitPartIndex = json.int('partIndex');
    d.json = json;
    return d;
  }
}

export class GapResync {
  static readonly debounceMs: number = 300;
  static readonly baseSeconds: number = 3;
  static readonly maxSeconds: number = 60;

  private last: Map<string, number> = new Map<string, number>();
  private tries: Map<string, number> = new Map<string, number>();

  due(id: string, now: number = Date.now()): boolean {
    const n = this.tries.get(id) ?? 0;
    const waitMs = n === 0 ? 0 : Math.min(GapResync.maxSeconds, GapResync.baseSeconds * Math.pow(2, Math.min(n - 1, 5))) * 1000;
    const prev = this.last.get(id);
    if (prev !== undefined && now - prev < waitMs) {
      return false;
    }
    this.last.set(id, now);
    this.tries.set(id, n + 1);
    if (this.last.size > 32) {
      let drop: string | null = null;
      this.last.forEach((v: number, k: string) => {
        if (drop === null && k !== id) {
          drop = k;
        }
      });
      if (drop !== null) {
        this.last.delete(drop);
        this.tries.delete(drop);
      }
    }
    return true;
  }

  reset(id: string): void {
    this.last.delete(id);
    this.tries.delete(id);
  }

  resetAll(): void {
    this.last.clear();
    this.tries.clear();
  }

  count(id: string): number {
    return this.tries.get(id) ?? 0;
  }
}

export class MissedTurn {
  static readonly settleMs: number = 3000;
  static readonly outputTypes: string[] = ['text_append', 'part_add', 'tool_input_append'];

  private ask: GapResync = new GapResync();
  private ranAt: number | null = null;

  due(generating: boolean, now: number = Date.now()): boolean {
    if (generating) {
      this.ranAt = now;
      this.ask.resetAll();
      return false;
    }
    if (this.ranAt !== null && now - this.ranAt < MissedTurn.settleMs) {
      return false;
    }
    return this.ask.due('turn', now);
  }
}

export class Watermark {
  epoch: string | null = null;
  seq: number = 0;
  hasSeq: boolean = false;

  constructor(epoch: string | null, seq: number, hasSeq: boolean) {
    this.epoch = epoch;
    this.seq = seq;
    this.hasSeq = hasSeq;
  }
}

export class DeltaAccumulator {
  static readonly maxStreamingTail: number = 100000;
  static readonly maxPendingDeltas: number = 512;

  message: ChatMessage;
  epoch: string | null = null;
  lastSeq: number = 0;
  private seeded: boolean = false;
  private pending: Map<number, MessageDelta> = new Map<number, MessageDelta>();
  private orphanStreaming: Map<string, MessageDelta[]> = new Map<string, MessageDelta[]>();

  static watermark(message: ChatMessage): Watermark {
    const raw = message.metadata.raw;
    const rawEpoch = raw.str('streamEpoch');
    const epoch = rawEpoch !== null && rawEpoch.length > 0 ? rawEpoch : null;
    const rawSeq = raw.int('streamSeq');
    if (rawSeq !== null && rawSeq >= 0) {
      return new Watermark(epoch, rawSeq, true);
    }
    return new Watermark(epoch, 0, false);
  }

  private static isOutOfBand(d: MessageDelta): boolean {
    if (d.type === 'tool_output_streaming') {
      return true;
    }
    if (d.type !== 'part_update' || d.explicitPartIndex !== -1) {
      return false;
    }
    const callId = d.json.str('toolCallId');
    return callId !== null && callId.length > 0;
  }

  constructor(message: ChatMessage) {
    this.message = message;
    const wm = DeltaAccumulator.watermark(message);
    this.epoch = wm.epoch;
    this.lastSeq = wm.seq;
    this.seeded = wm.hasSeq;
  }

  hasGap(): boolean {
    return this.pending.size > 0;
  }

  pendingCount(): number {
    return this.pending.size;
  }

  isStalled(): boolean {
    return this.pending.size >= 20;
  }

  apply(deltas: MessageDelta[]): boolean {
    let changed = false;
    const sorted = deltas.slice();
    sorted.sort((a: MessageDelta, b: MessageDelta): number => a.seq - b.seq);
    for (const d of sorted) {
      if (DeltaAccumulator.isOutOfBand(d)) {
        if (d.streamEpoch !== null && this.epoch !== null && d.streamEpoch !== this.epoch) {
          continue;
        }
        if (this.applyOne(d)) {
          changed = true;
        }
        continue;
      }
      if (d.streamEpoch !== null) {
        if (this.epoch === null) {
          this.epoch = d.streamEpoch;
        } else if (d.streamEpoch !== this.epoch) {
          continue;
        }
      }
      if ((this.lastSeq > 0 || this.seeded) && d.seq <= this.lastSeq) {
        continue;
      }
      if ((this.lastSeq > 0 || this.seeded) && d.seq > this.lastSeq + 1) {
        if (this.pending.has(d.seq) || this.pending.size < DeltaAccumulator.maxPendingDeltas) {
          this.pending.set(d.seq, d);
        }
        continue;
      }
      if (this.applyOne(d)) {
        changed = true;
      }
      this.lastSeq = d.seq;
      if (this.drainPending()) {
        changed = true;
      }
    }
    return changed;
  }

  private drainPending(): boolean {
    let changed = false;
    while (true) {
      const next = this.pending.get(this.lastSeq + 1);
      if (next === undefined) {
        break;
      }
      this.pending.delete(this.lastSeq + 1);
      if (this.applyOne(next)) {
        changed = true;
      }
      this.lastSeq = next.seq;
    }
    return changed;
  }

  private resolveIndex(d: MessageDelta): number | null {
    const rawIdx = d.json.int('partIndex');
    const idx = rawIdx === null ? -1 : rawIdx;
    if (idx >= 0 && idx < this.message.parts.length) {
      return idx;
    }
    const callId = d.json.str('toolCallId');
    if (callId !== null) {
      for (let i = 0; i < this.message.parts.length; i++) {
        if (this.message.parts[i].toolCallId === callId) {
          return i;
        }
      }
    }
    return null;
  }

  private applyOne(d: MessageDelta): boolean {
    if (d.type === 'text_append') {
      const rawIdx = d.json.int('partIndex');
      const idx = rawIdx === null ? -1 : rawIdx;
      if (idx < 0 || idx >= this.message.parts.length) {
        return false;
      }
      const part = this.message.parts[idx];
      if (part.kind !== PartKind.TEXT && part.kind !== PartKind.REASONING) {
        return false;
      }
      part.text += d.json.str('text') ?? '';
      part.state = 'streaming';
      return true;
    }
    if (d.type === 'text_done') {
      const idx = this.resolveIndex(d);
      if (idx === null) {
        return false;
      }
      this.message.parts[idx].state = 'done';
      return true;
    }
    if (d.type === 'part_add') {
      const pj = d.json.get('part');
      if (pj === null) {
        return false;
      }
      const p = Part.parse(pj, this.message.parts.length);
      if (p.toolCallId !== null && p.toolCallId.length > 0) {
        for (const existing of this.message.parts) {
          if (existing.toolCallId === p.toolCallId) {
            return false;
          }
        }
      }
      const explicit = d.explicitPartIndex;
      if (explicit !== null && explicit >= 0 && explicit < this.message.parts.length) {
        return false;
      }
      this.message.parts.push(p);
      if (p.toolCallId !== null) {
        const queued = this.orphanStreaming.get(p.toolCallId);
        if (queued !== undefined) {
          this.orphanStreaming.delete(p.toolCallId);
          for (const q of queued) {
            this.applyOne(q);
          }
        }
      }
      return true;
    }
    if (d.type === 'part_update') {
      const idx = this.resolveIndex(d);
      if (idx === null) {
        return false;
      }
      const updates = d.json.get('updates');
      if (updates === null) {
        return false;
      }
      const old = this.message.parts[idx];
      const merged = old.raw.merging(updates);
      const p = Part.parse(merged, idx);
      if (updates.get('input') === null) {
        p.input = old.input;
      }
      if (updates.get('output') === null) {
        p.output = old.output;
      }
      if (updates.get('state') === null) {
        p.state = old.state;
      }
      if (updates.get('errorText') === null) {
        p.errorText = old.errorText;
      }
      p.streamingOutput = old.streamingOutput === null
        ? null
        : new StreamingOutput(old.streamingOutput.stdout, old.streamingOutput.stderr);
      this.message.parts[idx] = p;
      return true;
    }
    if (d.type === 'tool_input_append') {
      const idx = this.resolveIndex(d);
      if (idx === null) {
        return false;
      }
      const key = d.json.str('inputKey');
      if (key === null) {
        return false;
      }
      const text = d.json.str('text') ?? '';
      const obj = new Map<string, J>();
      const existingObj = this.message.parts[idx].input.asObject();
      if (existingObj !== null) {
        existingObj.forEach((v: J, k: string) => {
          obj.set(k, v.clone());
        });
      }
      const cur = obj.get(key);
      const base = cur === undefined ? '' : (cur.asString() ?? '');
      obj.set(key, J.vStr(base + text));
      this.message.parts[idx].input = J.vObj(obj);
      return true;
    }
    if (d.type === 'tool_output_set') {
      const idx = this.resolveIndex(d);
      if (idx === null) {
        return false;
      }
      const p = this.message.parts[idx];
      const out = d.json.get('output');
      if (out !== null) {
        p.output = ToolOutputMarkers.stripValue(out);
      }
      const st = d.json.str('state');
      if (st !== null) {
        p.state = st;
      }
      const err = d.json.str('errorText');
      if (err !== null) {
        p.errorText = err;
      }
      const input = d.json.get('input');
      if (input !== null && input.asObject() !== null) {
        p.input = p.input.merging(input);
      }
      DeltaAccumulator.mergeACPFlags(p, d.json);
      return true;
    }
    if (d.type === 'tool_output_streaming') {
      const stream = d.json.get('stream');
      if (stream === null) {
        return false;
      }
      const idx = this.resolveIndex(d);
      if (idx === null) {
        const callId = d.json.str('toolCallId');
        if (callId !== null) {
          const list = this.orphanStreaming.get(callId);
          if (list === undefined) {
            this.orphanStreaming.set(callId, [d]);
          } else {
            list.push(d);
          }
        }
        return false;
      }
      const p = this.message.parts[idx];
      let so = p.streamingOutput === null ? new StreamingOutput('', '') : p.streamingOutput;
      const out = stream.str('stdout');
      if (out !== null) {
        so.stdout = DeltaAccumulator.tail(so.stdout + out);
      }
      const err = stream.str('stderr');
      if (err !== null) {
        so.stderr = DeltaAccumulator.tail(so.stderr + err);
      }
      p.streamingOutput = so;
      return true;
    }
    if (d.type === 'metadata_update') {
      const m = d.json.get('metadata');
      if (m === null) {
        return false;
      }
      this.message.metadata = this.message.metadata.merged(m);
      return true;
    }
    return false;
  }

  private static tail(s: string): string {
    return s.length > DeltaAccumulator.maxStreamingTail
      ? s.substring(s.length - DeltaAccumulator.maxStreamingTail)
      : s;
  }

  adopt(early: MessageDelta[], row: ChatMessage): void {
    const wm = DeltaAccumulator.watermark(row);
    if (wm.hasSeq || wm.epoch !== null) {
      this.reconcile(row, true);
      this.apply(early);
      return;
    }
    for (const d of early) {
      if (!DeltaAccumulator.isOutOfBand(d)) {
        if (this.pending.has(d.seq) || this.pending.size < DeltaAccumulator.maxPendingDeltas) {
          this.pending.set(d.seq, d);
        }
      }
    }
    this.reconcile(row, true);
  }

  private mergeMetadataAndTools(snapshot: ChatMessage, appendTrailing: boolean): void {
    const src = snapshot.metadata.raw;
    const obj = src.asObject();
    if (obj !== null) {
      const copy = new Map<string, J>();
      obj.forEach((v: J, k: string) => {
        if (k !== 'streamEpoch' && k !== 'streamSeq') {
          copy.set(k, v.clone());
        }
      });
      this.message.metadata = this.message.metadata.merged(J.vObj(copy));
    } else {
      this.message.metadata = this.message.metadata.merged(src);
    }
    for (const sp of snapshot.parts) {
      if (!sp.isTool() || sp.toolCallId === null) {
        continue;
      }
      let at = -1;
      for (let i = 0; i < this.message.parts.length; i++) {
        if (this.message.parts[i].toolCallId === sp.toolCallId) {
          at = i;
          break;
        }
      }
      if (at < 0) {
        continue;
      }
      const cur = this.message.parts[at];
      if (cur.state !== sp.state && !DeltaAccumulator.regresses(cur.state, sp.state)) {
        cur.state = sp.state;
        cur.output = sp.output;
        cur.errorText = sp.errorText;
      }
      cur.input = cur.input.merging(sp.input);
      DeltaAccumulator.mergeACPFlags(cur, sp.raw);
    }
    if (appendTrailing && snapshot.parts.length > this.message.parts.length) {
      for (let i = this.message.parts.length; i < snapshot.parts.length; i++) {
        const p = snapshot.parts[i].clone();
        p.index = this.message.parts.length;
        this.message.parts.push(p);
      }
    }
  }

  private carryingLiveToolParts(snapshot: ChatMessage): ChatMessage {
    const next = snapshot.clone();
    for (let i = 0; i < next.parts.length; i++) {
      const tp = next.parts[i];
      if (tp.toolCallId === null) {
        continue;
      }
      let old: Part | null = null;
      for (const mp of this.message.parts) {
        if (mp.toolCallId === tp.toolCallId) {
          old = mp;
          break;
        }
      }
      if (old === null) {
        continue;
      }
      const p = tp.clone();
      p.streamingOutput = old.streamingOutput === null
        ? null
        : new StreamingOutput(old.streamingOutput.stdout, old.streamingOutput.stderr);
      if (DeltaAccumulator.regresses(old.state, p.state)) {
        p.state = old.state;
        p.output = old.output.clone();
        p.errorText = old.errorText;
      }
      DeltaAccumulator.mergeACPFlags(p, old.raw);
      next.parts[i] = p;
    }
    return next;
  }

  private static mergeACPFlags(part: Part, source: J): void {
    const patch = new Map<string, J>();
    const curParent = part.raw.str('parentToolCallId');
    if (curParent === null || curParent.length === 0) {
      const parent = source.str('parentToolCallId');
      if (parent !== null && parent.length > 0) {
        patch.set('parentToolCallId', J.vStr(parent));
      }
    }
    if (part.raw.bool('asyncAgentLaunched') !== true && source.bool('asyncAgentLaunched') === true) {
      patch.set('asyncAgentLaunched', J.vBool(true));
    }
    if (patch.size > 0) {
      part.raw = part.raw.merging(J.vObj(patch));
    }
  }

  reconcile(snapshot: ChatMessage, authoritative: boolean): void {
    const wm = DeltaAccumulator.watermark(snapshot);
    if (wm.epoch !== null && this.epoch !== null && wm.epoch !== this.epoch) {
      this.message = snapshot.clone();
      this.epoch = wm.epoch;
      this.lastSeq = wm.seq;
      this.seeded = wm.hasSeq;
      this.pending.clear();
      this.orphanStreaming.clear();
      return;
    }
    if (wm.hasSeq && (wm.seq > 0 || wm.epoch !== null)) {
      if (this.epoch === null) {
        this.epoch = wm.epoch;
      }
      this.seeded = true;
      if (this.epoch !== null) {
        const cur = this.epoch;
        const filtered = new Map<number, MessageDelta>();
        this.pending.forEach((d: MessageDelta, k: number) => {
          if (d.streamEpoch === null || d.streamEpoch === cur) {
            filtered.set(k, d);
          }
        });
        this.pending = filtered;
      }
      if (wm.seq < this.lastSeq) {
        this.mergeMetadataAndTools(snapshot, false);
        return;
      }
      this.message = this.carryingLiveToolParts(snapshot);
      this.lastSeq = wm.seq;
      const filtered2 = new Map<number, MessageDelta>();
      this.pending.forEach((d: MessageDelta, k: number) => {
        if (k > wm.seq) {
          filtered2.set(k, d);
        }
      });
      this.pending = filtered2;
      this.drainPending();
      return;
    }
    if (this.epoch === null) {
      this.epoch = wm.epoch;
    }
    let accText = 0;
    for (const p of this.message.parts) {
      accText += p.text.length;
    }
    let snapText = 0;
    for (const p of snapshot.parts) {
      snapText += p.text.length;
    }
    const ahead = this.lastSeq > 0 && accText >= snapText && this.message.parts.length >= snapshot.parts.length;
    if (ahead && !authoritative) {
      this.mergeMetadataAndTools(snapshot, true);
    } else {
      const finished: MessageDelta[] = [];
      if (authoritative) {
        let newest = -1;
        this.pending.forEach((_d: MessageDelta, k: number) => {
          if (k > newest) {
            newest = k;
          }
        });
        if (newest >= 0) {
          this.lastSeq = Math.max(this.lastSeq, newest);
          this.pending.forEach((d: MessageDelta) => {
            if (d.type === 'tool_output_set' && DeltaAccumulator.isTerminal(d.json.str('state'))) {
              finished.push(d);
            }
          });
          finished.sort((a: MessageDelta, b: MessageDelta): number => a.seq - b.seq);
          this.pending.clear();
        }
      }
      this.message = this.carryingLiveToolParts(snapshot);
      for (const d of finished) {
        const idx = this.resolveIndex(d);
        if (idx === null) {
          continue;
        }
        const p = this.message.parts[idx];
        if (!p.isTool() || DeltaAccumulator.isTerminal(p.state)) {
          continue;
        }
        this.applyOne(d);
      }
    }
  }

  static isTerminal(state: string | null): boolean {
    return state === 'output-available' || state === 'output-error' || state === 'output-denied';
  }

  static regresses(from: string | null, to: string | null): boolean {
    return DeltaAccumulator.isTerminal(from) && !DeltaAccumulator.isTerminal(to);
  }
}
