import { OpenLinkOptions } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { AppModel } from '../core/AppModel';
import { Store } from '../core/Store';
import { HighlightPalette, HighlightSpan, Highlighter } from './Highlighter';
import { RemoteImage } from './RemoteImage';
import { Palette, Theme } from './Theme';

export function openExternalUrl(url: string): void {
  const ctx = Store.context;
  if (ctx === null || url.length === 0) {
    return;
  }
  const lower = url.toLowerCase();
  if (lower.startsWith('http://') || lower.startsWith('https://')) {
    if (AppModel.shared().openBrowser(url)) {
      return;
    }
  }
  if (!lower.startsWith('http://') && !lower.startsWith('https://') && !lower.startsWith('mailto:')) {
    return;
  }
  try {
    const opts: OpenLinkOptions = { appLinkingOnly: false };
    ctx.openLink(url, opts).catch((e: Error) => {
    });
  } catch (e) {
  }
}

export class MdSpan {
  text: string = '';
  bold: boolean = false;
  italic: boolean = false;
  code: boolean = false;
  link: boolean = false;
  url: string = '';

  constructor(text: string, bold: boolean, italic: boolean, code: boolean, link: boolean, url: string = '') {
    this.text = text;
    this.bold = bold;
    this.italic = italic;
    this.code = code;
    this.link = link;
    this.url = url;
  }
}

export class MdSegment {
  kind: string = 'text';
  text: string = '';
  alt: string = '';
  url: string = '';

  static text(value: string): MdSegment {
    const s = new MdSegment();
    s.kind = 'text';
    s.text = value;
    return s;
  }

  static image(alt: string, url: string): MdSegment {
    const s = new MdSegment();
    s.kind = 'image';
    s.alt = alt;
    s.url = url;
    return s;
  }
}

export class MdTable {
  headers: string[] = [];
  aligns: string[] = [];
  rows: string[][] = [];

  columnCount(): number {
    return this.headers.length;
  }

  totalRowCount(): number {
    return this.headers.length === 0 ? 0 : 1 + this.rows.length;
  }

  allRows(): string[][] {
    if (this.headers.length === 0) {
      return [];
    }
    const out: string[][] = [this.headers];
    for (const row of this.rows) {
      out.push(row);
    }
    return out;
  }

  static plainInline(text: string): string {
    const segs = parseInlineSegments(text);
    let out = '';
    for (const seg of segs) {
      if (seg.kind === 'image') {
        out += seg.alt;
      } else {
        for (const span of parseInlineSpans(seg.text)) {
          out += span.text;
        }
      }
    }
    return out.replace(/<[^>]+>/g, '').replace(/~~/g, '').replace(/__/g, '');
  }

  private static tsvCell(text: string): string {
    return MdTable.plainInline(text)
      .split('\t').join(' ')
      .split('\r\n').join(' ')
      .split('\n').join(' ')
      .split('\r').join(' ')
      .trim();
  }

  tsv(): string {
    const lines: string[] = [];
    const all = this.allRows();
    for (const row of all) {
      const cells: string[] = [];
      for (let c = 0; c < this.headers.length; c++) {
        cells.push(MdTable.tsvCell(c < row.length ? row[c] : ''));
      }
      lines.push(cells.join('\t'));
    }
    return lines.join('\n');
  }
}

export class MdBlock {
  kind: string = 'paragraph';
  text: string = '';
  level: number = 0;
  lang: string = '';
  marker: string = '';

  constructor(kind: string, text: string) {
    this.kind = kind;
    this.text = text;
  }
}

class BracketMatch {
  label: string = '';
  url: string = '';
  end: number = 0;
}

