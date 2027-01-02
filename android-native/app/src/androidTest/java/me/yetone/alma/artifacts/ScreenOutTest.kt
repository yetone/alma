package me.yetone.alma.artifacts

import android.accessibilityservice.AccessibilityService
import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import android.util.Base64
import androidx.activity.compose.setContent
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createEmptyComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import androidx.test.runner.lifecycle.ActivityLifecycleMonitorRegistry
import androidx.test.runner.lifecycle.Stage
import me.yetone.alma.app.AlmaActivity
import me.yetone.alma.app.AlmaApplication
import me.yetone.alma.app.AlmaFront
import me.yetone.alma.app.DevSurface
import me.yetone.alma.app.LocalApp
import me.yetone.alma.support.JsonValue
import org.junit.After
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.webrtc.MediaConstraints
import java.io.ByteArrayOutputStream

/**
 * A computer's picture out of its page, in the real activities: Picture in
 * Picture over the page and over a chat, a window of its own, and every way
 * back. The stream is held all the way through, and let go once nothing
 * shows it.
 */
@RunWith(AndroidJUnit4::class)
class ScreenOutTest {
    @get:Rule val rule = createEmptyComposeRule()
    private val inst = InstrumentationRegistry.getInstrumentation()

    private fun <T> main(body: () -> T): T {
        var r: Result<T>? = null
        inst.runOnMainSync { r = runCatching(body) }
        return r!!.getOrThrow()
    }

    private fun windows(): List<ScreenWindowActivity> = main {
        Stage.entries.filter { it != Stage.DESTROYED }
            .flatMap { ActivityLifecycleMonitorRegistry.getInstance().getActivitiesInStage(it) }
            .filterIsInstance<ScreenWindowActivity>()
    }

    private fun window(act: (ScreenWindowActivity) -> Unit) {
        val w = windows().single()
        main { act(w) }
    }

    /** Waits on the rule's clock, which is what draws Alma's windows here. */
    private fun until(what: String, ms: Long = 10_000, yes: () -> Boolean) = rule.waitUntil("never: $what", ms, yes)

    /** Longer than the stream is kept for a page to take it. */
    private fun aWhile() {
        val end = System.currentTimeMillis() + 3_500
        until("a while") { System.currentTimeMillis() >= end }
    }

    private fun shown(tag: String) = rule.onAllNodes(hasTestTag(tag)).fetchSemanticsNodes().isNotEmpty()

    private fun frame(): JsonValue {
        val bmp = Bitmap.createBitmap(320, 200, Bitmap.Config.ARGB_8888).apply { eraseColor(android.graphics.Color.rgb(61, 96, 140)) }
        val out = ByteArrayOutputStream()
        bmp.compress(Bitmap.CompressFormat.JPEG, 80, out)
        return JsonValue.of("type" to "frame", "data" to Base64.encodeToString(out.toByteArray(), Base64.NO_WRAP))
    }

    private var page by mutableStateOf(true)

    /** The Computer page over a chat, as the chats list's button opens it. */
    private fun withPage(body: (ActivityScenario<AlmaActivity>, ScreenLiveModel) -> Unit) {
        page = true
        ActivityScenario.launch(AlmaActivity::class.java).use { scenario ->
            val app = AlmaApplication.app
            val live = main { ScreenLiveModel(app) }
            scenario.onActivity { a ->
                a.setContent {
                    CompositionLocalProvider(LocalApp provides app) {
                        DevSurface("chat", app)
                        if (page) ComputerSheet(live) { page = false }
                    }
                }
            }
            main {
                live.debugReceive(JsonValue.of("type" to "status", "bound" to true, "width" to 1512, "height" to 982))
                live.debugReceive(frame())
            }
            until("the page holds the stream") { live.held && live.hasPicture }
            body(scenario, live)
        }
    }

    private fun start(s: ActivityScenario<AlmaActivity>, live: ScreenLiveModel, place: ScreenPlace) {
        s.onActivity { ScreenOut.start(it, live, place) }
        if (place == ScreenPlace.Pip) {
            until("in picture in picture") { windows().singleOrNull()?.isInPictureInPictureMode == true }
            until("the page gives the picture away") { shown("screen.away") }
        } else {
            // On a phone it covers Alma, whose page isn't drawn meanwhile.
            until("its window has the whole page") { ScreenOut.of(live)?.arrived == true && shown("screen.window") }
        }
        assertTrue(live.held)
    }

