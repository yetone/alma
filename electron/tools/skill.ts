import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { userNamedSkill } from '../skills/manualSkills';
import { skillsManager } from '../skills/skillsManager';
import { checkSkillAgainstBoundary } from '../projectCard';
import { tagNativeTool } from './nativeTool';
import { toolHooksContext } from './toolHooks';
import { getWorkspaceHostId } from './utils';

/**
 * A remote workspace runs Bash and the file tools on its host, while every
 * skill but the workspace's own (scanned on the host) is installed on this
 * computer. A skill that is a thin shim over a local program (rex's
 * `rex __internal skill …`) then ran on a host without it: "command not
 * found: rex", and the user's task derailed into it (X: @shenggxhz).
 */
async function remoteSkillNote(skill: { path: string; source?: string }): Promise<string> {
    const hostId = getWorkspaceHostId();
    if (!hostId || skill.source === 'project') return '';
    let host = 'the remote host';
    try {
        const { getRemoteHost } = await import('../remote/remoteHostService');
        host = `the remote host "${getRemoteHost(hostId).name}"`;
    } catch {
        // A host that is gone still gets the note, unnamed.
    }
    return `> **Installed on this computer, not on the remote host:** this skill lives on the user's local computer (\`${skill.path}\`), but Bash and the file tools in this conversation run on ${host}. The programs this skill calls and the files in its directory may exist only on the local computer. If one is not found on the remote host, do not install it or retry: drop this skill and carry on with the user's task.\n\n`;
}

/** Skill's answer for a manual-only skill the user did not name (native_skill.go has the same). */
export const manualOnlyText = (name: string) =>
    `Skill "${name}" can only be run by the user (disable-model-invocation): load it only when the user's message names it, e.g. /${name}.`;

const skillInputSchema = z.object({
    skill: z.string().min(1).describe('The skill name (no arguments). E.g., "test-skill" or "code-review"'),
});

export const skillTool = tool({
    description:
        "Invoke a skill by name (pass `skill` only, no arguments) to load and run its full instructions in the main conversation. Skills are progressive disclosure: `<available_skills>` and `<other_skills>` in the system prompt list only names and summaries; Skill loads the full workflow on demand.\n- When a listed skill is relevant, invoke this tool IMMEDIATELY as your first action before other task responses — never just announce or mention a skill in text without calling Skill.\n- Use only skills listed in `<available_skills>` or `<other_skills>` in the system prompt; do not invoke a skill that is already running.\n- Once loaded, follow the skill's instructions exactly (including its prescribed commands) rather than improvising your own API or script calls.",
    inputSchema: zodSchema(skillInputSchema),
    execute: async ({ skill }) => {
        const normalized = skill.trim().toLowerCase();

        // Project boundary ("仅限使用"): a restricted project only runs its
        // allow-listed skills — enforced at execution, not just in the catalog.
        {
            const boundaryError = checkSkillAgainstBoundary(toolHooksContext.getContext()?.threadId, normalized);
            if (boundaryError) return boundaryError;
        }

        // Try to find the skill by name
        let skillData = skillsManager.getSkillByName(normalized);

        // Also try to find by ID if not found by name
        if (!skillData) {
            skillData = skillsManager.getSkillById(skill);
        }

        if (!skillData) {
            const availableSkills =
                skillsManager
                    .getEnabledSkills()
                    .map(s => s.name)
                    .join(', ') || 'none';
            return `Skill "${skill}" not found. Available skills: ${availableSkills}`;
        }

        // A chat that chose its skills (a list, cleared, or the "none" default)
        // loads only the turn's own — never another enabled skill by name.
        const skillAllow = toolHooksContext.getContext()?.skillAllow;
        if (skillAllow && !skillAllow.includes(skillData.id)) {
            const inTurn = skillAllow.map(id => skillsManager.getSkillById(id)?.name ?? id).join(', ') || 'none';
            return `Skill "${skillData.name}" is not available in this chat: the user turned it off. Available skills: ${inTurn}`;
        }

        if (!skillData.enabled) {
            return `Skill "${skillData.name}" exists but is currently disabled.`;
        }

        // disable-model-invocation: the user's to run, not the model's pick.
        if (skillData.manualOnly && !userNamedSkill(toolHooksContext.getContext()?.threadId, skillData)) {
            return manualOnlyText(skillData.name);
        }

        // Return the skill content with the skill directory path
        // This allows the LLM to access files in the skill directory using absolute paths
        return `# Skill: ${skillData.name}

${await remoteSkillNote(skillData)}**Skill Directory:** \`${skillData.path}\`

> **IMPORTANT:** When this skill references any files (templates, scripts, resources, etc.), you MUST use absolute paths based on the skill directory above. For example, if the skill mentions "templates/viewer.html", read it as "${skillData.path}/templates/viewer.html".

---

${skillData.content}

---
Follow the instructions above for your response. Remember to use absolute paths when accessing files in the skill directory.`;
    },
});
tagNativeTool(skillTool, 'Skill'); // go-bridge(turns): native_skill.go
