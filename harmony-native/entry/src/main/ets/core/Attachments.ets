import { common } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { camera, cameraPicker } from '@kit.CameraKit';
import { fileIo, picker } from '@kit.CoreFileKit';
import { image } from '@kit.ImageKit';
import { photoAccessHelper } from '@kit.MediaLibraryKit';
import { util } from '@kit.ArkTS';
import { errorMessage } from './Errors';
import { ComposerFile } from './ThreadModel';
import { Store } from './Store';

export class PickResult {
  files: ComposerFile[] = [];
  error: string | null = null;

  add(file: ComposerFile): void {
    this.files.push(file);
  }
}

function arrayBufferOf(bytes: Uint8Array): ArrayBuffer {
  if (bytes.byteOffset === 0 && bytes.byteLength === bytes.buffer.byteLength) {
    return bytes.buffer as ArrayBuffer;
  }
  const copy = new Uint8Array(bytes.byteLength);
  copy.set(bytes);
  return copy.buffer as ArrayBuffer;
}

function errorText(e: Object): string {
  const msg = errorMessage(e);
  return msg.length > 0 && msg !== 'Unknown error' ? msg : 'The attachment couldn\'t be read.';
}

export class Attachments {
  static readonly maxFileBytes: number = 20 * 1024 * 1024;
  static readonly maxImagePixels: number = 1600;
  static readonly jpegQuality: number = 85;
  static readonly maxPicks: number = 8;

  static extension(name: string): string {
    const dot = name.lastIndexOf('.');
    if (dot < 0 || dot + 1 >= name.length) {
      return '';
    }
    return name.substring(dot + 1).toLowerCase();
  }

  static mimeForName(name: string): string {
    const ext = Attachments.extension(name);
    switch (ext) {
      case 'jpg':
      case 'jpeg':
        return 'image/jpeg';
      case 'png':
        return 'image/png';
      case 'gif':
        return 'image/gif';
      case 'webp':
        return 'image/webp';
      case 'heic':
      case 'heif':
        return 'image/heic';
      case 'bmp':
        return 'image/bmp';
      case 'svg':
        return 'image/svg+xml';
      case 'tif':
      case 'tiff':
        return 'image/tiff';
      case 'pdf':
        return 'application/pdf';
      case 'txt':
      case 'log':
        return 'text/plain';
      case 'md':
        return 'text/markdown';
      case 'csv':
        return 'text/csv';
      case 'json':
        return 'application/json';
      case 'xml':
        return 'application/xml';
      case 'html':
      case 'htm':
        return 'text/html';
      case 'css':
        return 'text/css';
      case 'js':
      case 'mjs':
      case 'cjs':
        return 'text/javascript';
      case 'ts':
      case 'tsx':
        return 'text/typescript';
      case 'jsx':
        return 'text/jsx';
      case 'py':
        return 'text/x-python';
      case 'go':
        return 'text/x-go';
      case 'java':
        return 'text/x-java';
      case 'c':
      case 'h':
        return 'text/x-c';
      case 'cpp':
      case 'cc':
      case 'hpp':
        return 'text/x-c++';
      case 'rs':
        return 'text/x-rust';
      case 'sh':
        return 'text/x-shellscript';
      case 'sql':
        return 'application/sql';
      case 'yaml':
      case 'yml':
        return 'application/yaml';
      case 'doc':
        return 'application/msword';
      case 'docx':
        return 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';
      case 'xls':
        return 'application/vnd.ms-excel';
      case 'xlsx':
        return 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet';
      case 'ppt':
        return 'application/vnd.ms-powerpoint';
      case 'pptx':
        return 'application/vnd.openxmlformats-officedocument.presentationml.presentation';
      case 'zip':
        return 'application/zip';
      case 'gz':
      case 'tgz':
        return 'application/gzip';
      case 'mp3':
        return 'audio/mpeg';
      case 'wav':
        return 'audio/wav';
      case 'm4a':
        return 'audio/mp4';
      case 'mp4':
        return 'video/mp4';
      case 'm4v':
        return 'video/x-m4v';
      case 'mov':
        return 'video/quicktime';
      case 'webm':
        return 'video/webm';
      case 'mkv':
        return 'video/x-matroska';
      default:
        return 'application/octet-stream';
    }
  }

  static dataUrl(mediaType: string, bytes: Uint8Array): string {
    const b64 = new util.Base64Helper().encodeToStringSync(bytes);
    return 'data:' + mediaType + ';base64,' + b64;
  }

