import { databaseService } from '../database-sqlite';

type Named = { id: string; name: string };

/**
 * Whether the user's message names the skill: picked in the composer's
 * /skills: list (slashSelectedSkills, and its <name> token) or typed as
 * Claude Code's /name.
 */
export function messageNamesSkill(text: string, picked: readonly Named[] | undefined, skill: Named): boolean {
    if (picked?.some(p => p.id === skill.id || p.name === skill.name)) return true;
    const name = skill.name.toLowerCase();
    const lower = text.toLowerCase();
    if (lower.includes(`<${name}>`)) return true;
    const esc = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    return new RegExp(`(^|\\s)/(skills:)?${esc}(?=\\s|$)`).test(lower);
}

/**
 * The ids of the skills a message's metadata names (slashSelectedSkills, what
 * the composer's "/" sends), in order, each once. Go's twin:
 * turnprep/skillsbody.go NamedSkillIDs.
 */
export function slashSkillIds(metadata: unknown): string[] {
    const list = (metadata as { slashSelectedSkills?: unknown } | null | undefined)?.slashSelectedSkills;
    if (!Array.isArray(list)) return [];
    return [...new Set(list.map(s => (s as Partial<Named> | null)?.id).filter((id): id is string => typeof id === 'string' && id !== ''))];
}

/**
 * The skills named by the message a turn answers. A fresh send carries its
 * metadata; a retry has it on the stored row (before the message it replaces).
 */
export function turnNamedSkillIds(
    threadId: string,
    opts: { source?: unknown; retryOfMessageId?: string | null; regenerate?: boolean; userMessageMetadata?: unknown } | undefined
): string[] {
    if (opts?.source) return []; // not the user's send
    if (opts?.userMessageMetadata) return slashSkillIds(opts.userMessageMetadata);
    if (!opts?.retryOfMessageId && !opts?.regenerate) return [];
    const rows = databaseService.getActivePathMessages(threadId);
    const cut = opts.retryOfMessageId ? rows.findIndex(m => m.id === opts.retryOfMessageId) : -1;
    const last = (cut < 0 ? rows : rows.slice(0, cut)).findLast(m => m.message?.role === 'user' && !m.parentToolCallId);
    return slashSkillIds(last?.metadata);
}

/**
 * A manual-only skill (disable-model-invocation) loads only when the latest
 * user message of the thread names it (Discord: cgyy). Mirrored for Go's
 * Skill by goNativeSkillsConfig's manualOnly.
 */
export function userNamedSkill(threadId: string | undefined, skill: Named): boolean {
    if (!threadId) return false;
    const last = databaseService.getActivePathMessages(threadId).findLast(m => m.message?.role === 'user' && !m.parentToolCallId);
    if (!last) return false;
    const text = (last.message.parts ?? []).map(p => (p.type === 'text' ? p.text : '')).join('\n');
    return messageNamesSkill(text, last.metadata?.slashSelectedSkills, skill);
}
