/**
 * Thin outbound system envelope for independent ACP agent runtimes (DSH) —
 * Wave 2.1, Module B.
 *
 * Go twin: server-go/internal/agentprofile/envelope.go.
 * Keep code-point budgets, fixed template text, section tags, and
 * never-truncate safety boundary semantics in exact parity with Go.
 */
import { agentCapabilityProfileFor, type AgentCapabilityProfile } from './agent-capability-profile';

export const MAX_THIN_SYSTEM_TEMPLATE_CP = 1024;
export const MAX_THIN_TITLE_CP = 160;
export const MAX_THIN_PROJECT_GOAL_CP = 600;
export const MAX_THIN_HANDOFF_CP = 2400;
export const MAX_THIN_BOUNDARY_BUDGET_CP = 2000;
export const MAX_THIN_LEAD_ROSTER_CP = 300;
export const MAX_THIN_LEAD_ROSTER_LINES = 3;

export const READONLY_SAFETY_BOUNDARY =
    'READ-ONLY BOUNDARY (enforced): this turn is read-only; do not modify files, run mutating commands, or invoke write tools.';
export const ISOLATED_SAFETY_BOUNDARY =
    'ISOLATED REVIEW BOUNDARY (enforced): this thread is isolated; do not assume cross-thread memory, user profile, or project card context.';

export interface ThinEnvelopeInput {
    profile: Pick<AgentCapabilityProfile, 'id'>;
    threadTitle?: string | null;
    projectGoal?: string | null;
    projectBoundary?: string | null;
    readonlyConstraint?: boolean;
    isolatedConstraint?: boolean;
    explicitSkillNotes?: readonly string[] | null;
    extraSafetyConstraints?: readonly string[] | null;
}

export interface ThinEnvelopeResult {
    systemPrompt: string;
    templateCodePoints: number;
    titleCodePoints: number;
    projectGoalCodePoints: number;
    boundaryCodePoints: number;
    boundaryOverBudget: boolean;
}

/** Count Unicode scalar values (code points), matching Go's utf8.RuneCountInString. */
export function codePointLength(s: string): number {
    let n = 0;
    for (const _ of s) n++;
    return n;
}

/** Clip a string to at most maxCp Unicode code points, matching Go's ClipRunes. */
export function clipCodePoints(s: string, maxCp: number): string {
    const trimmed = s.trim();
    const cps = Array.from(trimmed);
    if (cps.length <= maxCp) return trimmed;
    if (maxCp <= 1) return '…';
    return `${cps.slice(0, maxCp - 1).join('').trimEnd()}…`;
}

/** Feature flag: `chat.dshThinPrompt` (defaults to true for DSH; false reverts to legacy prompt). */
export function dshThinPromptEnabled(settings: unknown): boolean {
    if (!settings || typeof settings !== 'object') return true;
    const chat = (settings as { chat?: unknown }).chat;
    if (!chat || typeof chat !== 'object') return true;
    return (chat as { dshThinPrompt?: unknown }).dshThinPrompt !== false;
}

/**
 * True when generic main-conversation / lead ephemeralContext templates MUST
 * be suppressed so they cannot bypass the thin prompt gate via user message
 * prepending (Wave 3 P1-1 / P0-24).
 */
export function shouldSuppressEphemeralTemplates(input: {
    acpCommand?: string | null;
    settings?: unknown;
}): boolean {
    const profile = agentCapabilityProfileFor({ acpCommand: input.acpCommand });
    return profile.thinPrompt && dshThinPromptEnabled(input.settings);
}

/**
 * Distill a full `<lead-mode>` boilerplate context into a compact
 * `<lead_roster>` summary (<= 3 content lines, <= 300 Unicode code points) for
 * DSH lead threads: keeps Goal + active/blocked/recent child thread status
 * while stripping 100% of the verbose `How:` command manual and persona text.
 * Go twin: agentprofile.CompactLeadRosterForThinPrompt.
 */