  static decodeDataUrl(url: string): Uint8Array | null {
    const comma = url.indexOf(',');
    if (comma < 0) {
      return null;
    }
    const meta = url.substring(0, comma);
    if (!meta.includes(';base64')) {
      return null;
    }
    try {
      return new util.Base64Helper().decodeSync(url.substring(comma + 1));
    } catch (e) {
      return null;
    }
  }

  private static fileNameFromUri(uri: string): string {
    let clean = uri;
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
    return name.length > 0 ? name : 'file';
  }

  private static readUri(uri: string): Uint8Array {
    const file = fileIo.openSync(uri, fileIo.OpenMode.READ_ONLY);
    try {
      const stat = fileIo.statSync(file.fd);
      if (stat.size > Attachments.maxFileBytes) {
        throw new Error('Files larger than 20 MB are not supported.');
      }
      if (stat.size <= 0) {
        return new Uint8Array(0);
      }
      const buf = new ArrayBuffer(stat.size);
      const n = fileIo.readSync(file.fd, buf, { offset: 0, length: stat.size });
      return new Uint8Array(buf, 0, n > 0 ? n : 0);
    } finally {
      fileIo.closeSync(file);
    }
  }

  private static async jpegFromSource(src: image.ImageSource): Promise<Uint8Array | null> {
    try {
      const info = await src.getImageInfo();
      let w = info.size.width;
      let h = info.size.height;
      if (w <= 0 || h <= 0) {
        return null;
      }
      const longest = Math.max(w, h);
      const scale = longest > Attachments.maxImagePixels ? Attachments.maxImagePixels / longest : 1;
      const opts: image.DecodingOptions = {
        desiredSize: {
          width: Math.max(1, Math.round(w * scale)),
          height: Math.max(1, Math.round(h * scale))
        }
      };
      const pm = await src.createPixelMap(opts);
      try {
        return await Attachments.encodeJpeg(pm);
      } finally {
        await pm.release().catch((e: Error) => {
        });
      }
    } catch (e) {
      return null;
    }
  }

  private static async encodeJpeg(pm: image.PixelMap): Promise<Uint8Array> {
    const packer = image.createImagePacker();
    try {
      const opts: image.PackingOption = {
        format: 'image/jpeg',
        quality: Attachments.jpegQuality
      };
      const buf = await packer.packToData(pm, opts);
      return new Uint8Array(buf);
    } finally {
      await packer.release().catch((e: Error) => {
      });
    }
  }

  private static async fromImageFd(fd: number, filename: string): Promise<ComposerFile | null> {
    let src: image.ImageSource | null = null;
    try {
      src = image.createImageSource(fd);
      if (src === null) {
        return null;
      }
      const bytes = await Attachments.jpegFromSource(src);
      if (bytes === null || bytes.length === 0) {
        return null;
      }
      return new ComposerFile('image/jpeg', Attachments.dataUrl('image/jpeg', bytes), filename);
    } catch (e) {
      return null;
    } finally {
      if (src !== null) {
        await src.release().catch((e: Error) => {
        });
      }
    }
  }

  private static async fromImageBytes(bytes: Uint8Array, filename: string): Promise<ComposerFile | null> {
    let src: image.ImageSource | null = null;
    try {
      src = image.createImageSource(arrayBufferOf(bytes));
      if (src === null) {
        return null;
      }
      const jpeg = await Attachments.jpegFromSource(src);
      if (jpeg === null || jpeg.length === 0) {
        return null;
      }
      return new ComposerFile('image/jpeg', Attachments.dataUrl('image/jpeg', jpeg), filename);
    } catch (e) {
      return null;
    } finally {
      if (src !== null) {
        await src.release().catch((e: Error) => {
        });
      }
    }
  }

  private static async imageFromUri(uri: string, filename: string, originalName: string): Promise<ComposerFile> {
    const file = fileIo.openSync(uri, fileIo.OpenMode.READ_ONLY);
    let converted: ComposerFile | null = null;
    try {
      const stat = fileIo.statSync(file.fd);
      if (stat.size > Attachments.maxFileBytes) {
        throw new Error((originalName.length > 0 ? originalName : filename) + ' is larger than 20 MB.');
      }
      converted = await Attachments.fromImageFd(file.fd, filename);
    } finally {
      fileIo.closeSync(file);
    }
    if (converted === null) {
      throw new Error('The photo couldn\'t be read.');
    }
    return converted;
  }

  private static async fileFromUri(uri: string): Promise<ComposerFile | null> {
    const name = Attachments.fileNameFromUri(uri);
    const mime = Attachments.mimeForName(name);
    const bytes = Attachments.readUri(uri);
    if (bytes.length > Attachments.maxFileBytes) {
      throw new Error(name + ' is larger than 20 MB.');
    }
    if (mime.startsWith('image/') && mime !== 'image/svg+xml') {
      const converted = await Attachments.fromImageBytes(bytes, name);
      if (converted !== null) {
        return converted;
      }
    }
    if (mime.startsWith('image/') && mime === 'image/svg+xml') {
      return new ComposerFile(mime, Attachments.dataUrl(mime, bytes), name);
    }
    return new ComposerFile(mime, Attachments.dataUrl(mime, bytes), name);
  }