function parseBracketAt(input: string, bracket: number): BracketMatch | null {
  if (bracket < 0 || bracket >= input.length || input.charAt(bracket) !== '[') {
    return null;
  }
  let p = bracket + 1;
  const n = input.length;
  while (p < n) {
    const c = input.charAt(p);
    if (c === '\n' || c === '[') {
      return null;
    }
    if (c === ']') {
      break;
    }
    p++;
  }
  if (p >= n || input.charAt(p) !== ']') {
    return null;
  }
  const open = p + 1;
  if (open >= n || input.charAt(open) !== '(') {
    return null;
  }
  let depth = 1;
  let q = open + 1;
  while (q < n && depth > 0) {
    const c = input.charAt(q);
    if (c === '\n') {
      return null;
    }
    if (c === '(') {
      depth++;
    } else if (c === ')') {
      depth--;
    }
    q++;
  }
  if (depth !== 0) {
    return null;
  }
  const label = input.substring(bracket + 1, p);
  let raw = input.substring(open + 1, q - 1).trim();
  if (raw.startsWith('<')) {
    const close = raw.indexOf('>');
    if (close > 0) {
      raw = raw.substring(1, close).trim();
    }
  } else {
    const sp = raw.indexOf(' ');
    if (sp > 0) {
      raw = raw.substring(0, sp);
    }
    const tab = raw.indexOf('\t');
    if (tab > 0) {
      raw = raw.substring(0, tab);
    }
  }
  const m = new BracketMatch();
  m.label = label;
  m.url = raw;
  m.end = q;
  return m;
}

function isUrlBoundary(prev: string): boolean {
  if (prev.length === 0) {
    return true;
  }
  return prev === ' ' || prev === '\t' || prev === '\n' || prev === '(' || prev === '[' ||
    prev === '{' || prev === '<' || prev === '>' || prev === '"' || prev === '\'' || prev === '*';
}

function trimUrlTail(url: string): string {
  let end = url.length;
  while (end > 0) {
    const c = url.charAt(end - 1);
    if (c === '.' || c === ',' || c === ';' || c === ':' || c === '!' || c === '?' || c === '"' || c === '\'') {
      end--;
    } else {
      break;
    }
  }
  let out = url.substring(0, end);
  while (out.endsWith(')')) {
    let opens = 0;
    let closes = 0;
    for (let i = 0; i < out.length; i++) {
      const c = out.charAt(i);
      if (c === '(') {
        opens++;
      } else if (c === ')') {
        closes++;
      }
    }
    if (closes > opens) {
      out = out.substring(0, out.length - 1);
    } else {
      break;
    }
  }
  return out;
}

export function parseInlineSpans(input: string): MdSpan[] {
  const out: MdSpan[] = [];
  let i = 0;
  let buf = '';
  const flush = (): void => {
    if (buf.length > 0) {
      out.push(new MdSpan(buf, false, false, false, false));
      buf = '';
    }
  };
  while (i < input.length) {
    const ch = input.charAt(i);
    if (ch === '`') {
      const end = input.indexOf('`', i + 1);
      if (end > i + 1) {
        flush();
        out.push(new MdSpan(input.substring(i + 1, end), false, false, true, false));
        i = end + 1;
        continue;
      }
    }
    if (ch === '*' && input.charAt(i + 1) === '*') {
      const end = input.indexOf('**', i + 2);
      if (end > i + 2) {
        flush();
        out.push(new MdSpan(input.substring(i + 2, end), true, false, false, false));
        i = end + 2;
        continue;
      }
    }
    if (ch === '*') {
      const end = input.indexOf('*', i + 1);
      if (end > i + 1) {
        flush();
        out.push(new MdSpan(input.substring(i + 1, end), false, true, false, false));
        i = end + 1;
        continue;
      }
    }
    if (ch === '[') {
      const match = parseBracketAt(input, i);
      if (match !== null && match.label.length > 0) {
        flush();
        out.push(new MdSpan(match.label, false, false, false, true, match.url));
        i = match.end;
        continue;
      }
    }
    if (ch === '<') {
      const close = input.indexOf('>', i + 1);
      if (close > i + 1) {
        const inner = input.substring(i + 1, close);
        const lower = inner.toLowerCase();
        if (lower.startsWith('http://') || lower.startsWith('https://')) {
          flush();
          out.push(new MdSpan(inner, false, false, false, true, inner));
          i = close + 1;
          continue;
        }
      }
    }
    if (ch === 'h' || ch === 'H') {
      const rest = input.substring(i, Math.min(input.length, i + 8)).toLowerCase();
      if ((rest.startsWith('http://') || rest.startsWith('https://')) && isUrlBoundary(i > 0 ? input.charAt(i - 1) : '')) {
        let j = i;
        while (j < input.length) {
          const c = input.charAt(j);
          if (c === ' ' || c === '\t' || c === '\n' || c === '<' || c === '>' || c === '"' || c === '\'') {
            break;
          }
          j++;
        }
        const raw = trimUrlTail(input.substring(i, j));
        if (raw.length > 8) {
          flush();
          out.push(new MdSpan(raw, false, false, false, true, raw));
          i = i + raw.length;
          continue;
        }
      }
    }
    buf += ch;
    i++;
  }
  flush();
  if (out.length === 0) {
    out.push(new MdSpan(input, false, false, false, false));
  }
  return out;
}

