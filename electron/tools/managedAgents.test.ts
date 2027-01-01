import { afterEach, describe, expect, it, vi } from 'vitest';

const state = vi.hoisted(() => ({ settings: { agents: { enabled: false, subagents: true, allowSubagentDelegation: true } } }));

vi.mock('../database-sqlite', () => ({
    databaseService: {
        getSettings: () => ({ settingsData: JSON.stringify(state.settings) }),
    },
}));

import { getManagedAgentCatalogPrompt, getManagedAgentsSettings, subagentsEnabled, withoutSubagents } from './managedAgents';
import { taskTool } from './task';
import { taskInputJsonSchema } from './taskSchema';

afterEach(() => {
    state.settings = { agents: { enabled: false, subagents: true, allowSubagentDelegation: true } };
});

describe('managed agent visibility', () => {
    it('hides the managed roster when Agents are off without disabling ordinary subagents', () => {
        expect(getManagedAgentsSettings().enabled).toBe(false);
        expect(subagentsEnabled()).toBe(true);
        expect(withoutSubagents({ Task: 'generic Task' })).toEqual({ Task: 'generic Task' });
        const catalog = getManagedAgentCatalogPrompt(undefined, { requireDelegationEnabled: false });
        expect(catalog).toBe('');
        const taskJsonSchema = taskInputJsonSchema as unknown as { jsonSchema: unknown };
        const modelVisible = `${taskTool.description}\n${JSON.stringify(taskJsonSchema.jsonSchema)}\n${catalog}`;
        for (const id of ['developer', 'designer', 'researcher', 'product-manager', 'operator']) {
            expect(modelVisible).not.toContain(`"agent_id": "${id}"`);
            expect(modelVisible).not.toContain(`\n- ${id}:`);
        }
    });

    it('keeps the roster available when Agents are on', () => {
        state.settings.agents.enabled = true;
        expect(getManagedAgentCatalogPrompt(undefined, { requireDelegationEnabled: false })).toContain('developer');
    });
});
