package me.yetone.alma.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.requiredHeight
import androidx.compose.foundation.layout.requiredWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import me.yetone.alma.agents.AgentStatus
import me.yetone.alma.agents.BackgroundEvent
import me.yetone.alma.agents.BackgroundEventCard
import me.yetone.alma.agents.CommandCard
import me.yetone.alma.agents.HerdrPane
import me.yetone.alma.agents.HerdrToolCall
import me.yetone.alma.agents.SlashCommand
import me.yetone.alma.app.AppModel
import me.yetone.alma.app.LocalApp
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.design.Theme
import me.yetone.alma.personal.HerdrCardFace
import me.yetone.alma.personal.HerdrChatMade
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.time.Instant

/** Every kind of row a chat shows between its words, for the eye and for
 *  its height. Port of ReplyRowsTests.swift. */
@RunWith(AndroidJUnit4::class)
class ReplyRowsShotTest {
    @get:Rule val rule = createComposeRule()

    private val ended = Instant.ofEpochSecond(1_798_700_000)

    private class Face(val agent: String, val title: String, val status: AgentStatus, val cwd: String = "/Users/me/workspace/projects/alma", val gone: Boolean = false)

    @Composable
    private fun Herdr(vararg faces: Face) = ReplyRows(faces.toList(), { it.title }) { f ->
        val pane = HerdrPane(
            id = f.title, workspaceID = "w", tabID = "t", cwd = f.cwd, agent = f.agent, title = null, agentStatus = f.status,
            sessionAgent = null, sessionKind = null, turnTitle = f.title, lastActive = Instant.now().minusSeconds(3600),
        )
        HerdrCardFace(HerdrChatMade(f.title, f.agent, "alma", reused = false), if (f.gone) null else pane, f.gone)
    }

    private fun job(input: Map<String, String>, result: String, seconds: Long) =
        HerdrToolCall("j", "Bash", null, input.mapValues { JsonValue.Str(it.value) }, result, emptyList(), false, true, ended.minusSeconds(seconds))

    private fun event(text: String) = BackgroundEvent.parse(text)!!

    private fun resource(json: String) = EndResource.from(JsonValue.parse(json)!!)!!

    @Composable
    private fun Everything() {
        Herdr(
            Face("claude", "修复右侧竖排图标栏重叠", AgentStatus.Working),
            Face("codex", "Fix the session chip opening the wrong herdr pane", AgentStatus.Blocked, cwd = "/Users/me/alma-wt-chip"),
            Face("pi", "Release notes", AgentStatus.Done),
            Face("claude", "Login timeout", AgentStatus.Idle),
            Face("claude", "Old chat", AgentStatus.Unknown, gone = true),
        )
        EndResourceCards(listOf(
            resource("""{"type":"file","path":"/Users/me/report.pdf","description":"Q3 sales by region, with the two outliers explained"}"""),
            resource("""{"type":"file","path":"/Users/me/a-very-long-file-name-of-a-spreadsheet-that-does-not-fit-2026-12-31.xlsx"}"""),
            resource("""{"type":"website","target":"https://alma.now/docs","title":"Alma docs"}"""),
        ))
        BackgroundEventCard(event("Background command \"Run the phone tests\" completed (exit code 0)"), ended, job(mapOf("command" to "xcodebuild test"), "ok", 272))
        BackgroundEventCard(event("Background command \"Sign it\" failed (exit code 1)"), ended, job(mapOf("command" to "gradlew assembleRelease"), "no", 31))
        BackgroundEventCard(
            event("Agent \"Read the docs\" is waiting on its own background work"), ended,
            job(mapOf("prompt" to "Read them", "agent" to "explore", "model" to "anthropic/claude-haiku-5-5"), "", 0),
        )
        BackgroundEventCard(event("Background command \"gh run watch\" stopped"), ended, null)
        CommandCard(SlashCommand.parse("/loop 5m check the deploy and tell me when all four platforms are out")!!, ended)
        CommandCard(SlashCommand.parse("/compact")!!, ended)
        Box(Modifier.fillMaxWidth(), Alignment.CenterEnd) { FileChip("invoice-2026-12.pdf", "application/pdf") }
        Box(Modifier.fillMaxWidth(), Alignment.CenterEnd) {
            FileChip("a-very-long-file-name-of-a-spreadsheet-that-does-not-fit.xlsx", "", note = "12 MB / 80 MB", busy = true)
        }
        Box(Modifier.fillMaxWidth(), Alignment.CenterEnd) {
            Box(Modifier.background(Theme.Bubble.user, RoundedCornerShape(16.dp)).padding(horizontal = 12.dp, vertical = 6.dp)) {
                ChatFilePart(
                    Part.from(JsonValue.parse("""{"type":"file","url":"/api/gallery/cache/plan.pdf","mediaType":"application/pdf","filename":"plan-2027.pdf"}""")!!, 0),
                    FileLook.InBubble, Theme.Bubble.userText,
                )
            }
        }
    }

