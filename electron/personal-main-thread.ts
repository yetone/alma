export const PERSONAL_MAIN_THREAD_TITLE = 'Alma';

export interface PersonalMainWorkspace {
    id: string;
    path: string;
    remoteHostId?: string | null;
}

export interface ResolvePersonalMainWorkspaceDeps<W extends PersonalMainWorkspace> {
    configuredDefaultWorkspaceId(): string | undefined;
    getWorkspaceById(id: string): W | undefined;
    getExistingDefaultWorkspace(): W | undefined;
    getOrCreateDefaultWorkspace(): W;
    folderAnswers(dir: string, timeoutMs: number): Promise<boolean>;
}

/**
 * Resolve a stable default workspace for `personal.mainThreadId` instead of
 * creating a one-off dated per-chat session folder (`Documents/Alma/<date>/<slug>`).
 *
 * Priority:
 *   1. `settings.general.defaultWorkspaceId` when it names an existing, local,
 *      responsive workspace.
 *   2. The built-in `Default` workspace (`<userData>/workspaces/default`).
 */
export async function resolvePersonalMainWorkspace<W extends PersonalMainWorkspace>(
    deps: ResolvePersonalMainWorkspaceDeps<W>
): Promise<{ workspace: W; created: boolean }> {
    const configuredId = deps.configuredDefaultWorkspaceId();
    if (configuredId) {
        const configured = deps.getWorkspaceById(configuredId);
        if (configured && configured.path && !configured.remoteHostId && (await deps.folderAnswers(configured.path, 5000))) {
            return { workspace: configured, created: false };
        }
    }
    const existingDefault = deps.getExistingDefaultWorkspace();
    if (existingDefault) {
        return { workspace: existingDefault, created: false };
    }
    return { workspace: deps.getOrCreateDefaultWorkspace(), created: true };
}

export interface EnsurePersonalMainTitleDeps {
    getThreadTitle(threadId: string): string | undefined;
    updateTitle(threadId: string, title: string): void;
    broadcastTitle(threadId: string, title: string): void;
}

/**
 * Keep `personal.mainThreadId` on a stable title ("Alma") instead of running
 * first-message auto-title generation. Only replaces the initial `"New Chat"`
 * placeholder; any title the user explicitly chose is left untouched.
 */
export function ensurePersonalMainThreadTitle(threadId: string, deps: EnsurePersonalMainTitleDeps): boolean {
    const title = deps.getThreadTitle(threadId);
    if (title !== 'New Chat') return false;
    deps.updateTitle(threadId, PERSONAL_MAIN_THREAD_TITLE);
    deps.broadcastTitle(threadId, PERSONAL_MAIN_THREAD_TITLE);
    return true;
}
