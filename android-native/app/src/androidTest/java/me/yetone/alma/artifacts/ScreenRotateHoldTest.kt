package me.yetone.alma.artifacts

import android.content.pm.ActivityInfo
import android.content.res.Configuration
import android.graphics.Bitmap
import android.os.ParcelFileDescriptor
import android.util.Base64
import androidx.activity.compose.setContent
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import me.yetone.alma.app.AlmaApplication
import me.yetone.alma.app.LocalApp
import me.yetone.alma.app.AlmaActivity
import me.yetone.alma.design.IosSheet
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.OrientationLock
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.ByteArrayOutputStream

/**
 * fengweilin, 2026-11-25 (4.59): the full-screen computer screen's rotate
 * button turned the phone sideways for a second and then back upright,
 * rotation lock on or off. Sideways a phone is 600dp wide and more, so the
 * Computer sheet (`IosSheet(page = true)`) swapped from a bottom sheet to a
 * full-screen cover; the page inside was built anew, the full-screen view
 * left with it, and its dispose handed the orientation back to the phone.
 * Runs in the real activity (its configChanges and onConfigurationChanged),
 * on the real clock, with the rotation lock both ways.
 */
@RunWith(AndroidJUnit4::class)
class ScreenRotateHoldTest {
    @get:Rule val rule = createEmptyComposeRule()

    private fun shell(cmd: String): String {
        val pfd = InstrumentationRegistry.getInstrumentation().uiAutomation.executeShellCommand(cmd)
        return ParcelFileDescriptor.AutoCloseInputStream(pfd).use { it.readBytes().decodeToString() }
    }

    private fun frameJson(): JsonValue {
        val bmp = Bitmap.createBitmap(160, 100, Bitmap.Config.ARGB_8888).apply { eraseColor(android.graphics.Color.rgb(41, 46, 61)) }
        val out = ByteArrayOutputStream()
        bmp.compress(Bitmap.CompressFormat.JPEG, 80, out)
        return JsonValue.of("type" to "frame", "data" to Base64.encodeToString(out.toByteArray(), Base64.NO_WRAP))
    }

    private fun holdsSideways(lock: String) {
        val before = shell("wm user-rotation").trim()
        shell("wm user-rotation $lock")
        try {
            ActivityScenario.launch(AlmaActivity::class.java).use { scenario ->
                val app = AlmaApplication.app
                val live = ScreenLiveModel(app)
                scenario.onActivity { a ->
                    a.setContent {
                        CompositionLocalProvider(LocalApp provides app) {
                            // ComputerSheet: the chats list's "Control Computer",
                            // only ever full screen.
                            ComputerSheet(live) {}
                        }
                    }
                }
                rule.waitForIdle()
                InstrumentationRegistry.getInstrumentation().runOnMainSync {
                    live.debugReceive(JsonValue.of("type" to "status", "bound" to true, "width" to 1512, "height" to 982))
                    live.debugReceive(frameJson())
                    // The button is on the bar, which waits behind its handle.
                    live.fullBarShown = true
                }
                rule.waitUntil(5_000) { rule.onAllNodes(hasContentDescription("Turn sideways")).fetchSemanticsNodes().isNotEmpty() }
                rule.onNodeWithContentDescription("Turn sideways").performClick()

                // Past the turn and anything that answers it a moment later.
                Thread.sleep(3_000)
                rule.waitForIdle()
                var orientation = 0
                var requested = 0
                scenario.onActivity { orientation = it.resources.configuration.orientation; requested = it.requestedOrientation }
                val fullOpen = rule.onAllNodes(hasContentDescription("Turn upright")).fetchSemanticsNodes().isNotEmpty() ||
                    rule.onAllNodes(hasContentDescription("Turn sideways")).fetchSemanticsNodes().isNotEmpty()
                assertTrue("lock $lock: full screen closed by the turn (orientation $orientation, requested $requested)", fullOpen)
                assertEquals("lock $lock: requested $requested", Configuration.ORIENTATION_LANDSCAPE, orientation)
                assertTrue(
                    "lock $lock: pin let go ($requested)",
                    requested == ActivityInfo.SCREEN_ORIENTATION_LANDSCAPE || requested == ActivityInfo.SCREEN_ORIENTATION_SENSOR_LANDSCAPE,
                )

                // And back: upright stays upright.
                rule.onNodeWithContentDescription("Turn upright").performClick()
                Thread.sleep(3_000)
                rule.waitForIdle()
                scenario.onActivity { orientation = it.resources.configuration.orientation }
                assertEquals("lock $lock: back upright", Configuration.ORIENTATION_PORTRAIT, orientation)
                InstrumentationRegistry.getInstrumentation().runOnMainSync { OrientationLock.allow(OrientationLock.base) }
            }
        } finally {
            shell(if (before.startsWith("lock")) "wm user-rotation $before" else "wm user-rotation free")
        }
    }

    @Test fun sidewaysHoldsUnderTheRotationLock() = holdsSideways("lock 0")

    @Test fun sidewaysHoldsWithTheLockOff() = holdsSideways("free")
}
