package me.yetone.alma.markdown

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.height
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.Sys
import me.yetone.alma.design.Theme
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.io.FileOutputStream

/** The button beside Copy that wraps a block's lines. Its pictures are left in the app's files, under `wrap-`. */
@RunWith(AndroidJUnit4::class)
class CodeWrapTest {
    @get:Rule val rule = createComposeRule()
    private val inst = InstrumentationRegistry.getInstrumentation()

    private val fits = "```swift\nlet retries = 3\n```"
    private val wide = "```swift\nfunc load(_ url: URL, retries: Int = 3, timeout: TimeInterval = 30) async throws -> Data {\n" +
        "    // 网络不好时最多重试三次，每次等待的时间翻倍，最后一次失败就把错误抛给调用者\n    try await session.data(from: url).0\n}\n```"
    private val prose = "```text\nThe archive step stopped because the vendored framework had no slice for the new deployment target.\n```"
    private val long = "```swift\n" + (1..60).joinToString("\n") { "table[$it] = Row(id: $it, title: \"Row number $it\", detail: \"wider than a phone\")" } + "\n```"

    private fun save(name: String) {
        rule.waitForIdle()
        Thread.sleep(400)
        val shot = inst.uiAutomation.takeScreenshot()
        FileOutputStream(File(inst.targetContext.getExternalFilesDir(null), "wrap-$name.png")).use { shot.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun high(tag: String) = rule.onNodeWithTag(tag).getUnclippedBoundsInRoot().height.value

    @Test fun theButtonWrapsAndUnwraps() {
        var dark by mutableStateOf(false)
        lateinit var list: LazyListState
        rule.setContent {
            CompositionLocalProvider(LocalDark provides dark, androidx.compose.material3.LocalContentColor provides Sys.label) {
                list = rememberLazyListState()
                LazyColumn(Modifier.fillMaxSize().background(Theme.Surface.background).statusBarsPadding(), list) {
                    for ((i, source) in listOf(fits, wide, prose, long).withIndex()) item(key = i) {
                        Box(Modifier.fillMaxWidth().padding(16.dp, 8.dp).testTag("block$i")) { CodeBlockView(source) }
                    }
                    item { Box(Modifier.height(3000.dp)) }
                }
            }
        }
        rule.waitForIdle()
        // The one that fits has none.
        rule.onAllNodesWithTag("codeWrap").assertCountEquals(3)
        save("off")
        val off = high("block1")
        val short = high("block0")
        rule.onAllNodesWithTag("codeWrap")[0].performClick()
        save("on")
        val on = high("block1")
        assertTrue("$off -> $on", on > off + 30f)
        rule.onAllNodesWithTag("codeWrap")[2].performClick()
        save("long")
        dark = true
        save("long-dark")
        // Away and back: the choice stands.
        rule.runOnIdle { list.requestScrollToItem(4, 2_000) }
        rule.waitForIdle()
        rule.runOnIdle { list.requestScrollToItem(0) }
        rule.waitForIdle()
        assertEquals(on, high("block1"), 0.5f)
        assertEquals(short, high("block0"), 0.5f)
        rule.onAllNodesWithTag("codeWrap")[0].performClick()
        rule.waitForIdle()
        assertEquals(off, high("block1"), 0.5f)
        // Prose wraps until told not to.
        val proseOn = high("block2")
        rule.onAllNodesWithTag("codeWrap")[1].performClick()
        rule.waitForIdle()
        assertTrue(high("block2") < proseOn)
        save("prose-off")
    }

    /** A block that is being written shows what it has, wrapped, at every step. */
    @Test fun aBlockBeingWrittenStaysWrapped() {
        var n by mutableStateOf(20)
        rule.setContent {
            CompositionLocalProvider(LocalDark provides false, androidx.compose.material3.LocalContentColor provides Sys.label) {
                LazyColumn(Modifier.fillMaxSize().background(Theme.Surface.background).statusBarsPadding()) {
                    item { Box(Modifier.fillMaxWidth().padding(16.dp).testTag("block")) { CodeBlockView(wide.dropLast(4).take(n), streaming = true) } }
                }
            }
        }
        n = 110
        rule.waitForIdle()
        rule.onNodeWithTag("codeWrap").performClick()
        var last = 0f
        while (n < wide.length - 4) {
            n = minOf(wide.length - 4, n + 7)
            rule.waitForIdle()
            val now = high("block")
            assertTrue("$last -> $now at $n", now >= last - 0.5f)
            last = now
        }
        save("written")
    }
}