export function parseInlineSegments(input: string): MdSegment[] {
  const out: MdSegment[] = [];
  let start = 0;
  let i = 0;
  while (i < input.length) {
    const ch = input.charAt(i);
    if (ch === '`') {
      const end = input.indexOf('`', i + 1);
      if (end > i + 1) {
        i = end + 1;
        continue;
      }
    }
    if (ch === '!' && input.charAt(i + 1) === '[') {
      const match = parseBracketAt(input, i + 1);
      if (match !== null && match.url.length > 0) {
        if (i > start) {
          out.push(MdSegment.text(input.substring(start, i)));
        }
        out.push(MdSegment.image(match.label, match.url));
        i = match.end;
        start = i;
        continue;
      }
    }
    i++;
  }
  if (start < input.length) {
    out.push(MdSegment.text(input.substring(start)));
  }
  if (out.length === 0) {
    out.push(MdSegment.text(''));
  }
  return out;
}

function hasInlineImage(input: string): boolean {
  const segs = parseInlineSegments(input);
  for (const s of segs) {
    if (s.kind === 'image') {
      return true;
    }
  }
  return false;
}

function isRule(line: string): boolean {
  const t = line.trim();
  if (t.length < 3) {
    return false;
  }
  const first = t.charAt(0);
  if (first !== '-' && first !== '*' && first !== '_') {
    return false;
  }
  for (let i = 1; i < t.length; i++) {
    if (t.charAt(i) !== first) {
      return false;
    }
  }
  return true;
}

function headingLevel(line: string): number {
  let n = 0;
  while (n < line.length && line.charAt(n) === '#' && n < 6) {
    n++;
  }
  if (n > 0 && n < line.length && line.charAt(n) === ' ') {
    return n;
  }
  return 0;
}

function bulletText(line: string): string | null {
  if (line.startsWith('- ') || line.startsWith('* ') || line.startsWith('+ ')) {
    return line.substring(2);
  }
  return null;
}

function numberedText(line: string): string | null {
  let i = 0;
  while (i < line.length && line.charAt(i) >= '0' && line.charAt(i) <= '9') {
    i++;
  }
  if (i > 0 && i + 1 < line.length && line.charAt(i) === '.' && line.charAt(i + 1) === ' ') {
    return line.substring(i + 2);
  }
  return null;
}

function fenceMarker(line: string): string {
  const t = line.trim();
  if (t.startsWith('```')) {
    return '```';
  }
  if (t.startsWith('~~~')) {
    return '~~~';
  }
  return '';
}

function isBlockStart(line: string): boolean {
  const t = line.trim();
  if (t.length === 0) {
    return true;
  }
  if (fenceMarker(line).length > 0) {
    return true;
  }
  if (headingLevel(line) > 0) {
    return true;
  }
  if (line.startsWith('>')) {
    return true;
  }
  if (bulletText(line) !== null || numberedText(line) !== null) {
    return true;
  }
  if (isRule(line)) {
    return true;
  }
  if (t.startsWith('|')) {
    return true;
  }
  return false;
}

