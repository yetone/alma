import { describe, expect, it } from 'vitest';
import { taskTool } from './task';

describe('Task tool description', () => {
    it('does not advertise managed specialists outside the enabled crew catalog', () => {
        const description = taskTool.description ?? '';
        expect(description).not.toMatch(/^\s*- (developer|designer|researcher|product-manager|operator):/m);
        expect(description).not.toContain('"agent_id": "developer"');
        expect(description).not.toContain('"agent_id": "product-manager"');
        expect(description).not.toContain('Built-in managed specialist agents:');
    });
});
