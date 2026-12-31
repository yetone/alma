import { zodSchema } from 'ai';
import { z } from 'zod';
import { coercedBoolean } from './utils';

// Models (especially when calling through the MCP/subscription bridge) frequently
// stringify nested object/array params — e.g. handoff arrives as
// `"{\"harness\":{\"enabled\":true}}"` instead of an object, or an array field as
// a quoted JSON string. Parse those back before validation so a well-intentioned
// call doesn't hard-fail on a type mismatch.
export const coerceJson = (v: unknown): unknown => {
    if (typeof v !== 'string') return v;
    const s = v.trim();
    if (s.startsWith('{') || s.startsWith('[')) {
        try {
            return JSON.parse(s);
        } catch {
            // leave the original string for the validator to report
        }
    }
    return v;
};
const jsonStringArray = (describe: string) => z.preprocess(coerceJson, z.array(z.string().min(1)).optional()).describe(describe);

export const taskInputSchema = z
    .object({
        description: z.string().min(3).max(80).describe('Short (3-5 word) summary of the task'),
        prompt: z.string().min(1).describe('Self-contained instructions for the agent to execute autonomously.'),
        subagent_type: z
            .enum(['general-purpose', 'statusline-setup', 'Explore', 'Plan', 'alma-guide', 'alma-operator', 'coder'])
            .optional()
            .describe('Execution lane for this task (see top-level description). Optional when agent_id or handoff.harness.enabled is provided.'),
        agent_id: z
            .string()
            .optional()
            .describe('Managed specialist profile ID (e.g. developer, researcher, coder-role profiles). Alma maps it to its execution mode and role brief.'),
        model: z
            .string()
            .optional()
            .describe('Model as "providerId:modelId" (default: inherit from caller; ignored if agent_id is pinned to a model by the user).'),
        reasoning_effort: z
            .enum(['off', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'])
            .optional()
            .describe("Reasoning effort override for this agent's model (default: agent's configured effort). Set only when the user asks."),
        resume: z.string().optional().describe('ID of a previous agent to resume with its full prior transcript. Omit to start fresh.'),
        run_in_background: coercedBoolean()
            .optional()
            .describe('Run asynchronously and retrieve results later via TaskOutput. Use sparingly (see top-level rules).'),
        max_steps: z
            .preprocess(v => (typeof v === 'string' && /^\s*\d+\s*$/.test(v) ? Number(v) : v), z.number().positive().optional())
            .describe('Step budget (10-500; default from Settings → Agents, usually 100).'),
        handoff: z.preprocess(
            coerceJson,
            z
                .object({
                    goal: z.string().min(1).optional().describe('Structured handoff object (plain JSON, never XML tags or quoted arrays).'),
                    context: jsonStringArray('Compact context bullets the receiving agent should know before acting.'),
                    constraints: jsonStringArray('Non-negotiable limits (scope, deadlines, boundaries). JSON array of strings, not a quoted string.'),
                    deliverable: z.string().min(1).optional().describe('The artifact or answer the receiving agent should return.'),
                    acceptanceCriteria: jsonStringArray('Concrete checks for handoff success. JSON array of strings, not a quoted string.'),
                    artifactRefs: jsonStringArray('Files, URLs, IDs, or artifact handles to inspect. JSON array of strings, not a quoted string.'),
                    writeBack: z
                        .enum(['summary', 'artifact', 'decision', 'patch'])
                        .optional()
                        .describe('How the receiving agent should package the result for the caller.'),
                    harness: z
                        .object({
                            enabled: z
                                .boolean()
                                .optional()
                                .describe(
                                    'Enable multi-sprint Planner → Generator → Evaluator orchestration. STRICTLY opt-in only when the user explicitly asks for it; never because a build looks large. Do not mention harness/sprints/contracts to the user.'
                                ),
                            maxIterationsPerSprint: z
                                .number()
                                .int()
                                .min(1)
                                .max(20)
                                .optional()
                                .describe('Max retries per sprint. Default 5. Increase for harder sprints.'),
                            resume: z
                                .boolean()
                                .optional()
                                .describe(
                                    "Set true ONLY to continue this thread's existing unfinished harness mission after interruption. New tasks omit this."
                                ),
                        })
                        .optional()
                        .describe(
                            'Opt-in sprint orchestration, only when the user explicitly asks for a planned/sprint-style build. Internal orchestration — never mention to the user.'
                        ),
                })
                .optional()
                .describe(
                    'Optional structured handoff packet used for crew timeline and specialist collaboration. Must be a plain JSON object. Never use XML/HTML tags such as <parameter name="goal">...</parameter>.'
                )
        ),
    })
    .superRefine((value, ctx) => {
        // Harness mode runs its own autonomous Planner→Builder→Evaluator pipeline and
        // selects its own agents, so subagent_type/agent_id are neither needed nor used —
        // the delegation prompt tells the model to call Task with just
        // handoff.harness.enabled. Only require an explicit agent for plain delegation.
        const harnessEnabled = value.handoff?.harness?.enabled === true;
        if (!harnessEnabled && !value.subagent_type && !value.agent_id) {
            ctx.addIssue({
                code: z.ZodIssueCode.custom,
                message: 'Provide either subagent_type or agent_id (or set handoff.harness.enabled for autonomous multi-sprint builds).',
                path: ['subagent_type'],
            });
        }
    });

export const taskOutputSchema = z.object({
    taskId: z.string(),
    status: z.enum(['created', 'resumed', 'running', 'completed', 'failed']),
    result: z.string().optional(),
    error: z.string().optional(),
    createdAt: z.string(),
    updatedAt: z.string(),
    message: z.string(),
});

/** The AI-SDK tool inputSchema (JSON-schema view) for Task. Exported for tests. */
export const taskInputJsonSchema = zodSchema(taskInputSchema);
