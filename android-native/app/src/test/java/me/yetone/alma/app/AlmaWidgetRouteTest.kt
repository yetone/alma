package me.yetone.alma.app

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AlmaWidgetRouteTest {

    @Test
    fun roundTripsEveryAction() {
        for (action in PendingShortcut.Action.entries) {
            val uri = AlmaWidgetRoute.uriFor(action)
            assertEquals(action, AlmaWidgetRoute.parse(uri))
        }
    }

    @Test
    fun boardRouteKeepsBoardAndComputerIdentifiers() {
        val route = AlmaWidgetRoute.board("board/one", "mac two")
        assertEquals("board/one" to "mac two", AlmaWidgetRoute.boardTarget(route))
        assertNull(AlmaWidgetRoute.boardTarget("alma://widget/board"))
        assertNull(AlmaWidgetRoute.boardTarget("https://alma.now/widget/board?id=b1"))
    }

    @Test
    fun normalizesCaseQueryAndTrailingSlash() {
        assertEquals(PendingShortcut.Action.NewChat, AlmaWidgetRoute.parse("ALMA://WIDGET/New-Chat/"))
        assertEquals(PendingShortcut.Action.PersonalChat, AlmaWidgetRoute.parse("alma://widget/personal?source=home"))
        assertEquals(PendingShortcut.Action.VoiceChat, AlmaWidgetRoute.parse("  alma://widget/voice#now "))
        assertEquals(PendingShortcut.Action.Agents, AlmaWidgetRoute.parse("alma://widget/AGENTS"))
    }

    @Test
    fun rejectsUnknownAndNonWidgetUrls() {
        assertNull(AlmaWidgetRoute.parse(null))
        assertNull(AlmaWidgetRoute.parse(""))
        assertNull(AlmaWidgetRoute.parse("https://alma.now/widget/new-chat"))
        assertNull(AlmaWidgetRoute.parse("alma://thread/123"))
        assertNull(AlmaWidgetRoute.parse("alma://widget/"))
        assertNull(AlmaWidgetRoute.parse("alma://widget/unknown"))
        assertNull(AlmaWidgetRoute.parse("alma://widget/new-chat/extra"))
    }

    @Test
    fun targetsPersonalOnlyForPersonalAndVoice() {
        assertTrue(PendingShortcut.Action.PersonalChat.targetsPersonal)
        assertTrue(PendingShortcut.Action.VoiceChat.targetsPersonal)
        assertFalse(PendingShortcut.Action.NewChat.targetsPersonal)
        assertFalse(PendingShortcut.Action.Agents.targetsPersonal)
    }

    @Test
    fun compactWidthThresholdBehavesPredictably() {
        assertFalse(AlmaQuickChatWidgetProvider.isCompactWidth(0))
        assertTrue(AlmaQuickChatWidgetProvider.isCompactWidth(110))
        assertTrue(AlmaQuickChatWidgetProvider.isCompactWidth(189))
        assertFalse(AlmaQuickChatWidgetProvider.isCompactWidth(190))
        assertFalse(AlmaQuickChatWidgetProvider.isCompactWidth(250))
    }
}
