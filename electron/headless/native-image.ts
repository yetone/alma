/**
 * Electron's nativeImage for the headless server: an image is tightly packed
 * BGRA pixels (what toBitmap/createFromBitmap speak). PNG and JPEG decode
 * synchronously here, as Electron's do; encoding and scaling go through
 * @napi-rs/canvas, whose own decoding is asynchronous.
 */
import fs from 'node:fs';
import { createRequire } from 'node:module';
import zlib from 'node:zlib';
import jpeg from 'jpeg-js';

type CanvasLib = typeof import('@napi-rs/canvas');
type Canvas = import('@napi-rs/canvas').Canvas;

let canvasLib: CanvasLib | null | undefined;
/** @napi-rs/canvas, loaded on first use (it's external to the bundle); null when it can't load. */
function canvasLibrary(): CanvasLib | null {
    if (canvasLib === undefined) {
        try {
            canvasLib = createRequire(import.meta.url)('@napi-rs/canvas') as CanvasLib;
        } catch (e) {
            console.warn('[headless] nativeImage: @napi-rs/canvas unavailable:', e instanceof Error ? e.message : e);
            canvasLib = null;
        }
    }
    return canvasLib;
}

/** Swaps R and B of 4-byte pixels into a new buffer: BGRA <-> RGBA. */
function swapRB(src: Uint8Array | Uint8ClampedArray): Buffer {
    const out = Buffer.allocUnsafe(src.length);
    for (let i = 0; i < src.length; i += 4) {
        out[i] = src[i + 2];
        out[i + 1] = src[i + 1];
        out[i + 2] = src[i];
        out[i + 3] = src[i + 3];
    }
    return out;
}

const SMOOTHING: Record<string, 'low' | 'medium' | 'high'> = { good: 'medium', better: 'high', best: 'high' };

export class HeadlessImage {
    constructor(
        private readonly bgra: Buffer,
        private readonly width: number,
        private readonly height: number,
        private drawn: Canvas | null = null
    ) {}

    isEmpty(): boolean {
        return this.width === 0 || this.height === 0;
    }
    getSize(): { width: number; height: number } {
        return { width: this.width, height: this.height };
    }
    getAspectRatio(): number {
        return this.height ? this.width / this.height : 1;
    }
    toBitmap(): Buffer {
        return Buffer.from(this.bgra);
    }
    getBitmap(): Buffer {
        return this.toBitmap();
    }
    private canvas(): Canvas | null {
        if (this.drawn || this.isEmpty()) return this.drawn;
        const lib = canvasLibrary();
        if (!lib) return null;
        const c = lib.createCanvas(this.width, this.height);
        const rgba = swapRB(this.bgra);
        const data = new lib.ImageData(new Uint8ClampedArray(rgba.buffer, rgba.byteOffset, rgba.length), this.width, this.height);
        c.getContext('2d').putImageData(data, 0, 0);
        this.drawn = c;
        return c;
    }
    toPNG(): Buffer {
        return this.canvas()?.toBuffer('image/png') ?? Buffer.alloc(0);
    }
    toJPEG(quality: number): Buffer {
        return this.canvas()?.toBuffer('image/jpeg', Math.max(0, Math.min(100, quality))) ?? Buffer.alloc(0);
    }
    toDataURL(): string {
        const png = this.toPNG();
        return png.length ? `data:image/png;base64,${png.toString('base64')}` : '';
    }
    /** As Electron's: a side left out keeps the aspect ratio. */
    resize(opts: { width?: number; height?: number; quality?: string }): HeadlessImage {
        const ratio = this.getAspectRatio();
        const w = Math.max(1, Math.round(opts.width ?? (opts.height ?? this.height) * ratio));
        const h = Math.max(1, Math.round(opts.height ?? (opts.width ?? this.width) / ratio));
        const src = this.canvas();
        const lib = canvasLibrary();
        if (!src || !lib) return nativeImage.createEmpty();
        const c = lib.createCanvas(w, h);
        const ctx = c.getContext('2d');
        ctx.imageSmoothingQuality = SMOOTHING[opts.quality ?? 'best'] ?? 'high';
        ctx.drawImage(src, 0, 0, w, h);
        return new HeadlessImage(swapRB(ctx.getImageData(0, 0, w, h).data), w, h, c);
    }
}

const PNG_SIGNATURE = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const PNG_CHANNELS: Record<number, number> = { 0: 1, 2: 3, 3: 1, 4: 2, 6: 4 };

