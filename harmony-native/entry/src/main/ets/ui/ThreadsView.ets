import { common } from '@kit.AbilityKit';
import { AppModel } from '../core/AppModel';
import { ChatThread } from '../core/Models';
import { scanPairingQr } from './PairingView';
import { formatRelativeTime, Palette, Theme } from './Theme';

@Component
export struct ThreadsView {
  private app: AppModel = AppModel.shared();
  private listener: () => void = () => {};
  @State tick: number = 0;
  @State query: string = '';
  @State menuId: string | null = null;
  @State renameText: string = '';
  @State macSheet: boolean = false;
  @State addLink: string = '';
  @State addError: string = '';
  @State scanning: boolean = false;

  aboutToAppear(): void {
    this.listener = () => {
      this.tick = this.app.tick;
      if (this.menuId !== null && this.menuThread() === null) {
        this.menuId = null;
      }
    };
    this.app.addListener('threads-view', this.listener);
  }

  aboutToDisappear(): void {
    this.app.removeListener('threads-view');
  }

  private p(): Palette {
    const dark = this.tick >= 0 ? this.app.darkTheme() : false;
    return Theme.palette(dark);
  }

  private now(): number {
    return Date.now();
  }

  private visibleThreads(): ChatThread[] {
    if (this.tick < 0) {
      return [];
    }
    const q = this.query.trim().toLowerCase();
    if (q.length === 0) {
      return this.app.threads;
    }
    const out: ChatThread[] = [];
    for (const t of this.app.threads) {
      const title = t.displayTitle().toLowerCase();
      const model = (t.model ?? '').toLowerCase();
      if (title.includes(q) || model.includes(q)) {
        out.push(t);
      }
    }
    return out;
  }

  private isOffline(): boolean {
    return this.tick >= 0 && !this.app.status.isOnline();
  }

  private loadingThreads(): boolean {
    return this.tick >= 0 && !this.app.threadsLoaded && this.app.threads.length === 0;
  }

  private statusLabel(): string {
    return this.tick >= 0 ? this.app.status.label() : '';
  }

  private statusDetail(): string {
    return this.tick >= 0 ? this.app.status.detail : '';
  }

  private deviceName(): string {
    const p = this.tick >= 0 ? this.app.pairing : null;
    return p !== null ? p.title() : 'Alma';
  }

  private pairingNoticeText(): string {
    if (this.tick < 0) {
      return '';
    }
    const n = this.app.pairingNotice;
    return n === null ? '' : n;
  }

  private generalNoticeText(): string {
    if (this.tick < 0) {
      return '';
    }
    const n = this.app.generalNotice;
    return n === null ? '' : n;
  }

  private addNoticeText(): string {
    if (this.tick < 0) {
      return '';
    }
    if (this.addError.length > 0) {
      return this.addError;
    }
    const n = this.app.pairingNotice;
    return n === null ? '' : n;
  }

  private menuThread(): ChatThread | null {
    if (this.tick < 0) {
      return null;
    }
    const id = this.menuId;
    if (id === null) {
      return null;
    }
    for (const t of this.app.threads) {
      if (t.id === id) {
        return t;
      }
    }
    return null;
  }

  private menuTitle(): string {
    const t = this.menuThread();
    return t === null ? 'Chat' : t.displayTitle();
  }

  private menuIsFavorite(): boolean {
    const t = this.menuThread();
    return t !== null && t.isFavorited;
  }

  private pairingRows(): PairingRow[] {
    const out: PairingRow[] = [];
    if (this.tick < 0) {
      return out;
    }
    for (const p of this.app.pairings) {
      const row = new PairingRow();
      row.id = p.id;
      row.name = p.title();
      row.host = p.link.host;
      row.e2e = p.link.e2e;
      row.active = this.app.pairing !== null && this.app.pairing.id === p.id;
      out.push(row);
    }
    return out;
  }

  private openMenu(t: ChatThread): void {
    this.menuId = t.id;
    this.renameText = t.displayTitle();
  }

  private closeMenu(): void {
    this.menuId = null;
  }