function splitTableLine(line: string): string[] {
  const t = line.trim();
  const out: string[] = [];
  let i = 0;
  const n = t.length;
  if (t.charAt(0) === '|') {
    i = 1;
  }
  let buf = '';
  let inCode = false;
  while (i < n) {
    const ch = t.charAt(i);
    if (ch === '`') {
      inCode = !inCode;
      buf += ch;
      i++;
      continue;
    }
    if (ch === '\\' && i + 1 < n && t.charAt(i + 1) === '|') {
      buf += '|';
      i += 2;
      continue;
    }
    if (ch === '|' && !inCode) {
      out.push(buf.trim());
      buf = '';
      i++;
      continue;
    }
    buf += ch;
    i++;
  }
  if (buf.trim().length > 0 || t.charAt(n - 1) !== '|') {
    out.push(buf.trim());
  }
  return out;
}

function isSeparatorCell(cell: string): boolean {
  const t = cell.trim();
  if (t.length === 0) {
    return false;
  }
  let i = 0;
  let end = t.length;
  if (t.charAt(0) === ':') {
    i++;
  }
  if (end > i && t.charAt(end - 1) === ':') {
    end--;
  }
  if (end <= i) {
    return false;
  }
  for (let k = i; k < end; k++) {
    if (t.charAt(k) !== '-') {
      return false;
    }
  }
  return true;
}

function isSeparatorLine(line: string): boolean {
  const cells = splitTableLine(line);
  if (cells.length === 0) {
    return false;
  }
  for (const c of cells) {
    if (!isSeparatorCell(c)) {
      return false;
    }
  }
  return true;
}

function alignmentOf(cell: string): string {
  const t = cell.trim();
  const left = t.startsWith(':');
  const right = t.endsWith(':');
  if (left && right) {
    return 'center';
  }
  if (right) {
    return 'right';
  }
  if (left) {
    return 'left';
  }
  return '';
}

export function parseTable(text: string): MdTable | null {
  const normalized = text.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  const rawLines = normalized.split('\n');
  const lines: string[] = [];
  for (const l of rawLines) {
    if (l.trim().length > 0) {
      lines.push(l.trim());
    }
  }
  if (lines.length === 0) {
    return null;
  }
  const headers = splitTableLine(lines[0]);
  if (headers.length === 0) {
    return null;
  }
  const table = new MdTable();
  table.headers = headers;
  for (let c = 0; c < headers.length; c++) {
    table.aligns.push('');
  }
  let rowStart = 1;
  if (lines.length >= 2 && isSeparatorLine(lines[1])) {
    const sep = splitTableLine(lines[1]);
    for (let c = 0; c < headers.length; c++) {
      table.aligns[c] = c < sep.length ? alignmentOf(sep[c]) : '';
    }
    rowStart = 2;
  }
  for (let r = rowStart; r < lines.length; r++) {
    const cells = splitTableLine(lines[r]);
    const row: string[] = [];
    for (let c = 0; c < headers.length; c++) {
      row.push(c < cells.length ? cells[c] : '');
    }
    table.rows.push(row);
  }
  return table;
}

