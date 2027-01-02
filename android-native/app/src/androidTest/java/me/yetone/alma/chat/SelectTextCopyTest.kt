package me.yetone.alma.chat

import android.content.ClipboardManager
import android.content.Context
import android.os.SystemClock
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.widget.TextView
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.material3.Text
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/** In Select Text a passage is held, and the Copy under the text takes just
 *  that passage and closes the sheet (GitHub #1294, X: @heyiwei5). */
@RunWith(AndroidJUnit4::class)
class SelectTextCopyTest {
    @get:Rule val rule = createComposeRule()
    private val inst get() = InstrumentationRegistry.getInstrumentation()

    private fun all(v: View): List<View> =
        listOf(v) + if (v is ViewGroup) (0 until v.childCount).flatMap { all(v.getChildAt(it)) } else emptyList()

    private fun roots(): List<View> {
        val wmg = Class.forName("android.view.WindowManagerGlobal")
        val f = wmg.getDeclaredField("mViews").apply { isAccessible = true }
        @Suppress("UNCHECKED_CAST")
        return (f.get(wmg.getMethod("getInstance").invoke(null)) as List<View>).toList()
    }

    private fun textView(): TextView? {
        var found: TextView? = null
        inst.runOnMainSync {
            found = roots().flatMap(::all).filterIsInstance<TextView>()
                .firstOrNull { it.isAttachedToWindow && it.height > 0 && it.text.startsWith("Alpha") }
        }
        return found
    }

    private fun clipboard(): String {
        var s = ""
        inst.runOnMainSync {
            val c = inst.targetContext.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
            s = c.primaryClip?.getItemAt(0)?.text?.toString().orEmpty()
        }
        return s
    }

    private fun copies(quote: Boolean) {
        var dismissed = false
        rule.setContent {
            SelectTextSheet("Alpha bravo.\n\nCharlie delta.", onQuote = if (quote) { { } } else null, onAskSide = if (quote) { { } } else null) { dismissed = true }
        }
        var tv: TextView? = null
        rule.waitUntil(10_000) { tv = textView(); tv != null }
        Thread.sleep(900)
        assertEquals("nothing to copy yet", 0, rule.onAllNodesWithTag("copySelection").fetchSemanticsNodes().size)
        val at = IntArray(2)
        inst.runOnMainSync { tv!!.getLocationOnScreen(at) }
        val x = at[0] + tv!!.paddingLeft + 20f
        val y = at[1] + tv!!.paddingTop + 20f
        val down = SystemClock.uptimeMillis()
        fun ev(action: Int) = inst.sendPointerSync(
            MotionEvent.obtain(down, SystemClock.uptimeMillis(), action, x, y, 0).apply { source = android.view.InputDevice.SOURCE_TOUCHSCREEN })
        ev(MotionEvent.ACTION_DOWN)
        Thread.sleep(900)
        ev(MotionEvent.ACTION_UP)
        rule.waitUntil(5_000) { rule.onAllNodesWithTag("copySelection").fetchSemanticsNodes().isNotEmpty() }
        // Time for a picture of the bar and the menu over the selection.
        Thread.sleep(InstrumentationRegistry.getArguments().getString("hold")?.toLongOrNull() ?: 300)
        rule.onNodeWithTag("copySelection").performClick()
        rule.waitUntil(5_000) { dismissed }
        assertTrue(dismissed)
        assertEquals("Alpha", clipboard())
    }

    /** Held, then Select Text: that paragraph is selected already, and Copy is the next tap. */
    @Test fun opensWithTheHeldParagraphSelected() {
        val long = "Alpha bravo.\n\n" + (1..60).joinToString("\n\n") { "Paragraph number $it goes here." } + "\n\nThe **held** one,\nwrapped.\n\nAfter it."
        var open by mutableStateOf(false)
        var dismissed = false
        rule.setContent {
            Column(Modifier.safeDrawingPadding()) {
                Text("Another paragraph.")
                Text("The held one, wrapped.", Modifier.testTag("held"))
                // The lifted message: the same words elsewhere don't count.
                Box(Modifier.testTag(HeldPassage.LIFTED)) { Text("Alpha bravo.") }
            }
            if (open) SelectTextSheet(long, onQuote = {}) { dismissed = true }
        }
        val at = rule.onNodeWithTag("held").fetchSemanticsNode().boundsInWindow.center
        inst.runOnMainSync {
            val down = MotionEvent.obtain(0, 0, MotionEvent.ACTION_DOWN, at.x, at.y, 0)
            HeldPassage.touched(down, roots().first { it.isShown && it.hasWindowFocus() })
            HeldPassage.hold()
            HeldPassage.find()
            open = true
        }
        rule.waitUntil(10_000) { rule.onAllNodesWithTag("copySelection").fetchSemanticsNodes().isNotEmpty() }
        Thread.sleep(InstrumentationRegistry.getArguments().getString("hold")?.toLongOrNull() ?: 900)
        val tv = textView()!!
        inst.runOnMainSync {
            assertEquals("The held one,\nwrapped.", tv.text.substring(tv.selectionStart, tv.selectionEnd))
            val line = tv.layout.getLineTop(tv.layout.getLineForOffset(tv.selectionStart)) - tv.scrollY
            assertTrue("in sight: $line of ${tv.height}", line in 0 until tv.height)
        }
        rule.onNodeWithTag("copySelection").performClick()
        rule.waitUntil(5_000) { dismissed }
        assertEquals("The held one,\nwrapped.", clipboard())
    }

    /** Every kind of block a reply is made of can be the one that was held. */
    @Test fun whateverWasHeldIsFoundInTheReply() {
        val reply = "## The plan\n\nFirst **bold** part,\nwrapped here.\n\n- one thing\n- two things\n\n" +
            "```sh\nmake all\nmake test\n```\n\n| Name | Size |\n| --- | --- |\n| apple | 12 |\n| pear | 34 |\n\nLast words."
        rule.setContent { Column(Modifier.safeDrawingPadding()) { me.yetone.alma.markdown.MarkdownText(reply) } }
        fun nodes(words: String) = rule.onAllNodes(hasText(words, substring = true), useUnmergedTree = true).fetchSemanticsNodes()
        rule.waitUntil(10_000) { nodes("Last words").isNotEmpty() && nodes("pear").isNotEmpty() && nodes("make test").isNotEmpty() }
        rule.waitForIdle()
        val shown = SelectableTextStyle.plain(reply)
        val said = mapOf("The plan" to "The plan", "bold" to "First bold part,\nwrapped here.", "two things" to "two things",
            "make test" to "make all\nmake test", "Last words" to "Last words.", "pear" to "pear").mapValues { (words, _) ->
            val at = nodes(words).minBy { it.boundsInWindow.height }.boundsInWindow.center
            var found: String? = null
            inst.runOnMainSync {
                HeldPassage.touched(MotionEvent.obtain(0, 0, MotionEvent.ACTION_DOWN, at.x, at.y, 0), roots().first { it.isShown })
                HeldPassage.hold()
                HeldPassage.find()
                found = HeldPassage.take(shown)?.let { shown.substring(it) }
            }
            found
        }
        assertEquals("The plan", said["The plan"])
        assertEquals("First bold part,\nwrapped here.", said["bold"])
        assertEquals("two things", said["two things"])
        assertEquals("make all\nmake test", said["make test"])
        assertEquals("Last words.", said["Last words"])
        assertEquals("a table's cell", "pear", said["pear"])
    }

    @Test fun copiesThePassageBesideTheOtherActions() = copies(quote = true)

    @Test fun copiesThePassageWhereThereIsNothingElseToDo() = copies(quote = false)
}
