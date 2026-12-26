import { parseIsoOr, utf8Encode } from './Bytes';
import { J } from './Json';

export function trimText(s: string): string {
  return s.trim();
}

export function collapseWhitespace(text: string): string {
  const parts = text.trim().split(/\s+/);
  const out: string[] = [];
  for (const p of parts) {
    if (p.length > 0) {
      out.push(p);
    }
  }
  return out.join(' ');
}

export class ToolOutputMarkers {
  private static hasMarkers(text: string): boolean {
    return text.includes('[alma compacted') || text.includes('[TRUNCATED for storage:');
  }

  static strip(text: string): string {
    if (!ToolOutputMarkers.hasMarkers(text)) {
      return text;
    }
    let out = text;
    out = out.replace(new RegExp('\\n?\\.{3}\\[alma compacted\\b[^\\n]*?\\]\\.{3}\\n?', 'g'), '\n…\n');
    out = out.replace(new RegExp('\\.{0,3}\\[alma compacted\\b[^\\]\\n]*\\]\\.{0,3}', 'g'), '…');
    out = out.replace(new RegExp('\\n*\\[TRUNCATED for storage:[^\\n]*\\]', 'g'), '\n…');
    return out;
  }

  private static containsMarkers(value: J): boolean {
    if (value.isStr()) {
      return ToolOutputMarkers.hasMarkers(value.s);
    }
    if (value.isArr()) {
      for (const it of value.a) {
        if (ToolOutputMarkers.containsMarkers(it)) {
          return true;
        }
      }
      return false;
    }
    if (value.isObj()) {
      let found = false;
      value.o.forEach((v: J) => {
        if (!found && ToolOutputMarkers.containsMarkers(v)) {
          found = true;
        }
      });
      return found;
    }
    return false;
  }

  private static stripAssuming(value: J): J {
    if (value.isStr()) {
      return ToolOutputMarkers.hasMarkers(value.s) ? J.vStr(ToolOutputMarkers.strip(value.s)) : value;
    }
    if (value.isArr()) {
      const out: J[] = [];
      for (const it of value.a) {
        out.push(ToolOutputMarkers.stripAssuming(it));
      }
      return J.vArr(out);
    }
    if (value.isObj()) {
      const out = new Map<string, J>();
      value.o.forEach((v: J, k: string) => {
        out.set(k, ToolOutputMarkers.stripAssuming(v));
      });
      return J.vObj(out);
    }
    return value;
  }

  static stripValue(value: J): J {
    if (!ToolOutputMarkers.containsMarkers(value)) {
      return value;
    }
    return ToolOutputMarkers.stripAssuming(value);
  }
}

export class Christmas {
  private static markerSource(): string {
    return '<span\\s+christmas\\s*/?>(?:\\s*</span>)?|<!?--\\s*christmas\\s*-->';
  }

  static isNear(nowMs: number): boolean {
    const d = new Date(nowMs);
    return d.getMonth() === 11 && (d.getDate() === 24 || d.getDate() === 25);
  }

  static isOn(nowMs: number): boolean {
    const d = new Date(nowMs);
    if (d.getMonth() !== 11) {
      return false;
    }
    const day = d.getDate();
    if (day === 25) {
      return true;
    }
    return day === 24 && (d.getHours() * 60 + d.getMinutes()) >= 18 * 60 + 30;
  }

  private static opens(text: string): boolean {
    if (utf8Encode(text).length >= 24 || !text.includes('<')) {
      return false;
    }
    const t = text.trim().toLowerCase();
    if (t.length === 0) {
      return false;
    }
    return '<span christmas>'.startsWith(t) || '<--christmas-->'.startsWith(t);
  }

  static words(text: string, near: boolean): string {
    if (text.includes('hristmas')) {
      const re = new RegExp(Christmas.markerSource(), 'i');
      if (re.test(text)) {
        const all = new RegExp(Christmas.markerSource(), 'gi');
        return text.replace(all, '').trim();
      }
    }
    if (Christmas.opens(text) && near) {
      return '';
    }
    return text;
  }

  static place(text: string): string | null {
    if (!text.includes('hristmas')) {
      return null;
    }
    const re = new RegExp(Christmas.markerSource(), 'i');
    const m = re.exec(text);
    if (m === null) {
      return null;
    }
    const before = text.substring(0, m.index);
    if (before.trim().length === 0) {
      return 'above';
    }
    return 'below';
  }

  static marked(message: ChatMessage): boolean {
    if (message.role !== MessageRole.ASSISTANT) {
      return false;
    }
    for (const p of message.parts) {
      let text = '';
      if (p.kind === PartKind.TEXT) {
        text = p.text;
      } else {
        const c = p.completionResult();
        if (c !== null) {
          text = c;
        }
      }
      if (Christmas.place(text) !== null) {
        return true;
      }
    }
    return false;
  }
}

export enum MessageRole {
  USER = 'user',
  ASSISTANT = 'assistant',
  SYSTEM = 'system'
}

export function roleFrom(value: string | null): MessageRole {
  if (value === 'user') {
    return MessageRole.USER;
  }
  if (value === 'system') {
    return MessageRole.SYSTEM;
  }
  return MessageRole.ASSISTANT;
}

