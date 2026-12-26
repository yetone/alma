import { asset } from '@kit.AssetStoreKit';
import { BusinessError } from '@kit.BasicServicesKit';
import { utf8Decode, utf8Encode } from './Bytes';
import { Store } from './Store';

export class SecureStore {
  private static available: boolean = true;

  private static alias(key: string): Uint8Array {
    return utf8Encode('alma.' + key);
  }

  private static codeOf(e: Object): number {
    try {
      const err = e as BusinessError;
      return typeof err.code === 'number' ? err.code : -1;
    } catch (ignored) {
      return -1;
    }
  }

  private static isServiceDown(code: number): boolean {
    return code === 801 || code === 201 || code === 24000001 || code === 24000010 ||
      code === 24000017 || code === 24000011 || code === 24000012 || code === 24000013;
  }

  private static putAsset(key: string, value: string): boolean {
    if (!SecureStore.available) {
      return false;
    }
    try {
      const attrs = new Map<asset.Tag, asset.Value>();
      attrs.set(asset.Tag.ALIAS, SecureStore.alias(key));
      attrs.set(asset.Tag.SECRET, utf8Encode(value));
      attrs.set(asset.Tag.ACCESSIBILITY, asset.Accessibility.DEVICE_FIRST_UNLOCKED);
      attrs.set(asset.Tag.CONFLICT_RESOLUTION, asset.ConflictResolution.OVERWRITE);
      asset.addSync(attrs);
      return true;
    } catch (e) {
      const code = SecureStore.codeOf(e);
      if (code === 24000003) {
        try {
          const query = new Map<asset.Tag, asset.Value>();
          query.set(asset.Tag.ALIAS, SecureStore.alias(key));
          const update = new Map<asset.Tag, asset.Value>();
          update.set(asset.Tag.SECRET, utf8Encode(value));
          update.set(asset.Tag.ACCESSIBILITY, asset.Accessibility.DEVICE_FIRST_UNLOCKED);
          asset.updateSync(query, update);
          return true;
        } catch (e2) {
          if (SecureStore.isServiceDown(SecureStore.codeOf(e2))) {
            SecureStore.available = false;
          }
          return false;
        }
      }
      if (SecureStore.isServiceDown(code)) {
        SecureStore.available = false;
      }
      return false;
    }
  }

  static get(key: string): string | null {
    if (SecureStore.available) {
      try {
        const query = new Map<asset.Tag, asset.Value>();
        query.set(asset.Tag.ALIAS, SecureStore.alias(key));
        query.set(asset.Tag.RETURN_TYPE, asset.ReturnType.ALL);
        const rows = asset.querySync(query);
        for (const row of rows) {
          const secret = row.get(asset.Tag.SECRET);
          if (secret instanceof Uint8Array) {
            if (Store.kv.get(key) !== null) {
              Store.kv.del(key);
            }
            return utf8Decode(secret as Uint8Array);
          }
        }
      } catch (e) {
        const code = SecureStore.codeOf(e);
        if (code !== 24000002 && SecureStore.isServiceDown(code)) {
          SecureStore.available = false;
        }
      }
    }
    const legacy = Store.kv.get(key);
    if (legacy !== null) {
      if (SecureStore.putAsset(key, legacy)) {
        Store.kv.del(key);
      }
      return legacy;
    }
    return null;
  }

  static set(key: string, value: string): void {
    if (SecureStore.putAsset(key, value)) {
      Store.kv.del(key);
      return;
    }
    Store.kv.set(key, value);
  }

  static del(key: string): void {
    if (SecureStore.available) {
      try {
        const query = new Map<asset.Tag, asset.Value>();
        query.set(asset.Tag.ALIAS, SecureStore.alias(key));
        asset.removeSync(query);
      } catch (e) {
        const code = SecureStore.codeOf(e);
        if (code !== 24000002 && SecureStore.isServiceDown(code)) {
          SecureStore.available = false;
        }
      }
    }
    Store.kv.del(key);
  }
}
