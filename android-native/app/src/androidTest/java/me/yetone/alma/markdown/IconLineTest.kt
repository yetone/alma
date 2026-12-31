package me.yetone.alma.markdown

import android.graphics.Bitmap
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.text.TextMeasurer
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.commonmark.parser.Parser
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/** Text may break after a picture: a long name went to the next line and left
 *  its icon alone at the end of the one before. */
@RunWith(AndroidJUnit4::class)
class IconLineTest {
    @get:Rule val rule = createComposeRule()

    @Test fun anIconStaysOnItsLinksLine() {
        lateinit var measurer: TextMeasurer
        lateinit var density: Density
        rule.runOnUiThread { Favicons.put("a.invalid", Bitmap.createBitmap(16, 16, Bitmap.Config.ARGB_8888).asImageBitmap()) }
        rule.setContent { measurer = rememberTextMeasurer(); density = LocalDensity.current }
        rule.waitForIdle()
        for (said in listOf("文件放在这里了：[2026年度合作方案【修订版】-20261230.pdf](https://a.invalid/x)", "The file is here: **[partnership-overview-2026-final.pdf](https://a.invalid/x)**")) {
            val words = inlineWords(Parser.builder().build().parse(said).firstChild, Color.Blue, Color.Gray)!!
            val at = words.icons.single()
            val rooms = listOf(androidx.compose.ui.text.AnnotatedString.Range(WebLinks.placeholder(density), at.start, at.end))
            for (width in 110..400 step 3) {
                val laid = measurer.measure(words.text, TextStyle(fontSize = 17.sp), placeholders = rooms, constraints = Constraints(maxWidth = with(density) { width.dp.roundToPx() }))
                val name = words.links.single().start
                assertTrue(name > at.start)
                assertEquals("$width: $said", laid.getLineForOffset(at.start), laid.getLineForOffset(name))
            }
        }
    }
}