/** A non-interlaced PNG as BGRA; null for anything else. */
export function decodePng(buf: Buffer): { width: number; height: number; bgra: Buffer } | null {
    if (buf.length < 33 || !buf.subarray(0, 8).equals(PNG_SIGNATURE)) return null;
    let width = 0,
        height = 0,
        depth = 0,
        type = 0,
        interlace = 0;
    let palette: Buffer | null = null;
    let alphas: Buffer | null = null;
    const idat: Buffer[] = [];
    for (let at = 8; at + 8 <= buf.length; ) {
        const len = buf.readUInt32BE(at);
        const kind = buf.toString('latin1', at + 4, at + 8);
        const data = buf.subarray(at + 8, at + 8 + len);
        at += 12 + len;
        if (kind === 'IHDR') {
            width = data.readUInt32BE(0);
            height = data.readUInt32BE(4);
            depth = data[8];
            type = data[9];
            interlace = data[12];
        } else if (kind === 'PLTE') palette = data;
        else if (kind === 'tRNS') alphas = data;
        else if (kind === 'IDAT') idat.push(data);
        else if (kind === 'IEND') break;
    }
    const channels = PNG_CHANNELS[type];
    if (!width || !height || !channels || interlace || (type === 3 && !palette)) return null;
    const bits = channels * depth;
    const bpp = Math.max(1, bits >> 3);
    const rowBytes = Math.ceil((width * bits) / 8);
    const raw = zlib.inflateSync(Buffer.concat(idat));
    if (raw.length < (rowBytes + 1) * height) return null;

    const max = (1 << Math.min(depth, 8)) - 1;
    const out = Buffer.alloc(width * height * 4);
    let prev = Buffer.alloc(rowBytes);
    for (let y = 0; y < height; y++) {
        const filter = raw[y * (rowBytes + 1)];
        const row = Buffer.from(raw.subarray(y * (rowBytes + 1) + 1, (y + 1) * (rowBytes + 1)));
        for (let i = 0; i < rowBytes; i++) {
            const a = i >= bpp ? row[i - bpp] : 0;
            const b = prev[i];
            const c = i >= bpp ? prev[i - bpp] : 0;
            let add = 0;
            if (filter === 1) add = a;
            else if (filter === 2) add = b;
            else if (filter === 3) add = (a + b) >> 1;
            else if (filter === 4) {
                const p = a + b - c;
                const pa = Math.abs(p - a),
                    pb = Math.abs(p - b),
                    pc = Math.abs(p - c);
                add = pa <= pb && pa <= pc ? a : pb <= pc ? b : c;
            }
            row[i] = (row[i] + add) & 255;
        }
        prev = row;
        // Sample n of this row, at most 8 bits deep.
        const sample = (n: number) => (depth === 8 ? row[n] : depth === 16 ? row[n * 2] : (row[(n * depth) >> 3] >> (8 - depth - ((n * depth) & 7))) & max);
        for (let x = 0; x < width; x++) {
            let r: number,
                g: number,
                b: number,
                alpha = 255;
            if (type === 3) {
                const i = sample(x);
                r = palette![i * 3];
                g = palette![i * 3 + 1];
                b = palette![i * 3 + 2];
                if (alphas && i < alphas.length) alpha = alphas[i];
            } else if (type === 0 || type === 4) {
                r = g = b = Math.round((sample(x * channels) * 255) / max);
                if (type === 4) alpha = sample(x * 2 + 1);
            } else {
                r = sample(x * channels);
                g = sample(x * channels + 1);
                b = sample(x * channels + 2);
                if (type === 6) alpha = sample(x * 4 + 3);
            }
            const o = (y * width + x) * 4;
            out[o] = b;
            out[o + 1] = g;
            out[o + 2] = r;
            out[o + 3] = alpha;
        }
    }
    return { width, height, bgra: out };
}

export const nativeImage = {
    async createThumbnailFromPath(_file: string, _size: { width: number; height: number }): Promise<HeadlessImage> {
        // OS shell/QuickLook thumbnails are owned by the native app.
        return nativeImage.createEmpty();
    },
    createEmpty(): HeadlessImage {
        return new HeadlessImage(Buffer.alloc(0), 0, 0);
    },
    /** Raw BGRA pixels, as Electron's createFromBitmap. */
    createFromBitmap(buffer: Buffer, opts: { width: number; height: number }): HeadlessImage {
        const { width, height } = opts;
        if (!(width > 0 && height > 0) || buffer.length < width * height * 4) throw new Error('Invalid buffer size');
        return new HeadlessImage(Buffer.from(buffer.subarray(0, width * height * 4)), width, height);
    },
    /** A PNG or JPEG; empty for anything else, or one that can't be read. */
    createFromBuffer(buffer: Buffer): HeadlessImage {
        try {
            if (buffer?.[0] === 0xff && buffer[1] === 0xd8) {
                const { width, height, data } = jpeg.decode(buffer, { maxMemoryUsageInMB: 1024 });
                return new HeadlessImage(swapRB(data), width, height);
            }
            const png = buffer ? decodePng(buffer) : null;
            return png ? new HeadlessImage(png.bgra, png.width, png.height) : nativeImage.createEmpty();
        } catch {
            return nativeImage.createEmpty();
        }
    },
    createFromPath(file: string): HeadlessImage {
        try {
            return nativeImage.createFromBuffer(fs.readFileSync(file));
        } catch {
            return nativeImage.createEmpty();
        }
    },
    createFromDataURL(url: string): HeadlessImage {
        const m = /^data:[^,]*?;base64,(.*)$/s.exec(url ?? '');
        return m ? nativeImage.createFromBuffer(Buffer.from(m[1], 'base64')) : nativeImage.createEmpty();
    },
};