export function compactLeadRosterForThinPrompt(leadCtx: string | null | undefined): string {
    if (!leadCtx || !leadCtx.trim()) return '';

    const rawLines = leadCtx.replace(/\r\n/g, '\n').split('\n');
    let goal = '';
    let inThreads = false;
    const activeItems: string[] = [];
    const otherItems: string[] = [];

    for (const raw of rawLines) {
        const line = raw.trim();
        if (!line) continue;
        if (line === 'How:' || line.startsWith('How:') || line === '</lead-mode>') {
            break;
        }
        if (line.startsWith('Goal:')) {
            goal = line.slice('Goal:'.length).trim();
            inThreads = false;
            continue;
        }
        if (line === 'Threads:') {
            inThreads = true;
            continue;
        }
        if (inThreads && line.startsWith('#')) {
            const formatted = formatCompactLeadChildLine(line);
            const lower = formatted.toLowerCase();
            if (
                lower.includes('[working]') ||
                lower.includes('[running]') ||
                lower.includes('[needs you]') ||
                lower.includes('[needs_you]') ||
                lower.includes('[blocked]') ||
                lower.includes('[error]') ||
                lower.includes('[failed]')
            ) {
                activeItems.push(formatted);
            } else {
                otherItems.push(formatted);
            }
        }
    }

    const orderedThreads = [...activeItems, ...otherItems];
    const bodyLines: string[] = [];
    if (goal) {
        bodyLines.push(`Goal: ${clipCodePoints(goal, 120)}`);
    }
    const slots = Math.max(0, MAX_THIN_LEAD_ROSTER_LINES - bodyLines.length);
    if (slots > 0 && orderedThreads.length > 0) {
        const picked = orderedThreads.slice(0, slots);
        const remaining = orderedThreads.length - picked.length;
        for (let i = 0; i < picked.length; i++) {
            let entry = clipCodePoints(picked[i], 85);
            if (i === picked.length - 1 && remaining > 0) {
                const suffix = ` (+${remaining} more)`;
                entry = `${clipCodePoints(picked[i], Math.max(12, 85 - codePointLength(suffix)))}${suffix}`;
            }
            bodyLines.push(entry);
        }
    }
    if (bodyLines.length === 0) {
        bodyLines.push('Lead: active (no threads yet)');
    }

    const openTag = '<lead_roster>\n';
    const closeTag = '\n</lead_roster>';
    const maxBodyCp = MAX_THIN_LEAD_ROSTER_CP - codePointLength(openTag) - codePointLength(closeTag);
    let body = bodyLines.slice(0, MAX_THIN_LEAD_ROSTER_LINES).join('\n');
    if (codePointLength(body) > maxBodyCp) {
        const perLine = Math.max(16, Math.floor((maxBodyCp - (bodyLines.length - 1)) / bodyLines.length));
        body = bodyLines
            .slice(0, MAX_THIN_LEAD_ROSTER_LINES)
            .map(l => clipCodePoints(l, perLine))
            .join('\n');
        if (codePointLength(body) > maxBodyCp) {
            body = clipCodePoints(body, maxBodyCp);
        }
    }
    return `${openTag}${body}${closeTag}`;
}

function formatCompactLeadChildLine(line: string): string {
    const dashIdx = line.indexOf(' — ');
    if (dashIdx < 0) return line;
    const head = line.slice(0, dashIdx).trim();
    const tail = line.slice(dashIdx + ' — '.length).trim();
    const parts = tail.split(',').map(p => p.trim()).filter(Boolean);
    // Typical tail: "Claude, working" or "Alma, done, PR #12 open" -> pick status token after agent
    let state = parts.length >= 2 ? parts[1] : parts[0] || '';
    if (state === 'isolated' && parts.length >= 3) {
        state = parts[2];
    }
    return state ? `${head} [${state}]` : head;
}

/**
 * Apply the agent profile's autoCompact capability gate (DSH owns its own
 * compaction -> enabled forced false; legacy ACP/direct models unchanged).
 * Used directly by server.ts prepareTurnRequest & token-limit recovery (P0-23 / M12).
 */