export class PartKind {
  static readonly TEXT: string = 'text';
  static readonly REASONING: string = 'reasoning';
  static readonly FILE: string = 'file';
  static readonly STEP_START: string = 'step-start';
  static readonly TOOL: string = 'tool';
  static readonly OTHER: string = 'other';
}

export class StreamingOutput {
  stdout: string = '';
  stderr: string = '';

  constructor(stdout: string, stderr: string) {
    this.stdout = stdout;
    this.stderr = stderr;
  }
}

export class Part {
  index: number = 0;
  kind: string = PartKind.OTHER;
  otherType: string = '';
  text: string = '';
  state: string | null = null;
  mediaType: string | null = null;
  url: string | null = null;
  filename: string | null = null;
  toolName: string | null = null;
  toolCallId: string | null = null;
  input: J = J.vNull();
  output: J = J.vNull();
  errorText: string | null = null;
  streamingOutput: StreamingOutput | null = null;
  reasoningDuration: number | null = null;
  raw: J = J.vNull();
  threadIdHint: string | null = null;

  static parse(json: J, index: number): Part {
    const p = new Part();
    p.index = index;
    p.raw = json;
    const type = json.str('type') ?? '';
    if (type === 'text') {
      p.kind = PartKind.TEXT;
    } else if (type === 'reasoning') {
      p.kind = PartKind.REASONING;
    } else if (type === 'file') {
      p.kind = PartKind.FILE;
    } else if (type === 'step-start') {
      p.kind = PartKind.STEP_START;
    } else if (type === 'dynamic-tool') {
      p.kind = PartKind.TOOL;
      p.toolName = json.str('toolName') ?? 'tool';
    } else if (type.startsWith('tool-')) {
      p.kind = PartKind.TOOL;
      p.toolName = type.substring(5);
    } else {
      p.kind = PartKind.OTHER;
      p.otherType = type;
    }
    p.text = json.str('text') ?? '';
    p.state = json.str('state');
    p.mediaType = json.str('mediaType');
    p.url = json.str('url');
    p.filename = json.str('filename');
    p.toolCallId = json.str('toolCallId');
    const inp = json.get('input');
    const rawInp = json.get('rawInput');
    if (inp !== null) {
      p.input = inp;
    } else if (rawInp !== null) {
      p.input = rawInp;
    } else {
      p.input = J.vNull();
    }
    const rawOut = json.get('output');
    p.output = rawOut === null ? J.vNull() : ToolOutputMarkers.stripValue(rawOut);
    p.errorText = json.str('errorText');
    const ms = json.num('reasoningDurationMs');
    if (ms !== null) {
      p.reasoningDuration = ms / 1000;
    }
    const so = json.get('streamingOutput');
    if (so !== null && so.isObj()) {
      p.streamingOutput = new StreamingOutput(so.str('stdout') ?? '', so.str('stderr') ?? '');
    }
    return p;
  }

  id(): string {
    return this.toolCallId !== null ? this.toolCallId : String(this.index);
  }

  isTool(): boolean {
    return this.kind === PartKind.TOOL;
  }

  isCompletion(): boolean {
    return this.isTool() && this.toolName === 'AttemptCompletion';
  }

  completionResult(): string | null {
    if (!this.isCompletion()) {
      return null;
    }
    let r = this.input.str('result');
    if (r === null) {
      r = this.output.str('result');
    }
    if (r === null || r.length === 0) {
      return null;
    }
    return r;
  }

  isDone(): boolean {
    return this.state === null || this.state === 'done';
  }

  clone(): Part {
    const p = new Part();
    p.index = this.index;
    p.kind = this.kind;
    p.otherType = this.otherType;
    p.text = this.text;
    p.state = this.state;
    p.mediaType = this.mediaType;
    p.url = this.url;
    p.filename = this.filename;
    p.toolName = this.toolName;
    p.toolCallId = this.toolCallId;
    p.input = this.input.clone();
    p.output = this.output.clone();
    p.errorText = this.errorText;
    p.streamingOutput = this.streamingOutput === null
      ? null
      : new StreamingOutput(this.streamingOutput.stdout, this.streamingOutput.stderr);
    p.reasoningDuration = this.reasoningDuration;
    p.raw = this.raw.clone();
    p.threadIdHint = this.threadIdHint;
    return p;
  }
}

export class Cite {
  messageId: string = '';
  threadId: string = '';
  text: string = '';
  prefix: string = '';
  suffix: string = '';

  static readonly contextChars: number = 40;
  static readonly textMax: number = 2000;

  constructor(messageId: string, threadId: string, text: string, prefix: string = '', suffix: string = '') {
    this.messageId = messageId;
    this.threadId = threadId;
    this.text = text;
    this.prefix = prefix;
    this.suffix = suffix;
  }

  static parse(json: J | null): Cite | null {
    if (json === null || !json.isObj()) {
      return null;
    }
    const rawId = json.str('messageId');
    if (rawId === null) {
      return null;
    }
    const id = rawId.trim();
    if (id.length === 0 || id.length > 200) {
      return null;
    }
    const text = json.str('text');
    if (text === null || text.trim().length === 0) {
      return null;
    }
    return new Cite(id, json.str('threadId') ?? '', text, json.str('prefix') ?? '', json.str('suffix') ?? '');
  }

