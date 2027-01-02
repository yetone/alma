package me.yetone.alma.chat

import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** Select Text opens at the paragraph that was held, already selected
 *  (X: @heyiwei5). iOS's HeldPassageTests. */
class HeldPassageTest {
    private fun picked(passage: String, message: String): String? {
        val shown = SelectableTextStyle.plain(message)
        return HeldPassage.range(passage, shown)?.let { shown.substring(it) }
    }

    @Test fun aParagraphIsFoundInThePage() {
        val message = "# Plan\n\nFirst **bold** part,\nwrapped in the source.\n\n- one\n- two things\n\n第二段，中文。"
        assertEquals("Plan", picked("Plan", message))
        assertEquals("two things", picked("two things", message))
        assertEquals("第二段，中文。", picked("第二段，中文。", message))
        assertEquals("First bold part,\nwrapped in the source.", picked("First bold part, wrapped in the source.", message))
        assertNull(picked("not there", message))
        assertNull(picked("  \n", message))
    }

    @Test fun aParagraphOfItsOwnComesBeforeTheSameWordsInAnother() {
        val shown = "Run it again, then stop.\nRun it\n• Run it again"
        assertEquals(25..30, HeldPassage.range("Run it", shown))
        assertEquals("then stop.", shown.substring(HeldPassage.range("then stop.", shown)!!))
    }

    @Test fun emojiAndIconsKeepTheirPlaces() {
        val shown = "\uFFFC done 👩‍💻 ok\nnext"
        assertEquals("done 👩‍💻 ok", shown.substring(HeldPassage.range("done 👩‍💻 ok", shown)!!))
    }

    @Test fun theParagraphUnderTheFinger() {
        fun seen(top: Float, height: Float, text: String) = HeldPassage.Seen(Rect(16f, top, 316f, top + height), text)
        val all = listOf(seen(100f, 60f, "above"), seen(170f, 200f, "a block"), seen(180f, 40f, "inside it"))
        fun at(y: Float) = HeldPassage.nearest(all, Offset(90f, y), 24f).firstOrNull()
        assertEquals("above", at(120f))
        assertEquals("inside it", at(200f))
        assertEquals("a block", at(300f))
        assertEquals("a gap belongs to the nearer one", "above", at(163f))
        assertNull("nothing was held", at(600f))
    }

    @Test fun aLineOfWhatYouWrote() {
        val mine = "first line\nsecond line\n\nlast line"
        assertEquals("first line", HeldPassage.line(mine, 3))
        assertEquals("first line", HeldPassage.line(mine, 10))
        assertEquals("second line", HeldPassage.line(mine, 11))
        assertEquals("an empty line stands for the one before it", "second line", HeldPassage.line(mine, 23))
        assertEquals("last line", HeldPassage.line(mine, mine.length))
        assertEquals("only this", HeldPassage.line("only this", 4))
    }

    @Test fun nothingHeldNothingTaken() {
        HeldPassage.find()
        assertNull(HeldPassage.take("anything"))
    }
}
