import { AbilityConstant, Configuration, ConfigurationConstant, UIAbility, Want } from '@kit.AbilityKit';
import { window } from '@kit.ArkUI';
import { AppModel } from '../core/AppModel';
import { Store } from '../core/Store';

export default class EntryAbility extends UIAbility {
  private mainWindow: window.Window | null = null;
  private themeListener: () => void = () => {};

  onCreate(want: Want, launchParam: AbilityConstant.LaunchParam): void {
    Store.init(this.context);
    this.syncSystemTheme();
    this.handleWant(want);
  }

  onNewWant(want: Want, launchParam: AbilityConstant.LaunchParam): void {
    this.handleWant(want);
  }

  private handleWant(want: Want): void {
    const params = want.parameters;
    if (params !== undefined) {
      const threadId = params['threadId'];
      if (typeof threadId === 'string' && threadId.length > 0) {
        AppModel.shared().openThreadFromNotification(threadId);
      }
    }
    const uri = want.uri;
    if (uri !== undefined && uri.length > 0) {
      AppModel.shared().openLink(uri);
    }
  }

  onConfigurationUpdate(newConfig: Configuration): void {
    this.syncSystemTheme();
  }

  private syncSystemTheme(): void {
    const dark = this.context.config.colorMode === ConfigurationConstant.ColorMode.COLOR_MODE_DARK;
    AppModel.shared().setSystemDark(dark);
  }

  onForeground(): void {
    AppModel.shared().setForeground(true);
    AppModel.shared().resume();
  }

  onBackground(): void {
    AppModel.shared().setForeground(false);
  }

  onWindowStageCreate(windowStage: window.WindowStage): void {
    try {
      this.mainWindow = windowStage.getMainWindowSync();
    } catch (e) {
      this.mainWindow = null;
    }
    this.themeListener = () => {
      this.applySystemBars();
    };
    AppModel.shared().addListener('entry-ability', this.themeListener);
    this.applySystemBars();
    windowStage.loadContent('pages/Index');
  }

  onWindowStageDestroy(): void {
    AppModel.shared().removeListener('entry-ability');
    this.mainWindow = null;
  }

  onDestroy(): void {
    AppModel.shared().removeListener('entry-ability');
  }

  private applySystemBars(): void {
    const win = this.mainWindow;
    if (win === null) {
      return;
    }
    const dark = AppModel.shared().darkTheme();
    const background = dark ? '#1a1a1e' : '#ffffff';
    const content = dark ? '#ededf1' : '#1c1c21';
    try {
      win.setWindowSystemBarProperties({
        statusBarColor: background,
        navigationBarColor: background,
        statusBarContentColor: content,
        navigationBarContentColor: content
      }).catch((e: Error) => {
      });
    } catch (e) {
    }
  }
}
