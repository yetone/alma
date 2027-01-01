import { describe, expect, it, vi } from 'vitest';
import { PERSONAL_MAIN_THREAD_TITLE, ensurePersonalMainThreadTitle, resolvePersonalMainWorkspace, type PersonalMainWorkspace } from './personal-main-thread';

describe('resolvePersonalMainWorkspace', () => {
    it('prefers a configured local responsive defaultWorkspaceId without marking created', async () => {
        const localWs: PersonalMainWorkspace = { id: 'ws-local', path: '/Users/me/work' };
        const getOrCreateDefaultWorkspace = vi.fn(() => ({ id: 'ws-default', path: '/data/workspaces/default' }));

        const res = await resolvePersonalMainWorkspace({
            configuredDefaultWorkspaceId: () => 'ws-local',
            getWorkspaceById: id => (id === 'ws-local' ? localWs : undefined),
            getExistingDefaultWorkspace: () => undefined,
            getOrCreateDefaultWorkspace,
            folderAnswers: async () => true,
        });

        expect(res).toEqual({ workspace: localWs, created: false });
        expect(getOrCreateDefaultWorkspace).not.toHaveBeenCalled();
    });

    it('falls back to an existing built-in Default workspace when configured workspace is remote or unresponsive', async () => {
        const remoteWs: PersonalMainWorkspace = { id: 'ws-remote', path: '/srv/app', remoteHostId: 'host-1' };
        const existingDefault: PersonalMainWorkspace = { id: 'ws-default', path: '/data/workspaces/default' };
        const getOrCreateDefaultWorkspace = vi.fn(() => existingDefault);

        const resRemote = await resolvePersonalMainWorkspace({
            configuredDefaultWorkspaceId: () => 'ws-remote',
            getWorkspaceById: () => remoteWs,
            getExistingDefaultWorkspace: () => existingDefault,
            getOrCreateDefaultWorkspace,
            folderAnswers: async () => true,
        });
        expect(resRemote).toEqual({ workspace: existingDefault, created: false });
        expect(getOrCreateDefaultWorkspace).not.toHaveBeenCalled();

        const unresponsiveLocal: PersonalMainWorkspace = { id: 'ws-tcc', path: '/Users/me/Documents/locked' };
        const resUnresponsive = await resolvePersonalMainWorkspace({
            configuredDefaultWorkspaceId: () => 'ws-tcc',
            getWorkspaceById: () => unresponsiveLocal,
            getExistingDefaultWorkspace: () => existingDefault,
            getOrCreateDefaultWorkspace,
            folderAnswers: async () => false,
        });
        expect(resUnresponsive).toEqual({ workspace: existingDefault, created: false });
    });

    it('creates the built-in Default workspace when none exists yet', async () => {
        const createdDefault: PersonalMainWorkspace = { id: 'ws-default', path: '/data/workspaces/default' };
        const getOrCreateDefaultWorkspace = vi.fn(() => createdDefault);

        const res = await resolvePersonalMainWorkspace({
            configuredDefaultWorkspaceId: () => undefined,
            getWorkspaceById: () => undefined,
            getExistingDefaultWorkspace: () => undefined,
            getOrCreateDefaultWorkspace,
            folderAnswers: async () => true,
        });

        expect(res).toEqual({ workspace: createdDefault, created: true });
        expect(getOrCreateDefaultWorkspace).toHaveBeenCalledTimes(1);
    });
});

describe('ensurePersonalMainThreadTitle', () => {
    it('sets "New Chat" to "Alma" and broadcasts title_generated', () => {
        const updateTitle = vi.fn();
        const broadcastTitle = vi.fn();

        const changed = ensurePersonalMainThreadTitle('main-1', {
            getThreadTitle: () => 'New Chat',
            updateTitle,
            broadcastTitle,
        });

        expect(changed).toBe(true);
        expect(updateTitle).toHaveBeenCalledWith('main-1', PERSONAL_MAIN_THREAD_TITLE);
        expect(broadcastTitle).toHaveBeenCalledWith('main-1', PERSONAL_MAIN_THREAD_TITLE);
    });

    it('preserves existing "Alma" or user-chosen titles without rewriting', () => {
        for (const existing of ['Alma', 'My Personal Hub', undefined]) {
            const updateTitle = vi.fn();
            const broadcastTitle = vi.fn();
            const changed = ensurePersonalMainThreadTitle('main-1', {
                getThreadTitle: () => existing,
                updateTitle,
                broadcastTitle,
            });
            expect(changed).toBe(false);
            expect(updateTitle).not.toHaveBeenCalled();
            expect(broadcastTitle).not.toHaveBeenCalled();
        }
    });
});
