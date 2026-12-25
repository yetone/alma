/* eslint-disable @typescript-eslint/no-explicit-any */
import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
    goBrainEnabled: false,
    botCtorCalls: [] as Array<{ token: string; opts: Record<string, unknown> }>,
    botStart: vi.fn(async () => {}),
    botStop: vi.fn(async () => {}),
    postGoDiscordBrain: vi.fn(async () => ({ ledger: false, send: false })),
    unregisterGoDiscordBrain: vi.fn(),
    wsClose: vi.fn(),
}));

vi.mock('ws', () => ({
    WebSocket: class MockWebSocket {
        on = vi.fn();
        close = mocks.wsClose;
    },
}));

vi.mock('./discord-bot', () => ({
    DiscordBot: class MockDiscordBot {
        constructor(token: string, opts: Record<string, unknown>) {
            mocks.botCtorCalls.push({ token, opts });
        }
        start = mocks.botStart;
        stop = mocks.botStop;
        isRunning = vi.fn(() => true);
    },
}));

vi.mock('../database-sqlite', () => ({ databaseService: { getSettings: () => null } }));
vi.mock('./channel-mapping', () => ({ channelMappingService: {}, getWorkspaceIdForChannel: vi.fn() }));
vi.mock('./model-picker-providers', () => ({ listModelPickerProviders: vi.fn(), getModelPickerProvider: vi.fn() }));
vi.mock('./tts-utils', () => ({ shouldSendVoiceReply: vi.fn(), shouldSendVoiceSmart: vi.fn(), textToSpeech: vi.fn() }));
vi.mock('./discord-wire', () => ({
    goDiscordBrainEnabled: () => mocks.goBrainEnabled,
    postGoDiscordBrain: mocks.postGoDiscordBrain,
    registerGoDiscordBrain: () => 'brain-1',
    unregisterGoDiscordBrain: mocks.unregisterGoDiscordBrain,
}));

import { DiscordBridge } from './discord-bridge';

beforeEach(() => {
    mocks.goBrainEnabled = false;
    mocks.botCtorCalls.length = 0;
    mocks.botStart.mockClear();
    mocks.botStop.mockClear();
    mocks.postGoDiscordBrain.mockClear();
    mocks.unregisterGoDiscordBrain.mockClear();
    mocks.wsClose.mockClear();
});

describe('DiscordBridge startup prefix config propagation', () => {
    it('forwards ignoreInteractionCustomIdPrefixes on the Node start() path', async () => {
        mocks.goBrainEnabled = false;
        const bridge = new DiscordBridge(
            {
                enabled: true,
                botToken: 'tok-node',
                ignoreInteractionCustomIdPrefixes: ['ext:', 'partner_'],
            },
            23001
        );

        try {
            await bridge.start();
            expect(mocks.botCtorCalls).toHaveLength(1);
            expect(mocks.botCtorCalls[0].token).toBe('tok-node');
            expect(mocks.botCtorCalls[0].opts.ignoreInteractionCustomIdPrefixes).toEqual(['ext:', 'partner_']);
            expect(mocks.botStart).toHaveBeenCalledTimes(1);
            expect(mocks.postGoDiscordBrain).not.toHaveBeenCalled();
        } finally {
            await bridge.stop();
        }
    });

    it('forwards ignoreInteractionCustomIdPrefixes on the startGoBrain() path', async () => {
        mocks.goBrainEnabled = true;
        const bridge = new DiscordBridge(
            {
                enabled: true,
                botToken: 'tok-go-brain',
                ignoreInteractionCustomIdPrefixes: ['ext:', 'partner_'],
            },
            23001
        );

        try {
            await bridge.start();
            expect(mocks.postGoDiscordBrain).toHaveBeenCalledWith({ op: 'start', id: 'brain-1' });
            expect(mocks.botCtorCalls).toHaveLength(1);
            expect(mocks.botCtorCalls[0].token).toBe('tok-go-brain');
            expect(mocks.botCtorCalls[0].opts.ignoreInteractionCustomIdPrefixes).toEqual(['ext:', 'partner_']);
            expect(mocks.botStart).toHaveBeenCalledTimes(1);
        } finally {
            await bridge.stop();
        }
    });

    it('leaves ignoreInteractionCustomIdPrefixes undefined by default on both startup paths', async () => {
        for (const goBrain of [false, true]) {
            mocks.goBrainEnabled = goBrain;
            mocks.botCtorCalls.length = 0;
            const bridge = new DiscordBridge({ enabled: true, botToken: 'tok-default' }, 23001);
            try {
                await bridge.start();
                expect(mocks.botCtorCalls).toHaveLength(1);
                expect(mocks.botCtorCalls[0].opts.ignoreInteractionCustomIdPrefixes).toBeUndefined();
            } finally {
                await bridge.stop();
            }
        }
    });
});
