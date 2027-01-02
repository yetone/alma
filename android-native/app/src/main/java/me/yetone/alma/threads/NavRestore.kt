package me.yetone.alma.threads

import me.yetone.alma.agents.AgentRoute
import me.yetone.alma.agents.HerdrScope
import me.yetone.alma.inbox.InboxRoute
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.PairingScoped

/** Coarse classification of why the previous Android process exited. */
enum class ProcessExitKind { BackgroundKill, UserOrClean, Crash, Unknown }

data class NavRestoreSnapshot(
    val ids: List<String>,
    val side: SidebarSide,
    val savedAt: Long,
)

data class SubagentRestoreSnapshot(
    val route: String,
    val list: Boolean,
    val id: String?,
    val savedAt: Long,
)

/**
 * Pure state-sanitization and disk-fallback persistence for restoring the
 * reader's screen (and open subagent sheet) after Android recreates
 * AlmaActivity or kills the background process and drops savedInstanceState
 * (Discord: tangcuyu).
 */
object NavRestore {
    const val MAX_AGE_MS: Long = 24 * 60 * 60 * 1000L
    private const val FUTURE_SKEW_MS: Long = 60_000L
    private const val HOME_ROUTE = "alma-route:home"

    fun threadRoute(threadId: String): String = "thread:$threadId"

    fun paneRoute(computer: String?, paneId: String): String = "pane:${computer.orEmpty()}:$paneId"

    /** Only run the activity's launch intent on a genuinely fresh start, never on
     *  recreation or when Android replays an old intent from Recents history. */
    fun shouldHandleLaunchIntent(hasSavedState: Boolean, fromHistory: Boolean): Boolean =
        !hasSavedState && !fromHistory

    /** Whether a fresh process with no savedInstanceState should fall back to the
     *  persisted navigation snapshot. User swipe-aways, clean exits, and crashes
     *  never restore so LaunchPage and crash recovery behave predictably. */
    fun shouldRestoreExit(kind: ProcessExitKind, fromHistory: Boolean): Boolean = when (kind) {
        ProcessExitKind.BackgroundKill -> true
        ProcessExitKind.UserOrClean, ProcessExitKind.Crash -> false
        ProcessExitKind.Unknown -> fromHistory
    }

    /** Drops ephemeral routes that cannot safely be restored (e.g. pending new
     *  worktree tabs, or unsent drafts whose in-memory model no longer exists). */
    fun sanitizeIds(
        ids: List<String>,
        safeMode: Boolean,
        hasLiveThread: (String) -> Boolean,
    ): List<String> {
        if (safeMode) return emptyList()
        return ids.filter { id ->
            id.isNotEmpty() &&
                !id.startsWith(AgentRoute.NEW_PREFIX) &&
                id != InboxRoute.CARD && // which row it showed isn't kept
                (!id.startsWith("draft-") || hasLiveThread(id))
        }
    }

    /** Converts a live stack into durable route IDs, resolving adopted drafts to
     *  their real server thread ID and omitting unsent/pending routes. */
    fun persistableIds(ids: List<String>, resolveDraft: (String) -> String?): List<String> =
        ids.mapNotNull { id ->
            when {
                id.isEmpty() || id.startsWith(AgentRoute.NEW_PREFIX) || id == InboxRoute.CARD -> null
                id.startsWith("draft-") -> resolveDraft(id)?.takeIf { it.isNotEmpty() && !it.startsWith("draft-") }
                else -> id
            }
        }

    fun encode(snapshot: NavRestoreSnapshot): String = JsonValue.of(
        "ids" to snapshot.ids,
        "side" to normalizeSide(snapshot.side).name,
        "savedAt" to snapshot.savedAt.toString(),
    ).text

