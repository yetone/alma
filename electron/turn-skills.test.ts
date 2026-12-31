import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createOpenAI } from '@ai-sdk/openai';
import { generateText, type ModelMessage } from 'ai';
import { placeTurnContexts } from './turnContext';
import type { Skill } from './skills/skillsManager';

let mockSkills: Skill[] = [];
let mockMessages: Array<{ metadata?: unknown }> = [];
let mockMapping: { chatId?: string } | null = null;

vi.mock('./database-sqlite', () => ({
    databaseService: {
        getMessageMetadataByThreadId: () => mockMessages,
    },
}));

vi.mock('./channels/channel-mapping', () => ({
    channelMappingService: {
        getMappingByThreadId: () => mockMapping,
    },
}));

vi.mock('./skills/skillsManager', () => ({
    skillsManager: {
        getSkillById: (id: string) => mockSkills.find(s => s.id === id),
        getAlwaysInjectSkills: () => mockSkills.filter(s => s.enabled && s.alwaysInject),
        getSkillsForThread: (ids: string[]) => ids.map(id => mockSkills.find(s => s.id === id && s.enabled)).filter((s): s is Skill => !!s),
        buildSkillsContext: (ids: string[], opts?: { withPaths?: boolean; brief?: boolean }) =>
            ids
                .map(id => mockSkills.find(s => s.id === id && s.enabled))
                .filter((s): s is Skill => !!s)
                .map(s => {
                    const base = `- "${s.name}": ${s.description}`;
                    return opts?.withPaths ? `${base} (read: ${s.path}/SKILL.md)` : base;
                })
                .join('\n'),
        offerSplit: () => ({ enabled: mockSkills.filter(s => s.enabled).map(s => s.id), unoffered: [] }),
    },
}));

import { buildTurnSkills, manualSkillIds, OTHER_SKILLS_INTRO, turnSkills, type TurnSkillsRequest } from './turn-skills';

function makeSkill(over: Partial<Skill> & { id: string; name: string }): Skill {
    return {
        description: `Does ${over.name}`,
        path: `/skills/${over.name}`,
        source: 'personal',
        enabled: true,
        ...over,
    } as Skill;
}

function baseReq(over: Partial<TurnSkillsRequest> = {}): TurnSkillsRequest {
    return {
        threadId: 't1',
        hasThread: true,
        auto: true,
        analysisSkillIds: [],
        presentation: false,
        threadSkillIds: '__auto_skill__',
        defaultSkillSelection: 'auto',
        hideOtherSkills: false,
        allow: null,
        forceNoTools: false,
        acp: false,
        enabledSkills: mockSkills.filter(s => s.enabled),
        ...over,
    };
}

describe('composer skill chips', () => {
    const pdf = makeSkill({ id: 's1', name: 'pdf', content: 'SYNTHETIC-PDF-BODY' });
    const off = makeSkill({ id: 's2', name: 'off', enabled: false, content: 'DISABLED-BODY' });
    beforeEach(() => {
        mockSkills = [pdf, off];
        mockMessages = [];
    });

    it('delivers the body once in a model request even with zero automatic picks', async () => {
        const text = '请用 <pdf> 检查 <pdf>，费用 $19.99，变量 $HOME';
        const chip = { id: 's1', name: 'pdf' };
        const ids = manualSkillIds(text, [chip, chip, off, null, { id: 'unknown', name: 'pdf' }]);
        const skills = await buildTurnSkills(baseReq({ manualSkillIds: ids }));
        const messages: ModelMessage[] = [{ role: 'user', content: text }];
        placeTurnContexts(messages, ['u1'], new Map(), { memory: '', dynamic: '', fileMemory: '', once: skills.instructions ?? [] });
        // 在 SDK 序列化后截获请求，不打开网络连接。
        let request = '';
        const provider = createOpenAI({
            apiKey: 'synthetic',
            baseURL: 'https://synthetic.invalid/v1',
            fetch: async (_url, init) => {
                request = String(init?.body);
                return Response.json({ choices: [{ index: 0, message: { role: 'assistant', content: 'ok' }, finish_reason: 'stop' }] });
            },
        });
        await generateText({ model: provider.chat('synthetic'), system: skills.prompt, messages, maxRetries: 0 });
        const sent = JSON.parse(request).messages.find((m: ModelMessage) => m.role === 'user').content;
        expect(sent).toContain(text);
        expect(sent.match(/SYNTHETIC-PDF-BODY/g)).toHaveLength(1);
        expect(request).not.toContain('DISABLED-BODY');
        expect(skills.prompt).not.toContain(pdf.content);
        expect(skills.skillIds).toEqual([]);
    });

    it('requires a matching chip and respects the skill, project and chat gates', () => {
        expect(manualSkillIds('$pdf $HOME $45', [pdf])).toEqual([]);
        expect(manualSkillIds('<pdf> <off>', [off, { id: 's1', name: 'off' }, null])).toEqual([]);
        for (const gate of [{ allow: new Set(['other']) }, { forceNoTools: true }, { auto: false, threadSkillIds: [] }, { auto: false, threadSkillIds: ['other'] }]) {
            expect(turnSkills(baseReq({ ...gate, manualSkillIds: ['s1', 's2', 'missing'] })).instructions).toBeUndefined();
        }
    });
});