  private saveRename(): void {
    const id = this.menuId;
    const title = this.renameText.trim();
    if (id === null || title.length === 0) {
      return;
    }
    this.menuId = null;
    this.app.renameThread(id, title).catch((e: Error) => {
    });
  }

  private toggleFavorite(id: string): void {
    const t = this.menuThread();
    if (t === null) {
      return;
    }
    this.app.toggleFavorite(t).catch((e: Error) => {
    });
  }

  private confirmDelete(t: ChatThread): void {
    this.menuId = null;
    AlertDialog.show({
      title: 'Delete chat?',
      message: '“' + t.displayTitle() + '” will be deleted on your computer too.',
      primaryButton: {
        value: 'Cancel',
        action: () => {
        }
      },
      secondaryButton: {
        value: 'Delete',
        fontColor: this.p().destructive,
        action: () => {
          this.app.deleteThread(t.id).catch((e: Error) => {
          });
        }
      }
    });
  }

  private threadSubtitle(t: ChatThread): string {
    if (this.tick < 0) {
      return '';
    }
    const parts: string[] = [];
    if (this.app.isThreadWorking(t)) {
      parts.push('Working…');
    }
    if (t.model !== null && t.model.length > 0) {
      parts.push(t.model.includes(':') ? t.model.substring(t.model.indexOf(':') + 1) : t.model);
    }
    if (t.workspaceId !== null) {
      for (const w of this.app.workspaces) {
        if (w.id === t.workspaceId) {
          parts.push(w.displayName());
          break;
        }
      }
    }
    return parts.join(' · ');
  }

  private threadKey(t: ChatThread): string {
    return t.id + '|' + t.title + '|' + String(t.updatedAt) + '|' + (t.isGenerating ? '1' : '0') + '|' +
      (t.isFavorited ? '1' : '0') + '|' + (t.model ?? '') + '|' + (t.workspaceId ?? '');
  }

  private connectAdd(): void {
    const text = this.addLink.trim();
    if (text.length === 0) {
      this.addError = 'Paste an alma://connect link first.';
      return;
    }
    const ok = this.app.openLink(text);
    if (!ok) {
      this.addError = 'That isn’t an Alma pairing link.';
      return;
    }
    this.addLink = '';
    this.addError = '';
    this.macSheet = false;
  }

  private async scanAdd(): Promise<void> {
    if (this.scanning) {
      return;
    }
    this.addError = '';
    this.scanning = true;
    try {
      const ctx = getContext(this) as common.UIAbilityContext;
      const code = await scanPairingQr(ctx);
      this.scanning = false;
      if (code.trim().length > 0) {
        this.addLink = code.trim();
        this.connectAdd();
      }
    } catch (e) {
      this.scanning = false;
      const err = e as Error;
      this.addError = err !== null && err.message !== undefined && err.message.length > 0
        ? err.message
        : 'Couldn’t scan a QR code.';
    }
  }

  private statusColor(): string {
    if (this.tick < 0) {
      return this.p().statusFailed;
    }
    const k = this.app.status.kind;
    if (k === 'online') {
      return this.p().statusDone;
    }
    if (k === 'connecting') {
      return this.p().statusWaiting;
    }
    return this.p().statusFailed;
  }

