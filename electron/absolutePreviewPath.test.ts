import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { absolutePreviewPath } from './absolutePreviewPath';

describe('absolute file previews', () => {
    it('uses the Windows drive for I/O and keeps the requested path for the text response', () => {
        const requestedPath = '/d/reports/one file.pdf';
        expect(absolutePreviewPath(requestedPath, 'win32')).toEqual({ requestedPath, filePath: 'D:\\reports\\one file.pdf' });
        expect(absolutePreviewPath(requestedPath, 'linux')?.filePath).toBe(requestedPath);
    });

    it('only treats forward-slash drive prefixes as Git Bash paths on Windows', () => {
        expect(absolutePreviewPath('/d/file.pdf', 'win32')?.filePath).toBe('D:\\file.pdf');
        for (const value of ['\\d\\file.pdf', '/docs/file.pdf', 'C:\\d\\file.pdf', '\\\\host\\share\\file.pdf']) {
            expect(absolutePreviewPath(value, 'win32')?.filePath).toBe(value);
        }
    });

    it('rejects missing, repeated and relative paths', () => {
        for (const value of [undefined, ['/d/file.pdf'], 'file.pdf', 'D:file.pdf']) {
            expect(absolutePreviewPath(value, 'win32')).toBeNull();
        }
    });

    it.runIf(process.platform === 'win32')('reads the same PDF bytes via drive and Git Bash paths', () => {
        const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-preview-'));
        try {
            const file = path.join(dir, '报告 final.pdf');
            const bytes = Buffer.from('%PDF-1.7\n%\x80\xff\n%%EOF', 'latin1');
            fs.writeFileSync(file, bytes);
            const drivePath = file.replaceAll('\\', '/');
            const msysPath = `/${drivePath[0].toLowerCase()}${drivePath.slice(2)}`;
            for (const query of [drivePath, msysPath]) {
                expect(fs.readFileSync(absolutePreviewPath(query)!.filePath)).toEqual(bytes);
            }
        } finally {
            fs.rmSync(dir, { recursive: true, force: true });
        }
    });
});
