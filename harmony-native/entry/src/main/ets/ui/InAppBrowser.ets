import { OpenLinkOptions } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { webview } from '@kit.ArkWeb';
import { AppModel } from '../core/AppModel';
import { Store } from '../core/Store';
import { Palette, Theme } from './Theme';

@Component
export struct InAppBrowser {
  @Prop @Watch('onUrlChanged') url: string = '';
  @Prop dark: boolean = false;
  @State progress: number = 0;
  @State loading: boolean = true;
  @State failed: boolean = false;
  @State errorText: string = '';
  @State canBack: boolean = false;
  @State canForward: boolean = false;
  @State copied: boolean = false;
  @State currentUrl: string = '';
  private controller: webview.WebviewController = new webview.WebviewController();
  private app: AppModel = AppModel.shared();
  private timer: number = -1;
  private attached: boolean = false;

  aboutToAppear(): void {
    this.currentUrl = this.url;
  }

  aboutToDisappear(): void {
    if (this.timer >= 0) {
      clearTimeout(this.timer);
      this.timer = -1;
    }
  }

  onUrlChanged(): void {
    this.currentUrl = this.url;
    this.failed = false;
    this.loading = true;
    this.progress = 0;
    this.errorText = '';
    this.canBack = false;
    this.canForward = false;
  }

  private p(): Palette {
    return Theme.palette(this.dark);
  }

  private pageUrl(): string {
    return this.currentUrl.length > 0 ? this.currentUrl : this.url;
  }

  private isWebScheme(target: string): boolean {
    const lower = target.trim().toLowerCase();
    return lower.length === 0 || lower.startsWith('http://') || lower.startsWith('https://') ||
      lower.startsWith('about:') || lower.startsWith('data:') || lower.startsWith('blob:') ||
      lower.startsWith('file://') || lower.startsWith('javascript:');
  }

  private openWithSystem(target: string): void {
    const ctx = Store.context;
    if (ctx === null || target.length === 0) {
      return;
    }
    try {
      const opts: OpenLinkOptions = { appLinkingOnly: false };
      ctx.openLink(target, opts).catch((e: Error) => {
      });
    } catch (e) {
    }
  }

  private syncNav(): void {
    if (!this.attached) {
      return;
    }
    try {
      this.canBack = this.controller.accessBackward();
      this.canForward = this.controller.accessForward();
      const live = this.controller.getUrl();
      if (live.length > 0 && live !== this.currentUrl) {
        this.currentUrl = live;
      }
    } catch (e) {
    }
  }

  private goBack(): void {
    try {
      this.controller.backward();
    } catch (e) {
    }
    this.syncNav();
  }

  private goForward(): void {
    try {
      this.controller.forward();
    } catch (e) {
    }
    this.syncNav();
  }

  private reload(): void {
    this.failed = false;
    this.loading = true;
    this.progress = 0;
    this.errorText = '';
    try {
      this.controller.refresh();
    } catch (e) {
    }
  }

  private retry(): void {
    this.failed = false;
    this.loading = true;
    this.progress = 0;
    this.errorText = '';
    try {
      this.controller.loadUrl(this.pageUrl());
    } catch (e) {
    }
  }

