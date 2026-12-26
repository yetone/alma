import { common } from '@kit.AbilityKit';
import { AppModel } from '../core/AppModel';
import { Pairing } from '../core/Pairing';
import { scanPairingQr } from './PairingView';
import { formatRelativeTime, Palette, Theme } from './Theme';

const APP_VERSION: string = '0.4.0';

@Component
export struct SettingsView {
  private app: AppModel = AppModel.shared();
  private listener: () => void = () => {};
  @State tick: number = 0;
  @State addLink: string = '';
  @State localError: string = '';
  @State scanning: boolean = false;

  aboutToAppear(): void {
    this.listener = () => {
      this.tick = this.app.tick;
    };
    this.app.addListener('settings-view', this.listener);
  }

  aboutToDisappear(): void {
    this.app.removeListener('settings-view');
  }

  private p(): Palette {
    const dark = this.tick >= 0 ? this.app.darkTheme() : false;
    return Theme.palette(dark);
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
    if (this.localError.length > 0) {
      return this.localError;
    }
    const n = this.app.pairingNotice;
    return n === null ? '' : n;
  }

  private hasPairing(): boolean {
    return this.tick >= 0 && this.app.pairing !== null;
  }

  private pairingList(): Pairing[] {
    if (this.tick < 0) {
      return [];
    }
    return this.app.pairings;
  }

  private statusLabel(): string {
    return this.tick >= 0 ? this.app.status.label() : '';
  }

  private statusDetail(): string {
    return this.tick >= 0 ? this.app.status.detail : '';
  }

  private themeModes(): string[] {
    if (this.tick < 0) {
      return [];
    }
    return ['system', 'light', 'dark'];
  }

  private themeLabel(mode: string): string {
    if (mode === 'light') {
      return 'Light';
    }
    if (mode === 'dark') {
      return 'Dark';
    }
    return 'System';
  }

  private isActive(p: Pairing): boolean {
    return this.tick >= 0 && this.app.pairing !== null && this.app.pairing.id === p.id;
  }

  private transport(e2e: boolean): string {
    return e2e ? 'E2E relay' : 'Direct';
  }

  private activeTransport(): string {
    const p = this.tick >= 0 ? this.app.pairing : null;
    if (p === null) {
      return 'Not paired';
    }
    return this.transport(p.link.e2e);
  }

  private activeTarget(): string {
    const p = this.tick >= 0 ? this.app.pairing : null;
    if (p === null) {
      return '';
    }
    return p.link.target;
  }

  private pairingStatus(p: Pairing): string {
    if (this.isActive(p)) {
      return this.statusLabel();
    }
    return 'Paired ' + formatRelativeTime(p.pairedAt, Date.now());
  }

  private connectAdd(): void {
    const text = this.addLink.trim();
    if (text.length === 0) {
      this.localError = 'Paste an alma://connect link first.';
      return;
    }
    const ok = this.app.openLink(text);
    if (!ok) {
      this.localError = 'That isn’t an Alma pairing link.';
      return;
    }
    this.localError = '';
    this.addLink = '';
    this.app.closeSettings();
  }

  private async scanAdd(): Promise<void> {
    if (this.scanning) {
      return;
    }
    this.localError = '';
    this.scanning = true;
    try {
      const ctx = getContext(this) as common.UIAbilityContext;
      const code = await scanPairingQr(ctx);
      this.scanning = false;
      if (code.trim().length > 0) {
        const ok = this.app.openLink(code);
        if (!ok) {
          this.localError = 'That QR code isn’t an Alma pairing link.';
        } else {
          this.app.closeSettings();
        }
      }
    } catch (e) {
      this.scanning = false;
      const err = e as Error;
      if (err !== null && err.message !== undefined && err.message.length > 0) {
        this.localError = err.message;
      } else {
        this.localError = 'Couldn’t scan a QR code. Paste the pairing link instead.';
      }
    }
  }

  private notificationLabel(): string {
    if (this.tick < 0) {
      return '';
    }
    const v = this.app.notificationsEnabled;
    if (v === true) {
      return 'On';
    }
    if (v === false) {
      return 'Off';
    }
    return 'Checking…';
  }

