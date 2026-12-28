import { describe, expect, it } from 'vitest';
import { atMagpieGateway, providerIconOf } from './provider-icon';

describe('providerIconOf', () => {
    it('keeps the icon the user picked', () => {
        expect(providerIconOf({ id: 'x', icon: 'deepseek', baseURL: 'http://127.0.0.1:3425/v1' })).toBe('deepseek');
    });
    it('gives the Magpie preset its mark', () => {
        expect(providerIconOf({ id: 'magpie', icon: null })).toBe('magpie');
    });
    it('gives any provider at Magpie’s gateway its mark, whatever its type', () => {
        expect(providerIconOf({ id: 'muq', icon: null, baseURL: 'http://127.0.0.1:3425/v1' })).toBe('magpie');
        expect(providerIconOf({ id: 'muq', baseURL: 'http://localhost:3425' })).toBe('magpie');
        expect(providerIconOf({ id: 'muq', baseURL: 'http://[::1]:3425/v1' })).toBe('magpie');
    });
    it('gives the TrustedRouter preset its mark', () => {
        expect(providerIconOf({ id: 'trustedrouter', icon: null, baseURL: 'https://api.trustedrouter.com/v1' })).toBe('trustedrouter');
        expect(providerIconOf({ id: 'trustedrouter', icon: 'deepseek' })).toBe('deepseek');
    });
    it('leaves everything else alone', () => {
        expect(providerIconOf({ id: 'o', baseURL: 'https://api.openai.com/v1' })).toBeNull();
        expect(providerIconOf({ id: 'o', baseURL: 'http://127.0.0.1:34250/v1' })).toBeNull();
        expect(providerIconOf({ id: 'o', baseURL: 'http://10.0.0.2:3425/v1' })).toBeNull();
        expect(atMagpieGateway('not a url')).toBe(false);
    });
});
