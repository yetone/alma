package me.yetone.alma.threads

import me.yetone.alma.inbox.InboxRoute
import me.yetone.alma.support.KeyValue
import me.yetone.alma.support.PairingScoped
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class NavRestoreTest {
    private val map = HashMap<String, String>()
    private lateinit var prevStore: KeyValue

    @Before
    fun setUp() {
        prevStore = PairingScoped.store
        PairingScoped.store = object : KeyValue {
            override fun get(key: String): String? = map[key]
            override fun set(key: String, value: String?) {
                if (value == null) map.remove(key) else map[key] = value
            }
            override fun contains(key: String): Boolean = key in map
        }
    }

    @After
    fun tearDown() {
        PairingScoped.store = prevStore
    }

    @Test
    fun shouldRestoreExitOnlyForBackgroundKillOrUnknownFromHistory() {
        assertTrue(NavRestore.shouldRestoreExit(ProcessExitKind.BackgroundKill, fromHistory = false))
        assertTrue(NavRestore.shouldRestoreExit(ProcessExitKind.BackgroundKill, fromHistory = true))
        assertFalse(NavRestore.shouldRestoreExit(ProcessExitKind.UserOrClean, fromHistory = false))
        assertFalse(NavRestore.shouldRestoreExit(ProcessExitKind.UserOrClean, fromHistory = true))
        assertFalse(NavRestore.shouldRestoreExit(ProcessExitKind.Crash, fromHistory = false))
        assertFalse(NavRestore.shouldRestoreExit(ProcessExitKind.Crash, fromHistory = true))
        assertFalse(NavRestore.shouldRestoreExit(ProcessExitKind.Unknown, fromHistory = false))
        assertTrue(NavRestore.shouldRestoreExit(ProcessExitKind.Unknown, fromHistory = true))
    }

    @Test
    fun shouldHandleLaunchIntentSkipsSavedStateAndRecentsHistory() {
        assertTrue(NavRestore.shouldHandleLaunchIntent(hasSavedState = false, fromHistory = false))
        assertFalse(NavRestore.shouldHandleLaunchIntent(hasSavedState = true, fromHistory = false))
        assertFalse(NavRestore.shouldHandleLaunchIntent(hasSavedState = false, fromHistory = true))
        assertFalse(NavRestore.shouldHandleLaunchIntent(hasSavedState = true, fromHistory = true))
    }

    @Test
    fun sanitizeIdsDropsEphemeralDeadDraftsAndEverythingInSafeMode() {
        val raw = listOf("alma-route:threads", "t1", "draft-LIVE", "draft-DEAD", "herdr-new:9", "herdr:p1")
        assertEquals(
            listOf("alma-route:threads", "t1", "draft-LIVE", "herdr:p1"),
            NavRestore.sanitizeIds(raw, safeMode = false) { it == "draft-LIVE" },
        )
        assertEquals(
            emptyList<String>(),
            NavRestore.sanitizeIds(raw, safeMode = true) { true },
        )
    }

    @Test
    fun persistableIdsResolvesAdoptedDraftsAndOmitsUnsent() {
        val raw = listOf("alma-route:threads", "draft-ADOPTED", "draft-UNSENT", "herdr-new:1")
        val resolved = NavRestore.persistableIds(raw) {
            when (it) {
                "draft-ADOPTED" -> "thread-42"
                else -> it
            }
        }
        assertEquals(listOf("alma-route:threads", "thread-42"), resolved)
    }

    @Test
    fun saveAndLoadRoundTripIsScopedByPairingAndExpires() {
        val now = 1_700_000_000_000L
        NavRestore.save("mac-1", listOf("alma-route:threads", "herdr:p7"), SidebarSide.Herdr, nowMs = now)
        assertNull(NavRestore.load("mac-2", nowMs = now))

        val loaded = NavRestore.load("mac-1", nowMs = now + 60_000L)
        assertNotNull(loaded)
        assertEquals(listOf("alma-route:threads", "herdr:p7"), loaded!!.ids)
        assertEquals(SidebarSide.Herdr, loaded.side)

        assertNull(NavRestore.load("mac-1", nowMs = now + NavRestore.MAX_AGE_MS + 1))

        // Returning to root Alma clears the stored snapshot.
        NavRestore.save("mac-1", emptyList(), SidebarSide.Alma, nowMs = now)
        assertNull(NavRestore.load("mac-1", nowMs = now))
    }

    @Test
    fun subagentSnapshotRoundTripAndRouteMatching() {
        val now = 1_700_000_000_000L
        val route = NavRestore.threadRoute("t1")
        NavRestore.saveSubagent("mac-1", route, list = true, id = "call-9", nowMs = now)
        val snap = NavRestore.loadSubagent("mac-1", nowMs = now + 1_000L)
        assertEquals(SubagentRestoreSnapshot(route, true, "call-9", now), snap)

        // Clearing for a different route leaves the active one intact.
        NavRestore.clearSubagentIfRoute("mac-1", NavRestore.threadRoute("t2"))
        assertNotNull(NavRestore.loadSubagent("mac-1", nowMs = now + 1_000L))
        NavRestore.clearSubagentIfRoute("mac-1", route)
        assertNull(NavRestore.loadSubagent("mac-1", nowMs = now + 1_000L))

        assertTrue(NavRestore.subagentMatchesRoute(NavRestore.threadRoute("p0"), emptyList(), "p0"))
        assertFalse(NavRestore.subagentMatchesRoute(NavRestore.threadRoute("t1"), emptyList(), "p0"))
        assertTrue(NavRestore.subagentMatchesRoute(NavRestore.threadRoute("t1"), listOf("alma-route:threads", "t1"), "p0"))
        assertTrue(NavRestore.subagentMatchesRoute(NavRestore.paneRoute(null, "pane-1"), listOf("herdr:pane-1"), "p0"))
        assertFalse(NavRestore.subagentMatchesRoute(NavRestore.paneRoute(null, "pane-1"), listOf("herdr:pane-2"), "p0"))
    }

    @Test
    fun theInboxComesBackAsItsListNotAsACard() {
        val now = 1_700_000_000_000L
        assertEquals(listOf(InboxRoute.HOME, "t1"), NavRestore.persistableIds(listOf(InboxRoute.HOME, InboxRoute.CARD, "t1")) { null })
        assertEquals(emptyList<String>(), NavRestore.sanitizeIds(listOf(InboxRoute.CARD), safeMode = false) { true })
        NavRestore.save("mac-1", emptyList(), SidebarSide.Inbox, nowMs = now)
        assertEquals(SidebarSide.Inbox, NavRestore.load("mac-1", nowMs = now)?.side)
    }
}