  static quotingFirst(passage: string, shown: string, messageId: string, threadId: string): Cite | null {
    const text = passage.trim();
    if (text.length === 0) {
      return null;
    }
    let prefix = '';
    let suffix = '';
    const at = shown.indexOf(text);
    if (at >= 0) {
      const before = shown.substring(0, at);
      const after = shown.substring(at + text.length);
      const nlBefore = before.lastIndexOf('\n');
      const paraBefore = nlBefore >= 0 ? before.substring(nlBefore + 1) : before;
      const nlAfter = after.indexOf('\n');
      const paraAfter = nlAfter >= 0 ? after.substring(0, nlAfter) : after;
      prefix = Cite.edge(paraBefore, true);
      suffix = Cite.edge(paraAfter, false);
    }
    const kept = text.length > Cite.textMax ? text.substring(0, Cite.textMax - 1) + '…' : text;
    return new Cite(messageId, threadId, kept, prefix, suffix);
  }

  private static edge(s: string, isPrefix: boolean): string {
    const flat = collapseWhitespace(s);
    if (flat.length === 0) {
      return '';
    }
    if (flat.length <= Cite.contextChars) {
      return flat;
    }
    return isPrefix ? '…' + flat.substring(flat.length - Cite.contextChars) : flat.substring(0, Cite.contextChars) + '…';
  }

  json(): J {
    const map = new Map<string, J>();
    map.set('messageId', J.vStr(this.messageId));
    map.set('text', J.vStr(this.text));
    if (this.threadId.length > 0) {
      map.set('threadId', J.vStr(this.threadId));
    }
    if (this.prefix.length > 0) {
      map.set('prefix', J.vStr(this.prefix));
    }
    if (this.suffix.length > 0) {
      map.set('suffix', J.vStr(this.suffix));
    }
    return J.vObj(map);
  }

  shownText(): string {
    return collapseWhitespace(this.text);
  }
}

export class ReplyTo {
  messageId: string = '';
  threadId: string = '';
  role: MessageRole = MessageRole.ASSISTANT;
  excerpt: string = '';
  cite: Cite | null = null;

  static readonly excerptMax: number = 280;

  constructor(messageId: string, threadId: string, role: MessageRole, excerpt: string) {
    this.messageId = messageId;
    this.threadId = threadId;
    this.role = role;
    this.excerpt = excerpt;
  }

  static parse(json: J | null): ReplyTo | null {
    if (json === null || !json.isObj()) {
      return null;
    }
    const id = json.str('messageId');
    if (id === null || id.length === 0) {
      return null;
    }
    const role = json.str('role') === 'user' ? MessageRole.USER : MessageRole.ASSISTANT;
    return new ReplyTo(id, json.str('threadId') ?? '', role, json.str('excerpt') ?? '');
  }

  static replyingTo(message: ChatMessage, text: string): ReplyTo | null {
    if (message.isOptimistic() || message.role === MessageRole.SYSTEM) {
      return null;
    }
    const oneLine = collapseWhitespace(text);
    const excerpt = oneLine.length > ReplyTo.excerptMax
      ? oneLine.substring(0, ReplyTo.excerptMax - 1) + '…'
      : oneLine;
    return new ReplyTo(message.id, message.threadId, message.role, excerpt);
  }

  json(): J {
    const map = new Map<string, J>();
    map.set('messageId', J.vStr(this.messageId));
    map.set('threadId', J.vStr(this.threadId));
    map.set('role', J.vStr(this.role));
    map.set('excerpt', J.vStr(this.excerpt));
    return J.vObj(map);
  }
}

export class MessageReaction {
  emoji: string = '';
  reactedAt: string = '';

  static readonly quick: string[] = ['👍', '❤️', '😂', '🎉', '🔥', '👀'];
  static readonly maxPerMessage: number = 12;

  constructor(emoji: string, reactedAt: string) {
    this.emoji = emoji;
    this.reactedAt = reactedAt;
  }

  static parse(json: J): MessageReaction | null {
    const e = json.str('emoji');
    if (e === null || e.length === 0) {
      return null;
    }
    return new MessageReaction(e, json.str('reactedAt') ?? '');
  }

  json(): J {
    const map = new Map<string, J>();
    map.set('emoji', J.vStr(this.emoji));
    map.set('reactedAt', J.vStr(this.reactedAt));
    return J.vObj(map);
  }

  static list(raw: J | null): MessageReaction[] {
    const out: MessageReaction[] = [];
    if (raw === null) {
      return out;
    }
    const arr = raw.asArray();
    if (arr === null) {
      return out;
    }
    const seen = new Set<string>();
    for (const item of arr) {
      if (!item.isObj()) {
        continue;
      }
      const r = MessageReaction.parse(item);
      if (r !== null && !seen.has(r.emoji)) {
        seen.add(r.emoji);
        out.push(r);
      }
    }
    return out;
  }
}

export class VoiceWaveform {
  static readonly maxPoints: number = 64;

  static level(rms: number): number {
    if (!Number.isFinite(rms)) {
      return 0;
    }
    const db = 20 * Math.log10(Math.max(rms, 0.000001));
    const v = (db + 45) / 35;
    return Math.max(0, Math.min(1, v));
  }

  static clipped(levels: number[]): number[] {
    const out: number[] = [];
    for (const n of levels) {
      if (!Number.isFinite(n)) {
        continue;
      }
      out.push(Math.max(0, Math.min(1, n)));
    }
    return out;
  }

