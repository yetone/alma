import { abilityAccessCtrl, common, Permissions } from '@kit.AbilityKit';
import { scanBarcode, scanCore } from '@kit.ScanKit';
import { AppModel } from '../core/AppModel';
import { Palette, Theme } from './Theme';

export async function scanPairingQr(ctx: common.UIAbilityContext): Promise<string> {
  const perms: Permissions[] = ['ohos.permission.CAMERA'];
  const at = abilityAccessCtrl.createAtManager();
  const grant = await at.requestPermissionsFromUser(ctx, perms);
  if (grant.authResults.length === 0 || grant.authResults[0] !== 0) {
    throw new Error('Camera permission is needed to scan the QR code.');
  }
  const options: scanBarcode.ScanOptions = {
    scanTypes: [scanCore.ScanType.QR_CODE],
    enableMultiMode: false,
    enableAlbum: true
  };
  const result: scanBarcode.ScanResult = await scanBarcode.startScanForResult(ctx, options);
  return result.originalValue ?? '';
}

@Component
export struct PairingView {
  private app: AppModel = AppModel.shared();
  private listener: () => void = () => {};
  @State tick: number = 0;
  @State pasted: string = '';
  @State scanning: boolean = false;
  @State localError: string = '';

  aboutToAppear(): void {
    this.listener = () => {
      this.tick = this.app.tick;
    };
    this.app.addListener('pairing-view', this.listener);
  }

  aboutToDisappear(): void {
    this.app.removeListener('pairing-view');
  }

  private p(): Palette {
    const dark = this.tick >= 0 ? this.app.darkTheme() : false;
    return Theme.palette(dark);
  }

  private noticeText(): string {
    const remote = this.tick >= 0 ? this.app.pairingNotice : null;
    if (remote !== null) {
      return remote;
    }
    return this.localError;
  }

  private connect(raw: string): void {
    const text = raw.trim();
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
    this.pasted = '';
  }

  private async scan(): Promise<void> {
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
        this.connect(code);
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

  build() {
    Scroll() {
      Column() {
        Column() {
          Image($r('app.media.icon'))
            .width(88)
            .height(88)
            .borderRadius(22)
            .margin({ bottom: 24 })
          Text('Alma')
            .fontSize(34)
            .fontWeight(FontWeight.Bold)
            .fontColor(this.p().foreground)
          Text('Your computer’s agent, in your pocket.')
            .fontSize(15)
            .fontColor(this.p().mutedForeground)
            .margin({ top: 6 })
            .textAlign(TextAlign.Center)
          Row() {
            Text('Not paired')
              .fontSize(12)
              .fontColor(this.p().mutedForeground)
          }
          .padding({ left: 12, right: 12, top: 6, bottom: 6 })
          .backgroundColor(this.p().secondary)
          .borderRadius(14)
          .margin({ top: 16 })
        }
        .width('100%')
        .alignItems(HorizontalAlign.Center)
        .margin({ top: 64, bottom: 32 })

        if (this.noticeText().length > 0) {
          Column() {
            Text(this.noticeText())
              .fontSize(14)
              .fontColor(this.p().destructive)
              .textAlign(TextAlign.Center)
            Button('Dismiss')
              .fontSize(13)
              .fontColor(this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .height(30)
              .onClick(() => {
                this.localError = '';
                this.app.dismissPairingNotice();
              })
          }
          .width('100%')
          .padding(12)
          .backgroundColor(this.p().card)
          .borderRadius(12)
          .border({ width: 1, color: this.p().border })
          .margin({ bottom: 16 })
        }

        Button(this.scanning ? 'Opening scanner…' : 'Scan QR code')
          .width('100%')
          .height(50)
          .fontSize(16)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.p().primaryForeground)
          .backgroundColor(this.p().primary)
          .borderRadius(14)
          .enabled(!this.scanning)
          .onClick(() => {
            this.scan();
          })

        Column() {
          Text('Or paste a pairing link')
            .fontSize(13)
            .fontColor(this.p().mutedForeground)
            .width('100%')
            .margin({ bottom: 8 })
          TextInput({ text: this.pasted, placeholder: 'alma://connect?...' })
            .width('100%')
            .height(46)
            .fontSize(14)
            .fontColor(this.p().foreground)
            .placeholderColor(this.p().mutedForeground)
            .backgroundColor(this.p().card)
            .borderRadius(12)
            .border({ width: 1, color: this.p().input })
            .onChange((value: string) => {
              this.pasted = value;
            })
          Button('Connect')
            .width('100%')
            .height(46)
            .fontSize(15)
            .fontWeight(FontWeight.Medium)
            .fontColor(this.p().primaryForeground)
            .backgroundColor(this.p().primary)
            .borderRadius(12)
            .margin({ top: 10 })
            .onClick(() => {
              this.connect(this.pasted);
            })
        }
        .width('100%')
        .margin({ top: 20 })

        Text('On your computer, open Alma → Settings → Remote Access, then scan the QR code or copy the pairing link.')
          .fontSize(12)
          .lineHeight(18)
          .fontColor(this.p().mutedForeground)
          .textAlign(TextAlign.Center)
          .margin({ top: 20, bottom: 32 })
      }
      .width('100%')
      .padding({ left: 24, right: 24 })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.p().background)
    .scrollBar(BarState.Off)
  }
}
