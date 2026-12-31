import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { tagNativeTool } from './nativeTool';
import { getShellSnapshot, killShell, killGoShell } from './shellManager';

const killShellInputSchema = z.object({
    shell_id: z.string(),
});

const killShellOutputSchema = z.object({
    shell_id: z.string(),
    killed: z.boolean(),
    signal: z.string().nullable(),
});

export const killShellTool = tagNativeTool(
    tool({
        description: 'Terminate a running background Bash shell by `shell_id` (Bash bash_id). Returns whether it was killed and the signal sent.',
        inputSchema: zodSchema(killShellInputSchema),
        outputSchema: zodSchema(killShellOutputSchema),
        execute: async ({ shell_id }) => {
            // A shell a Go turn started is killed in the Go server (shell_node.go).
            const result = getShellSnapshot(shell_id) ? killShell(shell_id) : ((await killGoShell(shell_id)) ?? { killed: false });
            return {
                shell_id,
                killed: result.killed,
                signal: result.signal ?? null,
            };
        },
    }),
    'KillShell'
); // go-bridge(turns): native_bash.go (shells the Go turn started)