export function parseMarkdown(input: string): MdBlock[] {
  const blocks: MdBlock[] = [];
  const normalized = input.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
  const lines = normalized.split('\n');
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();
    if (trimmed.length === 0) {
      i++;
      continue;
    }
    const fence = fenceMarker(line);
    if (fence.length > 0) {
      const lang = trimmed.substring(3).trim();
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith(fence)) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) {
        i++;
      }
      const b = new MdBlock('code', codeLines.join('\n'));
      b.lang = lang;
      blocks.push(b);
      continue;
    }
    const hl = headingLevel(line);
    if (hl > 0) {
      const b = new MdBlock('heading', line.substring(hl + 1).trim());
      b.level = hl;
      blocks.push(b);
      i++;
      continue;
    }
    if (isRule(line)) {
      blocks.push(new MdBlock('rule', ''));
      i++;
      continue;
    }
    if (line.startsWith('>')) {
      const quoteLines: string[] = [];
      while (i < lines.length && lines[i].startsWith('>')) {
        let q = lines[i].substring(1);
        if (q.startsWith(' ')) {
          q = q.substring(1);
        }
        quoteLines.push(q);
        i++;
      }
      blocks.push(new MdBlock('quote', quoteLines.join('\n')));
      continue;
    }
    const bt = bulletText(line);
    if (bt !== null) {
      const b = new MdBlock('bullet', bt);
      b.marker = '•';
      blocks.push(b);
      i++;
      continue;
    }
    const nt = numberedText(line);
    if (nt !== null) {
      let num = 0;
      while (num < line.length && line.charAt(num) >= '0' && line.charAt(num) <= '9') {
        num++;
      }
      const b = new MdBlock('numbered', nt);
      b.marker = line.substring(0, num) + '.';
      blocks.push(b);
      i++;
      continue;
    }
    if (trimmed.startsWith('|')) {
      const tableLines: string[] = [];
      while (i < lines.length && lines[i].trim().startsWith('|')) {
        tableLines.push(lines[i].trim());
        i++;
      }
      blocks.push(new MdBlock('table', tableLines.join('\n')));
      continue;
    }
    const paraLines: string[] = [];
    while (i < lines.length && !isBlockStart(lines[i])) {
      paraLines.push(lines[i].trim());
      i++;
    }
    if (paraLines.length > 0) {
      blocks.push(new MdBlock('paragraph', paraLines.join('\n')));
    } else {
      i++;
    }
  }
  return blocks;
}

@Component
export struct MdInline {
  @Prop text: string = '';
  @Prop dark: boolean = false;
  @Prop fontSize: number = 16;
  @Prop textColor: string = '';
  @Prop strong: boolean = false;
  @Prop flowAlign: string = 'left';

  private p(): Palette {
    return Theme.palette(this.dark);
  }

  private color(): string {
    return this.textColor.length > 0 ? this.textColor : this.p().foreground;
  }

  private resolveTextAlign(): TextAlign {
    if (this.flowAlign === 'center') {
      return TextAlign.Center;
    }
    if (this.flowAlign === 'right') {
      return TextAlign.End;
    }
    return TextAlign.Start;
  }

  build() {
    Text() {
      ForEach(parseInlineSpans(this.text), (s: MdSpan) => {
        Span(s.text)
          .fontWeight(s.bold || this.strong ? FontWeight.Bold : FontWeight.Normal)
          .fontStyle(s.italic ? FontStyle.Italic : FontStyle.Normal)
          .fontSize(s.code ? this.fontSize - 1 : this.fontSize)
          .fontColor(s.link || s.code ? this.p().primary : this.color())
          .decoration({
            type: s.link ? TextDecorationType.Underline : TextDecorationType.None,
            color: s.link ? this.p().primary : this.color()
          })
          .textBackgroundStyle({
            color: s.code ? this.p().inlineCode : Color.Transparent,
            radius: s.code ? 4 : 0
          })
          .onClick(() => {
            if (s.link && s.url.length > 0) {
              openExternalUrl(s.url);
            }
          })
      }, (s: MdSpan, index: number) => String(index) + ':' + s.text + ':' + (s.link ? s.url : ''))
    }
    .width('100%')
    .fontSize(this.fontSize)
    .lineHeight(this.fontSize + 7)
    .fontColor(this.color())
    .textAlign(this.resolveTextAlign())
    .copyOption(CopyOptions.LocalDevice)
  }
}

@Component
struct MdRichText {
  @Prop markdown: string = '';
  @Prop dark: boolean = false;
  @Prop fontSize: number = 16;
  @Prop textColor: string = '';
  @Prop strong: boolean = false;
  @Prop flowAlign: string = 'left';

  private openImage(url: string): void {
    AppModel.shared().openLightbox(url);
  }

  private resolveBoxAlign(): HorizontalAlign {
    if (this.flowAlign === 'center') {
      return HorizontalAlign.Center;
    }
    if (this.flowAlign === 'right') {
      return HorizontalAlign.End;
    }
    return HorizontalAlign.Start;
  }

