import { image } from '@kit.ImageKit';
import { util } from '@kit.ArkTS';
import { AlmaAPI } from './AlmaAPI';
import { APIError } from './Errors';

export class RemoteLoadResult {
  kind: string = 'retryable';
  pixelMap: image.PixelMap | null = null;
  width: number = 0;
  height: number = 0;
  status: number = 0;
  message: string = '';

  static loaded(pm: image.PixelMap, width: number, height: number): RemoteLoadResult {
    const r = new RemoteLoadResult();
    r.kind = 'loaded';
    r.pixelMap = pm;
    r.width = width;
    r.height = height;
    return r;
  }

  static failed(kind: string, status: number, message: string): RemoteLoadResult {
    const r = new RemoteLoadResult();
    r.kind = kind;
    r.status = status;
    r.message = message;
    return r;
  }
}

export class RemoteImages {
  static readonly displayPixels: number = 1600;
  private static inflight: Map<string, Promise<RemoteLoadResult>> = new Map<string, Promise<RemoteLoadResult>>();

  static loadAny(api: AlmaAPI | null, url: string, maxPixels: number = RemoteImages.displayPixels): Promise<RemoteLoadResult> {
    if (url.startsWith('data:')) {
      const comma = url.indexOf(',');
      if (comma < 0) {
        return Promise.resolve(RemoteLoadResult.failed('permanent', 0, 'Bad data URL.'));
      }
      let bytes: Uint8Array;
      try {
        bytes = new util.Base64Helper().decodeSync(url.substring(comma + 1));
      } catch (e) {
        return Promise.resolve(RemoteLoadResult.failed('permanent', 0, 'Bad data URL.'));
      }
      return RemoteImages.decode(bytes, maxPixels);
    }
    return RemoteImages.load(api, url, maxPixels);
  }

  static load(api: AlmaAPI | null, url: string, maxPixels: number = RemoteImages.displayPixels): Promise<RemoteLoadResult> {
    if (api === null) {
      return Promise.resolve(RemoteLoadResult.failed('retryable', 0, 'Not connected.'));
    }
    const key = api.scope + '\n' + url;
    const existing = RemoteImages.inflight.get(key);
    if (existing !== undefined) {
      return existing;
    }
    const task = RemoteImages.run(api, url, maxPixels);
    RemoteImages.inflight.set(key, task);
    task.then((_r: RemoteLoadResult) => {
      const cur = RemoteImages.inflight.get(key);
      if (cur === task) {
        RemoteImages.inflight.delete(key);
      }
    }).catch((e: Error) => {
      const cur = RemoteImages.inflight.get(key);
      if (cur === task) {
        RemoteImages.inflight.delete(key);
      }
    });
    return task;
  }

  private static async run(api: AlmaAPI, url: string, maxPixels: number): Promise<RemoteLoadResult> {
    let bytes: Uint8Array;
    try {
      bytes = await api.imageBytes(url);
    } catch (e) {
      if (e instanceof APIError) {
        const err = e as APIError;
        if (err.status === 404) {
          return RemoteLoadResult.failed('notFound', 404, err.message);
        }
        if (err.status >= 400 && err.status < 500 && err.status !== 408 && err.status !== 429) {
          return RemoteLoadResult.failed('permanent', err.status, err.message);
        }
        return RemoteLoadResult.failed('retryable', err.status, err.message);
      }
      return RemoteLoadResult.failed('retryable', 0, 'The image could not be loaded.');
    }
    const decoded = await RemoteImages.decode(bytes, maxPixels);
    if (decoded.kind !== 'loaded') {
      api.forgetImage(url);
    }
    return decoded;
  }

  static async decode(bytes: Uint8Array, maxPixels: number): Promise<RemoteLoadResult> {
    if (bytes.length === 0) {
      return RemoteLoadResult.failed('retryable', 0, 'Empty image.');
    }
    let src: image.ImageSource | null = null;
    try {
      const copy = new ArrayBuffer(bytes.byteLength);
      new Uint8Array(copy).set(bytes);
      src = image.createImageSource(copy);
      const info = await src.getImageInfo();
      const w = info.size.width;
      const h = info.size.height;
      if (w <= 0 || h <= 0) {
        return RemoteLoadResult.failed('retryable', 0, 'Bad image size.');
      }
      const longest = Math.max(w, h);
      const scale = longest > maxPixels ? maxPixels / longest : 1;
      const tw = Math.max(1, Math.round(w * scale));
      const th = Math.max(1, Math.round(h * scale));
      const opts: image.DecodingOptions = {
        desiredSize: { width: tw, height: th }
      };
      const pm = await src.createPixelMap(opts);
      return RemoteLoadResult.loaded(pm, tw, th);
    } catch (e) {
      return RemoteLoadResult.failed('retryable', 0, 'The image could not be decoded.');
    } finally {
      if (src !== null) {
        await src.release().catch((e: Error) => {
        });
      }
    }
  }
}
