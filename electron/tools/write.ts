import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { resolveWorkspacePath, relativeToWorkspace, coercedBoolean } from './utils';
import { wfsWriteFile } from '../remote/workspaceFs';
import { withFileLock } from './fileLock';
import { tagNativeTool } from './nativeTool';

const writeInputSchema = z.object({
    file_path: z.string(),
    content: z.string(),
    create_directories: coercedBoolean().optional().default(true),
});

const writeOutputSchema = z.object({
    file_path: z.string(),
    bytes_written: z.number(),
    updatedAt: z.string(),
});

export const writeTool = tool({
    description:
        'Write or overwrite a file with full content (creates parent directories by default). Read the existing file before overwriting; use Edit for targeted changes.',
    inputSchema: zodSchema(writeInputSchema),
    outputSchema: zodSchema(writeOutputSchema),
    execute: async ({ file_path, content, create_directories = true }) => {
        const resolved = resolveWorkspacePath(file_path);

        // Note: File snapshots are now created at the message level (before assistant generation)
        // for a more intuitive rollback experience

        await withFileLock(resolved, () => wfsWriteFile(resolved, content, { mkdirp: create_directories }));
        return {
            file_path: relativeToWorkspace(resolved),
            bytes_written: Buffer.byteLength(content, 'utf8'),
            updatedAt: new Date().toISOString(),
        };
    },
});
tagNativeTool(writeTool, 'Write'); // go-bridge(turns): native.go
