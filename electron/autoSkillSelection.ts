/**
 * Bounded memory of a thread's auto-selected skills.
 *
 * Merging all previous picks can put nearly every installed skill and its
 * allowed tools into a long thread. A failed selection leaves those picks
 * in place, so bound the history independently of the selection model.
 *
 * Keep the introduction order append-only (new picks append at the end), but
 * retain only the most recently introduced skills once the list is over the
 * cap. Oldest introductions leave first; a turn that made no new picks
 * changes nothing, keeping the prompt prefix stable. Group/presentation/
 * always-inject skills are appended after this by turnSkills/turn and do not
 * count against the cap. Explicit (non-auto) selections are not touched.
 *
 * go-bridge: server-go/internal/skills/turn.go mergeAutoSkillPicks mirrors
 * this exactly. Keep the cap and order in sync.
 */
export const AUTO_SKILL_PICK_CAP = 16;

export interface AutoPickSkillInfo {
    id: string;
    name: string;
    alwaysInject?: boolean;
}

/** Names appended by rules, never by the auto picker; excluded when reading
 * legacy metadata so they do not consume the 16 auto-pick slots. */
export const NON_AUTO_SKILL_NAMES = new Set(['telegram', 'send-file', 'web-search', 'web-fetch', 'selfie', 'image-gen']);

export function isAutoPickSkill(skill: AutoPickSkillInfo): boolean {
    return !skill.alwaysInject && !NON_AUTO_SKILL_NAMES.has(skill.name) && skill.name.toLowerCase() !== 'presentations';
}

/**
 * Merge this turn's picks into the bounded active window:
 *   1. dedupe earlier picks and keep its last AUTO_SKILL_PICK_CAP (active window);
 *   2. an id already in that window keeps its place (stable prompt prefix);
 *   3. an id outside it (a new skill or an old one re-picked after eviction)
 *      appends at the end; the window is capped again.
 */
export function mergeAutoSkillPicks(earlier: Iterable<string>, current: Iterable<string> | null | undefined): string[] {
    const deduped: string[] = [];
    const seen = new Set<string>();
    for (const id of earlier) {
        if (seen.has(id)) continue;
        seen.add(id);
        deduped.push(id);
    }
    const active = deduped.length > AUTO_SKILL_PICK_CAP ? deduped.slice(deduped.length - AUTO_SKILL_PICK_CAP) : deduped;
    for (const id of current ?? []) {
        if (!active.includes(id)) active.push(id);
    }
    return active.length > AUTO_SKILL_PICK_CAP ? active.slice(active.length - AUTO_SKILL_PICK_CAP) : active;
}

/**
 * The auto picks a historical message contributes. New messages write
 * metadata.autoSkillPicks (auto picks only). Old messages fall back to
 * metadata.autoSelectedSkills after removing always-inject, group-chat and
 * presentation skills, which were appended separately and must not take the
 * 16 auto-pick slots.
 */
export function autoPickIdsFromMetadata(
    metadata: { autoSkillPicks?: unknown; autoSelectedSkills?: unknown } | undefined | null,
    enabledSkills: readonly AutoPickSkillInfo[]
): string[] {
    if (!metadata || typeof metadata !== 'object') return [];
    const enabled = new Set(enabledSkills.map(s => s.id));
    const asIds = (v: unknown): string[] => (Array.isArray(v) ? v.filter((id): id is string => typeof id === 'string' && enabled.has(id)) : []);
    if (Array.isArray(metadata.autoSkillPicks)) return asIds(metadata.autoSkillPicks);
    if (!Array.isArray(metadata.autoSelectedSkills)) return [];
    const byId = new Map(enabledSkills.map(s => [s.id, s]));
    return asIds(metadata.autoSelectedSkills).filter(id => {
        const s = byId.get(id);
        return !!s && isAutoPickSkill(s);
    });
}
