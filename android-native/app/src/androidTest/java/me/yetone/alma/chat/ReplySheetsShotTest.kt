package me.yetone.alma.chat

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Typeface
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.requiredHeight
import androidx.compose.foundation.layout.requiredWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import java.io.File
import me.yetone.alma.agents.AgentChatItemView
import me.yetone.alma.agents.HerdrChatItem
import me.yetone.alma.agents.LocalHerdrFolder
import me.yetone.alma.app.AppModel
import me.yetone.alma.app.LocalApp
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.design.Theme
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/** The files a reply names, as their own first pages, for the eye. Port of
 *  ReplySheetsTests.testRepliesShot. */
@RunWith(AndroidJUnit4::class)
class ReplySheetsShotTest {
    @get:Rule val rule = createComposeRule()

    private fun page(fill: Int, w: Int, h: Int, title: String, dark: Boolean = false): Bitmap {
        val k = 3f
        val b = Bitmap.createBitmap((w * k).toInt(), (h * k).toInt(), Bitmap.Config.ARGB_8888)
        val c = Canvas(b)
        c.drawColor(fill)
        val ink = if (dark) Color.WHITE else Color.BLACK
        val m = b.width * 0.1f
        val words = Paint(Paint.ANTI_ALIAS_FLAG).apply { textSize = b.width * 0.085f; color = ink; typeface = Typeface.create(Typeface.DEFAULT, 600, false) }
        var y = m * 1.3f + words.textSize
        for (line in title.split("\n")) {
            c.drawText(line, m, y, words)
            y += words.textSize * 1.25f
        }
        val bar = Paint().apply { color = ink; alpha = 90 }
        var i = 0
        y += b.width * 0.02f
        while (y < b.height - m) {
            c.drawRect(m, y, m + (b.width - 2 * m) * floatArrayOf(1f, 0.94f, 0.98f, 0.6f)[i % 4], y + b.width * 0.012f, bar)
            y += b.width * (if (i % 4 == 3) 0.075f else 0.036f)
            i += 1
        }
        b.setHasMipMap(true)
        return b
    }

    private val reply = """
        三份都导出来了，正式版按你说的把第二章提到了前面：

        - 正式版：`/Users/me/Documents/年度 计划/2027 年度计划（终稿）v2.pdf`
        - 一页摘要：`/Users/me/Documents/年度 计划/一页摘要.pdf`
        - 演示：`~/Documents/年度 计划/计划.pptx`

        数字都来自 `/Users/me/Documents/年度 计划/数据.xlsx`，改动在 `src/plan.go:42`。
    """.trimIndent()

    private fun item(id: String, text: String) =
        HerdrChatItem.from(JsonValue.Obj(mapOf("id" to JsonValue.Str(id), "kind" to JsonValue.Str("assistant"), "text" to JsonValue.Str(text))))!!

    @Composable
    private fun Page(width: Dp, height: Dp, dark: Boolean, scale: Float, app: AppModel, content: @Composable () -> Unit) {
        val d = LocalDensity.current
        CompositionLocalProvider(
            LocalDark provides dark, LocalApp provides app, LocalDensity provides Density(d.density, scale), LocalHerdrFolder provides "/Users/me/workspace/app",
        ) {
            ProvideGlass {
                Box(Modifier.verticalScroll(rememberScrollState())) {
                    Column(
                        Modifier.requiredWidth(width).requiredHeight(height).testTag("page").background(Theme.Palette.background).padding(horizontal = 16.dp, vertical = 20.dp),
                        verticalArrangement = Arrangement.spacedBy(18.dp),
                    ) { content() }
                }
            }
        }
    }

    @Test fun replies() {
        val app = AppModel()
        val at = "/Users/me/Documents/年度 计划/"
        InstrumentationRegistry.getInstrumentation().runOnMainSync {
            val faces = FileFaces.shared
            val scope = FileFaces.scope(app, null)
            faces.put(page(Color.WHITE, 210, 297, "2027\n年度计划").asImageBitmap(), 1_840_000, at + "2027 年度计划（终稿）v2.pdf", scope)
            faces.put(page(Color.rgb(247, 247, 247), 210, 297, "摘要").asImageBitmap(), 212_000, at + "一页摘要.pdf", scope)
            faces.put(page(Color.rgb(31, 31, 31), 320, 180, "Plan", dark = true).asImageBitmap(), 9_300_000, "~/Documents/年度 计划/计划.pptx", scope)
            faces.put(page(Color.WHITE, 297, 210, "数据").asImageBitmap(), 48_000, at + "数据.xlsx", scope)
            faces.put(
                NotePage.draw("# Release notes\n\nWhat changed since the last one.\n\n- Files show their first page\n- Everything else is a quiet line\n\n## Phones\n\nBoth follow this week.", "md").asImageBitmap(),
                1_900, "/Users/me/Desktop/notes.md", scope,
            )
            faces.put(page(Color.rgb(40, 60, 70), 320, 180, "Demo", dark = true).asImageBitmap(), 12_300_000, "/Users/me/Desktop/demo.mp4", scope)
            faces.put(null, 4_000_000, "/tmp/logs.zip", scope)
        }
        val items = listOf(
            item("many", reply),
            item("one", "写好了：`/Users/me/Desktop/notes.md`"),
            item("none", "The logs are in /tmp/logs.zip if you want them."),
        )
        var width by mutableStateOf(393.dp)
        var scale by mutableStateOf(1f)
        var dark by mutableStateOf(false)
        rule.mainClock.autoAdvance = false
        rule.setContent {
            key(width, scale) {
                Page(width, if (scale > 1f) 2700.dp else 1400.dp, dark, scale, app) {
                    for (i in items) key(i.id) { AgentChatItemView(i) }
                    ReplyFiles(listOf(ReplyFile("notes.md", "/x", "/Users/me/Desktop/notes.md", caption = "这一版的更新说明，中英各一份")))
                    ReplyFiles(listOf(ReplyFile("demo.mp4", "/y", "/Users/me/Desktop/demo.mp4")))
                }
            }
        }
        val dir = InstrumentationRegistry.getInstrumentation().targetContext.getExternalFilesDir("reply-rows")!!
        for ((w, s, name) in listOf(Triple(393.dp, 1f, "393"), Triple(320.dp, 1f, "320"), Triple(393.dp, 1.8f, "large"))) for (d in listOf(false, true)) {
            width = w
            scale = s
            dark = d
            rule.mainClock.advanceTimeBy(1200)
            val bmp = rule.onNodeWithTag("page").captureToImage().asAndroidBitmap()
            File(dir, "sheets-$name-${if (d) "dark" else "light"}.png").outputStream().use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
            // Four of the first reply, the note twice, the film; the archive is a line.
            assertEquals(7, rule.onAllNodesWithTag("chat.sheet").fetchSemanticsNodes().size)
            assertEquals(1, rule.onAllNodesWithTag("chat.file").fetchSemanticsNodes().size)
        }
    }
}
