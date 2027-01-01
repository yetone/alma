import { describe, expect, it } from 'vitest';
import { powerMonitor } from './electron-shim';

describe('headless powerMonitor idle', () => {
    it('reports unknown (-1) before any native feed, not 0', () => {
        expect(powerMonitor.getSystemIdleTime()).toBe(-1);
        expect(powerMonitor.getSystemIdleState(60)).toBe('unknown');
    });

    it('grows idle from the native feed', () => {
        const err = powerMonitor.nativeUpdate({ idleSeconds: 30 });
        expect(err).toBeNull();
        expect(powerMonitor.getSystemIdleTime()).toBeGreaterThanOrEqual(30);
        expect(powerMonitor.getSystemIdleState(60)).toBe('active');
    });
});
