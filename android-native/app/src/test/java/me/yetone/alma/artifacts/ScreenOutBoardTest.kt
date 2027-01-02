package me.yetone.alma.artifacts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

/** Where a computer's picture is while it is out of its page, and who keeps
 *  its stream up: held once from the button to the end, never left running
 *  after it, never dropped while a page is about to take it back. */
class ScreenOutBoardTest {
    private val log = mutableListOf<String>()
    private val board = ScreenOutBoard<String>(
        hold = { log += "hold $it" },
        letGo = { live, later -> log += if (later) "hand back $live" else "let go $live" },
        ended = { log += "ended ${it.live}" },
    )

    private fun out(key: String = "mac", live: String = key, place: ScreenPlace = ScreenPlace.Pip) = board.start(key, live, place).also(board::arrived)

    @Test fun `the page keeps the picture until its window is up`() {
        val out = board.start("mac", "mac", ScreenPlace.Pip)
        assertSame(out, board.of("mac"))
        assertFalse(out.arrived)
        board.arrived(out)
        assertTrue(out.arrived)
        assertEquals(listOf("hold mac"), log)
    }

    @Test fun `bring back hands the stream to the page`() {
        val out = out()
        board.end(out, later = true)
        assertTrue(out.over)
        assertNull(board.of("mac"))
        assertEquals(listOf("hold mac", "hand back mac", "ended mac"), log)
    }

    @Test fun `closed over its page in sight, the page goes on with it`() {
        board.pageOpened("mac")
        board.close(out(), seen = true)
        assertEquals("hand back mac", log[1])
    }

    @Test fun `closed with no page, or Alma out of sight, the stream ends`() {
        board.close(out(), seen = true)
        assertEquals("let go mac", log[1])
        log.clear()
        board.pageOpened("mac")
        board.close(out(), seen = false)
        assertEquals("let go mac", log[1])
    }

    @Test fun `opened up, it goes back to the page it came from`() {
        board.pageOpened("mac")
        val out = out()
        assertTrue(board.expanded(out))
        assertTrue(out.over)
        assertEquals("hand back mac", log[1])
    }

    @Test fun `opened up with its page closed, it is a window of its own, and stays one`() {
        board.pageOpened("mac")
        val out = out()
        board.pageClosed("mac")
        assertFalse(board.expanded(out))
        assertEquals(ScreenPlace.Window, out.place)
        assertFalse(out.over)
        // Small again, and a page of this computer opened meanwhile: still its window.
        board.pageOpened("mac")
        board.move(out, ScreenPlace.Pip)
        assertFalse(board.expanded(out))
        assertEquals(listOf("hold mac"), log)
    }

    @Test fun `a window of its own shrinks and grows back into itself`() {
        board.pageOpened("mac")
        val out = out(place = ScreenPlace.Window)
        board.move(out, ScreenPlace.Pip)
        assertEquals(ScreenPlace.Pip, out.place)
        assertFalse(board.expanded(out))
        assertEquals(ScreenPlace.Window, out.place)
    }

    @Test fun `two pages of one computer are both counted`() {
        board.pageOpened("mac")
        board.pageOpened("mac")
        board.pageClosed("mac")
        assertTrue(board.expanded(out()))
        board.pageClosed("mac")
        board.pageClosed("mac")
        assertFalse(board.expanded(out()))
    }

    @Test fun `out of sight for long the stream rests, and wakes once`() {
        val out = out()
        board.rest(out)
        board.rest(out)
        board.wake(out)
        board.wake(out)
        assertEquals(listOf("hold mac", "let go mac", "hold mac"), log)
        board.rest(out)
        log.clear()
        board.end(out)
        assertEquals(listOf("ended mac"), log)
    }

    @Test fun `over is over`() {
        val out = out()
        board.end(out)
        log.clear()
        board.end(out)
        board.rest(out)
        board.wake(out)
        board.move(out, ScreenPlace.Window)
        assertFalse(board.expanded(out))
        assertEquals(ScreenPlace.Pip, out.place)
        assertEquals(emptyList<String>(), log)
    }

    @Test fun `a second outing of a computer ends the first, whose late close leaves the second alone`() {
        val first = out(live = "a")
        val second = out(live = "b", place = ScreenPlace.Window)
        assertTrue(first.over)
        board.close(first, seen = true)
        assertSame(second, board.of("mac"))
        assertFalse(second.over)
        assertEquals(listOf("hold a", "let go a", "ended a", "hold b"), log)
    }

    @Test fun `two computers are out at once`() {
        val a = out("a")
        val b = out("b", place = ScreenPlace.Window)
        board.end(a)
        assertNull(board.of("a"))
        assertSame(b, board.of("b"))
    }

    @Test fun `a window of an earlier run finds nothing`() {
        val out = out()
        assertSame(out, board.find(out.id))
        assertNull(board.find(null))
        assertNull(board.find("8f6f0c1e-0000-0000-0000-000000000000"))
        board.end(out)
        assertNull(board.find(out.id))
        assertNotNull(out.id)
    }

    @Test fun `picture in picture takes the picture's shape, within what Android allows`() {
        assertEquals(1540 to 1000, ScreenPipShape.of(1.54f))
        assertEquals(462 to 1000, ScreenPipShape.of(0.462f))
        assertEquals(239 to 100, ScreenPipShape.of(3.56f))
        assertEquals(100 to 239, ScreenPipShape.of(0.2f))
        assertEquals(16 to 9, ScreenPipShape.of(0f))
        assertEquals(16 to 9, ScreenPipShape.of(Float.NaN))
    }
}
