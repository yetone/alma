import { describe, expect, it } from 'vitest';

import { sniffImageMediaType, sniffImageMediaTypeFromBase64 } from './image-utils';

const JPEG = Buffer.from([0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46]);
const PNG = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const GIF = Buffer.from([0x47, 0x49, 0x46, 0x38, 0x39, 0x61]);
const WEBP = Buffer.from([0x52, 0x49, 0x46, 0x46, 0x00, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50]);
const PDF = Buffer.from([0x25, 0x50, 0x44, 0x46, 0x2d]);

describe('sniffImageMediaType', () => {
    it('detects JPEG / PNG / GIF / WebP from magic bytes', () => {
        expect(sniffImageMediaType(JPEG)).toBe('image/jpeg');
        expect(sniffImageMediaType(PNG)).toBe('image/png');
        expect(sniffImageMediaType(Buffer.from('GIF87a'))).toBe('image/gif');
        expect(sniffImageMediaType(GIF)).toBe('image/gif');
        expect(sniffImageMediaType(WEBP)).toBe('image/webp');
    });

    it('returns undefined for non-image / unknown / too-short buffers', () => {
        expect(sniffImageMediaType(PDF)).toBeUndefined();
        expect(sniffImageMediaType(Buffer.from([0x01, 0x02]))).toBeUndefined();
        expect(sniffImageMediaType(undefined)).toBeUndefined();
        expect(sniffImageMediaType(null)).toBeUndefined();
    });

    it('requires a complete PNG or GIF signature before overriding an attachment type', () => {
        const badPng = Buffer.from(PNG);
        badPng[7] = 0;
        for (const bytes of [PNG.subarray(0, 7), badPng, GIF.subarray(0, 5), Buffer.from('GIF8-bit'), Buffer.from('GIF89b')]) {
            expect(sniffImageMediaType(bytes)).toBeUndefined();
            expect(sniffImageMediaTypeFromBase64(bytes.toString('base64'))).toBeUndefined();
        }
    });

    it('does not false-positive WebP on a RIFF container that is not WEBP', () => {
        const wav = Buffer.from([0x52, 0x49, 0x46, 0x46, 0x00, 0x00, 0x00, 0x00, 0x57, 0x41, 0x56, 0x45]);
        expect(sniffImageMediaType(wav)).toBeUndefined();
    });
});

describe('sniffImageMediaTypeFromBase64', () => {
    it('detects the real type from a base64 payload', () => {
        expect(sniffImageMediaTypeFromBase64(JPEG.toString('base64'))).toBe('image/jpeg');
        expect(sniffImageMediaTypeFromBase64(PNG.toString('base64'))).toBe('image/png');
        expect(sniffImageMediaTypeFromBase64(WEBP.toString('base64'))).toBe('image/webp');
    });

    it('exposes the mislabel: a JPEG declared as image/png sniffs to image/jpeg', () => {
        // This is the exact bug Anthropic rejects — declared png, bytes are jpeg.
        const declared = 'image/png';
        const sniffed = sniffImageMediaTypeFromBase64(JPEG.toString('base64'));
        expect(sniffed).toBe('image/jpeg');
        expect(sniffed).not.toBe(declared);
    });

    it('returns undefined for empty / non-image base64', () => {
        expect(sniffImageMediaTypeFromBase64('')).toBeUndefined();
        expect(sniffImageMediaTypeFromBase64(undefined)).toBeUndefined();
        expect(sniffImageMediaTypeFromBase64(PDF.toString('base64'))).toBeUndefined();
    });
});
