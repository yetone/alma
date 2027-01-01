import path from 'node:path';
import { msysPathToWindows } from './tools/utils';

// Match the file tools on Windows: /d/x names D:\x even if the current drive
// has a folder named d. Keep the original spelling for responses and downloads.
export function absolutePreviewPath(value: unknown, platform: NodeJS.Platform = process.platform) {
    const paths = platform === 'win32' ? path.win32 : path.posix;
    if (typeof value !== 'string' || !paths.isAbsolute(value)) return null;
    return { requestedPath: value, filePath: msysPathToWindows(value, platform) };
}
