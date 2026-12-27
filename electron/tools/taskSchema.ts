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
const jsonStringArray = (describe: string) =>
    z
        .preprocess(coerceJson, z.array(z.string().min(1)).optional())
        .optional()
        .describe(describe);

export const taskInputSchema = z
    .object({
        description: z.string().min(3).max(80).describe('A short (3-5 word) description of the task'),
        prompt: z.string().min(1).describe('The task for the agent to perform. Should be clear and detailed so the agent can work autonomously.'),
        subagent_type: z
            .enum(['general-purpose', 'statusline-setup', 'Explore', 'Plan', 'alma-guide', 'alma-operator', 'coder'])
            .optional()
            .describe('The type of specialized agent to use for this task. Optional when agent_id is provided.'),
        agent_id: z
            .string()
            .optional()
            .describe(
                'Optional managed specialist agent ID, such as designer, product-manager, developer, researcher, or operator. When provided, Alma maps it to the configured execution mode and injects the specialist brief.'
            ),
        model: z
            .string()
            .optional()
            .describe(
                'Optional model ("providerId:modelId") to use for this agent. If not specified, inherits from parent. Ignored when agent_id names an agent the user pinned to a model. Prefer smaller models for quick, straightforward tasks to minimize cost and latency.'
            ),
        reasoning_effort: z
            .enum(['off', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'])
            .optional()
            .describe(
                'Optional reasoning effort for this agent\'s model (on the model passed in `model`, or the inherited one). Leave unset to keep the agent\'s configured effort. Use it when the user asks for one, e.g. "run a subagent at high effort".'
            ),
        resume: z
            .string()
            .optional()
            .describe('Optional agent ID to resume from. If provided, the agent will continue from the previous execution transcript.'),
        run_in_background: coercedBoolean().optional().describe('Set to true to run this agent in the background. Use TaskOutput to read the output later.'),
        max_steps: z
            .preprocess(v => (typeof v === 'string' && /^\s*\d+\s*$/.test(v) ? Number(v) : v), z.number().positive().optional())
            .optional()
            .describe(
                'Optional step budget for this run (10-500; default from Settings → Agents, normally 100). Raise it for a large multi-file job; the agent is told when it is running low.'
            ),
        handoff: z
            .preprocess(
                coerceJson,
                z
                    .object({
                        goal: z.string().min(1).optional().describe('Why this agent is being engaged and what outcome it owns.'),
                        context: jsonStringArray('Compact context bullets the receiving agent should know before acting.'),
                        constraints: jsonStringArray(
                            'Non-negotiable constraints such as deadlines, scope limits, or technical boundaries. Use a real JSON array like ["..."], not a quoted JSON string.'
                        ),
                        deliverable: z.string().min(1).optional().describe('The artifact or answer the receiving agent should return.'),
                        acceptanceCriteria: jsonStringArray(
                            'Concrete checks that define a successful handoff completion. Use a real JSON array like ["..."], not a quoted JSON string.'
                        ),
                        artifactRefs: jsonStringArray(
                            'Relevant file paths, URLs, IDs, or artifact handles to inspect. Use a real JSON array like ["..."], not a quoted JSON string.'
                        ),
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
                                        'Set to true to run the pre-planned multi-sprint orchestration. STRICTLY opt-in: only when the user explicitly asks for a planned/sprint-style build (sprints, plan-first-then-execute, formal acceptance criteria) — never because a build looks big. Do NOT mention harness/sprints/contracts to the user — these are internal implementation details.'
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
                                        "Set true ONLY when the user asks to CONTINUE this thread's existing unfinished harness mission (after an interruption or failure). Never set it for a new task — a new task always gets a fresh mission and a fresh plan."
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
            )
            .optional(),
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
