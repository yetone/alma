package me.yetone.alma.support

import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/**
 * postmortem: issue #258 — VibrationEffect.createPredefined is API 29+ but
 * minSdk is 28, so on Android 9 every haptic fallback threw NoSuchMethodError.
 * All createPredefined calls must go through the SDK-gated `predefined()`
 * helper (createWaveform fallback), never be called bare.
 */
class HapticsSourceTest {
    private val src = File("src/main/java/me/yetone/alma/support/Haptics.kt").readText()

    @Test fun noBareCreatePredefinedCalls() {
        val calls = Regex("""VibrationEffect\.createPredefined\(""").findAll(src).toList()
        val gatedCall = Regex("""if \(Build\.VERSION\.SDK_INT >= 29\) VibrationEffect\.createPredefined\(effect\)""")
        assertTrue(
            "createPredefined must be called only once, inside the SDK-gated helper",
            calls.size == 1 && gatedCall.containsMatchIn(src),
        )
    }

    @Test fun helperGatesOnSdk29WithWaveformFallback() {
        assertTrue("helper must gate on SDK 29", src.contains("SDK_INT >= 29"))
        assertTrue("API 28 fallback must use createWaveform", Regex("""createWaveform\(""").containsMatchIn(src))
    }
}
