import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { imageNotLoadedNotice, modelCanSeeImages } from './toolHooks';
import { execFile } from 'child_process';
import { readFile, rm } from 'fs/promises';
import { tmpdir } from 'os';
import { join } from 'path';
import { promisify } from 'util';

const execFileAsync = promisify(execFile);

const screenshotInputSchema = z.object({
    region: z.enum(['full', 'window']).optional().default('full').describe('Capture full screen or a specific window. Default: full screen.'),
});

const screenshotOutputSchema = z.object({
    success: z.boolean(),
    image_base64: z.string().optional().describe('Base64 encoded JPEG image (resized for model context)'),
    full_image_path: z.string().optional().describe('Path to full resolution screenshot file'),
    width: z.number().optional(),
    height: z.number().optional(),
    error: z.string().optional(),
});

/**
 * Maximum width for the image sent to the model context.
 * Full-res screenshots (5K = 5120px) would be ~1-5MB base64 and blow up context.
 * 1024px wide is enough for the model to read text and see UI elements (~50-150KB).
 */
const MAX_MODEL_WIDTH = 1024;

export const screenshotTool = tool({
    description:
        'Take a screenshot of the screen. Returns a resized preview for you to see, and saves the full resolution file. Use this to check UI state, read on-screen content, debug visual issues, or verify your actions.',
    inputSchema: zodSchema(screenshotInputSchema),
    outputSchema: zodSchema(screenshotOutputSchema),
    execute: async ({ region }) => {
        if (!modelCanSeeImages()) {
            return { success: false, error: 'The current model does not support vision, so a screenshot would not be usable.' };
        }
        try {
            const ts = Date.now();
            const fullFile = join(tmpdir(), `alma-screenshot-full-${ts}.jpg`);
            const thumbFile = join(tmpdir(), `alma-screenshot-thumb-${ts}.jpg`);
            const flags = region === 'window' ? '-w' : '';

            // Capture full resolution screenshot
            await execFileAsync('/usr/sbin/screencapture', ['-x', ...(flags ? [flags] : []), '-t', 'jpg', fullFile], {
                timeout: 10_000,
                windowsHide: true,
            });

            // Get image dimensions via sips
            let width = 0;
            let height = 0;
            try {
                const { stdout: sipsOut } = await execFileAsync('/usr/bin/sips', ['-g', 'pixelWidth', '-g', 'pixelHeight', fullFile], {
                    encoding: 'utf8',
                    timeout: 10_000,
                    windowsHide: true,
                });
                const wMatch = sipsOut.match(/pixelWidth:\s*(\d+)/);
                const hMatch = sipsOut.match(/pixelHeight:\s*(\d+)/);
                if (wMatch) width = parseInt(wMatch[1]);
                if (hMatch) height = parseInt(hMatch[1]);
            } catch {
                /* ignore */
            }

            // Create a resized thumbnail for the model context
            let thumbBase64: string;
            if (width > MAX_MODEL_WIDTH) {
                try {
                    await execFileAsync(
                        '/usr/bin/sips',
                        ['--resampleWidth', String(MAX_MODEL_WIDTH), '--setProperty', 'formatOptions', '60', fullFile, '--out', thumbFile],
                        {
                            timeout: 10000,
                            windowsHide: true,
                        }
                    );
                    thumbBase64 = (await readFile(thumbFile)).toString('base64');
                    await rm(thumbFile, { force: true });
                } catch {
                    // Fallback: send full image if resize fails
                    thumbBase64 = (await readFile(fullFile)).toString('base64');
                }
            } else {
                thumbBase64 = (await readFile(fullFile)).toString('base64');
            }

            return {
                success: true,
                image_base64: thumbBase64,
                full_image_path: fullFile,
                width,
                height,
            };
        } catch (err: unknown) {
            return { success: false, error: err instanceof Error ? err.message : 'Screenshot failed' };
        }
    },
    // AI SDK v6: use `toModelOutput` (not the old `experimental_toToolResultContent`
    // — that was silently ignored on v6, meaning the model was never actually
    // seeing screenshots). Emit an `image-data` content part so the base64
    // reaches the provider as a vision input.
    toModelOutput: ({ output }) => {
        // Older DB records may have stored this output as a truncated JSON
        // string instead of an object. Never return value:undefined — AI SDK's
        // ModelMessage schema requires value to be a string.
        if (typeof output !== 'object' || output === null) {
            return { type: 'text' as const, value: typeof output === 'string' ? output : String(output ?? '') };
        }
        if (output.success && output.image_base64) {
            if (!modelCanSeeImages()) {
                return {
                    type: 'text' as const,
                    value: `Screenshot captured (${output.width}x${output.height}) and saved at: ${output.full_image_path}\n${imageNotLoadedNotice()}`,
                };
            }
            return {
                type: 'content' as const,
                value: [
                    {
                        type: 'text' as const,
                        text: `Screenshot captured (${output.width}x${output.height}, resized to ${MAX_MODEL_WIDTH}px wide for context). Full resolution saved at: ${output.full_image_path}`,
                    },
                    {
                        type: 'file' as const,
                        data: { type: 'data' as const, data: output.image_base64 },
                        mediaType: 'image/jpeg',
                        ...(output.full_image_path ? { filename: output.full_image_path } : {}),
                    },
                ],
            };
        }
        return { type: 'text' as const, value: output.error || 'Screenshot failed' };
    },
});