describe('turnSkills: prompt cache stability', () => {
    beforeEach(() => {
        mockMessages = [];
        mockMapping = null;
        mockSkills = [
            makeSkill({ id: 's-always', name: 'always', alwaysInject: true, allowedTools: ['Bash', 'run_script'] }),
            makeSkill({ id: 's-beta', name: 'beta', allowedTools: ['Bash', 'WebFetch'] }),
            makeSkill({ id: 's-gamma', name: 'gamma', allowedTools: ['Bash', 'Read', 'Write'] }),
            makeSkill({ id: 's-pres', name: 'Presentations', allowedTools: ['PresentationCreate', 'PresentationRender'] }),
        ];
    });

    it('separates auto-picked skill tools from eager skill tools and tracks only this turn picks in pickedRequiredTools', () => {
        mockMessages = [{ metadata: { autoSelectedSkills: ['s-beta'] } }];
        const res = turnSkills(baseReq({ analysisSkillIds: ['s-gamma'], presentation: true }));
        expect(res.requiredTools).toEqual(['Bash', 'Skill', 'WebFetch', 'Read', 'Write', 'PresentationCreate', 'PresentationRender', 'run_script']);
        expect(res.autoRequiredTools).toEqual(['WebFetch', 'Read', 'Write']);
        expect(res.pickedRequiredTools).toEqual(['Read', 'Write']);

        // Next turn with no new picks: earlier auto tools stay in autoRequiredTools, pickedRequiredTools is omitted.
        const followUp = turnSkills(baseReq({ analysisSkillIds: [] }));
        expect(followUp.autoRequiredTools).toEqual(['WebFetch']);
        expect(followUp.pickedRequiredTools).toBeUndefined();

        // Explicit (non-auto) selection does not mark tools as autoRequiredTools.
        const explicit = turnSkills(baseReq({ auto: false, threadSkillIds: ['s-beta'] }));
        expect(explicit.autoRequiredTools).toBeUndefined();
        expect(explicit.pickedRequiredTools).toBeUndefined();
    });

    it('emits identical <other_skills> and baseline Bash/Skill when no always-inject skills are enabled', () => {
        mockSkills = mockSkills.filter(s => !s.alwaysInject);
        const turn1 = turnSkills(baseReq({ analysisSkillIds: [] }));
        expect(turn1.skillIds).toEqual([]);
        expect(turn1.prompt).toContain(`<other_skills>\n${OTHER_SKILLS_INTRO}`);
        expect(turn1.requiredTools).toEqual(['Bash', 'Skill']);
        expect(turn1.autoRequiredTools).toBeUndefined();

        const turn2 = turnSkills(baseReq({ analysisSkillIds: ['s-beta'] }));
        expect(turn2.prompt).toBe(turn1.prompt);
        expect(turn2.picked).toContain('- "beta": Does beta');
        expect(turn2.requiredTools).toEqual(['Bash', 'Skill', 'WebFetch']);
        expect(turn2.autoRequiredTools).toEqual(['WebFetch']);
        expect(turn2.pickedRequiredTools).toEqual(['WebFetch']);

        // Unoffered-only pick still keeps prompt identical to turn 1.
        const unofferedOnly = turnSkills(baseReq({ analysisSkillIds: ['s-missing'] }));
        expect(unofferedOnly.prompt).toBe(turn1.prompt);

        // ACP + hideOtherSkills keeps prompt byte-identical across empty and picked turns.
        const acp1 = turnSkills(baseReq({ acp: true, hideOtherSkills: true, analysisSkillIds: [] }));
        const acp2 = turnSkills(baseReq({ acp: true, hideOtherSkills: true, analysisSkillIds: ['s-beta'] }));
        expect(acp1.prompt).toContain('There is no Skill tool here.');
        expect(acp2.prompt).toBe(acp1.prompt);

        // forceNoTools or explicit off still emits nothing.
        const noTools = turnSkills(baseReq({ forceNoTools: true }));
        expect(noTools.prompt).toBe('');
        expect(noTools.requiredTools).toEqual([]);
        const off = turnSkills(baseReq({ auto: false, threadSkillIds: [] }));
        expect(off.prompt).toBe('');
        expect(off.requiredTools).toEqual([]);
    });
});