  static downsample(levels: number[], count: number = VoiceWaveform.maxPoints): number[] {
    const clean = VoiceWaveform.clipped(levels);
    if (clean.length === 0 || count <= 0) {
      return [];
    }
    if (clean.length <= count) {
      return clean;
    }
    const out: number[] = [];
    for (let i = 0; i < count; i++) {
      const start = Math.floor(i * clean.length / count);
      const end = Math.min(clean.length, Math.max(start + 1, Math.floor((i + 1) * clean.length / count)));
      let peak = 0;
      for (let j = start; j < end; j++) {
        if (clean[j] > peak) {
          peak = clean[j];
        }
      }
      out.push(peak);
    }
    return out;
  }

  static bars(waveform: number[], count: number): number[] {
    if (count <= 0) {
      return [];
    }
    const clean = VoiceWaveform.clipped(waveform);
    if (clean.length === 0) {
      const zeros: number[] = [];
      for (let i = 0; i < count; i++) {
        zeros.push(0);
      }
      return zeros;
    }
    if (clean.length === count) {
      return clean;
    }
    if (clean.length > count) {
      return VoiceWaveform.downsample(clean, count);
    }
    const out: number[] = [];
    for (let i = 0; i < count; i++) {
      const pos = count === 1 ? 0 : i * (clean.length - 1) / (count - 1);
      const low = Math.floor(pos);
      const high = Math.min(clean.length - 1, low + 1);
      const frac = pos - low;
      const v = clean[low] * (1 - frac) + clean[high] * frac;
      out.push(Math.max(0, Math.min(1, v)));
    }
    return out;
  }
}

export class VoiceNote {
  url: string = '';
  mediaType: string = 'audio/mp4';
  durationMs: number = 0;
  waveform: number[] = [];

  constructor(url: string = '', mediaType: string = 'audio/mp4', durationMs: number = 0, waveform: number[] = []) {
    this.url = url;
    this.mediaType = mediaType.trim().length > 0 ? mediaType.trim() : 'audio/mp4';
    this.durationMs = Number.isFinite(durationMs) ? Math.max(0, Math.round(durationMs)) : 0;
    this.waveform = VoiceWaveform.downsample(waveform, VoiceWaveform.maxPoints);
  }

  static parse(json: J | null): VoiceNote | null {
    if (json === null || !json.isObj()) {
      return null;
    }
    const rawUrl = json.str('url');
    if (rawUrl === null) {
      return null;
    }
    const url = rawUrl.trim();
    if (url.length === 0) {
      return null;
    }
    const mediaType = json.str('mediaType') ?? 'audio/mp4';
    const d = json.num('durationMs');
    const wf = json.arr('waveform');
    const waveform: number[] = [];
    if (wf !== null) {
      for (const item of wf) {
        const n = item.asNum();
        if (n !== null) {
          waveform.push(n);
        }
      }
    }
    return new VoiceNote(url, mediaType, d === null ? 0 : d, waveform);
  }

  json(): J {
    const map = new Map<string, J>();
    map.set('url', J.vStr(this.url));
    map.set('mediaType', J.vStr(this.mediaType));
    map.set('durationMs', J.vNum(this.durationMs));
    const wf: J[] = [];
    for (const n of this.waveform) {
      const clean = Number.isFinite(n) ? Math.max(0, Math.min(1, n)) : 0;
      wf.push(J.vNum(Math.round(clean * 100) / 100));
    }
    map.set('waveform', J.vArr(wf));
    return J.vObj(map);
  }

  static localPath(url: string): string | null {
    if (!url.toLowerCase().startsWith('file:')) {
      return null;
    }
    let rest = url.substring(5);
    if (rest.startsWith('//')) {
      rest = rest.substring(2);
    }
    if (!rest.startsWith('/')) {
      return null;
    }
    let path = rest;
    try {
      path = decodeURIComponent(rest);
    } catch (e) {
    }
    return path.length > 0 ? path : null;
  }

  localFile(): string | null {
    return VoiceNote.localPath(this.url);
  }

  static clock(seconds: number): string {
    const total = Number.isFinite(seconds) ? Math.max(0, Math.floor(seconds)) : 0;
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    const s = total % 60;
    const ss = s < 10 ? '0' + String(s) : String(s);
    if (h > 0) {
      const mm = m < 10 ? '0' + String(m) : String(m);
      return String(h) + ':' + mm + ':' + ss;
    }
    return String(m) + ':' + ss;
  }

  static fileExtension(mediaType: string): string {
    let type = mediaType.trim().toLowerCase();
    const semi = type.indexOf(';');
    if (semi >= 0) {
      type = type.substring(0, semi).trim();
    }
    if (type === 'audio/wav' || type === 'audio/x-wav' || type === 'audio/wave') {
      return 'wav';
    }
    if (type === 'audio/mpeg' || type === 'audio/mp3') {
      return 'mp3';
    }
    if (type === 'audio/aac' || type === 'audio/x-aac') {
      return 'aac';
    }
    return 'm4a';
  }
}

