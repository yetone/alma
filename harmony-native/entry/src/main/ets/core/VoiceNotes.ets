import { fileIo } from '@kit.CoreFileKit';
import { hexEncode, randomUuid, sha256, utf8Encode } from './Bytes';
import { VoiceNote } from './Models';
import { Store } from './Store';

export class VoiceNoteFiles {
  static recordingsDirectory(): string {
    const base = Store.filesDir();
    return base.length === 0 ? '' : base + '/voice-notes';
  }

  static cacheDirectory(): string {
    const base = Store.cacheDir();
    return base.length === 0 ? '' : base + '/VoiceNotes';
  }

  private static ensureDir(dir: string): boolean {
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

  private static ensureParent(path: string): boolean {
    const slash = path.lastIndexOf('/');
    if (slash <= 0) {
      return false;
    }
    return VoiceNoteFiles.ensureDir(path.substring(0, slash));
  }

  static newRecording(): string {
    const dir = VoiceNoteFiles.recordingsDirectory();
    if (!VoiceNoteFiles.ensureDir(dir)) {
      return '';
    }
    return dir + '/rec-' + randomUuid() + '.m4a';
  }

  static fileUrl(path: string): string {
    if (path.startsWith('/')) {
      return 'file://' + path;
    }
    return 'file:///' + path;
  }

  static cachedPath(url: string, mediaType: string): string {
    const dir = VoiceNoteFiles.cacheDirectory();
    if (!VoiceNoteFiles.ensureDir(dir)) {
      return '';
    }
    const hash = hexEncode(sha256(utf8Encode(url))).substring(0, 24);
    return dir + '/clip-' + hash + '.' + VoiceNote.fileExtension(mediaType);
  }

  static size(path: string): number {
    if (path.length === 0) {
      return 0;
    }
    try {
      const st = fileIo.statSync(path);
      if (!st.isFile()) {
        return 0;
      }
      return st.size;
    } catch (e) {
      return 0;
    }
  }

  static exists(path: string): boolean {
    if (path.length === 0) {
      return false;
    }
    try {
      if (!fileIo.accessSync(path)) {
        return false;
      }
    } catch (e) {
      return false;
    }
    return VoiceNoteFiles.size(path) > 0;
  }

  static read(path: string): Uint8Array | null {
    const size = VoiceNoteFiles.size(path);
    if (size <= 0 || size > 64 * 1024 * 1024) {
      return null;
    }
    try {
      const file = fileIo.openSync(path, fileIo.OpenMode.READ_ONLY);
      try {
        const buf = new ArrayBuffer(size);
        const n = fileIo.readSync(file.fd, buf);
        if (n <= 0) {
          return null;
        }
        return new Uint8Array(buf, 0, n);
      } finally {
        fileIo.closeSync(file);
      }
    } catch (e) {
      return null;
    }
  }

  static writeAtomic(path: string, data: Uint8Array): boolean {
    if (path.length === 0 || data.length === 0 || !VoiceNoteFiles.ensureParent(path)) {
      return false;
    }
    const tmp = path + '.tmp';
    try {
      const file = fileIo.openSync(tmp, fileIo.OpenMode.WRITE_ONLY | fileIo.OpenMode.CREATE | fileIo.OpenMode.TRUNC);
      try {
        const copy = new ArrayBuffer(data.length);
        new Uint8Array(copy).set(data);
        const n = fileIo.writeSync(file.fd, copy);
        if (n < data.length) {
          throw new Error('Short write');
        }
      } finally {
        fileIo.closeSync(file);
      }
      fileIo.renameSync(tmp, path);
      return true;
    } catch (e) {
      try {
        if (fileIo.accessSync(tmp)) {
          fileIo.unlinkSync(tmp);
        }
      } catch (err) {
      }
      return false;
    }
  }

  static seed(url: string, mediaType: string, fromPath: string): void {
    const dest = VoiceNoteFiles.cachedPath(url, mediaType);
    if (dest.length === 0 || VoiceNoteFiles.exists(dest)) {
      return;
    }
    const data = VoiceNoteFiles.read(fromPath);
    if (data === null || data.length === 0) {
      return;
    }
    VoiceNoteFiles.writeAtomic(dest, data);
  }

  static resolveLocal(note: VoiceNote | null): VoiceNote | null {
    if (note === null) {
      return null;
    }
    const path = note.localFile();
    if (path === null) {
      return note;
    }
    if (VoiceNoteFiles.exists(path)) {
      return note;
    }
    const slash = Math.max(path.lastIndexOf('/'), path.lastIndexOf('\\'));
    const name = slash >= 0 ? path.substring(slash + 1) : path;
    if (name.length === 0) {
      return null;
    }
    const candidate = VoiceNoteFiles.recordingsDirectory() + '/' + name;
    if (!VoiceNoteFiles.exists(candidate)) {
      return null;
    }
    return new VoiceNote(VoiceNoteFiles.fileUrl(candidate), note.mediaType, note.durationMs, note.waveform);
  }

  static pruneRecordings(maxAgeMs: number = 8 * 24 * 3600 * 1000): void {
    const dir = VoiceNoteFiles.recordingsDirectory();
    if (dir.length === 0) {
      return;
    }
    try {
      const now = Date.now();
      const names = fileIo.listFileSync(dir);
      for (const name of names) {
        if (!name.startsWith('rec-') || name.endsWith('.tmp')) {
          continue;
        }
        const path = dir + '/' + name;
        try {
          const st = fileIo.statSync(path);
          if (!st.isFile()) {
            continue;
          }
          const mtime = st.mtime < 100000000000 ? st.mtime * 1000 : st.mtime;
          if (mtime < now - maxAgeMs) {
            fileIo.unlinkSync(path);
          }
        } catch (err) {
        }
      }
    } catch (e) {
    }
  }
}