  private copyLink(): void {
    const target = this.pageUrl();
    try {
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, target);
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

  private moreMenu(): MenuElement[] {
    const items: MenuElement[] = [];
    items.push({
      value: 'Reload',
      action: () => {
        this.reload();
      }
    });
    items.push({
      value: 'Copy Link',
      action: () => {
        this.copyLink();
      }
    });
    items.push({
      value: 'Open in Browser',
      action: () => {
        this.openWithSystem(this.pageUrl());
      }
    });
    return items;
  }

  build() {
    Stack({ alignContent: Alignment.Bottom }) {
      Stack({ alignContent: Alignment.Top }) {
        Web({ src: this.url, controller: this.controller })
          .width('100%')
          .height('100%')
          .backgroundColor(this.p().background)
          .javaScriptAccess(true)
          .domStorageAccess(true)
          .onControllerAttached(() => {
            this.attached = true;
            this.syncNav();
          })
          .onPageBegin((event: OnPageBeginEvent) => {
            this.loading = true;
            this.failed = false;
            this.errorText = '';
            this.progress = 0;
            if (event.url.length > 0) {
              this.currentUrl = event.url;
            }
            this.syncNav();
          })
          .onPageEnd((event: OnPageEndEvent) => {
            this.loading = false;
            this.progress = 100;
            if (event.url.length > 0) {
              this.currentUrl = event.url;
            }
            this.syncNav();
          })
          .onProgressChange((event: OnProgressChangeEvent) => {
            this.progress = event.newProgress;
          })
          .onErrorReceive((event: OnErrorReceiveEvent) => {
            if (event.request.isMainFrame()) {
              this.failed = true;
              this.loading = false;
              this.errorText = event.error.getErrorInfo();
            }
          })
          .onLoadIntercept((event: OnLoadInterceptEvent) => {
            const target = event.data.getRequestUrl();
            if (this.isWebScheme(target)) {
              return false;
            }
            this.openWithSystem(target);
            return true;
          })

        if (this.loading && this.progress < 100) {
          Row() {
            Row()
              .width(this.progress + '%')
              .height(2)
              .backgroundColor(this.p().foreground)
          }
          .width('100%')
          .height(2)
          .backgroundColor(this.p().border)
          .hitTestBehavior(HitTestMode.None)
        }

        if (this.failed) {
          Column() {
            Text('Couldn\'t load this page')
              .fontSize(17)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().foreground)
            if (this.errorText.length > 0) {
              Text(this.errorText)
                .fontSize(13)
                .fontColor(this.p().mutedForeground)
                .textAlign(TextAlign.Center)
                .margin({ top: 8 })
                .maxLines(3)
            }
            Row() {
              Button('Retry')
                .fontSize(14)
                .fontColor(this.p().primaryForeground)
                .backgroundColor(this.p().primary)
                .height(36)
                .borderRadius(18)
                .padding({ left: 18, right: 18 })
                .onClick(() => {
                  this.retry();
                })
              Button('Open in Browser')
                .fontSize(14)
                .fontColor(this.p().foreground)
                .backgroundColor(this.p().code)
                .height(36)
                .borderRadius(18)
                .padding({ left: 18, right: 18 })
                .margin({ left: 10 })
                .onClick(() => {
                  this.openWithSystem(this.pageUrl());
                })
            }
            .margin({ top: 18 })
          }
          .width('100%')
          .height('100%')
          .padding({ left: 32, right: 32, top: 48, bottom: 100 })
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.p().background)
        }
      }
      .width('100%')
      .height('100%')

      Row() {
        Button('×')
          .fontSize(22)
          .fontColor(this.p().foreground)
          .backgroundColor(this.p().background)
          .width(44)
          .height(44)
          .borderRadius(22)
          .padding(0)
          .border({ width: 1, color: this.p().border })
          .shadow({ radius: 12, color: '#33000000', offsetY: 2 })
          .onClick(() => {
            this.app.closeBrowser();
          })
        Row() {
        }
        .layoutWeight(1)
        if (this.canBack) {
          Button('‹')
            .fontSize(26)
            .fontColor(this.p().foreground)
            .backgroundColor(this.p().background)
            .width(44)
            .height(44)
            .borderRadius(22)
            .padding(0)
            .border({ width: 1, color: this.p().border })
            .shadow({ radius: 12, color: '#33000000', offsetY: 2 })
            .margin({ left: 8 })
            .onClick(() => {
              this.goBack();
            })
        }
        if (this.canForward) {
          Button('›')
            .fontSize(26)
            .fontColor(this.p().foreground)
            .backgroundColor(this.p().background)
            .width(44)
            .height(44)
            .borderRadius(22)
            .padding(0)
            .border({ width: 1, color: this.p().border })
            .shadow({ radius: 12, color: '#33000000', offsetY: 2 })
            .margin({ left: 8 })
            .onClick(() => {
              this.goForward();
            })
        }
        Button(this.copied ? 'Copied' : '⋯')
          .fontSize(this.copied ? 12 : 22)
          .fontColor(this.p().foreground)
          .backgroundColor(this.p().background)
          .width(44)
          .height(44)
          .borderRadius(22)
          .padding(0)
          .border({ width: 1, color: this.p().border })
          .shadow({ radius: 12, color: '#33000000', offsetY: 2 })
          .margin({ left: 8 })
          .bindMenu(this.moreMenu())
      }
      .width('100%')
      .padding({ left: 16, right: 16, bottom: 24 })
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.p().background)
    .expandSafeArea([SafeAreaType.SYSTEM], [SafeAreaEdge.TOP, SafeAreaEdge.BOTTOM])
  }
}