export class MessageMetadata {
  slotId: string | null = null;
  depth: number | null = null;
  versionIndex: number | null = null;
  versionCount: number | null = null;
  optimisticId: string | null = null;
  turnEndReason: string | null = null;
  reasoningDuration: number | null = null;
  isCompactionIndicator: boolean = false;
  isCompactionSummary: boolean = false;
  compactedMessageCount: number | null = null;
  originalTokens: number | null = null;
  compactedTokens: number | null = null;
  compactionSummary: string | null = null;
  replyTo: ReplyTo | null = null;
  cite: Cite | null = null;
  reactions: MessageReaction[] = [];
  raw: J = J.vNull();

  constructor(json: J | null) {
    const empty = new Map<string, J>();
    const j = json === null ? J.vObj(empty) : json;
    this.raw = j;
    this.slotId = j.str('slotId');
    this.depth = j.int('depth');
    this.versionIndex = j.int('versionIndex');
    this.versionCount = j.int('versionCount');
    this.optimisticId = j.str('optimisticId');
    this.turnEndReason = j.str('turnEndReason');
    this.reasoningDuration = j.num('reasoningDuration');
    this.isCompactionIndicator = j.bool('isCompactionIndicator') ?? false;
    this.isCompactionSummary = j.bool('isCompactionSummary') ?? false;
    this.compactedMessageCount = j.int('compactedMessageCount');
    this.originalTokens = j.int('originalTokens');
    this.compactedTokens = j.int('compactedTokens');
    this.compactionSummary = j.str('compactionSummary');
    this.replyTo = ReplyTo.parse(j.get('replyTo'));
    this.cite = Cite.parse(j.get('cite'));
    if (this.cite !== null && this.replyTo !== null && this.replyTo.messageId === this.cite.messageId) {
      this.replyTo.cite = this.cite;
    }
    this.reactions = MessageReaction.list(j.get('reactions'));
  }

  merged(json: J): MessageMetadata {
    return new MessageMetadata(this.raw.merging(json));
  }

  clone(): MessageMetadata {
    const m = new MessageMetadata(this.raw);
    m.slotId = this.slotId;
    return m;
  }

  slashSelectedSkills(): string[] {
    const out: string[] = [];
    const arr = this.raw.arr('slashSelectedSkills');
    if (arr === null) {
      return out;
    }
    for (const item of arr) {
      const name = item.str('name');
      if (name !== null && name.length > 0) {
        out.push(name);
      }
    }
    return out;
  }
}

export class OutgoingFile {
  mediaType: string = '';
  dataURL: string = '';
  filename: string = '';

  constructor(mediaType: string, dataURL: string, filename: string) {
    this.mediaType = mediaType;
    this.dataURL = dataURL;
    this.filename = filename;
  }
}

export class ChatMessage {
  id: string = '';
  threadId: string = '';
  role: MessageRole = MessageRole.ASSISTANT;
  parts: Part[] = [];
  metadata: MessageMetadata = new MessageMetadata(null);
  createdAt: number = 0;

  static parse(json: J): ChatMessage | null {
    if (!json.isObj()) {
      return null;
    }
    const id = json.str('id');
    if (id === null) {
      return null;
    }
    const m = new ChatMessage();
    m.id = id;
    m.threadId = json.str('threadId') ?? '';
    const empty = new Map<string, J>();
    const body = json.get('message') ?? J.vObj(empty);
    m.role = roleFrom(body.str('role') ?? 'assistant');
    const partsArr = body.arr('parts') ?? [];
    for (let i = 0; i < partsArr.length; i++) {
      m.parts.push(Part.parse(partsArr[i], i));
    }
    m.metadata = new MessageMetadata(json.get('metadata'));
    let created = parseIsoOr(json.str('createdAt'));
    if (isNaN(created)) {
      created = parseIsoOr(json.str('timestamp'));
    }
    m.createdAt = isNaN(created) ? Date.now() : created;
    return m;
  }

  static optimistic(
    optimisticId: string,
    threadId: string,
    text: string,
    files: OutgoingFile[],
    replyTo: ReplyTo | null,
    voice: VoiceNote | null
  ): ChatMessage {
    const m = new ChatMessage();
    m.id = optimisticId;
    m.threadId = threadId;
    m.role = MessageRole.USER;
    for (const f of files) {
      const map = new Map<string, J>();
      map.set('type', J.vStr('file'));
      map.set('mediaType', J.vStr(f.mediaType));
      map.set('url', J.vStr(f.dataURL));
      map.set('filename', J.vStr(f.filename));
      m.parts.push(Part.parse(J.vObj(map), m.parts.length));
    }
    const textMap = new Map<string, J>();
    textMap.set('type', J.vStr('text'));
    textMap.set('text', J.vStr(text));
    m.parts.push(Part.parse(J.vObj(textMap), m.parts.length));
    const meta = new Map<string, J>();
    if (replyTo !== null) {
      meta.set('replyTo', replyTo.json());
      if (replyTo.cite !== null) {
        meta.set('cite', replyTo.cite.json());
      }
    }
    if (voice !== null) {
      meta.set('voice', voice.json());
    }
    m.metadata = new MessageMetadata(J.vObj(meta));
    m.createdAt = Date.now();
    return m;
  }

  isOptimistic(): boolean {
    return this.id.startsWith('optimistic-');
  }

