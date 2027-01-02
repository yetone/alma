package me.yetone.alma.design

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class SplitSidebarTest {
    @Test fun onShowTheListStandsWhateverIsOpen() {
        assertFalse(splitListHidden(putAway = false, pageOpen = true))
        assertFalse(splitListHidden(putAway = false, pageOpen = false))
    }

    @Test fun putAwayItLeavesWhenAPageTakesItsPlace() {
        assertTrue(splitListHidden(putAway = true, pageOpen = true))
    }

    @Test fun putAwayWithNothingOpenTheListStays() {
        // Otherwise the window is an empty page and its toggle went with the list.
        assertFalse(splitListHidden(putAway = true, pageOpen = false))
    }

    @Test fun backPutsTheListAwayWhereItTakesHalfTheWindow() {
        // A Galaxy Z Fold opened out.
        assertTrue(backPutsListAway(windowWidth = 690f, putAway = false, pageOpen = true))
        // Away already, or nothing open beside it: Back is the app's.
        assertFalse(backPutsListAway(windowWidth = 690f, putAway = true, pageOpen = true))
        assertFalse(backPutsListAway(windowWidth = 690f, putAway = false, pageOpen = false))
        // A tablet on its side has room for both.
        assertFalse(backPutsListAway(windowWidth = 1280f, putAway = false, pageOpen = true))
    }

    @Test fun aFlickDecidesElseTheNearerSide() {
        assertTrue(peekOpens(at = 0.2f, velocity = 900f))
        assertFalse(peekOpens(at = 0.8f, velocity = -900f))
        assertTrue(peekOpens(at = 0.6f, velocity = 0f))
        assertFalse(peekOpens(at = 0.4f, velocity = 50f))
    }

    @Test fun aPickOfTheOpenChatIsHeardToo() {
        val window = NavPath(listOf("chat"))
        var picks = 0
        val list = SidebarPath(window, emptyList(), { picks++ }) {}
        list.push("chat")
        assertEquals(listOf("chat"), window.ids)
        assertEquals(1, picks)
        list.set(listOf("other"))
        assertEquals(2, picks)
        assertEquals("other", list.shown)
    }
}