    @Composable
    private fun Page(width: Dp, height: Dp, dark: Boolean, scale: Float, app: AppModel, content: @Composable () -> Unit) {
        val d = LocalDensity.current
        CompositionLocalProvider(LocalDark provides dark, LocalApp provides app, LocalDensity provides Density(d.density, scale)) {
            ProvideGlass {
                Box(Modifier.verticalScroll(rememberScrollState())) {
                    Column(
                        Modifier.requiredWidth(width).requiredHeight(height).testTag("page").background(Theme.Palette.background).padding(horizontal = 16.dp, vertical = 20.dp),
                        verticalArrangement = Arrangement.spacedBy(14.dp),
                    ) { content() }
                }
            }
        }
    }

    @Test fun everyKind() {
        val app = AppModel()
        var width by mutableStateOf(393.dp)
        var scale by mutableStateOf(1f)
        var dark by mutableStateOf(false)
        rule.mainClock.autoAdvance = false
        rule.setContent { key(width, scale) { Page(width, if (scale > 1f) 2300.dp else 1080.dp, dark, scale, app) { Everything() } } }
        val dir = InstrumentationRegistry.getInstrumentation().targetContext.getExternalFilesDir("reply-rows")!!
        for ((w, s, name) in listOf(Triple(393.dp, 1f, "393"), Triple(320.dp, 1f, "320"), Triple(393.dp, 1.8f, "large"))) for (d in listOf(false, true)) {
            width = w
            scale = s
            dark = d
            rule.mainClock.advanceTimeBy(800)
            val bmp = rule.onNodeWithTag("page").captureToImage().asAndroidBitmap()
            File(dir, "$name-${if (d) "dark" else "light"}.png").outputStream().use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }

    /** A closed row is a finger tall, whatever its kind and however long its
     *  words; a second one adds the same again. */
    @Test fun aClosedRowIsOneLine() {
        val app = AppModel()
        val heights = mutableMapOf<String, Int>()
        val long = "long words ".repeat(20).trim()
        rule.mainClock.autoAdvance = false
        rule.setContent {
            Page(320.dp, 900.dp, false, 1f, app) {
                @Composable fun measured(name: String, view: @Composable () -> Unit) = Box(Modifier.onSizeChanged { heights[name] = it.height }) { view() }
                measured("herdr") { Herdr(Face("claude", long, AgentStatus.Working)) }
                measured("two herdr") { Herdr(Face("claude", long, AgentStatus.Working), Face("claude", "修复登录", AgentStatus.Idle)) }
                measured("file") { EndResourceCards(listOf(resource("""{"type":"file","path":"/Users/me/$long.zip"}"""))) }
                measured("job") { BackgroundEventCard(event("Background command \"$long\" failed (exit code 1)"), ended, null) }
                measured("command") { CommandCard(SlashCommand.parse("/loop 5m $long")!!, ended) }
                measured("chip") { FileChip("$long.pdf", "") }
            }
        }
        rule.mainClock.advanceTimeBy(500)
        val density = InstrumentationRegistry.getInstrumentation().targetContext.resources.displayMetrics.density
        // Padding and line round up to whole pixels, each on its own.
        for (name in listOf("file", "job", "command")) assertEquals(name, 40f, heights.getValue(name) / density, 0.6f)
        assertEquals("chip", 44f, heights.getValue("chip") / density, 0.6f)
        // An agent says how it stands under its name.
        val herdr = heights.getValue("herdr") / density
        assertEquals("herdr", 54f, herdr, 3f)
        assertEquals("two herdr", herdr * 2, heights.getValue("two herdr") / density, 1.2f)
    }

    /** A job's row opens to its command and its output, and closes again. */
    @Test fun aJobOpensAndCloses() {
        val app = AppModel()
        rule.setContent {
            Page(393.dp, 900.dp, false, 1f, app) {
                BackgroundEventCard(event("Background command \"Run it\" completed (exit code 0)"), ended, job(mapOf("command" to "xcodebuild test"), "All 21 passed", 272))
            }
        }
        rule.onNodeWithText("All 21 passed", substring = true).assertDoesNotExist()
        val row = rule.onNode(androidx.compose.ui.test.hasContentDescription("Run it"))
        row.performClick()
        rule.onNodeWithText("All 21 passed", substring = true).assertExists()
        row.performClick()
        rule.waitForIdle()
        rule.onNodeWithText("All 21 passed", substring = true).assertDoesNotExist()
    }
}
