import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { tagNativeTool } from './nativeTool';

/**
 * AttemptCompletion tool - helps prevent Gemini models from stopping prematurely.
 *
 * Gemini models have a tendency to stop generation before fully completing tasks.
 * This tool provides a structured way for the model to signal task completion,
 * encouraging it to continue working until all steps are finished.
 *
 * Reference: avante.nvim implementation of attempt_completion tool
 */

const attemptCompletionInputSchema = z.object({
    result: z
        .string()
        .describe(
            "The result of the task. Formulate this result in a way that is final and does not require further input from the user. Don't end your result with questions or offers for further assistance."
        ),
    command: z
        .string()
        .optional()
        .describe(
            "A CLI command to execute to show a live demo of the result. For a web page or app, open it in Alma's sidebar browser: `alma iab goto http://localhost:3000` for a running dev server, or `alma preview start` to serve an HTML site (then `alma iab goto` its URL). Never use the OS browser (`open index.html`) or commands that only print text like `echo`/`cat`. Use a valid OS command with no harmful side effects."
        ),
});

const attemptCompletionOutputSchema = z.object({
    success: z.boolean().describe('Whether the task was completed successfully'),
    result: z.string().describe('The completion result message'),
});

export const attemptCompletionTool = tool({
    description:
        'Present the final result when the requested task is complete. Tool results are returned automatically: inspect them and keep working until done — never wait for the user to say "continue" or claim completion after a failed tool call or unfinished work. Ask the user only when their input or permission is genuinely required. Put the actual answer or deliverable summary in `result`. Before each tool call, write one short sentence in the user\'s language saying what you are about to do and why.',
    inputSchema: zodSchema(attemptCompletionInputSchema),
    outputSchema: zodSchema(attemptCompletionOutputSchema),
    execute: async ({ result }) => {
        // This tool simply signals completion - the result is passed through
        // The model should only call this after confirming all previous tool uses succeeded
        return {
            success: true,
            result: result,
        };
    },
});
tagNativeTool(attemptCompletionTool, 'AttemptCompletion'); // go-bridge(turns): genui.go