  plainText(): string {
    const texts: string[] = [];
    for (const p of this.parts) {
      if (p.kind === PartKind.TEXT) {
        texts.push(p.text);
      } else {
        const c = p.completionResult();
        if (c !== null) {
          texts.push(c);
        }
      }
    }
    const near = Christmas.isNear(Date.now());
    const out: string[] = [];
    for (const t of texts) {
      out.push(this.role === MessageRole.ASSISTANT ? Christmas.words(t, near) : t);
    }
    return out.join('\n\n');
  }

  slotId(): string {
    return this.metadata.slotId ?? this.id;
  }

  sendKey(): string {
    return this.metadata.optimisticId ?? this.id;
  }

  reindexParts(): void {
    for (let i = 0; i < this.parts.length; i++) {
      this.parts[i].index = i;
    }
  }

  clone(): ChatMessage {
    const m = new ChatMessage();
    m.id = this.id;
    m.threadId = this.threadId;
    m.role = this.role;
    m.parts = [];
    for (const p of this.parts) {
      m.parts.push(p.clone());
    }
    m.metadata = this.metadata.clone();
    m.createdAt = this.createdAt;
    return m;
  }
}

export class ModelInfo {
  providerId: string = '';
  providerName: string = '';
  modelId: string = '';
  name: string = '';
  reasoning: boolean = false;
  vision: boolean = false;
  reasoningLevels: string[] = [];
  fast: boolean = false;
  ultrafast: boolean = false;
  fastByDefault: boolean = false;
  agent: boolean = false;

  id(): string {
    return this.providerId + ':' + this.modelId;
  }

  static parse(json: J): ModelInfo | null {
    if (!json.isObj()) {
      return null;
    }
    const p = json.str('providerId');
    const m = json.str('id');
    if (p === null || m === null) {
      return null;
    }
    const info = new ModelInfo();
    info.providerId = p;
    info.modelId = m;
    info.providerName = json.str('providerName') ?? p;
    info.name = ModelInfo.displayName(json.str('name'), m);
    const caps = json.get('capabilities');
    info.reasoning = caps === null ? false : (caps.bool('reasoning') ?? false);
    info.vision = caps === null ? false : (caps.bool('vision') ?? false);
    info.reasoningLevels = ModelInfo.stringList(caps === null ? null : caps.arr('reasoningLevels'));
    const tiers = ModelInfo.stringList(caps === null ? null : caps.arr('serviceTiers'));
    info.agent = json.str('providerType') === 'acp';
    const acpFast = caps !== null && caps.bool('acpFastMode') === true;
    info.fast = tiers.includes('priority') || (info.agent && acpFast);
    info.ultrafast = info.agent && acpFast && caps !== null && caps.bool('acpUltrafast') === true;
    info.fastByDefault = caps !== null && caps.str('defaultServiceTier') === 'priority';
    return info;
  }

  private static stringList(arr: J[] | null): string[] {
    const out: string[] = [];
    if (arr === null) {
      return out;
    }
    for (const it of arr) {
      const s = it.asString();
      if (s !== null) {
        out.push(s);
      }
    }
    return out;
  }

  static displayName(name: string | null, id: string): string {
    const n = (name ?? '').trim();
    if (n.length === 0) {
      return ModelInfo.shortName(id);
    }
    if (!n.startsWith('·')) {
      return ModelInfo.shortName(n);
    }
    const source = n.substring(1).trim();
    if (source.length === 0) {
      return ModelInfo.shortName(id);
    }
    let base = ModelInfo.shortName(id);
    if (source.toLowerCase() === 'routing group') {
      const slash = id.lastIndexOf('/');
      if (slash >= 0 && slash + 1 < id.length) {
        base = id.substring(slash + 1);
      }
    }
    return base + ' · ' + source;
  }

  static shortName(name: string): string {
    if (!name.startsWith('accounts/')) {
      return name;
    }
    const parts = name.split('/');
    if (parts.length < 4) {
      return name;
    }
    const account = parts[1];
    const kind = parts[2];
    const restParts: string[] = [];
    for (let i = 3; i < parts.length; i++) {
      restParts.push(parts[i]);
    }
    const rest = restParts.join('/');
    if (account.length === 0 || rest.length === 0 || (kind !== 'models' && kind !== 'routers')) {
      return name;
    }
    const model = account === 'fireworks' ? rest : account + '/' + rest;
    return kind === 'routers' ? model + ' · router' : model;
  }
}

export class ThreadGroup {
  id: string = '';
  name: string = '';

  constructor(id: string, name: string) {
    this.id = id;
    this.name = name;
  }
}

export class ThreadLabel {
  id: string = '';
  name: string = '';
  color: string = '';
  sortOrder: number = 0;

  static parse(json: J): ThreadLabel | null {
    if (!json.isObj()) {
      return null;
    }
    const id = json.str('id');
    if (id === null) {
      return null;
    }
    const l = new ThreadLabel();
    l.id = id;
    l.name = json.str('name') ?? '';
    l.color = json.str('color') ?? '';
    l.sortOrder = json.int('sortOrder') ?? 0;
    return l;
  }
}

export class Workspace {
  id: string = '';
  name: string = '';
  path: string = '';
  isTemporary: boolean = false;
  isSession: boolean = false;
  isWorktree: boolean = false;
  parentWorkspaceId: string | null = null;
  threadCount: number = 0;
  folders: string[] = [];
  remoteHostId: string | null = null;

