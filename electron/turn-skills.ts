/**
 * Which skills a turn lists in <available_skills>, the text that lists them,
 * and the tools they need (Bash, Skill and each skill's allowed-tools).
 *
 * go-bridge(turnskills): the Go server reads the skills, the thread's earlier
 * picks and its channel mapping; POST /__alma_go/turn/skills answers
 * {"result": TurnSkills} or {"fallback": reason}, and on a fallback (or a
 * failed request) this file's own reading runs. Go only answers when its
 * enabled skills are this process's (enabledIds + unofferedIds).
 */
import { createHash } from 'node:crypto';
import { join } from 'node:path';
import { mergeAutoSelection } from './autoSelectionOrder';
import { channelMappingService } from './channels/channel-mapping';
import { databaseService } from './database-sqlite';
import { briefSkillDescription } from './skills/briefDescription';
import { skillsManager, type Skill } from './skills/skillsManager';
import { skillsChosenOff } from './turn-skill-gate';

export interface TurnSkillsRequest {
    threadId: string;
    workspacePath?: string | null;
    workspaceHostId?: string | null;
    hasThread: boolean;
    /** useAutoSkillSelection */
    auto: boolean;
    /** skillAnalysisResult?.skillIds */
    analysisSkillIds: string[] | null | undefined;
    /** shouldEnablePresentationSkill (only read in auto mode) */
    presentation: boolean;
    threadSkillIds: unknown;
    /** settings.chat.defaultSkillSelection, for a thread that never chose */
    defaultSkillSelection?: unknown;
    /** settings.chat.listUnpickedSkills === false: auto mode lists only its picks, no <other_skills> */
    hideOtherSkills?: boolean;
    /** getSkillAllowList */
    allow: Set<string> | null;
    forceNoTools: boolean;
    acp: boolean;
    /** The auto-selection candidates: enabled, offered, inside the allow list. */
    enabledSkills: Skill[];
    /** The skills the user's message names with "/": this turn has them whatever the chat's selection is (X: @zyh6036). */
    namedSkillIds?: readonly string[];
}

export interface TurnSkills {
    skillIds: string[];
    /** Appended to the system prompt. */
    prompt: string;
    /**
     * Auto mode: the picks' <available_skills>, for the turn's context
     * (turnContext.ts). A thread's picks grow, and in the system prompt each
     * new one had the whole history billed again (Discord: xinmm). An
     * ACP agent's come here too, each with its path (postmortem 727). '' for
     * none.
     */
    picked: string;
    /** The current brief discovery catalog, independently placed in turn context. */
    otherSkills: string;
    otherSkillsScope: string;
    names: string[];
    alwaysInject: string[];
    requiredTools: string[];
    /** Tools in requiredTools introduced solely by auto-selected skills (not always-inject, group-chat, presentation, or explicit selection). */
    autoRequiredTools?: string[];
    /** Subset of autoRequiredTools required by this turn's newly auto-selected skills (analysisSkillIds). */
    pickedRequiredTools?: string[];
}

let goServer: { base: string; secret: string } | null = null;

export function useGoTurnSkills(base: string, secret: string): void {
    goServer = base && secret ? { base, secret } : null;
}

/** request build R7b3: what /turn/skills takes, or null when Go does not read the skills. */
export function turnSkillsGoBody(req: TurnSkillsRequest): Record<string, unknown> | null {
    if (!goServer) return null;
    const split = skillsManager.offerSplit();
    return {
        threadId: req.threadId,
        workspacePath: req.workspacePath || '',
        hasThread: req.hasThread,
        auto: req.auto,
        analysisSkillIds: req.analysisSkillIds ?? null,
        presentation: req.presentation,
        threadSkillIds: req.threadSkillIds ?? null,
        defaultSkillSelection: typeof req.defaultSkillSelection === 'string' ? req.defaultSkillSelection : '',
        hideOtherSkills: !!req.hideOtherSkills,
        allow: req.allow ? [...req.allow] : null,
        forceNoTools: req.forceNoTools,
        acp: req.acp,
        enabledIds: split.enabled,
        unofferedIds: split.unoffered,
        ...(req.namedSkillIds?.length ? { namedSkillIds: [...req.namedSkillIds] } : {}),
        ...(req.workspaceHostId ? { workspaceHostId: req.workspaceHostId } : {}),
        ...(req.auto && !req.forceNoTools && !req.hideOtherSkills ? { catalogSignature: catalogSignature(otherSkillRows(req)) } : {}),
    };
}