  build() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column() {
        Row() {
          Column() {
            Text('Chats')
              .fontSize(28)
              .fontWeight(FontWeight.Bold)
              .fontColor(this.p().foreground)
            Row() {
              Column()
                .width(7)
                .height(7)
                .borderRadius(4)
                .backgroundColor(this.statusColor())
                .margin({ right: 6 })
              Text(this.deviceName())
                .fontSize(13)
                .fontColor(this.p().mutedForeground)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .margin({ top: 4 })
            .onClick(() => {
              this.macSheet = true;
              this.addError = '';
            })
          }
          .alignItems(HorizontalAlign.Start)
          .layoutWeight(1)

          Button('Devices')
            .fontSize(13)
            .fontColor(this.p().foreground)
            .backgroundColor(this.p().secondary)
            .borderRadius(14)
            .height(34)
            .margin({ right: 8 })
            .onClick(() => {
              this.macSheet = true;
              this.addError = '';
            })
          Button('Settings')
            .fontSize(13)
            .fontColor(this.p().foreground)
            .backgroundColor(this.p().secondary)
            .borderRadius(14)
            .height(34)
            .onClick(() => {
              this.app.openSettings();
            })
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
        .padding({ left: 16, right: 16, top: 16, bottom: 8 })

        if (this.isOffline()) {
          Row() {
            Column() {
              Text(this.statusLabel())
                .fontSize(13)
                .fontColor(this.p().foreground)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
              if (this.statusDetail().length > 0 && this.statusDetail() !== this.statusLabel()) {
                Text(this.statusDetail())
                  .fontSize(11)
                  .fontColor(this.p().mutedForeground)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }
            }
            .alignItems(HorizontalAlign.Start)
            .layoutWeight(1)
            Button('Retry')
              .fontSize(12)
              .fontColor(this.p().foreground)
              .backgroundColor(this.p().secondary)
              .height(30)
              .borderRadius(12)
              .onClick(() => {
                this.app.retryConnection();
              })
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 10, bottom: 10 })
          .backgroundColor(this.p().card)
          .border({ width: { top: 1, bottom: 1 }, color: this.p().border })
          .margin({ bottom: 8 })
        }

        if (this.pairingNoticeText().length > 0) {
          Row() {
            Text(this.pairingNoticeText())
              .fontSize(13)
              .fontColor(this.p().destructive)
              .layoutWeight(1)
            Button('Dismiss')
              .fontSize(12)
              .fontColor(this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .height(28)
              .onClick(() => {
                this.app.dismissPairingNotice();
              })
          }
          .width('100%')
          .padding({ left: 16, right: 12, top: 8, bottom: 8 })
          .backgroundColor(this.p().card)
        }

        if (this.generalNoticeText().length > 0) {
          Row() {
            Text(this.generalNoticeText())
              .fontSize(13)
              .fontColor(this.p().destructive)
              .layoutWeight(1)
            Button('Dismiss')
              .fontSize(12)
              .fontColor(this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .height(28)
              .onClick(() => {
                this.app.dismissGeneralNotice();
              })
          }
          .width('100%')
          .padding({ left: 16, right: 12, top: 8, bottom: 8 })
          .backgroundColor(this.p().card)
        }

        Row() {
          TextInput({ text: this.query, placeholder: 'Search chats' })
            .width('100%')
            .height(40)
            .fontSize(14)
            .fontColor(this.p().foreground)
            .placeholderColor(this.p().mutedForeground)
            .backgroundColor(this.p().secondary)
            .borderRadius(12)
            .onChange((value: string) => {
              this.query = value;
            })
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 4, bottom: 8 })

        if (this.loadingThreads()) {
          Column() {
            LoadingProgress()
              .width(32)
              .height(32)
              .color(this.p().mutedForeground)
            Text('Loading chats…')
              .fontSize(13)
              .fontColor(this.p().mutedForeground)
              .margin({ top: 10 })
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else if (this.visibleThreads().length === 0) {
          Column() {
            Text(this.query.trim().length > 0 ? 'No chats match your search.' : 'No chats yet')
              .fontSize(15)
              .fontColor(this.p().mutedForeground)
              .margin({ bottom: 12 })
            if (this.query.trim().length === 0) {
              Button('Start a new chat')
                .fontSize(14)
                .fontColor(this.p().primaryForeground)
                .backgroundColor(this.p().primary)
                .height(40)
                .borderRadius(14)
                .onClick(() => {
                  this.app.openNewChat(null, false);
                })
            }
          }
          .width('100%')
          .layoutWeight(1)
          .justifyContent(FlexAlign.Center)
        } else {
          List({ space: 2 }) {
            ForEach(this.visibleThreads(), (t: ChatThread) => {
              ListItem() {
                Row() {
                  Column() {
                    Row() {
                      if (t.isFavorited) {
                        Text('★')
                          .fontSize(12)
                          .fontColor(this.p().statusWaiting)
                          .margin({ right: 4 })
                      }
                      Text(t.displayTitle())
                        .fontSize(16)
                        .fontWeight(FontWeight.Medium)
                        .fontColor(this.p().foreground)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .layoutWeight(1)
                    }
                    .width('100%')
                    if (this.threadSubtitle(t).length > 0) {
                      Text(this.threadSubtitle(t))
                        .fontSize(12)
                        .fontColor(this.app.isThreadWorking(t) ? this.p().statusDone : this.p().mutedForeground)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                        .margin({ top: 3 })
                        .width('100%')
                    }
                  }
                  .alignItems(HorizontalAlign.Start)
                  .layoutWeight(1)
                  .padding({ top: 10, bottom: 10, left: 16 })
                  .onClick(() => {
                    this.app.openThread(t.id);
                  })

                  Text(formatRelativeTime(t.updatedAt, this.now()))
                    .fontSize(11)
                    .fontColor(this.p().mutedForeground)
                    .margin({ left: 8 })
                  Button('⋯')
                    .fontSize(16)
                    .fontColor(this.p().mutedForeground)
                    .backgroundColor(Color.Transparent)
                    .width(38)
                    .height(38)
                    .margin({ left: 2, right: 6 })
                    .onClick(() => {
                      this.openMenu(t);
                    })
                }
                .width('100%')
                .alignItems(VerticalAlign.Center)
                .backgroundColor(this.p().background)
              }
            }, (t: ChatThread) => this.threadKey(t))
          }
          .width('100%')
          .layoutWeight(1)
          .divider({ strokeWidth: 1, color: this.p().line2, startMargin: 16, endMargin: 16 })
          .scrollBar(BarState.Off)
        }

        if (this.visibleThreads().length > 0) {
          Row() {
            Button('+ New chat')
              .fontSize(15)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().primaryForeground)
              .backgroundColor(this.p().primary)
              .height(46)
              .borderRadius(14)
              .layoutWeight(1)
              .onClick(() => {
                this.app.openNewChat(null, false);
              })
          }
          .width('100%')
          .padding({ left: 16, right: 16, top: 8, bottom: 16 })
          .backgroundColor(this.p().background)
        }
      }
      .width('100%')
      .height('100%')
      .backgroundColor(this.p().background)

      if (this.menuId !== null) {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor(this.p().overlay)
          .onClick(() => {
            this.closeMenu();
          })
        Column() {
          Text(this.menuTitle())
            .fontSize(17)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.p().foreground)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')
            .margin({ bottom: 12 })
          TextInput({ text: this.renameText, placeholder: 'Chat title' })
            .width('100%')
            .height(44)
            .fontSize(14)
            .fontColor(this.p().foreground)
            .placeholderColor(this.p().mutedForeground)
            .backgroundColor(this.p().card)
            .borderRadius(12)
            .border({ width: 1, color: this.p().input })
            .onChange((value: string) => {
              this.renameText = value;
            })
          Button('Rename')
            .width('100%')
            .height(42)
            .fontSize(14)
            .fontColor(this.p().primaryForeground)
            .backgroundColor(this.p().primary)
            .borderRadius(12)
            .margin({ top: 10 })
            .onClick(() => {
              this.saveRename();
            })
          Button(this.menuIsFavorite() ? 'Remove from favorites' : 'Add to favorites')
            .width('100%')
            .height(42)
            .fontSize(14)
            .fontColor(this.p().foreground)
            .backgroundColor(this.p().secondary)
            .borderRadius(12)
            .margin({ top: 8 })
            .onClick(() => {
              const id = this.menuId;
              if (id !== null) {
                this.toggleFavorite(id);
              }
            })
          Button('Delete chat')
            .width('100%')
            .height(42)
            .fontSize(14)
            .fontColor(this.p().destructive)
            .backgroundColor(this.p().secondary)
            .borderRadius(12)
            .margin({ top: 8 })
            .onClick(() => {
              const t = this.menuThread();
              if (t !== null) {
                this.confirmDelete(t);
              }
            })
          Button('Cancel')
            .width('100%')
            .height(40)
            .fontSize(14)
            .fontColor(this.p().mutedForeground)
            .backgroundColor(Color.Transparent)
            .margin({ top: 4 })
            .onClick(() => {
              this.closeMenu();
            })
        }
        .width('100%')
        .padding({ left: 18, right: 18, top: 18, bottom: 24 })
        .backgroundColor(this.p().popover)
        .borderRadius({ topLeft: 22, topRight: 22 })
        .border({ width: { top: 1 }, color: this.p().border })
      }

      if (this.macSheet) {
        Column()
          .width('100%')
          .height('100%')
          .backgroundColor(this.p().overlay)
          .onClick(() => {
            this.macSheet = false;
          })
        Column() {
          Row() {
            Text('Computers')
              .fontSize(18)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().foreground)
              .layoutWeight(1)
            Button('Close')
              .fontSize(13)
              .fontColor(this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .height(30)
              .onClick(() => {
                this.macSheet = false;
              })
          }
          .width('100%')
          .margin({ bottom: 8 })

          ForEach(this.pairingRows(), (pair: PairingRow) => {
            Row() {
              Column() {
                Text(pair.name)
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.p().foreground)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .width('100%')
                Text((pair.e2e ? 'Encrypted relay · ' : 'Direct · ') + pair.host)
                  .fontSize(11)
                  .fontColor(this.p().mutedForeground)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .width('100%')
                  .margin({ top: 2 })
              }
              .alignItems(HorizontalAlign.Start)
              .layoutWeight(1)
              .onClick(() => {
                this.macSheet = false;
                this.app.switchTo(pair.id, false);
              })
              if (pair.active) {
                Text('Active')
                  .fontSize(11)
                  .fontColor(this.p().statusDone)
                  .margin({ left: 8 })
              }
            }
            .width('100%')
            .padding({ top: 10, bottom: 10, left: 12, right: 12 })
            .backgroundColor(pair.active ? this.p().secondary : this.p().card)
            .borderRadius(12)
            .margin({ bottom: 6 })
            .onClick(() => {
              this.macSheet = false;
              this.app.switchTo(pair.id, false);
            })
          }, (pair: PairingRow) => pair.id + '|' + pair.name + '|' + (pair.active ? '1' : '0'))

          Divider()
            .color(this.p().border)
            .margin({ top: 8, bottom: 12 })

          Text('Add a computer')
            .fontSize(13)
            .fontColor(this.p().mutedForeground)
            .width('100%')
            .margin({ bottom: 8 })
          TextInput({ text: this.addLink, placeholder: 'alma://connect?...' })
            .width('100%')
            .height(44)
            .fontSize(13)
            .fontColor(this.p().foreground)
            .placeholderColor(this.p().mutedForeground)
            .backgroundColor(this.p().card)
            .borderRadius(12)
            .border({ width: 1, color: this.p().input })
            .onChange((value: string) => {
              this.addLink = value;
            })
          if (this.addNoticeText().length > 0) {
            Text(this.addNoticeText())
              .fontSize(12)
              .fontColor(this.p().destructive)
              .width('100%')
              .margin({ top: 6 })
          }
          Row() {
            Button(this.scanning ? 'Opening…' : 'Scan QR')
              .fontSize(14)
              .fontColor(this.p().foreground)
              .backgroundColor(this.p().secondary)
              .height(42)
              .borderRadius(12)
              .layoutWeight(1)
              .enabled(!this.scanning)
              .onClick(() => {
                this.scanAdd();
              })
            Button('Connect')
              .fontSize(14)
              .fontColor(this.p().primaryForeground)
              .backgroundColor(this.p().primary)
              .height(42)
              .borderRadius(12)
              .layoutWeight(1)
              .margin({ left: 8 })
              .onClick(() => {
                this.connectAdd();
              })
          }
          .width('100%')
          .margin({ top: 10, bottom: 8 })
        }
        .width('100%')
        .padding({ left: 18, right: 18, top: 18, bottom: 24 })
        .backgroundColor(this.p().popover)
        .borderRadius({ topLeft: 22, topRight: 22 })
        .border({ width: { top: 1 }, color: this.p().border })
        .constraintSize({ maxHeight: '82%' })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.p().background)
  }
}

export class PairingRow {
  id: string = '';
  name: string = '';
  host: string = '';
  e2e: boolean = false;
  active: boolean = false;
}