  displayName(): string {
    if (this.isSession || this.name.includes('/') || this.name.includes('\\')) {
      const source = this.path.length === 0 ? this.name : this.path;
      const pieces = source.split(/[\/\\]/);
      let last = '';
      for (const p of pieces) {
        if (p.length > 0) {
          last = p;
        }
      }
      if (last.length === 0) {
        return this.name;
      }
      return last;
    }
    return this.name;
  }

  static parse(json: J): Workspace | null {
    if (!json.isObj()) {
      return null;
    }
    const id = json.str('id');
    if (id === null) {
      return null;
    }
    const w = new Workspace();
    w.id = id;
    w.name = json.str('name') ?? '';
    w.path = json.str('path') ?? '';
    w.isTemporary = json.bool('isTemporary') ?? false;
    w.isSession = json.bool('isSession') ?? false;
    w.isWorktree = json.bool('isWorktree') ?? false;
    w.parentWorkspaceId = json.str('parentWorkspaceId');
    w.threadCount = json.int('threadCount') ?? 0;
    w.folders = Workspace.folders(json.get('additionalPaths'));
    const rh = json.str('remoteHostId');
    w.remoteHostId = rh !== null && rh.length > 0 ? rh : null;
    return w;
  }

  static folders(raw: J | null): string[] {
    if (raw === null) {
      return [];
    }
    let list: J[] | null = null;
    if (raw.isStr()) {
      const parsed = J.parse(raw.s);
      if (parsed !== null) {
        list = parsed.asArray();
      }
    } else {
      list = raw.asArray();
    }
    const out: string[] = [];
    if (list === null) {
      return out;
    }
    for (const it of list) {
      const p = it.asString();
      if (p !== null && p.length > 0 && !out.includes(p)) {
        out.push(p);
      }
    }
    return out;
  }
}

export class ChatThread {
  static readonly untitled: string = 'New Chat';
  static readonly flags: Set<string> = new Set<string>(
    ['isGenerating', 'isFavorited', 'isFavoritePinned', 'isIncognito', 'enableArtifacts']);

  id: string = '';
  title: string = '';
  model: string | null = null;
  reasoningEffort: string | null = null;
  fastMode: boolean | null = null;
  isGenerating: boolean = false;
  isFavorited: boolean = false;
  workspaceId: string | null = null;
  sidebarPinSlot: number | null = null;
  artifactWorkspaceId: string | null = null;
  enableArtifacts: boolean = false;
  ultrafast: boolean = false;
  skillIds: string[] = [];
  activePath: string[] = [];
  createdAt: number = 0;
  updatedAt: number = 0;
  raw: J = J.vNull();
  isBackgroundRun: boolean = false;
  isHidden: boolean = false;
  botDmId: string | null = null;
  gtdStatus: string = 'inbox';
  labelIds: string[] = [];
  isFavoritePinned: boolean = false;
  favoritePinnedOrder: number = 0;
  titleByUser: boolean = false;
  readAt: number | null = null;
  threadGroup: ThreadGroup | null = null;
  leadParentId: string | null = null;

  displayTitle(): string {
    const t = this.title.trim();
    return t.length === 0 || t === ChatThread.untitled ? 'New chat' : t;
  }

  isArchived(): boolean {
    return this.gtdStatus === 'archived';
  }

  clone(): ChatThread {
    const c = new ChatThread();
    c.id = this.id;
    c.title = this.title;
    c.model = this.model;
    c.reasoningEffort = this.reasoningEffort;
    c.fastMode = this.fastMode;
    c.isGenerating = this.isGenerating;
    c.isFavorited = this.isFavorited;
    c.workspaceId = this.workspaceId;
    c.sidebarPinSlot = this.sidebarPinSlot;
    c.artifactWorkspaceId = this.artifactWorkspaceId;
    c.enableArtifacts = this.enableArtifacts;
    c.ultrafast = this.ultrafast;
    c.skillIds = this.skillIds.slice();
    c.activePath = this.activePath.slice();
    c.createdAt = this.createdAt;
    c.updatedAt = this.updatedAt;
    c.raw = this.raw;
    c.isBackgroundRun = this.isBackgroundRun;
    c.isHidden = this.isHidden;
    c.botDmId = this.botDmId;
    c.gtdStatus = this.gtdStatus;
    c.labelIds = this.labelIds.slice();
    c.isFavoritePinned = this.isFavoritePinned;
    c.favoritePinnedOrder = this.favoritePinnedOrder;
    c.titleByUser = this.titleByUser;
    c.readAt = this.readAt;
    c.threadGroup = this.threadGroup;
    c.leadParentId = this.leadParentId;
    return c;
  }