  build() {
    if (!hasInlineImage(this.markdown)) {
      MdInline({
        text: this.markdown,
        dark: this.dark,
        fontSize: this.fontSize,
        textColor: this.textColor,
        strong: this.strong,
        flowAlign: this.flowAlign
      })
    } else {
      Column({ space: 6 }) {
        ForEach(parseInlineSegments(this.markdown), (seg: MdSegment, index: number) => {
          if (seg.kind === 'image') {
            RemoteImage({
              url: seg.url,
              dark: this.dark,
              maxHeight: Math.min(260, 120 + this.fontSize * 5),
              maxWidth: 260,
              radius: 10,
              onOpen: (url: string) => {
                this.openImage(url);
              }
            })
          } else if (seg.text.length > 0) {
            MdInline({
              text: seg.text,
              dark: this.dark,
              fontSize: this.fontSize,
              textColor: this.textColor,
              strong: this.strong,
              flowAlign: this.flowAlign
            })
          }
        }, (seg: MdSegment, index: number) => String(index) + ':' + seg.kind + ':' +
          (seg.kind === 'image' ? seg.url : seg.text))
      }
      .width('100%')
      .alignItems(this.resolveBoxAlign())
    }
  }
}

@Component
struct MdCodeBlock {
  @Prop code: string = '';
  @Prop lang: string = '';
  @Prop dark: boolean = false;
  @Prop textColor: string = '';
  @State copied: boolean = false;
  private timer: number = -1;

  aboutToDisappear(): void {
    if (this.timer >= 0) {
      clearTimeout(this.timer);
      this.timer = -1;
    }
  }

  private p(): Palette {
    return Theme.palette(this.dark);
  }

  private spans(): HighlightSpan[] {
    const highlighted = Highlighter.highlight(this.code, this.lang, this.dark);
    if (highlighted !== null) {
      return highlighted;
    }
    const base = this.textColor.length > 0 ? this.textColor : this.p().foreground;
    return [new HighlightSpan(this.code, base)];
  }

  private copyCode(): void {
    try {
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, this.code);
      pasteboard.getSystemPasteboard().setData(data).catch((e: Error) => {
      });
    } catch (e) {
    }
    this.copied = true;
    if (this.timer >= 0) {
      clearTimeout(this.timer);
    }
    this.timer = setTimeout(() => {
      this.timer = -1;
      this.copied = false;
    }, 1500);
  }

  build() {
    Column() {
      Row() {
        Text(this.lang.length > 0 ? this.lang : 'code')
          .fontSize(11)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.p().mutedForeground)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
        Button(this.copied ? 'Copied' : 'Copy')
          .fontSize(11)
          .fontColor(this.p().mutedForeground)
          .backgroundColor(Color.Transparent)
          .height(24)
          .padding({ left: 6, right: 6 })
          .onClick(() => {
            this.copyCode();
          })
      }
      .width('100%')
      .padding({ left: 12, right: 8, top: 6, bottom: 6 })
      Divider()
        .color(this.p().codeEdge)
      Text() {
        ForEach(this.spans(), (s: HighlightSpan, index: number) => {
          Span(s.text)
            .fontColor(s.color)
        }, (s: HighlightSpan, index: number) => String(index) + ':' + s.color + ':' + s.text)
      }
      .width('100%')
      .fontSize(13)
      .lineHeight(19)
      .fontFamily('monospace')
      .fontColor(this.p().foreground)
      .padding(12)
      .copyOption(CopyOptions.LocalDevice)
    }
    .width('100%')
    .backgroundColor(this.p().codeBlock)
    .border({ width: 1, color: this.p().codeEdge })
    .borderRadius(Theme.codeRadius)
    .clip(true)
    .alignItems(HorizontalAlign.Start)
  }
}

@Component
struct MdTableBlock {
  @Prop markdown: string = '';
  @Prop dark: boolean = false;
  @Prop fontSize: number = 16;
  @Prop textColor: string = '';

  private parsedFor: string = '';
  private parsedTable: MdTable | null = null;
  private parsedWidths: number[] = [];
  private parsedTotal: number = 0;

