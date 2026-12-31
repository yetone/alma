import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import type { AskUserQuestionItem } from '../acp-ask-user-question';
import { requestUserQuestion } from '../user-question';
import { tagNativeTool } from './nativeTool';
import { toolHooksContext } from './toolHooks';

const optionSchema = z.object({
    label: z
        .string()
        .describe(
            'The answer text shown on the option, a few words. If you recommend this option, put it first and end the label with " (Recommended)"; the card shows that as a badge.'
        ),
    description: z
        .string()
        .optional()
        .describe('Shown under the label on the card: what this option does and what it costs, in a sentence or a few short "- " bullet lines (trade-offs).'),
});

const questionSchema = z.object({
    question: z.string().describe('The full question to put to the user.'),
    header: z.string().describe('A short label/tag for the question (keep it under ~12 characters).'),
    multiSelect: z.boolean().optional().describe('Set true to let the user pick more than one option.'),
    options: z.array(optionSchema).describe('The choices to offer. May be empty for a pure free-text question; a custom-answer field is always available.'),
});

const askUserQuestionInputSchema = z.object({
    questions: z.array(questionSchema).min(1).describe('One to four questions to ask, presented as a single card the user pages through.'),
});

const askUserQuestionOutputSchema = z.object({
    /** Map of question text → the user's chosen/typed answer (multi-select answers are comma-joined). */
    answers: z.record(z.string(), z.string()),
    /** True when the user skipped, dismissed, or no interactive surface was available. */
    skipped: z.boolean(),
    message: z.string(),
});

/**
 * Ask the user a structured multiple-choice question and block until they answer.
 *
 * Renders the same interactive question card as the ACP AskUserQuestion path, via
 * the shared `requestUserQuestion` dispatcher. Native (non-ACP) agents get parity
 * with Claude Code / ACP agents that have AskUserQuestion built in.
 */
export const askUserQuestionTool = tool({
    description:
        'Ask the user 1-4 multiple-choice questions in an interactive card when you need a decision or input only they can provide (blocks until answered, skipped, or dismissed). Options may describe effects/costs; put a recommended option first and end its label with " (Recommended)". Users can always type a custom free-text answer. Do NOT use for questions you can answer yourself, trivial confirmations with an obvious default, or non-interactive contexts.',
    inputSchema: zodSchema(askUserQuestionInputSchema),
    outputSchema: zodSchema(askUserQuestionOutputSchema),
    execute: async ({ questions }, options) => {
        const context = toolHooksContext.getContext();

        const items: AskUserQuestionItem[] = questions.map(q => ({
            header: q.header ?? '',
            question: q.question,
            multiSelect: q.multiSelect === true,
            // The built-in tool always offers a free-text escape hatch, mirroring
            // Claude Code's AskUserQuestion (which always includes a custom-answer box).
            allowCustomAnswer: true,
            options: (q.options ?? []).map(o => ({ label: o.label, ...(o.description ? { description: o.description } : {}) })),
        }));

        const result = await requestUserQuestion({
            source: 'claude',
            questions: items,
            threadId: context?.threadId,
            metadata: {
                source: context?.source,
                isSubagent: context?.sessionId?.startsWith('subagent:') === true,
                // Carry the tool-call id so the renderer can anchor the answered
                // summary to this tool part in the thread after the card is dismissed.
                ...(options?.toolCallId ? { toolCallId: options.toolCallId } : {}),
            },
            signal: options?.abortSignal,
        });

        if (result.action !== 'accept') {
            const message =
                result.reason === 'no-window'
                    ? 'No interactive window was available to ask the user; proceed using your best judgment.'
                    : result.action === 'cancel'
                      ? 'The user dismissed the question without answering.'
                      : 'The user skipped the question(s) without choosing an answer.';
            return { answers: {}, skipped: true, message };
        }

        const answers: Record<string, string> = {};
        items.forEach((q, index) => {
            const answer = result.answers[index];
            if (!answer) return;
            const custom = typeof answer.custom === 'string' ? answer.custom.trim() : '';
            const value = custom || (q.multiSelect ? answer.selected.join(', ') : (answer.selected[0] ?? ''));
            if (value) answers[q.question] = value;
        });

        const answered = Object.keys(answers).length > 0;
        return {
            answers,
            skipped: !answered,
            message: answered ? 'The user answered.' : 'The user left the question(s) blank.',
        };
    },
});

// go-bridge(turns): server-go/internal/turns/native_askuser.go
tagNativeTool(askUserQuestionTool, 'AskUserQuestion');
