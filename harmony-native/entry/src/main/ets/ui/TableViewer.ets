import { display } from '@kit.ArkUI';
import { pasteboard } from '@kit.BasicServicesKit';
import { AppModel } from '../core/AppModel';
import { MdInline, MdTable, parseTable } from './MarkdownText';
import { Palette, Theme } from './Theme';

@Component
export struct TableViewer {
  @Prop @Watch('onMarkdownChanged') markdown: string = '';
  @Prop dark: boolean = false;
  @State boxWidth: number = 360;
  @State copied: boolean = false;
  @State parsedTick: number = 0;
  private parsed: MdTable | null = null;
  private widthsCache: number[] = [];
  private widthsBox: number = -1;
  private widthsTable: MdTable | null = null;
  private timer: number = -1;
  private app: AppModel = AppModel.shared();

  aboutToAppear(): void {
    try {
      const width = display.getDefaultDisplaySync().width;
      if (width > 0) {
        this.boxWidth = this.getUIContext().px2vp(width);
      }
    } catch (e) {
    }
    this.reparse();
  }

  aboutToDisappear(): void {
    if (this.timer >= 0) {
      clearTimeout(this.timer);
      this.timer = -1;
    }
  }

  onMarkdownChanged(): void {
    this.reparse();
  }

  private reparse(): void {
    this.parsed = parseTable(this.markdown);
    this.widthsCache = [];
    this.widthsBox = -1;
    this.widthsTable = null;
    this.copied = false;
    this.parsedTick = this.parsedTick + 1;
  }

  private p(): Palette {
    return Theme.palette(this.dark);
  }

  private table(): MdTable | null {
    return this.parsedTick >= 0 ? this.parsed : null;
  }

  private textUnits(text: string): number {
    const plain = MdTable.plainInline(text);
    let units = 0;
    for (let i = 0; i < plain.length; i++) {
      units += plain.charCodeAt(i) >= 0x2e80 ? 2 : 1;
    }
    return units;
  }

  private widths(t: MdTable): number[] {
    const box = this.boxWidth > 0 ? this.boxWidth : 360;
    if (this.widthsTable === t && this.widthsBox === box) {
      return this.widthsCache;
    }
    const count = t.columnCount();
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
    const out: number[] = [];
    let total = 0;
    for (let c = 0; c < count; c++) {
      let w = units[c] * 7.4 + 28;
      if (w < 96) {
        w = 96;
      }
      if (w > 300) {
        w = 300;
      }
      out.push(w);
      total += w;
    }
    if (count > 0 && total < box) {
      const extra = (box - total) / count;
      for (let c = 0; c < count; c++) {
        out[c] = out[c] + extra;
      }
    }
    this.widthsCache = out;
    this.widthsBox = box;
    this.widthsTable = t;
    return out;
  }

  private widthAt(t: MdTable, col: number): number {
    const ws = this.widths(t);
    return col >= 0 && col < ws.length ? ws[col] : 96;
  }

  private totalWidth(t: MdTable): number {
    const ws = this.widths(t);
    let total = 0;
    for (const w of ws) {
      total += w;
    }
    return total;
  }