  private p(): Palette {
    return Theme.palette(this.dark);
  }

  private color(): string {
    return this.textColor.length > 0 ? this.textColor : this.p().foreground;
  }

  private cellFontSize(): number {
    return Math.max(12, this.fontSize - 2);
  }

  private textUnits(text: string): number {
    let units = 0;
    for (let i = 0; i < text.length; i++) {
      const ch = text.charAt(i);
      if (ch === '*' || ch === '`' || ch === '_' || ch === '~') {
        continue;
      }
      units += text.charCodeAt(i) >= 0x2e80 ? 2 : 1;
    }
    return units;
  }

  private columnWidths(t: MdTable): number[] {
    const count = t.headers.length;
    const units: number[] = [];
    for (let c = 0; c < count; c++) {
      units.push(0);
    }
    for (let c = 0; c < count; c++) {
      units[c] = Math.max(units[c], this.textUnits(t.headers[c]));
    }
    for (const row of t.rows) {
      for (let c = 0; c < count && c < row.length; c++) {
        units[c] = Math.max(units[c], this.textUnits(row[c]));
      }
    }
    const widths: number[] = [];
    const charW = this.cellFontSize() * 0.62;
    for (let c = 0; c < count; c++) {
      let w = units[c] * charW + 26;
      if (w < 86) {
        w = 86;
      }
      if (w > 280) {
        w = 280;
      }
      widths.push(w);
    }
    return widths;
  }

  private horizontalAlign(align: string): HorizontalAlign {
    if (align === 'center') {
      return HorizontalAlign.Center;
    }
    if (align === 'right') {
      return HorizontalAlign.End;
    }
    return HorizontalAlign.Start;
  }

  @Builder
  private cell(text: string, width: number, align: string, header: boolean) {
    Column() {
      MdInline({
        text: text,
        dark: this.dark,
        fontSize: this.cellFontSize(),
        textColor: this.color(),
        strong: header,
        flowAlign: align
      })
    }
    .width(width)
    .padding({ left: 10, right: 10, top: 8, bottom: 8 })
    .backgroundColor(header ? this.p().code : Color.Transparent)
    .border({ width: { right: 1, bottom: 1 }, color: this.p().border })
    .alignItems(this.horizontalAlign(align))
  }

  private rowKey(row: string[], index: number): string {
    return String(index) + '|' + row.join('\u0001');
  }

  private syncTable(): MdTable | null {
    if (this.parsedFor === this.markdown) {
      return this.parsedTable;
    }
    this.parsedFor = this.markdown;
    this.parsedTable = parseTable(this.markdown);
    this.parsedWidths = [];
    this.parsedTotal = 0;
    if (this.parsedTable !== null) {
      this.parsedWidths = this.columnWidths(this.parsedTable);
      for (const w of this.parsedWidths) {
        this.parsedTotal += w;
      }
    }
    return this.parsedTable;
  }

  private table(): MdTable {
    return this.syncTable() as MdTable;
  }

  private widthAt(col: number): number {
    return this.parsedWidths.length > col ? this.parsedWidths[col] : 86;
  }

  private totalWidth(): number {
    return this.parsedTotal;
  }

  private dimensions(): string {
    const t = this.syncTable();
    if (t === null) {
      return '';
    }
    return String(t.columnCount()) + ' × ' + String(t.totalRowCount());
  }

  private expand(): void {
    AppModel.shared().openTable(this.markdown);
  }