/** framed: Go's answer in a turn_prompt frame (R7b3), in place of the route. */
export async function buildTurnSkills(req: TurnSkillsRequest, framed?: { result?: TurnSkills; fallback?: string }): Promise<TurnSkills> {
    const scope = catalogScope(req);
    if (framed) {
        if (framed.result?.otherSkillsScope === scope) {
            logTurnSkills(req, framed.result);
            return framed.result;
        }
        console.warn('[GoTurnSkills] fallback:', framed.fallback);
        const local = turnSkills(req);
        logTurnSkills(req, local);
        return local;
    }
    const server = goServer;
    if (server) {
        try {
            const body = turnSkillsGoBody(req);
            const res = await fetch(server.base + '/__alma_go/turn/skills', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', 'X-Alma-Go-Secret': server.secret },
                body: JSON.stringify(body),
            });
            if (!res.ok) throw new Error(`HTTP ${res.status}`);
            const out = (await res.json()) as { result?: TurnSkills; fallback?: string };
            if (out.result?.otherSkillsScope === scope) {
                logTurnSkills(req, out.result);
                return out.result;
            }
            console.warn('[GoTurnSkills] fallback:', out.fallback);
        } catch (err) {
            console.warn('[GoTurnSkills] bridge failed:', err instanceof Error ? err.message : err);
        }
    }
    const result = turnSkills(req);
    logTurnSkills(req, result);
    return result;
}

function logTurnSkills(req: TurnSkillsRequest, r: TurnSkills): void {
    if (req.auto) console.log('[AutoSkillSelection] Accumulated skills for thread:', r.skillIds);
    if (r.alwaysInject.length > 0) console.log('[Skills] Always-inject skills:', r.alwaysInject.join(', '));
    if (req.forceNoTools) console.log('[Skills] Force-cleared all skills for image generation model');
    if (r.names.length > 0) console.log(`[Skills] ✨ Injected ${r.names.length} skill(s): ${r.names.join(', ')}`);
}

const GROUP_CHAT_SKILLS = ['telegram', 'send-file', 'web-search', 'web-fetch', 'selfie', 'image-gen'];

const ACP_SKILLS_TEXT = `\n\nThere is no Skill tool here. To use a skill from <available_skills>, read the SKILL.md file at the path listed for it and follow its instructions. Use exactly that file: do not search the disk for a skill by name, since other skills with the same name (e.g. under ~/.agents/skills) are different and do not apply.`;

// Discovery lists the offered candidates beside the accumulated picks. It
// stays independent of those picks, so the catalog changes only when the
// available material changes, including when a missed skill can be found.
export const OTHER_SKILLS_INTRO =
    'Also installed and enabled: whenever the task, or a step of it, needs one of these (also when the way you are trying does not work), load it with the Skill tool by name.';
export const OTHER_SKILLS_INTRO_ACP =
    'Also installed and enabled: whenever the task, or a step of it, needs one of these (also when the way you are trying does not work), read the SKILL.md at the JSON-quoted path listed for it.';
const CURRENT_CATALOG = 'This catalog replaces all earlier <other_skills> catalogs.';

function safeCatalogText(value: string): string {
    return value.replace(/[<>&\r\n]/g, c => ({ '<': '&lt;', '>': '&gt;', '&': '&amp;', '\r': '&#13;', '\n': '&#10;' })[c]!);
}

/** The manager already chooses one source per name. Keep the winning
 * snapshot's metadata and use byte order rather than scan or locale order. */
function otherSkillRows(req: TurnSkillsRequest): { skill: Skill; line: string }[] {
    return req.enabledSkills
        .filter(s => s.enabled && !s.manualOnly && !s.alwaysInject && (!req.allow || req.allow.has(s.name.toLowerCase())))
        .sort((a, b) => Buffer.compare(Buffer.from(a.name), Buffer.from(b.name)))
        .map(skill => {
            const description = briefSkillDescription(skill.description);
            const label = `- "${safeCatalogText(skill.name).replaceAll('"', '&quot;')}"`;
            const brief = description ? `${label}: ${safeCatalogText(description)}` : label;
            if (!req.acp) return { skill, line: brief };
            const file = JSON.stringify(join(skill.path, 'SKILL.md')).replaceAll('<', '\\u003c').replaceAll('>', '\\u003e');
            return { skill, line: `${brief}\t(read: ${file})` };
        });
}

