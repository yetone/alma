import { describe, expect, it } from 'vitest';
import { gateTurnToolSet, turnCatalogForChosen, turnChosenToolKeys } from './turn-tool-set';

const catalog = { Bash: 1, Skill: 2, ToolSearch: 3, Write: 4, Read: 5 };
const auto = { threadSkillIds: '__auto__', defaultSkillSelection: 'auto', effectiveSkillIds: [] as string[] };

describe('turn-tool-set (G7 step 4)', () => {
    it('picks tools by hand only outside ACP and without Auto', () => {
        expect(turnChosenToolKeys(['Bash'], false)).toEqual(['Bash']);
        expect(turnChosenToolKeys(['Bash'], true)).toBeNull();
        expect(turnChosenToolKeys(['__auto__', 'Bash'], false)).toBeNull();
        expect(turnChosenToolKeys(undefined, false)).toBeNull();
        expect(Object.keys(turnCatalogForChosen(catalog, ['Bash'])!)).not.toContain('ToolSearch');
        expect(turnCatalogForChosen(catalog, null)).toBe(catalog);
    });

    it('gates in prepare order: skill gate, keys over the gated names, then the picked tools', async () => {
        const seen: (string[] | null)[] = [];
        const off = await gateTurnToolSet(catalog, {
            skillGate: { threadSkillIds: [], defaultSkillSelection: 'auto', effectiveSkillIds: [] },
            chosenToolKeys: null,
            skillRequiredTools: [],
            artifacts: false,
            acp: false,
            keys: names => (seen.push(names), { effectiveToolKeys: ['Bash'], initialActiveTools: ['Bash'] }),
        });
        expect(seen[0]).toEqual(['Bash', 'ToolSearch', 'Write', 'Read']);
        expect(off.skillAllow).toEqual([]);
        expect(off.keys).toEqual({ effectiveToolKeys: ['Bash'], initialActiveTools: ['Bash'] });

        const picked = await gateTurnToolSet(turnCatalogForChosen(catalog, ['Read']), {
            skillGate: auto,
            chosenToolKeys: ['Read'],
            skillRequiredTools: [],
            artifacts: false,
            acp: false,
            keys: () => ({ effectiveToolKeys: ['Read', 'Write'], initialActiveTools: ['Read', 'Write'] }),
        });
        expect(Object.keys(picked.selectedTools!)).not.toContain('Write');
        expect(picked.keys!.effectiveToolKeys).toEqual(['Read']);
        expect(picked.skillAllow).toBeNull();

        const acp = await gateTurnToolSet(catalog, { skillGate: auto, chosenToolKeys: null, skillRequiredTools: [], artifacts: false, acp: true, keys: () => { throw new Error('no keys for ACP'); } });
        expect(acp.keys).toBeUndefined();
        expect(acp.selectedTools).toBe(catalog);
    });
});

it('removes stale MCP definitions and global discovery paths when Auto loses a server', async () => {
    const { scopeAutoMcp, restrictShellTools } = await import('./turn-tool-set');
    const full = { ...catalog, off__x: 1, ok__x: 2, run_script: 3, mcp_read_resource: 4 };
    const owners = [
        { id: 'off__x', serverName: 'Off' },
        { id: 'ok__x', serverName: 'OK' },
    ];
    const allowed = scopeAutoMcp(full, ['OK'], owners, ['Off'])!;
    expect(Object.keys(allowed)).toEqual(['Bash', 'Skill', 'Write', 'Read', 'ok__x']);
    expect(scopeAutoMcp(full, ['OK', 'Off'], owners, ['Off'])).toBe(full);
    expect(Object.keys(scopeAutoMcp(full, [], owners, ['Off'])!)).toEqual(['Bash', 'Skill', 'Write', 'Read']);
    expect(scopeAutoMcp({ ...catalog, ok__x: 1 }, ['OK', 'Off'], owners, [])).not.toHaveProperty('ToolSearch');
    expect(restrictShellTools(full, ['Read', 'ok__x', 'removed'])).toEqual({ Read: 5, ok__x: 2 });
    expect(scopeAutoMcp(full, ['OK', 'Off'], owners, ['OK', 'template-only'])).not.toHaveProperty('mcp_read_resource');
    expect(restrictShellTools(full, [])).toEqual({});
    expect(restrictShellTools(full, undefined)).toBe(full);
});
