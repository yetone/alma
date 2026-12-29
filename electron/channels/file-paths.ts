/**
 * File path extraction for bridge attachments (#601).
 *
 * Paths in reply and tool-result text may contain spaces and non-ASCII
 * characters (the default macOS workspace lives under "Application
 * Support"), so extraction matches up to a known media or document
 * extension instead of stopping at whitespace. Callers still verify each
 * candidate with fs.existsSync before sending, which keeps prose that
 * merely looks like a path harmless.
 */

const MEDIA_EXTENSIONS = [
    'jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp', 'svg', 'tiff', 'tif', 'heic', 'heif', 'avif',
    'mp4', 'mov', 'avi', 'mkv', 'webm', 'flv', 'm4v', '3gp',
    'mp3', 'wav', 'ogg', 'flac', 'aac', 'm4a', 'opus', 'wma', 'aiff',
    'pdf', 'zip', 'csv', 'xlsx',
].join('|');

const NON_SPACE = String.raw`[^\x00-\x20"'<>()[\]{}|,]`;
// One char that does not start a known extension at a path end, so a match
// stops at the first extension instead of running into the next path.
const TEMPERED = String.raw`(?:(?!\.(?:${MEDIA_EXTENSIONS})(?![\w])(?:[\s,.;:!?)\]}>"']|$))${NON_SPACE})`;

/** Any path-like token ending in a known media or document extension. */
export const FILE_PATH_REGEX = new RegExp(
    `([/~](?:${TEMPERED}+ )*(?:${NON_SPACE}+)\\.(?:${MEDIA_EXTENSIONS}))(?![\\w])`,
    'giu',
);

/** Replies often wrap paths in quotes, backticks or parentheses. */
export function stripPathPunctuation(path: string): string {
    return path.replace(/^[`"'([{]+/, '').replace(/[.,;:!?)\]}>"'`]+$/, '');
}

/** Every path candidate in `text`, punctuation-trimmed, in order. */
export function extractFilePaths(text: string): string[] {
    const paths: string[] = [];
    for (const match of text.matchAll(FILE_PATH_REGEX)) {
        const fp = stripPathPunctuation(match[1]);
        if (fp) paths.push(fp);
    }
    return paths;
}