  private notificationActionLabel(): string {
    if (this.tick < 0) {
      return '';
    }
    if (this.app.notificationsEnabled === true) {
      return 'Manage';
    }
    if (this.app.notificationsEnabled === false && this.app.notificationsAsked()) {
      return 'Open Settings';
    }
    return 'Enable';
  }

  private configureNotifications(): void {
    if (this.tick < 0) {
      return;
    }
    if (this.app.notificationsEnabled === true ||
      (this.app.notificationsEnabled === false && this.app.notificationsAsked())) {
      this.app.openNotificationSettings().catch((e: Error) => {
      });
    } else {
      this.app.requestNotifications().catch((e: Error) => {
      });
    }
  }

  private confirmForget(p: Pairing): void {
    const id = p.id;
    const name = p.title();
    AlertDialog.show({
      title: 'Forget ' + name + '?',
      message: 'This phone will lose its pairing and device key for this computer.',
      primaryButton: {
        value: 'Cancel',
        action: () => {
        }
      },
      secondaryButton: {
        value: 'Forget',
        fontColor: this.p().destructive,
        action: () => {
          this.app.forget(id);
        }
      }
    });
  }

  build() {
    Column() {
      Row() {
        Button('‹')
          .fontSize(24)
          .fontColor(this.p().foreground)
          .backgroundColor(Color.Transparent)
          .width(36)
          .height(38)
          .padding(0)
          .onClick(() => {
            this.app.closeSettings();
          })
        Text('Settings')
          .fontSize(18)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.p().foreground)
          .margin({ left: 4 })
          .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
      .padding({ left: 8, right: 8, top: 10, bottom: 8 })

      Scroll() {
        Column({ space: 18 }) {
          if (this.generalNoticeText().length > 0) {
            Column() {
              Text(this.generalNoticeText())
                .fontSize(13)
                .fontColor(this.p().destructive)
                .width('100%')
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
            .padding(12)
            .backgroundColor(this.p().card)
            .borderRadius(12)
            .border({ width: 1, color: this.p().border })
            .alignItems(HorizontalAlign.Start)
          }

          Column() {
            Text('Connection')
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().mutedForeground)
              .width('100%')
              .margin({ bottom: 8 })
            Row() {
              Column()
                .width(9)
                .height(9)
                .borderRadius(5)
                .backgroundColor(this.app.status.isOnline() ? this.p().statusDone : this.p().statusWaiting)
                .margin({ top: 4, right: 8 })
              Column() {
                Text(this.statusLabel())
                  .fontSize(15)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.p().foreground)
                  .width('100%')
                if (this.statusDetail().length > 0) {
                  Text(this.statusDetail())
                    .fontSize(12)
                    .fontColor(this.p().mutedForeground)
                    .width('100%')
                    .margin({ top: 2 })
                }
                if (this.activeTarget().length > 0) {
                  Text(this.activeTarget())
                    .fontSize(11)
                    .fontColor(this.p().mutedForeground)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                    .width('100%')
                    .margin({ top: 4 })
                }
              }
              .alignItems(HorizontalAlign.Start)
              .layoutWeight(1)
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)
            .margin({ bottom: 10 })
            Row({ space: 8 }) {
              Text(this.activeTransport())
                .fontSize(11)
                .fontColor(this.p().foreground2)
                .padding({ left: 9, right: 9, top: 4, bottom: 4 })
                .backgroundColor(this.p().secondary)
                .borderRadius(12)
              if (this.hasPairing()) {
                Button('Reconnect')
                  .fontSize(13)
                  .fontColor(this.p().foreground)
                  .backgroundColor(this.p().secondary)
                  .height(34)
                  .borderRadius(12)
                  .onClick(() => {
                    this.app.retryConnection();
                  })
              }
            }
            .width('100%')
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.p().card)
          .borderRadius(14)
          .border({ width: 1, color: this.p().border })
          .alignItems(HorizontalAlign.Start)

          Column() {
            Text('Appearance')
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().mutedForeground)
              .width('100%')
              .margin({ bottom: 8 })
            Row({ space: 8 }) {
              ForEach(this.themeModes(), (mode: string) => {
                Button(this.themeLabel(mode))
                  .layoutWeight(1)
                  .height(38)
                  .fontSize(13)
                  .fontColor(this.app.themeMode === mode ? this.p().primaryForeground : this.p().foreground)
                  .backgroundColor(this.app.themeMode === mode ? this.p().primary : this.p().secondary)
                  .borderRadius(12)
                  .onClick(() => {
                    this.app.setThemeMode(mode);
                  })
              }, (mode: string) => mode + '|' + this.app.themeMode)
            }
            .width('100%')
            Text('System follows the phone’s light or dark appearance.')
              .fontSize(11)
              .fontColor(this.p().mutedForeground)
              .width('100%')
              .margin({ top: 8 })
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.p().card)
          .borderRadius(14)
          .border({ width: 1, color: this.p().border })
          .alignItems(HorizontalAlign.Start)

          Column() {
            Text('Notifications')
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().mutedForeground)
              .width('100%')
              .margin({ bottom: 8 })
            Row() {
              Column() {
                Text('Reply notifications')
                  .fontSize(14)
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.p().foreground)
                  .width('100%')
                Text('Alert when a reply finishes while you’re looking at another chat or away from the app.')
                  .fontSize(11)
                  .lineHeight(16)
                  .fontColor(this.p().mutedForeground)
                  .width('100%')
                  .margin({ top: 3 })
              }
              .alignItems(HorizontalAlign.Start)
              .layoutWeight(1)
              Text(this.notificationLabel())
                .fontSize(12)
                .fontColor(this.app.notificationsEnabled === true ? this.p().statusDone : this.p().mutedForeground)
                .margin({ left: 10 })
            }
            .width('100%')
            .alignItems(VerticalAlign.Top)
            Button(this.notificationActionLabel())
              .width('100%')
              .height(38)
              .fontSize(13)
              .fontColor(this.p().foreground)
              .backgroundColor(this.p().secondary)
              .borderRadius(12)
              .margin({ top: 10 })
              .onClick(() => {
                this.configureNotifications();
              })
            Text('Alerts are local to this phone while Alma is running in the background. Notifications when the app is fully closed need the Mac to push through a relay, which isn’t available yet.')
              .fontSize(11)
              .lineHeight(16)
              .fontColor(this.p().mutedForeground)
              .width('100%')
              .margin({ top: 8 })
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.p().card)
          .borderRadius(14)
          .border({ width: 1, color: this.p().border })
          .alignItems(HorizontalAlign.Start)