  static async pickPhotos(startIndex: number): Promise<PickResult> {
    const result = new PickResult();
    let uris: string[] = [];
    try {
      const options = new photoAccessHelper.PhotoSelectOptions();
      options.MIMEType = photoAccessHelper.PhotoViewMIMETypes.IMAGE_TYPE;
      options.maxSelectNumber = 4;
      const pickerView = new photoAccessHelper.PhotoViewPicker();
      const selected = await pickerView.select(options);
      uris = selected.photoUris;
    } catch (e) {
      result.error = errorText(e);
      return result;
    }
    let n = startIndex;
    for (const uri of uris) {
      if (result.files.length >= Attachments.maxPicks) {
        break;
      }
      try {
        const jpegName = 'photo-' + String(n) + '.jpg';
        const file = await Attachments.imageFromUri(uri, jpegName, 'The photo');
        result.add(file);
        n++;
      } catch (e) {
        result.error = errorText(e);
      }
    }
    return result;
  }

  static async takePhoto(startIndex: number): Promise<PickResult> {
    const result = new PickResult();
    const ctx = Store.context;
    if (ctx === null) {
      result.error = 'Camera is not available.';
      return result;
    }
    try {
      const profile: cameraPicker.PickerProfile = {
        cameraPosition: camera.CameraPosition.CAMERA_POSITION_BACK
      };
      const picked = await cameraPicker.pick(ctx as common.UIAbilityContext,
        [cameraPicker.PickerMediaType.PHOTO], profile);
      if (picked === undefined || picked === null) {
        result.error = 'The camera isn’t available on this device.';
        return result;
      }
      if (picked.resultCode !== 0 || picked.resultUri.length === 0) {
        return result;
      }
      const jpegName = 'photo-' + String(startIndex) + '.jpg';
      const file = await Attachments.imageFromUri(picked.resultUri, jpegName, 'The photo');
      result.add(file);
    } catch (e) {
      result.error = errorText(e);
    }
    return result;
  }

  static async pickFiles(): Promise<PickResult> {
    const result = new PickResult();
    const ctx = Store.context;
    if (ctx === null) {
      result.error = 'Files are not available.';
      return result;
    }
    let uris: string[] = [];
    try {
      const pickerView = new picker.DocumentViewPicker(ctx);
      const options = new picker.DocumentSelectOptions();
      options.maxSelectNumber = Attachments.maxPicks;
      uris = await pickerView.select(options);
    } catch (e) {
      result.error = errorText(e);
      return result;
    }
    let n = 1;
    for (const uri of uris) {
      if (result.files.length >= Attachments.maxPicks) {
        break;
      }
      try {
        const name = Attachments.fileNameFromUri(uri);
        const mime = Attachments.mimeForName(name);
        const file = await Attachments.fileFromUri(uri);
        if (file !== null) {
          if (mime.startsWith('image/') && mime !== 'image/svg+xml' && file.mediaType === 'image/jpeg') {
            const jpegFile = new ComposerFile('image/jpeg', file.dataURL, 'photo-' + String(n) + '.jpg');
            result.add(jpegFile);
            n++;
          } else {
            result.add(file);
          }
        }
      } catch (e) {
        result.error = errorText(e);
      }
    }
    return result;
  }

  static async pasteImage(startIndex: number): Promise<PickResult> {
    const result = new PickResult();
    try {
      const board = pasteboard.getSystemPasteboard();
      const data = await board.getData();
      const types = data.getMimeTypes();
      let hasImage = false;
      for (const t of types) {
        if (t === pasteboard.MIMETYPE_PIXELMAP || t.startsWith('image/')) {
          hasImage = true;
          break;
        }
      }
      if (!hasImage) {
        result.error = 'There is no image on the clipboard.';
        return result;
      }
      const pm = data.getPrimaryPixelMap();
      try {
        const jpeg = await Attachments.encodeJpeg(pm);
        const jpegName = 'photo-' + String(startIndex) + '.jpg';
        result.add(new ComposerFile('image/jpeg', Attachments.dataUrl('image/jpeg', jpeg), jpegName));
      } finally {
        await pm.release().catch((e: Error) => {
        });
      }
    } catch (e) {
      result.error = 'There is no image on the clipboard.';
    }
    return result;
  }
}