  static parse(json: J): ChatThread | null {
    if (!json.isObj()) {
      return null;
    }
    const id = json.str('id');
    if (id === null) {
      return null;
    }
    const t = new ChatThread();
    t.id = id;
    t.title = json.str('title') ?? '';
    t.model = json.str('model');
    t.reasoningEffort = json.str('reasoningEffort');
    t.fastMode = json.bool('fastMode');
    t.isGenerating = json.bool('isGenerating') ?? false;
    t.isFavorited = json.bool('isFavorited') ?? false;
    t.workspaceId = json.str('workspaceId');
    t.sidebarPinSlot = json.int('sidebarPinSlot');
    t.artifactWorkspaceId = json.str('artifactWorkspaceId');
    t.enableArtifacts = json.bool('enableArtifacts') ?? false;
    const skills = json.arr('skillIds');
    if (skills !== null) {
      for (const s of skills) {
        const v = s.asString();
        if (v !== null) {
          t.skillIds.push(v);
        }
      }
    }
    const meta = json.get('metadata');
    t.ultrafast = meta !== null && meta.bool('ultrafast') === true;
    const active = meta === null ? null : meta.arr('activePath');
    if (active !== null) {
      for (const s of active) {
        const v = s.asString();
        if (v !== null) {
          t.activePath.push(v);
        }
      }
    }
    t.createdAt = ChatThread.isoOrNow(json.str('createdAt'));
    const upd = parseIsoOr(json.str('updatedAt'));
    t.updatedAt = isNaN(upd) ? t.createdAt : upd;
    t.raw = json.saying(ChatThread.flags);
    const pr = meta === null ? null : meta.get('personalRun');
    t.isBackgroundRun = pr !== null && !pr.isNull();
    const bl = meta === null ? null : meta.get('botLane');
    const tc = meta === null ? null : meta.get('teamChannel');
    t.isHidden = (bl !== null && !bl.isNull()) || (tc !== null && tc.truthy());
    const botDm = meta === null ? null : meta.get('botDm');
    if (botDm !== null) {
      t.botDmId = botDm.str('botId');
    }
    const status = meta === null ? null : meta.str('gtdStatus');
    t.gtdStatus = status === null || status.length === 0 ? 'inbox' : status;
    const labels = meta === null ? null : meta.arr('labelIds');
    if (labels !== null) {
      for (const s of labels) {
        const v = s.asString();
        if (v !== null) {
          t.labelIds.push(v);
        }
      }
    }
    t.isFavoritePinned = json.bool('isFavoritePinned') ?? false;
    t.favoritePinnedOrder = json.num('favoritePinnedOrder') ?? 0;
    const tbu = meta === null ? null : meta.get('titleByUser');
    t.titleByUser = tbu !== null && tbu.asBool() === true;
    const ra = meta === null ? null : meta.num('readAt');
    t.readAt = ra === null ? null : ra;
    const g = meta === null ? null : meta.get('threadGroup');
    if (g !== null && g.isObj()) {
      const gidRaw = g.str('id');
      const gnameRaw = g.str('name');
      if (gidRaw !== null && gnameRaw !== null) {
        const gid = gidRaw.trim();
        const gname = gnameRaw.trim();
        if (gid.length > 0 && gname.length > 0) {
          t.threadGroup = new ThreadGroup(gid, gname);
        }
      }
    }
    const lpRaw = meta === null ? null : meta.str('leadParentId');
    if (lpRaw !== null) {
      const lp = lpRaw.trim();
      if (lp.length > 0 && lp !== id) {
        t.leadParentId = lp;
      }
    }
    return t;
  }

  private static isoOrNow(s: string | null): number {
    const v = parseIsoOr(s);
    return isNaN(v) ? Date.now() : v;
  }
}

export class ThreadListing {
  etag: string | null = null;
  threads: ChatThread[] = [];
  change: J | null = null;

  private static readonly smallChange: number = 32;

  constructor(etag: string | null, threads: ChatThread[], change: J | null = null) {
    this.etag = etag;
    this.threads = threads;
    this.change = change;
  }

  static fromJson(json: J | null, etag: string | null): ThreadListing {
    const rows = json === null ? null : json.asArray();
    const threads: ChatThread[] = [];
    if (rows !== null) {
      for (const row of rows) {
        const t = ChatThread.parse(row);
        if (t !== null) {
          threads.push(t);
        }
      }
    }
    const rowCount = rows === null ? 0 : rows.length;
    return new ThreadListing(threads.length === rowCount ? etag : null, threads, null);
  }

  withDelta(delta: J, etag: string | null): ThreadListing | null {
    if (!delta.isObj()) {
      return null;
    }
    const base = delta.str('base');
    if (base === null || this.etag === null || base !== this.etag) {
      return null;
    }
    const count = delta.int('count');
    if (count === null || count < 0) {
      return null;
    }
    const gone = delta.arr('gone') ?? [];
    const rows = delta.arr('rows') ?? [];
    const out: ChatThread[] = [];
    let g = 0;
    let r = 0;

    const put = (): boolean => {
      while (r < rows.length) {
        const pair = rows[r].asArray();
        if (pair === null || pair.length < 2) {
          return false;
        }
        const at = pair[0].asInt();
        if (at !== out.length) {
          break;
        }
        const t = ChatThread.parse(pair[1]);
        if (t === null) {
          return false;
        }
        out.push(t);
        r++;
      }
      return true;
    };

    for (let i = 0; i < this.threads.length; i++) {
      if (!put()) {
        return null;
      }
      if (g < gone.length && gone[g].asInt() === i) {
        g++;
      } else {
        out.push(this.threads[i]);
      }
    }
    if (!put()) {
      return null;
    }
    if (g !== gone.length || r !== rows.length || out.length !== count) {
      return null;
    }
    return new ThreadListing(etag, out, rows.length <= ThreadListing.smallChange ? delta : null);
  }
}
