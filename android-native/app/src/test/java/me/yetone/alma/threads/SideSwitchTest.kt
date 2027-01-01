package me.yetone.alma.threads

import org.junit.Assert.assertEquals
import org.junit.Test

class SideSwitchTest {
    @Test fun aComputerWithoutADesktopHasNoRemoteDesktopTab() {
        assertEquals(
            listOf(SidebarSide.Alma, SidebarSide.Herdr, SidebarSide.Screen),
            switchSides(SidebarSide.Alma, herdr = true, alma = true, desktop = true),
        )
        assertEquals(listOf(SidebarSide.Alma, SidebarSide.Herdr), switchSides(SidebarSide.Alma, herdr = true, alma = true, desktop = false))
        assertEquals(listOf(SidebarSide.Alma), switchSides(SidebarSide.Alma, herdr = false, alma = true, desktop = false))
    }

    /** The side on screen keeps its tab when its setting goes off. */
    @Test fun theSideShownIsAlwaysThere() {
        assertEquals(listOf(SidebarSide.Alma, SidebarSide.Herdr), switchSides(SidebarSide.Alma, herdr = true, alma = false, desktop = false))
        assertEquals(listOf(SidebarSide.Alma, SidebarSide.Herdr), switchSides(SidebarSide.Herdr, herdr = false, alma = true, desktop = false))
    }

    @Test fun theInboxIsTheFirstTab() {
        assertEquals(
            listOf(SidebarSide.Inbox, SidebarSide.Alma, SidebarSide.Herdr, SidebarSide.Screen),
            switchSides(SidebarSide.Alma, herdr = true, alma = true, desktop = true, inbox = true),
        )
        assertEquals(listOf(SidebarSide.Inbox, SidebarSide.Herdr), switchSides(SidebarSide.Herdr, herdr = true, alma = false, desktop = false, inbox = true))
    }

    /** What was at rest before there was an inbox stays where it was. */
    @Test fun theListsStandBesideEachOther() {
        val all = listOf(SidebarSide.Inbox, SidebarSide.Alma, SidebarSide.Herdr, SidebarSide.Screen)
        assertEquals(listOf(-1f, 0f, 1f, null), all.map { paneSlot(all, it) })
        assertEquals(listOf(null, 0f, 1f, null), all.map { paneSlot(all.drop(1), it) })
        val herdrOnly = listOf(SidebarSide.Inbox, SidebarSide.Herdr)
        assertEquals(listOf(-1f, 0f), herdrOnly.map { paneSlot(herdrOnly, it) })
        assertEquals(0f, paneSlot(listOf(SidebarSide.Inbox), SidebarSide.Inbox))
    }

    @Test fun aFingerOnTheSwitchTakesTheListsAlong() {
        val all = listOf(SidebarSide.Inbox, SidebarSide.Alma, SidebarSide.Herdr, SidebarSide.Screen)
        assertEquals(-1f, dragSlot(all, -0.5f))
        assertEquals(0.5f, dragSlot(all, 1.5f))
        assertEquals("the desktop has no list to slide to", 1f, dragSlot(all, 3f))
        assertEquals(0.25f, dragSlot(all.drop(1), 0.25f))
        assertEquals(null, dragSlot(listOf(SidebarSide.Alma, SidebarSide.Screen), 1f))
    }
}
