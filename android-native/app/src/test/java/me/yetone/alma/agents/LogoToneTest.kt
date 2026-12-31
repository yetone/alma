package me.yetone.alma.agents

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** Which project logos a page would swallow (iOS: LogoToneTests, desktop: hds_logo_tone_test.go). */
class LogoToneTest {
    private val black = 0xFF1E1C1A.toInt()
    private val white = 0xFFFAFAFA.toInt()
    private val red = 0xFFE65A46.toInt()

    /** 100 pixels: [ink] over 40, [spot] over 8, [ground] elsewhere. */
    private fun logo(ink: Int, ground: Int = 0, spot: Int = ink) =
        IntArray(100) { if (it < 40) ink else if (it < 48) spot else ground }

    @Test fun tellsAMarkWithNothingBehindIt() {
        assertEquals(LogoTone.Black, LogoTone.of(logo(black)))
        assertEquals(LogoTone.White, LogoTone.of(logo(white)))
    }

    @Test fun leavesTheOthersAsTheyAre() {
        assertEquals(LogoTone.Plain, LogoTone.of(logo(black, spot = red)))
        assertEquals(LogoTone.Plain, LogoTone.of(logo(white, spot = red)))
        assertEquals(LogoTone.Plain, LogoTone.of(logo(white, ground = black)))
        assertEquals(LogoTone.Plain, LogoTone.of(logo(black, ground = black)))
        assertEquals(LogoTone.Plain, LogoTone.of(IntArray(100)))
    }

    @Test fun platesOnlyWhereThePageSwallowsIt() {
        assertNull(LogoTone.Black.plate(dark = false))
        assertNull(LogoTone.White.plate(dark = true))
        assertNull(LogoTone.Plain.plate(dark = true))
        assert(LogoTone.Black.plate(dark = true) != null)
        assert(LogoTone.White.plate(dark = false) != null)
    }
}