    fun decode(raw: String?): NavRestoreSnapshot? {
        if (raw.isNullOrBlank()) return null
        val obj = JsonValue.parse(raw) ?: return null
        val savedAt = obj["savedAt"]?.string?.toLongOrNull() ?: return null
        val ids = obj["ids"]?.array?.mapNotNull { it.string } ?: emptyList()
        val side = normalizeSide(SidebarSide.entries.firstOrNull { it.name == obj["side"]?.string } ?: SidebarSide.Alma)
        return NavRestoreSnapshot(ids = ids, side = side, savedAt = savedAt)
    }

    fun encodeSubagent(snapshot: SubagentRestoreSnapshot): String = JsonValue.of(
        "route" to snapshot.route,
        "list" to snapshot.list,
        "id" to snapshot.id,
        "savedAt" to snapshot.savedAt.toString(),
    ).text

    fun decodeSubagent(raw: String?): SubagentRestoreSnapshot? {
        if (raw.isNullOrBlank()) return null
        val obj = JsonValue.parse(raw) ?: return null
        val route = obj["route"]?.string?.takeIf { it.isNotEmpty() } ?: return null
        val savedAt = obj["savedAt"]?.string?.toLongOrNull() ?: return null
        val list = obj["list"]?.bool == true
        val id = obj["id"]?.string?.takeIf { it.isNotEmpty() }
        if (!list && id == null) return null
        return SubagentRestoreSnapshot(route = route, list = list, id = id, savedAt = savedAt)
    }

    fun isFresh(savedAt: Long, nowMs: Long): Boolean =
        savedAt <= nowMs + FUTURE_SKEW_MS && nowMs - savedAt <= MAX_AGE_MS

    fun subagentMatchesRoute(subRoute: String, ids: List<String>, personalThreadId: String?): Boolean {
        val top = ids.lastOrNull()
        return when {
            top == null || top == HOME_ROUTE -> personalThreadId != null && subRoute == threadRoute(personalThreadId)
            top.startsWith(AgentRoute.PANE_PREFIX) ->
                subRoute == paneRoute(AgentRoute.computer(top), HerdrScope.local(top.removePrefix(AgentRoute.PANE_PREFIX)))
            else -> subRoute == threadRoute(top)
        }
    }

    fun save(pairingId: String?, ids: List<String>, side: SidebarSide, nowMs: Long = System.currentTimeMillis()) {
        val normalized = normalizeSide(side)
        val value = if (ids.isEmpty() && normalized == SidebarSide.Alma) null else encode(NavRestoreSnapshot(ids, normalized, nowMs))
        PairingScoped.set(PairingScoped.NAV_STATE, pairingId, value)
    }

    fun load(pairingId: String?, nowMs: Long = System.currentTimeMillis()): NavRestoreSnapshot? =
        decode(PairingScoped.get(PairingScoped.NAV_STATE, pairingId))?.takeIf { isFresh(it.savedAt, nowMs) }

    fun saveSubagent(pairingId: String?, route: String, list: Boolean, id: String?, nowMs: Long = System.currentTimeMillis()) {
        val cleanId = id?.takeIf { it.isNotEmpty() }
        val value = if (route.isEmpty() || (!list && cleanId == null)) null else encodeSubagent(SubagentRestoreSnapshot(route, list, cleanId, nowMs))
        PairingScoped.set(PairingScoped.NAV_SUBAGENT, pairingId, value)
    }

    fun loadSubagent(pairingId: String?, nowMs: Long = System.currentTimeMillis()): SubagentRestoreSnapshot? =
        decodeSubagent(PairingScoped.get(PairingScoped.NAV_SUBAGENT, pairingId))?.takeIf { isFresh(it.savedAt, nowMs) }

    fun clearSubagent(pairingId: String?) {
        PairingScoped.set(PairingScoped.NAV_SUBAGENT, pairingId, null)
    }

    fun clearSubagentIfRoute(pairingId: String?, route: String) {
        val cur = decodeSubagent(PairingScoped.get(PairingScoped.NAV_SUBAGENT, pairingId))
        if (cur?.route == route) clearSubagent(pairingId)
    }

    private fun normalizeSide(side: SidebarSide): SidebarSide =
        if (side == SidebarSide.Screen) SidebarSide.Alma else side
}
