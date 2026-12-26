import { fileIo } from '@kit.CoreFileKit';
import { hexEncode, sha256, utf8Encode } from './Bytes';
import { Store } from './Store';

class CacheEntry {
  path: string = '';
  size: number = 0;
  used: number = 0;
}

export class DiskCache {
  private static sharedCache: DiskCache | null = null;
  readonly capacity: number = 500 * 1024 * 1024;

  static shared(): DiskCache {
    if (DiskCache.sharedCache === null) {
      DiskCache.sharedCache = new DiskCache();
    }
    return DiskCache.sharedCache;
  }

  private directory(): string {
    const base = Store.cacheDir();
    return base.length === 0 ? '' : base + '/RemoteFiles';
  }

  private file(key: string): string {
    return this.directory() + '/' + key;
  }

  static key(scope: string, path: string, version: string): string {
    const digest = sha256(utf8Encode(scope + '\n' + path + '\n' + version));
    return hexEncode(digest).substring(0, 40);
  }

  private ensureDir(): boolean {
    const dir = this.directory();
    if (dir.length === 0) {
      return false;
    }
    try {
      if (fileIo.accessSync(dir)) {
        return true;
      }
      fileIo.mkdirSync(dir, true);
      return true;
    } catch (e) {
      return false;
    }
  }

  private static usedMs(mtime: number): number {
    return mtime < 100000000000 ? mtime * 1000 : mtime;
  }

  data(key: string): Uint8Array | null {
    if (!this.ensureDir()) {
      return null;
    }
    const path = this.file(key);
    try {
      if (!fileIo.accessSync(path)) {
        return null;
      }
      const stat = fileIo.statSync(path);
      if (!stat.isFile() || stat.size <= 0 || stat.size > this.capacity) {
        return null;
      }
      const file = fileIo.openSync(path, fileIo.OpenMode.READ_ONLY);
      let bytes = new Uint8Array(0);
      try {
        const buf = new ArrayBuffer(stat.size);
        const n = fileIo.readSync(file.fd, buf);
        if (n <= 0) {
          return null;
        }
        bytes = new Uint8Array(buf, 0, n);
      } finally {
        fileIo.closeSync(file);
      }
      try {
        fileIo.utimes(path, Date.now());
      } catch (e) {
      }
      return bytes;
    } catch (e) {
      return null;
    }
  }

  private entries(): CacheEntry[] {
    const dir = this.directory();
    const out: CacheEntry[] = [];
    if (dir.length === 0) {
      return out;
    }
    try {
      const names = fileIo.listFileSync(dir);
      for (const name of names) {
        const path = dir + '/' + name;
        try {
          const st = fileIo.statSync(path);
          if (!st.isFile()) {
            continue;
          }
          const e = new CacheEntry();
          e.path = path;
          e.size = st.size;
          e.used = DiskCache.usedMs(st.mtime);
          out.push(e);
        } catch (err) {
        }
      }
    } catch (e) {
    }
    return out;
  }

  private count(): number {
    let total = 0;
    for (const e of this.entries()) {
      total += e.size;
    }
    return total;
  }

  private trim(toLimit: number): number {
    const all = this.entries();
    all.sort((a: CacheEntry, b: CacheEntry): number => a.used - b.used);
    let size = 0;
    for (const e of all) {
      size += e.size;
    }
    for (const e of all) {
      if (size <= toLimit) {
        break;
      }
      try {
        fileIo.unlinkSync(e.path);
        size -= e.size;
      } catch (err) {
      }
    }
    return size;
  }

  store(data: Uint8Array, key: string): void {
    if (data.length === 0 || data.length > this.capacity || !this.ensureDir()) {
      return;
    }
    const path = this.file(key);
    const tmp = path + '.tmp';
    try {
      const file = fileIo.openSync(tmp, fileIo.OpenMode.WRITE_ONLY | fileIo.OpenMode.CREATE | fileIo.OpenMode.TRUNC);
      try {
        const copy = new ArrayBuffer(data.length);
        new Uint8Array(copy).set(data);
        const n = fileIo.writeSync(file.fd, copy);
        if (n < data.length) {
          return;
        }
      } finally {
        fileIo.closeSync(file);
      }
      fileIo.renameSync(tmp, path);
      const total = this.count();
      if (total > this.capacity) {
        this.trim(Math.floor(this.capacity * 9 / 10));
      }
    } catch (e) {
      try {
        if (fileIo.accessSync(tmp)) {
          fileIo.unlinkSync(tmp);
        }
      } catch (err) {
      }
    }
  }

  remove(key: string): void {
    const dir = this.directory();
    if (dir.length === 0) {
      return;
    }
    try {
      const path = this.file(key);
      if (fileIo.accessSync(path)) {
        fileIo.unlinkSync(path);
      }
    } catch (e) {
    }
  }
}
