import { describe, expect, it } from 'vitest';
import { normalizeProviderCustomHeaders } from './providerCustomHeaders';

describe('normalizeProviderCustomHeaders', () => {
    it('stringifies an object sent through the API', () => {
        expect(normalizeProviderCustomHeaders({ 'x-opencode-session': 'abc' })).toBe('{"x-opencode-session":"abc"}');
    });

    it('passes the stored JSON string through unchanged', () => {
        expect(normalizeProviderCustomHeaders('{"x-a":"1"}')).toBe('{"x-a":"1"}');
    });

    it('maps null and undefined to null', () => {
        expect(normalizeProviderCustomHeaders(null)).toBeNull();
        expect(normalizeProviderCustomHeaders(undefined)).toBeNull();
    });

    it('rejects non-string header values and non-object shapes clearly', () => {
        expect(() => normalizeProviderCustomHeaders({ 'x-a': 1 })).toThrow('customHeaders["x-a"] must be a string');
        expect(() => normalizeProviderCustomHeaders(['x-a'])).toThrow(/must be a JSON string or an object/);
        expect(() => normalizeProviderCustomHeaders(42)).toThrow(/must be a JSON string or an object/);
    });
});