  private alignAt(t: MdTable, col: number): string {
    if (col < 0 || col >= t.aligns.length) {
      return 'left';
    }
    const a = t.aligns[col];
    if (a === 'center' || a === 'right') {
      return a;
    }
    return 'left';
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

  private copyText(text: string): void {
    try {
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, text);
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

  private copyMenu(): MenuElement[] {
    const items: MenuElement[] = [];
    const markdown = this.markdown.trim();
    items.push({
      value: 'Copy Markdown',
      action: () => {
        this.copyText(markdown);
      }
    });
    const t = this.table();
    if (t !== null) {
      items.push({
        value: 'Copy TSV',
        action: () => {
          this.copyText(t.tsv());
        }
      });
    }
    return items;
  }

  private rowKey(row: string[], index: number): string {
    return String(index) + '|' + this.widthKey() + '|' + row.join('\u0001');
  }

  private widthKey(): string {
    return String(Math.round(this.boxWidth * 10));
  }

  @Builder
  private cell(text: string, width: number, align: string, header: boolean) {
    Column() {
      MdInline({
        text: text,
        dark: this.dark,
        fontSize: 14,
        textColor: this.p().foreground,
        strong: header,
        flowAlign: align
      })
    }
    .width(width)
    .padding({ left: 12, right: 12, top: 9, bottom: 9 })
    .backgroundColor(header ? this.p().code : Color.Transparent)
    .border({ width: { right: 1, bottom: 1 }, color: this.p().border })
    .alignItems(this.horizontalAlign(align))
  }

  build() {
    Column() {
      Row() {
        Text('Table')
          .fontSize(16)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.p().foreground)
        if (this.table() !== null) {
          Text(String((this.table() as MdTable).columnCount()) + ' × ' +
            String((this.table() as MdTable).totalRowCount()))
            .fontSize(12)
            .fontColor(this.p().mutedForeground)
            .margin({ left: 8 })
        }
        Row() {
        }
        .layoutWeight(1)
        Button(this.copied ? 'Copied' : 'Copy')
          .fontSize(13)
          .fontColor(this.p().foreground)
          .backgroundColor(this.p().code)
          .height(32)
          .borderRadius(16)
          .padding({ left: 12, right: 12 })
          .bindMenu(this.copyMenu())
        Button('×')
          .fontSize(22)
          .fontColor(this.p().foreground)
          .backgroundColor(this.p().code)
          .width(32)
          .height(32)
          .borderRadius(16)
          .padding(0)
          .margin({ left: 8 })
          .onClick(() => {
            this.app.closeTable();
          })
      }
      .width('100%')
      .padding({ left: 16, right: 12, top: 8, bottom: 8 })
      .alignItems(VerticalAlign.Center)
      Divider()
        .color(this.p().border)

      if (this.table() === null || (this.table() as MdTable).columnCount() === 0) {
        Column() {
          Text('This table has no rows to show.')
            .fontSize(14)
            .fontColor(this.p().mutedForeground)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
      } else {
        Scroll() {
          Column() {
            Row() {
              ForEach((this.table() as MdTable).headers, (cellText: string, col: number) => {
                this.cell(cellText, this.widthAt(this.table() as MdTable, col),
                  this.alignAt(this.table() as MdTable, col), true)
              }, (cellText: string, col: number) => 'h:' + String(col) + ':' + this.widthKey() + ':' + cellText)
            }
            .width(this.totalWidth(this.table() as MdTable))
            .alignItems(VerticalAlign.Top)

            List() {
              ForEach((this.table() as MdTable).rows, (row: string[], r: number) => {
                ListItem() {
                  Row() {
                    ForEach(row, (cellText: string, col: number) => {
                      this.cell(cellText, this.widthAt(this.table() as MdTable, col),
                        this.alignAt(this.table() as MdTable, col), false)
                    }, (cellText: string, col: number) => String(col) + ':' + cellText)
                  }
                  .width(this.totalWidth(this.table() as MdTable))
                  .alignItems(VerticalAlign.Top)
                  .backgroundColor(r % 2 === 1 ? this.p().codeBlock : this.p().background)
                }
              }, (row: string[], r: number) => this.rowKey(row, r))
            }
            .width(this.totalWidth(this.table() as MdTable))
            .layoutWeight(1)
            .scrollBar(BarState.Auto)
            .edgeEffect(EdgeEffect.Spring)
          }
          .width(this.totalWidth(this.table() as MdTable))
          .height('100%')
          .alignItems(HorizontalAlign.Start)
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Auto)
        .edgeEffect(EdgeEffect.Spring)
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.TopStart)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.p().background)
    .onAreaChange((_oldValue: Area, newValue: Area) => {
      const w = Number(newValue.width);
      if (w > 0 && Math.abs(w - this.boxWidth) > 0.5) {
        this.boxWidth = w;
      }
    })
  }
}
