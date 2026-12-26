import { preferences } from '@kit.ArkData';
import { common } from '@kit.AbilityKit';

export class KV {
  get(key: string): string | null {
    return null;
  }

  set(key: string, value: string): void {
  }

  del(key: string): void {
  }
}

export class MemoryKV extends KV {
  map: Map<string, string> = new Map<string, string>();

  get(key: string): string | null {
    const v = this.map.get(key);
    return v === undefined ? null : v;
  }

  set(key: string, value: string): void {
    this.map.set(key, value);
  }

  del(key: string): void {
    this.map.delete(key);
  }
}

class PrefsKV extends KV {
  prefs: preferences.Preferences;

  constructor(prefs: preferences.Preferences) {
    super();
    this.prefs = prefs;
  }

  get(key: string): string | null {
    const sentinel = '\u0000alma-none';
    const v = this.prefs.getSync(key, sentinel);
    if (typeof v !== 'string' || v === sentinel) {
      return null;
    }
    return v as string;
  }

  set(key: string, value: string): void {
    this.prefs.putSync(key, value);
    this.prefs.flush().catch((err: Error) => {
    });
  }

  del(key: string): void {
    this.prefs.deleteSync(key);
    this.prefs.flush().catch((err: Error) => {
    });
  }
}

export class Store {
  static kv: KV = new MemoryKV();
  static context: common.UIAbilityContext | null = null;

  static init(context: common.UIAbilityContext): void {
    Store.context = context;
    try {
      const opts: preferences.Options = { name: 'alma' };
      const prefs = preferences.getPreferencesSync(context, opts);
      Store.kv = new PrefsKV(prefs);
    } catch (e) {
      Store.kv = new MemoryKV();
    }
  }

  static cacheDir(): string {
    const ctx = Store.context;
    if (ctx === null) {
      return '';
    }
    return ctx.cacheDir;
  }

  static filesDir(): string {
    const ctx = Store.context;
    if (ctx === null) {
      return '';
    }
    return ctx.filesDir;
  }
}
