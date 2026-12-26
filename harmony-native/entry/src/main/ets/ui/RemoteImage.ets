import { image } from '@kit.ImageKit';
import { AppModel } from '../core/AppModel';
import { sleep } from '../core/Bytes';
import { RemoteImages, RemoteLoadResult } from '../core/RemoteImages';
import { Palette, Theme } from './Theme';

let nextRemoteImageId: number = 1;

@Component
export struct RemoteImage {
  @Prop @Watch('onPropsChanged') url: string = '';
  @Prop dark: boolean = false;
  @Prop maxHeight: number = 260;
  @Prop maxWidth: number = 280;
  @Prop radius: number = 14;
  onOpen: (url: string) => void = () => {};
  @State pixelMap: image.PixelMap | null = null;
  @State imgW: number = 0;
  @State imgH: number = 0;
  @State loading: boolean = true;
  @State failed: boolean = false;
  @State tick: number = 0;

  private app: AppModel = AppModel.shared();
  private listenerId: string = '';
  private listener: () => void = () => {};
  private generation: number = 0;
  private lastEpoch: number = -1;
  private waitingForApi: boolean = false;
  private loadedUrl: string = '';

  aboutToAppear(): void {
    this.listenerId = 'remote-image-' + String(nextRemoteImageId++);
    this.lastEpoch = this.app.connectionEpoch;
    this.listener = () => {
      this.tick = this.app.tick;
      const epoch = this.app.connectionEpoch;
      if (epoch !== this.lastEpoch) {
        this.lastEpoch = epoch;
        if ((this.waitingForApi || this.failed) && this.app.status.isOnline()) {
          this.startLoad();
        }
      }
    };
    this.app.addListener(this.listenerId, this.listener);
    this.startLoad();
  }

  aboutToDisappear(): void {
    this.generation++;
    this.app.removeListener(this.listenerId);
    const pm = this.pixelMap;
    this.pixelMap = null;
    if (pm !== null) {
      pm.release().catch((e: Error) => {
      });
    }
  }

  onPropsChanged(): void {
    if (this.loadedUrl !== this.url) {
      this.startLoad();
    }
  }

  private p(): Palette {
    return Theme.palette(this.tick >= 0 ? this.dark : false);
  }

  private startLoad(): void {
    this.generation++;
    this.loadedUrl = this.url;
    this.waitingForApi = false;
    this.failed = false;
    this.loading = true;
    this.imgW = 0;
    this.imgH = 0;
    const gen = this.generation;
    this.runLoad(gen).catch((e: Error) => {
      if (gen === this.generation) {
        this.loading = false;
        this.failed = true;
      }
    });
  }

  private retry(): void {
    if (this.loading) {
      return;
    }
    this.startLoad();
  }

  private static isRetryable(kind: string): boolean {
    return kind === 'retryable';
  }

  private async runLoad(gen: number): Promise<void> {
    const delays: number[] = [600, 1500, 3000];
    let attempt = 0;
    const isData = this.url.startsWith('data:');
    while (gen === this.generation) {
      const api = this.app.apiNow();
      if (!isData && api === null) {
        this.waitingForApi = true;
        this.loading = true;
        return;
      }
      this.waitingForApi = false;
      const res: RemoteLoadResult = await RemoteImages.loadAny(isData ? null : api, this.url, RemoteImages.displayPixels);
      if (gen !== this.generation) {
        if (res.pixelMap !== null) {
          res.pixelMap.release().catch((e: Error) => {
          });
        }
        return;
      }
      if (res.kind === 'loaded' && res.pixelMap !== null) {
        this.pixelMap = res.pixelMap;
        this.imgW = res.width;
        this.imgH = res.height;
        this.loading = false;
        this.failed = false;
        return;
      }
      if (res.pixelMap !== null) {
        res.pixelMap.release().catch((e: Error) => {
        });
      }
      if (res.kind === 'permanent') {
        this.loading = false;
        this.failed = true;
        return;
      }
      if (res.kind === 'notFound') {
        if (attempt >= 1) {
          this.loading = false;
          this.failed = true;
          return;
        }
        attempt++;
        await sleep(500);
        continue;
      }
      if (!RemoteImage.isRetryable(res.kind) || attempt >= delays.length) {
        this.loading = false;
        this.failed = true;
        return;
      }
      await sleep(delays[attempt]);
      attempt++;
    }
  }

  private aspect(): number {
    if (this.imgW <= 0 || this.imgH <= 0) {
      return 1;
    }
    return this.imgW / this.imgH;
  }

  private displayW(): number {
    const a = this.aspect();
    let w = this.maxHeight * a;
    if (w > this.maxWidth) {
      w = this.maxWidth;
    }
    return Math.max(1, w);
  }

  private displayH(): number {
    return Math.max(1, this.displayW() / this.aspect());
  }

  build() {
    if (this.pixelMap !== null && !this.loading && !this.failed) {
      Image(this.pixelMap)
        .width(this.displayW())
        .height(this.displayH())
        .objectFit(ImageFit.Cover)
        .borderRadius(this.radius)
        .backgroundColor(this.p().code)
        .onClick(() => {
          this.onOpen(this.url);
        })
    } else {
      Stack() {
        if (this.failed) {
          Column() {
            Text('Tap to retry')
              .fontSize(11)
              .fontColor(this.p().foreground2)
            Text('Image failed to load')
              .fontSize(10)
              .fontColor(this.p().mutedForeground)
              .margin({ top: 2 })
          }
        } else {
          LoadingProgress()
            .width(22)
            .height(22)
            .color(this.p().mutedForeground)
        }
      }
      .width(160)
      .height(120)
      .backgroundColor(this.p().code)
      .borderRadius(this.radius)
      .border({ width: 1, color: this.p().codeEdge })
      .onClick(() => {
        this.retry();
      })
    }
  }
}
