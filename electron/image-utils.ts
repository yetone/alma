/**
 * Image media-type sniffing.
 *
 * Image attachments carry a *declared* media type that originates from a file
 * extension, an upload's Content-Type, or a stored data-URL header — none of
 * which are guaranteed to match the actual bytes. A JPEG saved as `foo.png`,
 * or a clipboard image mislabeled by the OS, ends up declared `image/png`
 * while its bytes are JPEG.
 *
 * Anthropic sniffs the real bytes server-side and rejects the request when the
 * declared type disagrees:
 *
 *   messages.N.content.M.image.source.base64: The image was specified using the
 *   image/png media type, but the image appears to be a image/jpeg image
 *
 * To avoid that, we sniff the same magic bytes ourselves and correct the
 * declared media type before sending. Only the four formats Anthropic accepts
 * are detected; anything else returns undefined so the caller keeps whatever it
 * had (e.g. PDFs and other documents pass through untouched).
 */

/** Detect a supported image media type from a buffer's magic bytes. */
export function sniffImageMediaType(bytes: Uint8Array | undefined | null): string | undefined {
    if (!bytes || bytes.length < 4) return undefined;
    // JPEG: FF D8 FF
    if (bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) return 'image/jpeg';
    // PNG: 89 50 4E 47 0D 0A 1A 0A
    if (
        bytes.length >= 8 &&
        bytes[0] === 0x89 &&
        bytes[1] === 0x50 &&
        bytes[2] === 0x4e &&
        bytes[3] === 0x47 &&
        bytes[4] === 0x0d &&
        bytes[5] === 0x0a &&
        bytes[6] === 0x1a &&
        bytes[7] === 0x0a
    ) {
        return 'image/png';
    }
    // GIF: "GIF87a" or "GIF89a"
    if (
        bytes.length >= 6 &&
        bytes[0] === 0x47 &&
        bytes[1] === 0x49 &&
        bytes[2] === 0x46 &&
        bytes[3] === 0x38 &&
        (bytes[4] === 0x37 || bytes[4] === 0x39) &&
        bytes[5] === 0x61
    ) {
        return 'image/gif';
    }
    // WebP: "RIFF" .... "WEBP"
    if (
        bytes.length >= 12 &&
        bytes[0] === 0x52 &&
        bytes[1] === 0x49 &&
        bytes[2] === 0x46 &&
        bytes[3] === 0x46 &&
        bytes[8] === 0x57 &&
        bytes[9] === 0x45 &&
        bytes[10] === 0x42 &&
        bytes[11] === 0x50
    ) {
        return 'image/webp';
    }
    return undefined;
}

/**
 * Detect a supported image media type from a base64-encoded payload. Only the
 * first few base64 groups are decoded — enough to read the 12-byte header — so
 * this stays cheap even for multi-megabyte images.
 */
export function sniffImageMediaTypeFromBase64(base64: string | undefined | null): string | undefined {
    if (!base64) return undefined;
    try {
        // 24 base64 chars (whitespace stripped) decode to 18 bytes — covers the
        // longest signature we check (WebP, 12 bytes).
        const header = base64.replace(/\s/g, '').slice(0, 24);
        return sniffImageMediaType(Buffer.from(header, 'base64'));
    } catch {
        return undefined;
    }
}
