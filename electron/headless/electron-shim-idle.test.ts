import { afterEach, describe, expect, it, vi } from 'vitest';

async function loadFreshPowerMonitor() {
    vi.resetModules();
    const { powerMonitor } = await import('./electron-shim');
    return powerMonitor;
}

describe('headless powerMonitor idle', () => {
    afterEach(() => {
        vi.useRealTimers();
    });

    it('reports idle as unknown before any native feed while keeping getSystemIdleTime() non-negative', async () => {
        const powerMonitor = await loadFreshPowerMonitor();
        expect(powerMonitor.nativeIdleKnown()).toBe(false);
        expect(powerMonitor.getSystemIdleTime()).toBe(0);
        expect(powerMonitor.getSystemIdleState(60)).toBe('unknown');
    });

    it('stays unknown after non-idle or invalid native updates', async () => {
        const powerMonitor = await loadFreshPowerMonitor();
        expect(powerMonitor.nativeUpdate({ focused: true })).toBeNull();
        expect(powerMonitor.nativeIdleKnown()).toBe(false);
        expect(powerMonitor.nativeUpdate({ idleSeconds: -1 })).toMatch(/idleSeconds/);
        expect(powerMonitor.nativeIdleKnown()).toBe(false);
        expect(powerMonitor.getSystemIdleState(60)).toBe('unknown');
    });

    it('reports locked and reverts to unknown on lock/unlock before any idle feed', async () => {
        const powerMonitor = await loadFreshPowerMonitor();
        expect(powerMonitor.nativeUpdate({ event: 'lock-screen' })).toBeNull();
        expect(powerMonitor.getSystemIdleState(60)).toBe('locked');
        expect(powerMonitor.nativeIdleKnown()).toBe(false);

        expect(powerMonitor.nativeUpdate({ event: 'unlock-screen' })).toBeNull();
        expect(powerMonitor.getSystemIdleState(60)).toBe('unknown');
        expect(powerMonitor.nativeIdleKnown()).toBe(false);
    });

    it('distinguishes a fed idleSeconds of 0 from unknown idle', async () => {
        const powerMonitor = await loadFreshPowerMonitor();
        expect(powerMonitor.nativeUpdate({ idleSeconds: 0 })).toBeNull();
        expect(powerMonitor.nativeIdleKnown()).toBe(true);
        expect(powerMonitor.getSystemIdleTime()).toBeGreaterThanOrEqual(0);
        expect(powerMonitor.getSystemIdleState(60)).toBe('active');
    });

    it('grows idle time from the native feed and crosses the threshold', async () => {
        vi.useFakeTimers();
        vi.setSystemTime(new Date('2026-01-01T00:00:00Z'));

        const powerMonitor = await loadFreshPowerMonitor();
        expect(powerMonitor.nativeUpdate({ idleSeconds: 30 })).toBeNull();
        expect(powerMonitor.nativeIdleKnown()).toBe(true);
        expect(powerMonitor.getSystemIdleTime()).toBe(30);
        expect(powerMonitor.getSystemIdleState(60)).toBe('active');
        expect(powerMonitor.getSystemIdleState(30)).toBe('idle');

        vi.advanceTimersByTime(30_000);
        expect(powerMonitor.getSystemIdleTime()).toBe(60);
        expect(powerMonitor.getSystemIdleState(60)).toBe('idle');
    });
});
