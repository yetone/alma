import { describe, expect, it } from 'vitest';
import { taskInputSchema, taskInputJsonSchema, coerceJson } from './taskSchema';

describe('coerceJson', () => {
    it('parses a JSON object string', () => {
        expect(coerceJson('{"a":1}')).toEqual({ a: 1 });
    });
    it('parses a JSON array string', () => {
        expect(coerceJson('["x","y"]')).toEqual(['x', 'y']);
    });
    it('leaves plain strings, numbers, and real objects alone', () => {
        expect(coerceJson('hello')).toBe('hello');
        expect(coerceJson(42)).toBe(42);
        expect(coerceJson({ a: 1 })).toEqual({ a: 1 });
    });
    it('leaves malformed JSON strings as-is (validator reports them)', () => {
        expect(coerceJson('{not json}')).toBe('{not json}');
    });
});

describe('taskInputSchema handoff coercion (the reported subscription-bridge bug)', () => {
    const base = { description: 'Build calendar', prompt: 'build it', subagent_type: 'coder' as const };

    it('accepts a stringified handoff packet — the exact failing shape', () => {
        const parsed = taskInputSchema.parse({ ...base, handoff: '{"harness": {"enabled": true}}' });
        expect(parsed.handoff).toEqual({ harness: { enabled: true } });
    });

    it('still accepts a real handoff object', () => {
        const parsed = taskInputSchema.parse({ ...base, handoff: { goal: 'ship', harness: { enabled: true } } });
        expect(parsed.handoff?.harness?.enabled).toBe(true);
    });

    it('coerces a stringified array field inside an object handoff', () => {
        const parsed = taskInputSchema.parse({ ...base, handoff: { constraints: '["no backend","single file"]' } });
        expect(parsed.handoff?.constraints).toEqual(['no backend', 'single file']);
    });

    it('still requires subagent_type or agent_id for plain delegation', () => {
        expect(() => taskInputSchema.parse({ description: 'x', prompt: 'y' })).toThrow();
    });

    it('EXEMPTS harness mode from the subagent_type/agent_id requirement (the reported sprint-harness bug)', () => {
        // The delegation prompt tells the model to call Task with just handoff.harness.enabled
        // (no subagent_type — the harness picks its own agents). This must NOT fail validation.
        const parsed = taskInputSchema.parse({ description: 'Build calendar', prompt: 'build it', handoff: { harness: { enabled: true } } });
        expect(parsed.handoff?.harness?.enabled).toBe(true);
        // also accepts the stringified-handoff harness shape with no subagent_type
        expect(() => taskInputSchema.parse({ description: 'Build calendar', prompt: 'build it', handoff: '{"harness":{"enabled":true}}' })).not.toThrow();
    });
});

describe('Task JSON schema (what the model sees) survives the preprocess wrapper', () => {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    const js = (taskInputJsonSchema as any).jsonSchema;

    it('still presents handoff as a structured object, not an opaque type', () => {
        const handoff = js?.properties?.handoff;
        expect(handoff).toBeTruthy();
        expect(handoff.type).toBe('object');
        expect(handoff.properties?.harness).toBeTruthy();
        expect(handoff.properties?.harness?.properties?.enabled).toBeTruthy();
    });

    it('does not mark preprocess-wrapped optional fields as required', () => {
        expect(js?.required).not.toEqual(expect.arrayContaining(['max_steps', 'handoff']));
        expect(js?.properties?.handoff?.required ?? []).not.toEqual(expect.arrayContaining(['context', 'constraints', 'acceptanceCriteria', 'artifactRefs']));
    });
});

describe('taskInputSchema reasoning_effort (Discord: youngw)', () => {
    const base = { description: 'Review the diff', prompt: 'review it', subagent_type: 'general-purpose' as const };

    it('takes an effort for the subagent, with or without a model', () => {
        expect(taskInputSchema.parse({ ...base, reasoning_effort: 'high' }).reasoning_effort).toBe('high');
        expect(taskInputSchema.parse({ ...base, reasoning_effort: 'persistent' }).reasoning_effort).toBe('persistent');
        expect(taskInputSchema.parse({ ...base, model: 'p:m', reasoning_effort: 'low' }).reasoning_effort).toBe('low');
        expect(taskInputSchema.parse(base).reasoning_effort).toBeUndefined();
        expect(() => taskInputSchema.parse({ ...base, reasoning_effort: 'extreme' })).toThrow();
    });

    it('is in the JSON schema the model sees', () => {
        const props = (taskInputJsonSchema as unknown as { jsonSchema: { properties?: Record<string, { enum?: string[] }> } }).jsonSchema.properties;
        expect(props?.reasoning_effort?.enum).toContain('xhigh');
        expect(props?.reasoning_effort?.enum).toContain('persistent');
    });
});