function hashCatalogFields(fields: Iterable<string>): string {
    const hash = createHash('sha256');
    for (const field of fields) hash.update(`${Buffer.byteLength(field)}:${field}`);
    return hash.digest('hex');
}

function catalogSignature(rows: ReturnType<typeof otherSkillRows>): string {
    return hashCatalogFields(rows.flatMap(({ skill, line }) => [skill.id, skill.source, skill.path, line]));
}

function catalogScope(req: TurnSkillsRequest): string {
    const allow = req.allow ? [...req.allow].sort((a, b) => Buffer.compare(Buffer.from(a), Buffer.from(b))) : [];
    const digest = hashCatalogFields([
        req.workspacePath || '',
        req.workspaceHostId || '',
        req.acp ? 'acp' : 'skill',
        req.allow ? 'restricted' : 'all',
        ...allow,
    ]);
    return req.acp ? `acp:${digest}` : digest;
}

function otherSkillsText(req: TurnSkillsRequest): string {
    if (!req.auto || req.forceNoTools || req.hideOtherSkills) return '';
    const lines = otherSkillRows(req).map(row => row.line);
    if (lines.length === 0) return '';
    return `<other_skills>\n${req.acp ? OTHER_SKILLS_INTRO_ACP : OTHER_SKILLS_INTRO}\n${CURRENT_CATALOG}\n${lines.join('\n')}\n</other_skills>`;
}

/**
 * Tells the model which skills the user's message names with "/", so that it
 * loads them instead of weighing whether they fit. Go's twin:
 * skills/turn.go namedSkillsText.
 */
function namedSkillsText(ids: readonly string[], acp?: boolean): string {
    const names = ids.map(id => `"${skillsManager.getSkillById(id)?.name ?? ''}"`).join(', ');
    const how = acp
        ? "Read each one's SKILL.md at the path listed for it before anything else and follow it."
        : 'Load each with the Skill tool before anything else and follow it.';
    return `The user named with / in this message: ${names}. ${how}`;
}

