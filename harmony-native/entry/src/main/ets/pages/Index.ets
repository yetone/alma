import { AppModel } from '../core/AppModel';
import { ChatView } from '../ui/ChatView';
import { ImageViewer } from '../ui/ImageViewer';
import { PairingView } from '../ui/PairingView';
import { SettingsView } from '../ui/SettingsView';
import { Palette, Theme } from '../ui/Theme';
import { ThreadsView } from '../ui/ThreadsView';

@Entry
@Component
struct Index {
  private app: AppModel = AppModel.shared();
  private listener: () => void = () => {};
  @State tick: number = 0;

  aboutToAppear(): void {
    this.listener = () => {
      this.tick = this.app.tick;
    };
    this.app.addListener('index', this.listener);
  }

  aboutToDisappear(): void {
    this.app.removeListener('index');
  }

  private p(): Palette {
    const dark = this.tick >= 0 ? this.app.darkTheme() : false;
    return Theme.palette(dark);
  }

  private viewName(): string {
    if (this.tick < 0) {
      return '';
    }
    if (this.app.pairing === null) {
      return 'pairing';
    }
    if (this.app.settingsOpen) {
      return 'settings';
    }
    if (this.app.openThreadId !== null) {
      return 'chat';
    }
    return 'threads';
  }

  private lightboxUrl(): string {
    if (this.tick < 0) {
      return '';
    }
    return this.app.lightboxUrl ?? '';
  }

  onBackPress(): boolean {
    if (this.app.lightboxUrl !== null) {
      this.app.closeLightbox();
      return true;
    }
    return false;
  }

  build() {
    Stack() {
      if (this.viewName() === 'pairing') {
        PairingView()
      } else if (this.viewName() === 'settings') {
        SettingsView()
      } else if (this.viewName() === 'chat') {
        ChatView()
      } else if (this.viewName() === 'threads') {
        ThreadsView()
      }
      if (this.lightboxUrl().length > 0) {
        ImageViewer({ url: this.lightboxUrl() })
          .zIndex(10)
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.p().background)
    .expandSafeArea([SafeAreaType.SYSTEM], [SafeAreaEdge.BOTTOM])
  }
}