          Column() {
            Text('Computers')
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().mutedForeground)
              .width('100%')
              .margin({ bottom: 8 })
            if (this.pairingList().length === 0) {
              Text('No computers are paired yet.')
                .fontSize(13)
                .fontColor(this.p().mutedForeground)
                .width('100%')
                .padding({ top: 4, bottom: 4 })
            }
            ForEach(this.pairingList(), (pairing: Pairing) => {
              Column({ space: 8 }) {
                Row() {
                  Column() {
                    Text(pairing.title())
                      .fontSize(15)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.p().foreground)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .width('100%')
                    Text(pairing.link.host)
                      .fontSize(11)
                      .fontColor(this.p().mutedForeground)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .width('100%')
                      .margin({ top: 2 })
                  }
                  .alignItems(HorizontalAlign.Start)
                  .layoutWeight(1)
                  if (this.isActive(pairing)) {
                    Text('Active')
                      .fontSize(11)
                      .fontColor(this.p().statusDone)
                      .padding({ left: 8, right: 8, top: 3, bottom: 3 })
                      .backgroundColor(this.p().secondary)
                      .borderRadius(10)
                      .margin({ left: 8 })
                  }
                }
                .width('100%')
                Row() {
                  Text(this.pairingStatus(pairing) + ' · ' + this.transport(pairing.link.e2e))
                    .fontSize(11)
                    .fontColor(this.p().mutedForeground)
                    .layoutWeight(1)
                  if (!this.isActive(pairing)) {
                    Button('Use')
                      .fontSize(12)
                      .fontColor(this.p().primaryForeground)
                      .backgroundColor(this.p().primary)
                      .height(30)
                      .borderRadius(12)
                      .onClick(() => {
                        this.app.switchTo(pairing.id, true);
                      })
                    Button('Forget')
                      .fontSize(12)
                      .fontColor(this.p().destructive)
                      .backgroundColor(this.p().secondary)
                      .height(30)
                      .borderRadius(12)
                      .margin({ left: 6 })
                      .onClick(() => {
                        this.confirmForget(pairing);
                      })
                  } else {
                    Button('Forget')
                      .fontSize(12)
                      .fontColor(this.p().destructive)
                      .backgroundColor(this.p().secondary)
                      .height(30)
                      .borderRadius(12)
                      .onClick(() => {
                        this.confirmForget(pairing);
                      })
                  }
                }
                .width('100%')
                .alignItems(VerticalAlign.Center)
              }
              .width('100%')
              .padding(12)
              .backgroundColor(this.p().cardSoft)
              .borderRadius(12)
              .margin({ bottom: 6 })
            }, (pairing: Pairing) => pairing.id + '|' + pairing.title() + '|' + pairing.name + '|' + this.isActive(pairing) + '|' + (this.isActive(pairing) ? this.app.status.label() : '') + '|' + pairing.link.host)
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.p().card)
          .borderRadius(14)
          .border({ width: 1, color: this.p().border })
          .alignItems(HorizontalAlign.Start)

          Column() {
            Text('Add a computer')
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().mutedForeground)
              .width('100%')
              .margin({ bottom: 8 })
            Button(this.scanning ? 'Opening scanner…' : 'Scan QR code')
              .width('100%')
              .height(42)
              .fontSize(14)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().primaryForeground)
              .backgroundColor(this.p().primary)
              .borderRadius(12)
              .enabled(!this.scanning)
              .onClick(() => {
                this.scanAdd();
              })
            TextInput({ text: this.addLink, placeholder: 'alma://connect?...' })
              .width('100%')
              .height(42)
              .fontSize(13)
              .fontColor(this.p().foreground)
              .placeholderColor(this.p().mutedForeground)
              .backgroundColor(this.p().cardSoft)
              .borderRadius(12)
              .border({ width: 1, color: this.p().input })
              .margin({ top: 8 })
              .onChange((value: string) => {
                this.addLink = value;
              })
            Button('Connect')
              .width('100%')
              .height(40)
              .fontSize(14)
              .fontColor(this.p().foreground)
              .backgroundColor(this.p().secondary)
              .borderRadius(12)
              .margin({ top: 8 })
              .onClick(() => {
                this.connectAdd();
              })
            if (this.addNoticeText().length > 0) {
              Text(this.addNoticeText())
                .fontSize(12)
                .fontColor(this.p().destructive)
                .width('100%')
                .margin({ top: 8 })
            }
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.p().card)
          .borderRadius(14)
          .border({ width: 1, color: this.p().border })
          .alignItems(HorizontalAlign.Start)

          Column() {
            Text('About')
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().mutedForeground)
              .width('100%')
              .margin({ bottom: 8 })
            Row() {
              Text('Version')
                .fontSize(13)
                .fontColor(this.p().foreground2)
                .layoutWeight(1)
              Text(APP_VERSION + ' (HarmonyOS)')
                .fontSize(13)
                .fontColor(this.p().mutedForeground)
            }
            .width('100%')
            Text('Alma for HarmonyOS NEXT pairs with Alma on your computer. E2E pairings encrypt traffic end to end; the relay only sees ciphertext.')
              .fontSize(11)
              .lineHeight(17)
              .fontColor(this.p().mutedForeground)
              .width('100%')
              .margin({ top: 10 })
          }
          .width('100%')
          .padding(14)
          .backgroundColor(this.p().card)
          .borderRadius(14)
          .border({ width: 1, color: this.p().border })
          .alignItems(HorizontalAlign.Start)
        }
        .width('100%')
        .padding({ left: 16, right: 16, top: 4, bottom: 32 })
      }
      .layoutWeight(1)
      .width('100%')
      .scrollBar(BarState.Off)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.p().background)
  }
}