  build() {
    Column() {
      if (this.syncTable() === null) {
        MdInline({
          text: this.markdown,
          dark: this.dark,
          fontSize: this.fontSize,
          textColor: this.color()
        })
      } else {
        Row() {
          Row() {
            Text('Table')
              .fontSize(11)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().mutedForeground)
            Text(this.dimensions())
              .fontSize(11)
              .fontColor(this.p().mutedForeground)
              .margin({ left: 6 })
          }
          .layoutWeight(1)
          Button('Expand')
            .fontSize(11)
            .fontColor(this.p().mutedForeground)
            .backgroundColor(Color.Transparent)
            .height(24)
            .padding({ left: 6, right: 6 })
            .onClick(() => {
              this.expand();
            })
        }
        .width('100%')
        .height(32)
        .padding({ left: 12, right: 6 })
        .backgroundColor(this.p().codeBlock)
        .border({ width: { bottom: 1 }, color: this.p().codeEdge })
        Scroll() {
          Column() {
            Row() {
              ForEach(this.table().headers, (cellText: string, col: number) => {
                this.cell(cellText, this.widthAt(col), this.table().aligns[col], true)
              }, (cellText: string, col: number) => String(col) + '|' + cellText)
            }
            .width(this.totalWidth())
            .justifyContent(FlexAlign.Start)
            ForEach(this.table().rows, (row: string[], r: number) => {
              Row() {
                ForEach(row, (cellText: string, col: number) => {
                  this.cell(cellText, this.widthAt(col), this.table().aligns[col], false)
                }, (cellText: string, col: number) => String(col) + '|' + cellText)
              }
              .width(this.totalWidth())
              .justifyContent(FlexAlign.Start)
            }, (row: string[], r: number) => this.rowKey(row, r))
          }
          .width(this.totalWidth())
          .alignItems(HorizontalAlign.Start)
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Off)
        .edgeEffect(EdgeEffect.Spring)
        .width('100%')
      }
    }
    .width('100%')
    .backgroundColor(this.p().codeBlock)
    .border({ width: 1, color: this.p().codeEdge })
    .borderRadius(Theme.codeRadius)
    .clip(true)
    .alignItems(HorizontalAlign.Start)
  }
}

@Component
export struct MarkdownText {
  @Prop markdown: string = '';
  @Prop dark: boolean = false;
  @Prop textColor: string = '';
  @Prop fontSize: number = 16;

  private p(): Palette {
    return Theme.palette(this.dark);
  }

  private color(): string {
    return this.textColor.length > 0 ? this.textColor : this.p().foreground;
  }

  build() {
    Column({ space: 10 }) {
      ForEach(parseMarkdown(this.markdown), (b: MdBlock, index: number) => {
        if (b.kind === 'code') {
          MdCodeBlock({
            code: b.text,
            lang: b.lang,
            dark: this.dark,
            textColor: this.color()
          })
        } else if (b.kind === 'table') {
          MdTableBlock({
            markdown: b.text,
            dark: this.dark,
            fontSize: this.fontSize,
            textColor: this.color()
          })
        } else if (b.kind === 'heading') {
          MdRichText({
            markdown: b.text,
            dark: this.dark,
            fontSize: b.level <= 1 ? 24 : (b.level === 2 ? 21 : (b.level === 3 ? 18 : 16)),
            textColor: this.color(),
            strong: true
          })
        } else if (b.kind === 'rule') {
          Divider()
            .color(this.p().border)
            .margin({ top: 4, bottom: 4 })
        } else if (b.kind === 'quote') {
          Column() {
            MdRichText({
              markdown: b.text,
              dark: this.dark,
              fontSize: this.fontSize - 1,
              textColor: this.p().foreground2
            })
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
          .padding({ left: 12, top: 2, bottom: 2 })
          .border({ width: { left: 3 }, color: this.p().primary })
        } else if (b.kind === 'bullet' || b.kind === 'numbered') {
          Row() {
            Text(b.marker)
              .fontSize(this.fontSize)
              .lineHeight(this.fontSize + 7)
              .fontColor(this.p().mutedForeground)
              .width(b.kind === 'numbered' ? 28 : 16)
            Column() {
              MdRichText({
                markdown: b.text,
                dark: this.dark,
                fontSize: this.fontSize,
                textColor: this.color()
              })
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .alignItems(VerticalAlign.Top)
        } else {
          MdRichText({
            markdown: b.text,
            dark: this.dark,
            fontSize: this.fontSize,
            textColor: this.color()
          })
        }
      }, (b: MdBlock, index: number) => String(index) + ':' + b.kind + ':' + b.text)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }
}
