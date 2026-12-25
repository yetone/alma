package me.yetone.alma.chat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class QuickPhrasesTest {
    @Test fun deadZoneSendsNothing() {
        assertNull(QuickPhrases.index(0f, 6))
        assertNull(QuickPhrases.index(QuickPhrases.DEAD_ZONE, 6))
    }

    @Test fun twoRowsPerRowMoved() {
        // 70dp up: (70-12)*2/44 = 2.6 → the third phrase, as the iOS UI test drags.
        assertEquals(2, QuickPhrases.index(70f, 6))
        assertEquals(0, QuickPhrases.index(QuickPhrases.DEAD_ZONE + 1, 6))
        assertEquals(5, QuickPhrases.index(1000f, 6))
    }

    @Test fun arcBowsLeftMostInTheMiddle() {
        val o = (0 until 5).map { QuickPhrases.bowOffset(it, 5) }
        assertTrue(o.all { it < 0 })
        assertEquals(o.minOrNull()!!, o[2], 0.001f)
        assertEquals(o[0], o[4], 0.001f)
    }

    @Test fun menuOffersThePhrases() {
        assertNull(QuickPhrases.menuItem(emptyList(), enabled = true) {})
        var picked: String? = null
        val item = QuickPhrases.menuItem((1..10).map { "p$it" }, enabled = false) { picked = it }!!
        assertEquals(false, item.enabled)
        assertEquals((1..QuickPhrases.LIMIT).map { "p$it" }, item.children?.map { it.title })
        item.children!![2].action()
        assertEquals("p3", picked)
    }

    @Test fun encodeKeepsOnePerLine() {
        assertEquals(listOf("a b", "c"), QuickPhrases.decode(QuickPhrases.encode(listOf(" a\nb ", "", "c"))))
    }
}