    @After fun close() {
        windows().forEach { w -> main { w.finishAndRemoveTask() } }
        until("its windows are gone") { windows().isEmpty() }
    }

    @Test fun pictureInPictureAndBroughtBack() = withPage { s, live ->
        assumeTrue(ScreenOut.hasPip(inst.targetContext))
        start(s, live, ScreenPlace.Pip)
        rule.onNodeWithTag("screen.bringBack").performClick()
        until("its window is gone") { windows().isEmpty() }
        until("the page has the picture") { !shown("screen.away") }
        aWhile()
        assertTrue("the page lost the stream", live.held)
        assertFalse(live.floating)
        main { page = false }
        until("nothing shows it: the stream ends") { !live.held }
    }

    @Test fun pictureInPictureStaysOverTheChat() = withPage { s, live ->
        assumeTrue(ScreenOut.hasPip(inst.targetContext))
        start(s, live, ScreenPlace.Pip)
        rule.onNodeWithTag("screen.away.close").performClick()
        until("the page is closed") { !page }
        aWhile()
        assertTrue("the stream went with the page", live.held)
        assertTrue(windows().single().isInPictureInPictureMode)
        window { it.finishAndRemoveTask() }
        until("closed, the stream ends") { !live.held }
    }

    /** Over another app there is no page in sight to take the picture back:
     *  it ends, and its sound with it, until Alma is opened again. */
    @Test fun closedOverAnotherAppNothingGoesOn() = withPage { s, live ->
        assumeTrue(ScreenOut.hasPip(inst.targetContext))
        start(s, live, ScreenPlace.Pip)
        inst.uiAutomation.performGlobalAction(AccessibilityService.GLOBAL_ACTION_HOME)
        until("Alma is out of sight") { !AlmaFront.shown }
        window { it.finishAndRemoveTask() }
        until("its window is gone") { windows().isEmpty() }
        aWhile()
        assertFalse("the page behind took it", live.held)
        val c = inst.targetContext
        main { c.startActivity(Intent(c, AlmaActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) }
        until("back in Alma, the page has it") { live.held }
    }

    /** The button on the little window, as the system sends its tap. */
    @Test fun theSoundButtonMutesAndBack() = withPage { s, live ->
        assumeTrue(ScreenOut.hasPip(inst.targetContext))
        main {
            val f = WebRtcEnv.factory
            live.debugSound(f.createAudioTrack("sound", f.createAudioSource(MediaConstraints())))
        }
        start(s, live, ScreenPlace.Pip)
        val before = live.soundMuted
        val tap = Intent("me.yetone.alma.screen.sound.${ScreenOut.of(live)!!.id}").setPackage(inst.targetContext.packageName)
        inst.targetContext.sendBroadcast(tap)
        until("the tap turns the sound") { live.soundMuted != before }
        inst.targetContext.sendBroadcast(tap)
        until("and back") { live.soundMuted == before }
    }

    @Test fun aWindowOfItsOwnOutlivesThePage() = withPage { s, live ->
        start(s, live, ScreenPlace.Window)
        assertFalse(windows().single().isInPictureInPictureMode)
        main { page = false }
        aWhile()
        assertTrue("the stream went with the page", live.held)
        window { it.onBackPressedDispatcher.onBackPressed() }
        until("its window is gone") { windows().isEmpty() }
        until("closed, the stream ends") { !live.held }
    }

    @Test fun aWindowClosedGivesThePageItsPicture() = withPage { s, live ->
        start(s, live, ScreenPlace.Window)
        window { it.finishAndRemoveTask() }
        until("the page has the picture") { windows().isEmpty() && !shown("screen.away") }
        aWhile()
        assertTrue("the page lost the stream", live.held)
    }

    /** What the system brings back from recents after Alma's process died. */
    @Test fun aWindowWithNoPictureLeftGoes() {
        val c = inst.targetContext
        main {
            c.startActivity(
                Intent(c, ScreenWindowActivity::class.java).setData(Uri.fromParts("alma-screen", "gone", null))
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_MULTIPLE_TASK),
            )
        }
        aWhile()
        assertTrue("it stayed", windows().isEmpty())
    }
}
