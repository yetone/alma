import { image } from '@kit.ImageKit';
import { AppModel } from '../core/AppModel';
import { RemoteImages, RemoteLoadResult } from '../core/RemoteImages';

@Component
export struct ImageViewer {
  @Prop @Watch('onUrlChanged') url: string = '';
  @State pixelMap: image.PixelMap | null = null;
  @State loading: boolean = true;
  @State failed: boolean = false;
  @State zoom: number = 1;
  @State offsetX: number = 0;
  @State offsetY: number = 0;
  @State boxW: number = 360;
  @State boxH: number = 720;
  private app: AppModel = AppModel.shared();
  private generation: number = 0;
  private baseZoom: number = 1;
  private baseX: number = 0;
  private baseY: number = 0;
  private loadedUrl: string = '';

  aboutToAppear(): void {
    this.startLoad();
  }

  aboutToDisappear(): void {
    this.generation++;
    const pm = this.pixelMap;
    this.pixelMap = null;
    if (pm !== null) {
      pm.release().catch((e: Error) => {
      });
    }
  }

  onUrlChanged(): void {
    if (this.loadedUrl !== this.url) {
      this.startLoad();
    }
  }

  private startLoad(): void {
    this.generation++;
    this.loadedUrl = this.url;
    this.loading = true;
    this.failed = false;
    this.zoom = 1;
    this.offsetX = 0;
    this.offsetY = 0;
    const gen = this.generation;
    this.load(gen).catch((e: Error) => {
      if (gen === this.generation) {
        this.loading = false;
        this.failed = true;
      }
    });
  }

  private async load(gen: number): Promise<void> {
    const res: RemoteLoadResult = await RemoteImages.loadAny(this.app.apiNow(), this.url, 3200);
    if (gen !== this.generation) {
      if (res.pixelMap !== null) {
        res.pixelMap.release().catch((e: Error) => {
        });
      }
      return;
    }
    if (res.kind === 'loaded' && res.pixelMap !== null) {
      this.pixelMap = res.pixelMap;
      this.loading = false;
      this.failed = false;
    } else {
      if (res.pixelMap !== null) {
        res.pixelMap.release().catch((e: Error) => {
        });
      }
      this.loading = false;
      this.failed = true;
    }
  }

  private clamp(v: number, lo: number, hi: number): number {
    if (v < lo) {
      return lo;
    }
    if (v > hi) {
      return hi;
    }
    return v;
  }

  private clampOffsets(): void {
    if (this.zoom <= 1.01) {
      this.zoom = 1;
      this.offsetX = 0;
      this.offsetY = 0;
      return;
    }
    const maxX = (this.zoom - 1) * this.boxW / 2;
    const maxY = (this.zoom - 1) * this.boxH / 2;
    this.offsetX = this.clamp(this.offsetX, -maxX, maxX);
    this.offsetY = this.clamp(this.offsetY, -maxY, maxY);
  }

  private onPinchStart(): void {
    this.baseZoom = this.zoom;
  }

  private onPinchUpdate(event: GestureEvent): void {
    const next = this.clamp(this.baseZoom * event.scale, 1, 4);
    this.zoom = next;
  }

  private onPinchEnd(): void {
    this.clampOffsets();
  }

  private onPanStart(): void {
    this.baseX = this.offsetX;
    this.baseY = this.offsetY;
  }

  private onPanUpdate(event: GestureEvent): void {
    if (this.zoom <= 1.01) {
      return;
    }
    const maxX = (this.zoom - 1) * this.boxW / 2;
    const maxY = (this.zoom - 1) * this.boxH / 2;
    this.offsetX = this.clamp(this.baseX + event.offsetX, -maxX, maxX);
    this.offsetY = this.clamp(this.baseY + event.offsetY, -maxY, maxY);
  }

  private onPanEnd(): void {
    this.clampOffsets();
  }

  private toggleZoom(): void {
    if (this.zoom > 1.2) {
      this.zoom = 1;
      this.offsetX = 0;
      this.offsetY = 0;
    } else {
      this.zoom = 2.5;
      this.offsetX = 0;
      this.offsetY = 0;
    }
  }

  build() {
    Stack({ alignContent: Alignment.TopStart }) {
      if (this.pixelMap !== null) {
        Stack() {
          Image(this.pixelMap)
            .width('100%')
            .height('100%')
            .objectFit(ImageFit.Contain)
            .scale({ x: this.zoom, y: this.zoom })
            .translate({ x: this.offsetX, y: this.offsetY })
        }
        .width('100%')
        .height('100%')
        .gesture(
          GestureGroup(GestureMode.Parallel,
            TapGesture({ count: 2 })
              .onAction(() => {
                this.toggleZoom();
              }),
            PinchGesture({ fingers: 2 })
              .onActionStart(() => {
                this.onPinchStart();
              })
              .onActionUpdate((event: GestureEvent) => {
                this.onPinchUpdate(event);
              })
              .onActionEnd(() => {
                this.onPinchEnd();
              }),
            PanGesture({ fingers: 1, direction: PanDirection.All })
              .onActionStart(() => {
                this.onPanStart();
              })
              .onActionUpdate((event: GestureEvent) => {
                this.onPanUpdate(event);
              })
              .onActionEnd(() => {
                this.onPanEnd();
              })
          )
        )
      } else if (this.failed) {
        Column() {
          Text('Couldn’t load this image')
            .fontSize(15)
            .fontColor('#ffffff')
          Button('Retry')
            .fontSize(14)
            .fontColor('#111111')
            .backgroundColor('#eeeeee')
            .height(38)
            .borderRadius(14)
            .margin({ top: 14 })
            .onClick(() => {
              this.startLoad();
            })
        }
        .width('100%')
        .height('100%')
        .justifyContent(FlexAlign.Center)
      } else {
        Column() {
          LoadingProgress()
            .width(34)
            .height(34)
            .color('#ffffff')
        }
        .width('100%')
        .height('100%')
        .justifyContent(FlexAlign.Center)
      }

      Row() {
        Button('×')
          .fontSize(24)
          .fontColor('#ffffff')
          .backgroundColor('#66000000')
          .width(40)
          .height(40)
          .borderRadius(20)
          .padding(0)
          .onClick(() => {
            this.app.closeLightbox();
          })
      }
      .width('100%')
      .padding({ left: 14, top: 48, right: 14 })

      if (this.pixelMap !== null && this.zoom <= 1.01) {
        Column() {
          Text('Pinch or double-tap to zoom')
            .fontSize(11)
            .fontColor('#b3ffffff')
        }
        .width('100%')
        .height('100%')
        .justifyContent(FlexAlign.End)
        .alignItems(HorizontalAlign.Center)
        .padding({ bottom: 40 })
        .hitTestBehavior(HitTestMode.None)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor('#000000')
    .onAreaChange((_oldValue: Area, newValue: Area) => {
      const w = Number(newValue.width);
      const h = Number(newValue.height);
      if (w > 0 && h > 0) {
        this.boxW = w;
        this.boxH = h;
      }
    })
    .expandSafeArea([SafeAreaType.SYSTEM], [SafeAreaEdge.TOP, SafeAreaEdge.BOTTOM])
  }
}