/** This process's own reading (the fallback). */
export function turnSkills(req: TurnSkillsRequest): TurnSkills {
    const { enabledSkills } = req;
    let ids: string[] = [];
    const eagerIds = new Set<string>();
    const currentAnalysisIds = new Set<string>();
    if (req.auto) {
        // Merge with previously accumulated skills from this thread's messages.
        // Earlier picks keep their place: this order is the order of
        // <available_skills> in the system prompt (see mergeAutoSelection).
        const earlierSkillIds: string[] = [];
        // Lightweight metadata query: no message content (base64 images).
        for (const msg of databaseService.getMessageMetadataByThreadId(req.threadId)) {
            const metadata = msg.metadata as { autoSelectedSkills?: string[] } | undefined;
            if (metadata?.autoSelectedSkills) {
                for (const skillId of metadata.autoSelectedSkills) {
                    if (enabledSkills.some(s => s.id === skillId)) earlierSkillIds.push(skillId);
                }
            }
        }
        for (const id of req.analysisSkillIds ?? []) currentAnalysisIds.add(id);
        ids = mergeAutoSelection(earlierSkillIds, req.analysisSkillIds);

        // Group chats always get the Telegram API, send-file and friends.
        const mapping = req.hasThread ? channelMappingService.getMappingByThreadId(req.threadId) : null;
        if (mapping?.chatId?.startsWith('-')) {
            for (const skillName of GROUP_CHAT_SKILLS) {
                const skill = enabledSkills.find(s => s.name === skillName);
                if (skill) {
                    eagerIds.add(skill.id);
                    if (!ids.includes(skill.id)) ids.push(skill.id);
                }
            }
        }

        // Presentation requests never depend on the tool model's choice alone.
        if (req.presentation) {
            const presentationSkill = enabledSkills.find(skill => skill.name.toLowerCase() === 'presentations');
            if (presentationSkill) {
                eagerIds.add(presentationSkill.id);
                if (!ids.includes(presentationSkill.id)) ids.push(presentationSkill.id);
            }
        }
    } else if (Array.isArray(req.threadSkillIds) && req.threadSkillIds.length > 0) {
        ids = [...(req.threadSkillIds as string[])];
    }

    // Project boundary: explicitly-selected skills outside the allow-list
    // are dropped too (thread-level selections predate the boundary).
    const allow = req.allow;
    if (allow) {
        ids = ids.filter(id => {
            const sk = skillsManager.getSkillById(id);
            return sk ? allow.has(sk.name.toLowerCase()) : false;
        });
    }

    // A chat whose skills the user turned off gets none, the always-inject
    // ones included: image-gen is always-inject, so "Generate an SVG of a
    // pelican" with every skill cleared still listed it (Discord: Lifesign).
    const off = !req.auto && skillsChosenOff(req.threadSkillIds, req.defaultSkillSelection);
    const alwaysInjectSkills = off ? [] : skillsManager.getAlwaysInjectSkills();
    for (const skill of alwaysInjectSkills) {
        eagerIds.add(skill.id);
        if (!ids.includes(skill.id)) ids.push(skill.id);
    }
    // The ones the message names come last, for this turn only. own is what
    // the chat has without them: the system prompt lists no more than that, so
    // naming a skill does not have the history billed again.
    let own = [...ids];
    let named: string[] = [];
    for (const id of new Set(req.namedSkillIds ?? [])) {
        const skill = enabledSkills.find(s => s.id === id);
        if (!skill || (allow && !allow.has(skill.name.toLowerCase()))) continue;
        eagerIds.add(id);
        named.push(id);
        if (!ids.includes(id)) ids.push(id);
    }
    if (req.forceNoTools) {
        ids = [];
        own = [];
        named = [];
    }

    const out: TurnSkills = {
        skillIds: ids,
        prompt: '',
        picked: '',
        otherSkills: otherSkillsText(req),
        otherSkillsScope: catalogScope(req),
        names: [],
        alwaysInject: alwaysInjectSkills.map(s => s.name),
        requiredTools: [],
    };
    if (ids.length === 0) {
        // Auto mode with no always-inject skills enabled and no picks yet:
        // still emit <other_skills> and the baseline Bash/Skill tools on turn 1
        // so the first auto-picked skill on a later turn does not mutate the
        // system prompt or tool list and drop the prompt cache.
        if (req.auto && !req.forceNoTools && enabledSkills.length > 0) {
            if (req.acp) out.prompt = ACP_SKILLS_TEXT;
            out.requiredTools = ['Bash', 'Skill'];
        }
        return out;
    }

    const listed = (l: string[]): string => {
        const text = l.length > 0 ? skillsManager.buildSkillsContext(l, { withPaths: req.acp }) : '';
        return text ? `<available_skills>\n${text}\n</available_skills>` : '';
    };
    const always = new Set(alwaysInjectSkills.map(s => s.id));
    const inPrompt = req.auto ? [...always] : own;
    out.picked = listed(ids.filter(id => !inPrompt.includes(id)));
    if (named.length > 0) out.picked += `${out.picked && '\n\n'}${namedSkillsText(named, req.acp)}`;
    const head = listed(inPrompt);
    if (head || out.otherSkills || (req.auto && out.picked)) {
        out.prompt = `${head && `\n\n${head}`}${req.acp ? ACP_SKILLS_TEXT : ''}`;
    } else if (req.auto && !req.forceNoTools && req.acp && enabledSkills.length > 0) {
        out.prompt = ACP_SKILLS_TEXT;
    }
    if (head || out.picked) out.names = skillsManager.getSkillsForThread(ids).map(s => s.name);
    const required = new Set(['Bash', 'Skill']);
    const eagerTools = new Set(['Bash', 'Skill']);
    const currentAllowed = new Set<string>();
    for (const skillId of ids) {
        const skill = skillsManager.getSkillById(skillId);
        if (skill?.allowedTools) {
            const isEager = !req.auto || eagerIds.has(skillId);
            const isCurrent = req.auto && currentAnalysisIds.has(skillId);
            for (const tool of skill.allowedTools) {
                required.add(tool);
                if (isEager) eagerTools.add(tool);
                if (isCurrent) currentAllowed.add(tool);
            }
        }
    }
    out.requiredTools = [...required];
    if (req.auto) {
        const autoOnly = out.requiredTools.filter(t => !eagerTools.has(t));
        if (autoOnly.length > 0) {
            out.autoRequiredTools = autoOnly;
            const pickedOnly = autoOnly.filter(t => currentAllowed.has(t));
            if (pickedOnly.length > 0) out.pickedRequiredTools = pickedOnly;
        }
    }
    return out;
}
