import { Palette, Theme } from './Theme';

export class MdSpan {
  text: string = '';
  bold: boolean = false;
  italic: boolean = false;
  code: boolean = false;
  link: boolean = false;

  constructor(text: string, bold: boolean, italic: boolean, code: boolean, link: boolean) {
    this.text = text;
    this.bold = bold;
    this.italic = italic;
    this.code = code;
    this.link = link;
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
      const close = input.indexOf(']', i + 1);
      if (close > i + 1 && input.charAt(close + 1) === '(') {
        const end = input.indexOf(')', close + 2);
        if (end > close + 2) {
          flush();
          out.push(new MdSpan(input.substring(i + 1, close), false, false, false, true));
          i = end + 1;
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

function isBlockStart(line: string): boolean {
  const t = line.trim();
  if (t.length === 0) {
    return true;
  }
  if (t.startsWith('```')) {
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
    if (trimmed.startsWith('```')) {
      const lang = trimmed.substring(3).trim();
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith('```')) {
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
struct MdInline {
  @Prop text: string = '';
  @Prop dark: boolean = false;
  @Prop fontSize: number = 16;
  @Prop textColor: string = '';
  @Prop strong: boolean = false;

  private p(): Palette {
    return Theme.palette(this.dark);
  }

  private color(): string {
    return this.textColor.length > 0 ? this.textColor : this.p().foreground;
  }

  build() {
    Text() {
      ForEach(parseInlineSpans(this.text), (s: MdSpan) => {
        Span(s.text)
          .fontWeight(s.bold || this.strong ? FontWeight.Bold : FontWeight.Normal)
          .fontStyle(s.italic ? FontStyle.Italic : FontStyle.Normal)
          .fontSize(s.code ? this.fontSize - 1 : this.fontSize)
          .fontColor(s.link || s.code ? this.p().primary : this.color())
      }, (s: MdSpan, index: number) => String(index) + ':' + s.text)
    }
    .fontSize(this.fontSize)
    .lineHeight(this.fontSize + 7)
    .fontColor(this.color())
    .copyOption(CopyOptions.LocalDevice)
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
        if (b.kind === 'code' || b.kind === 'table') {
          Column() {
            if (b.kind === 'code' && b.lang.length > 0) {
              Text(b.lang)
                .fontSize(11)
                .fontColor(this.p().mutedForeground)
                .width('100%')
                .margin({ bottom: 6 })
            }
            Text(b.text)
              .fontSize(13)
              .lineHeight(19)
              .fontFamily('monospace')
              .fontColor(this.color())
              .copyOption(CopyOptions.LocalDevice)
              .width('100%')
          }
          .width('100%')
          .padding(12)
          .backgroundColor(this.p().codeBlock)
          .border({ width: 1, color: this.p().codeEdge })
          .borderRadius(Theme.codeRadius)
          .alignItems(HorizontalAlign.Start)
        } else if (b.kind === 'heading') {
          MdInline({
            text: b.text,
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
            MdInline({
              text: b.text,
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
              MdInline({
                text: b.text,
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
          MdInline({
            text: b.text,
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