export function resolveAutoCompactForAgentProfile<T extends { enabled: boolean }>(
    profile: Pick<AgentCapabilityProfile, 'autoCompact'>,
    resolved: T
): T {
    return profile.autoCompact ? resolved : { ...resolved, enabled: false };
}

/**
 * Build the minimal outbound system prompt for a thin-prompt runtime directly,
 * without assembling and regex-stripping Alma's full prompt.
 *
 * Budgets:
 * - Fixed system template <= 1024 Unicode code points.
 * - Thread title <= 160 code points.
 * - Project goal <= 600 code points (omitted when isolated).
 * - Safety/project/readonly/isolation boundaries are NEVER truncated; if they
 *   exceed MAX_THIN_BOUNDARY_BUDGET_CP, `boundaryOverBudget` is set to true
 *   while keeping every character intact.
 */
export function buildThinEnvelope(input: ThinEnvelopeInput): ThinEnvelopeResult {
    const name = input.profile.id === 'dsh' ? 'DeepSeek Harness' : 'an autonomous ACP agent';
    const fixedTemplate = [
        `You are ${name} running in an Alma thread.`,
        '',
        'Work from the current user message and its explicit attachments or references. Your own session owns its context, skills, MCP tools and memory discovery; Alma does not auto-inject its skill catalogue, memory, activity digest or summaries here.',
        '',
        'If a decision belongs to the user, ask and stop. When done, report what you ran, what it showed, and anything still open.',
    ].join('\n');

    const templateCodePoints = codePointLength(fixedTemplate);
    const sections: string[] = [fixedTemplate];

    const clippedTitle = input.threadTitle ? clipCodePoints(input.threadTitle, MAX_THIN_TITLE_CP) : '';
    const titleCodePoints = clippedTitle ? codePointLength(clippedTitle) : 0;
    if (clippedTitle) {
        sections.push(`Thread title: ${clippedTitle}`);
    }

    // Isolated threads never receive project card goals or project boundaries.
    const clippedGoal =
        !input.isolatedConstraint && input.projectGoal ? clipCodePoints(input.projectGoal, MAX_THIN_PROJECT_GOAL_CP) : '';
    const projectGoalCodePoints = clippedGoal ? codePointLength(clippedGoal) : 0;
    if (clippedGoal) {
        sections.push(`<project_goal>\n${clippedGoal}\n</project_goal>`);
    }

    const boundaries: string[] = [];
    if (!input.isolatedConstraint && input.projectBoundary?.trim()) {
        boundaries.push(input.projectBoundary.trim());
    }
    if (input.readonlyConstraint) {
        boundaries.push(READONLY_SAFETY_BOUNDARY);
    }
    if (input.isolatedConstraint) {
        boundaries.push(ISOLATED_SAFETY_BOUNDARY);
    }
    for (const extra of input.extraSafetyConstraints ?? []) {
        const t = extra?.trim();
        if (t) boundaries.push(t);
    }

    const joinedBoundaries = boundaries.join('\n');
    const boundaryCodePoints = joinedBoundaries ? codePointLength(joinedBoundaries) : 0;
    const boundaryOverBudget = boundaryCodePoints > MAX_THIN_BOUNDARY_BUDGET_CP;
    if (joinedBoundaries) {
        // Safety boundaries are never silently truncated.
        sections.push(`<safety_boundaries>\n${joinedBoundaries}\n</safety_boundaries>`);
    }

    const explicitSkills = (input.explicitSkillNotes ?? []).map(s => s.trim()).filter(Boolean);
    if (explicitSkills.length > 0) {
        sections.push(`<explicit_skills>\n${explicitSkills.join('\n')}\n</explicit_skills>`);
    }

    return {
        systemPrompt: sections.join('\n\n'),
        templateCodePoints,
        titleCodePoints,
        projectGoalCodePoints,
        boundaryCodePoints,
        boundaryOverBudget,
    };
}
