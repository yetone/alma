import { Want, wantConstant } from '@kit.AbilityKit';
import { fileIo, fileUri } from '@kit.CoreFileKit';
import { AppModel } from '../core/AppModel';
import { Attachments } from '../core/Attachments';
import { APIError, errorMessage } from '../core/Errors';
import { Store } from '../core/Store';
import { Palette, Theme } from './Theme';

export function mimeExtension(mediaType: string | null): string {
  const mt = (mediaType ?? '').toLowerCase();
  switch (mt) {
    case 'image/jpeg':
      return 'jpg';
    case 'image/png':
      return 'png';
    case 'image/gif':
      return 'gif';
    case 'image/webp':
      return 'webp';
    case 'image/heic':
      return 'heic';
    case 'image/bmp':
      return 'bmp';
    case 'image/svg+xml':
      return 'svg';
    case 'application/pdf':
      return 'pdf';
    case 'text/plain':
      return 'txt';
    case 'text/markdown':
      return 'md';
    case 'text/csv':
      return 'csv';
    case 'application/json':
      return 'json';
    case 'application/xml':
      return 'xml';
    case 'text/html':
      return 'html';
    case 'text/css':
      return 'css';
    case 'text/javascript':
      return 'js';
    case 'application/zip':
      return 'zip';
    case 'audio/mpeg':
      return 'mp3';
    case 'audio/wav':
      return 'wav';
    case 'video/mp4':
      return 'mp4';
    case 'video/quicktime':
      return 'mov';
    default:
      return '';
  }
}

function cleanFileName(name: string): string {
  let out = '';
  for (let i = 0; i < name.length; i++) {
    const ch = name.charAt(i);
    const code = name.charCodeAt(i);
    if (code < 32 || ch === '/' || ch === '\\' || ch === ':' || ch === '*' || ch === '?' ||
      ch === '"' || ch === '<' || ch === '>' || ch === '|') {
      out += '_';
    } else {
      out += ch;
    }
  }
  const t = out.trim();
  return t.length > 0 ? t : 'file';
}

function nameFromUrl(url: string): string {
  if (url.length === 0 || url.startsWith('data:')) {
    return '';
  }
  let clean = url;
  const q = clean.indexOf('?');
  if (q >= 0) {
    clean = clean.substring(0, q);
  }
  const hash = clean.indexOf('#');
  if (hash >= 0) {
    clean = clean.substring(0, hash);
  }
  const slash = clean.lastIndexOf('/');
  let name = slash >= 0 ? clean.substring(slash + 1) : clean;
  try {
    name = decodeURIComponent(name);
  } catch (e) {
  }
  return name;
}

export function attachmentName(filename: string | null, mediaType: string | null, url: string | null): string {
  let name = (filename ?? '').trim();
  if (name.length === 0) {
    name = nameFromUrl(url ?? '');
  }
  if (name.length === 0) {
    name = 'Attachment';
  }
  const ext = mimeExtension(mediaType);
  if (ext.length > 0 && name.lastIndexOf('.') <= 0) {
    name += '.' + ext;
  }
  return name;
}

export function fileKind(filename: string | null, mediaType: string | null, url: string | null): string {
  const name = attachmentName(filename, mediaType, url);
  const dot = name.lastIndexOf('.');
  if (dot >= 0 && dot + 1 < name.length) {
    return name.substring(dot + 1).toUpperCase();
  }
  const mt = mediaType ?? '';
  const slash = mt.indexOf('/');
  if (slash >= 0 && slash + 1 < mt.length) {
    return mt.substring(slash + 1).toUpperCase();
  }
  return 'FILE';
}

export function isImageAttachment(filename: string | null, mediaType: string | null, url: string | null): boolean {
  const mt = (mediaType ?? '').toLowerCase();
  if (mt.length > 0) {
    return mt.startsWith('image/') && mt !== 'image/svg+xml';
  }
  const u = url ?? '';
  if (u.startsWith('data:')) {
    return u.startsWith('data:image/') && !u.startsWith('data:image/svg+xml');
  }
  const name = attachmentName(filename, mediaType, url).toLowerCase();
  const dot = name.lastIndexOf('.');
  if (dot < 0) {
    return false;
  }
  const ext = name.substring(dot + 1);
  return ext === 'jpg' || ext === 'jpeg' || ext === 'png' || ext === 'gif' ||
    ext === 'webp' || ext === 'bmp' || ext === 'heic' || ext === 'heif';
}

