package me.yetone.alma.chat

import android.accessibilityservice.AccessibilityServiceInfo
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.runtime.CompositionLocalProvider
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import java.time.Instant
import me.yetone.alma.app.AlmaActivity
import me.yetone.alma.app.AppModel
import me.yetone.alma.app.LocalApp
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.networking.ThreadEvent
import me.yetone.alma.personal.LocalPersonalChat
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith

/**
 * A reply of steps alone that a failure cut off draws nothing in her
 * conversation: the page itself says so, over the composer, until the chat
 * goes on (postmortem/882).
 */
@RunWith(AndroidJUnit4::class)
class CutReplyPageTest {
    private val automation by lazy {
        InstrumentationRegistry.getInstrumentation().uiAutomation.also { a ->
            a.serviceInfo = a.serviceInfo.apply { flags = flags or AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS }
        }
    }

    @Test fun herConversationSaysTheReplyWasCut() {
        val app = AppModel()
        val model = ThreadModel.draft("cut", null, app, lazy = true)
        fun add(m: String, role: String, parts: String, metadata: String = "{}") = model.handle(
            ThreadEvent.local(
                "message_added",
                JsonValue.parse("""{"id":"$m","threadId":"cut","createdAt":"${Instant.now()}","metadata":$metadata,"message":{"role":"$role","parts":$parts}}""")!!,
            ),
        )
        add("u", "user", """[{"type":"text","text":"Start an agent on it","state":"done"}]""")
        add("a", "assistant", """[{"type":"tool-Bash","toolCallId":"c1","state":"output-available","input":{"command":"ls"},"output":{}}]""", """{"turnEndReason":"error"}""")
        ActivityScenario.launch(AlmaActivity::class.java).use { scenario ->
            scenario.onActivity { a ->
                a.setContent {
                    CompositionLocalProvider(LocalApp provides app, LocalPersonalChat provides true) { ProvideGlass { ChatView(app, model) } }
                }
            }
            val end = SystemClock.uptimeMillis() + 15_000
            while (texts("Reply interrupted").isEmpty() && SystemClock.uptimeMillis() < end) Thread.sleep(200)
            Thread.sleep(1500)
            shot("cut-reply")
            val said = texts("Reply interrupted")
            assertEquals("said once", 1, said.size)
            assertEquals("with a way on", 1, texts("Continue").size)
            assertTrue("over the composer", said[0].bottom < all { it.isEditable }.maxByOrNull { it.top }!!.top)
            scenario.onActivity { add("b", "assistant", """[{"type":"text","text":"Done","state":"done"}]""", """{"turnEndReason":"stop"}""") }
            Thread.sleep(1000)
            assertTrue("gone once she answers", texts("Reply interrupted").isEmpty())
        }
    }

    private fun shot(name: String) {
        val dir = File(InstrumentationRegistry.getInstrumentation().targetContext.getExternalFilesDir(null), "shots").apply { mkdirs() }
        File(dir, "$name.png").outputStream().use { automation.takeScreenshot().compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun texts(words: String) = all { it.text?.toString() == words }

    private fun all(match: (AccessibilityNodeInfo) -> Boolean): List<Rect> {
        val out = ArrayList<Rect>()
        fun walk(n: AccessibilityNodeInfo?, d: Int) {
            if (n == null || d > 50) return
            if (match(n)) out.add(Rect().also(n::getBoundsInScreen))
            for (c in 0 until n.childCount) walk(n.getChild(c), d + 1)
        }
        if (android.os.Build.VERSION.SDK_INT >= 34) automation.clearCache()
        automation.windows.forEach { walk(it.root, 0) }
        return out
    }
}