function copyBytes(bytes: Uint8Array): ArrayBuffer {
  const out = new ArrayBuffer(bytes.byteLength);
  new Uint8Array(out).set(bytes);
  return out;
}

@Component
export struct FileCard {
  @Prop url: string = '';
  @Prop filename: string = '';
  @Prop mediaType: string = '';
  @Prop dark: boolean = false;
  @State busy: boolean = false;
  private app: AppModel = AppModel.shared();

  private p(): Palette {
    return Theme.palette(this.dark);
  }

  private name(): string {
    return attachmentName(this.filename, this.mediaType, this.url);
  }

  private kind(): string {
    return fileKind(this.filename, this.mediaType, this.url);
  }

  private fail(message: string): void {
    AlertDialog.show({
      title: 'Couldn’t open file',
      message: message,
      confirm: {
        value: 'OK',
        action: () => {
        }
      }
    });
  }

  private async openFile(): Promise<void> {
    if (this.busy || this.url.length === 0) {
      return;
    }
    this.busy = true;
    try {
      const isData = this.url.startsWith('data:');
      const api = this.app.apiNow();
      let bytes: Uint8Array | null = null;
      if (isData) {
        bytes = Attachments.decodeDataUrl(this.url);
        if (bytes === null) {
          throw new Error('The attachment is damaged.');
        }
      } else if (api === null) {
        throw new Error('Not connected to your computer.');
      } else {
        bytes = await api.imageBytes(this.url);
      }
      if (bytes === null || bytes.length === 0) {
        throw new Error('The file is empty.');
      }
      const ctx = Store.context;
      const dir = Store.filesDir() + '/opened';
      if (ctx === null || dir.length === 0) {
        throw new Error('Storage is not available.');
      }
      if (!fileIo.accessSync(dir)) {
        fileIo.mkdirSync(dir, true);
      }
      const name = cleanFileName(this.name());
      const path = dir + '/' + name;
      const out = fileIo.openSync(path, fileIo.OpenMode.READ_WRITE | fileIo.OpenMode.CREATE | fileIo.OpenMode.TRUNC);
      try {
        fileIo.writeSync(out.fd, copyBytes(bytes));
      } finally {
        fileIo.closeSync(out);
      }
      const mime = this.mediaType.length > 0 ? this.mediaType : Attachments.mimeForName(name);
      const want: Want = {
        action: 'ohos.want.action.viewData',
        uri: fileUri.getUriFromPath(path),
        type: mime,
        flags: wantConstant.Flags.FLAG_AUTH_READ_URI_PERMISSION
      };
      await ctx.startAbility(want);
    } catch (e) {
      if (e instanceof APIError && (e as APIError).status === 404) {
        this.fail('This file is no longer on your computer.');
      } else {
        const text = errorMessage(e);
        this.fail(text.length > 0 ? text : 'The file couldn’t be opened.');
      }
    } finally {
      this.busy = false;
    }
  }

  build() {
    Row({ space: 9 }) {
      Stack() {
        Text(this.kind())
          .fontSize(this.kind().length > 4 ? 8 : 10)
          .fontWeight(FontWeight.Bold)
          .fontColor(this.p().primaryForeground)
          .maxLines(1)
      }
      .width(38)
      .height(38)
      .backgroundColor(this.p().primary)
      .borderRadius(9)
      if (this.busy) {
        LoadingProgress()
          .width(16)
          .height(16)
          .color(this.p().mutedForeground)
      }
      Column({ space: 2 }) {
        Text(this.name())
          .fontSize(13)
          .fontWeight(FontWeight.Medium)
          .fontColor(this.p().foreground)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .width('100%')
        Text(this.url.length > 0 ? 'Tap to open' : 'Attachment')
          .fontSize(10)
          .fontColor(this.p().mutedForeground)
          .maxLines(1)
          .width('100%')
      }
      .alignItems(HorizontalAlign.Start)
      .layoutWeight(1)
    }
    .width(232)
    .padding({ left: 9, right: 11, top: 8, bottom: 8 })
    .backgroundColor(this.p().card)
    .border({ width: 1, color: this.p().border })
    .borderRadius(12)
    .onClick(() => {
      this.openFile();
    })
  }
}
