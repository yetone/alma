package me.yetone.alma.personal

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import me.yetone.alma.agents.AgentRoute
import me.yetone.alma.agents.AgentStatus
import me.yetone.alma.agents.HerdrPane
import me.yetone.alma.app.AppModel
import me.yetone.alma.app.LocalApp
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.design.Theme
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

/** `alma herdr card --pane P` output (a chat mid-turn, nothing sent) read
 *  as a card in an Alma reply: "Herdr · Chat", and a tap opens that chat. */
@RunWith(AndroidJUnit4::class)
class HerdrCardShownShotTest {
    @get:Rule val rule = createComposeRule()

    private val out = "✅ Herdr chat: w2:p7J [claude] in \"alma\" — Fix login timeout\n" +
        "Status: working — Editing auth.ts\nFolder: ~/workspace/projects/alma\n" +
        "Alma shows this as a card that opens the chat. Nothing was sent to it.\n" +
        "✅ Herdr chat: w2:p7J [claude] in \"alma\" — Fix login timeout"

    private fun save(name: String) {
        rule.waitForIdle()
        Thread.sleep(700)
        val dir = InstrumentationRegistry.getInstrumentation().targetContext.getExternalFilesDir("herdr-card-shots")!!
        val bmp = InstrumentationRegistry.getInstrumentation().uiAutomation.takeScreenshot()
        File(dir, "$name.png").outputStream().use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test fun shownCard() {
        val cards = HerdrChatMade.parse(out)
        assertEquals(1, cards.size)
        val app = AppModel()
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalDark provides dark, LocalApp provides app) { ProvideGlass {
                Column(
                    Modifier.fillMaxSize().background(Theme.Personal.page).statusBarsPadding().padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) { HerdrChatRows(cards) }
            }
            }
        }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("herdr-card-shown-$scheme")
        }
        rule.onNodeWithContentDescription("Herdr · Chat", substring = true).performClick()
        rule.waitForIdle()
        assertEquals(AgentRoute.pane("w2:p7J"), app.requestedThreadId)
    }

    /** A name and how it stands, whatever the names: a tile each for the workspace and the
     *  status took half a screen (Discord: ɴᴇᴋᴏ). */
    @Test fun cardsStayCompact() {
        val app = AppModel()
        var dark by mutableStateOf(false)
        fun pane(cwd: String, title: String, status: AgentStatus) = HerdrPane(
            id = "p", workspaceID = "w", tabID = "t", cwd = cwd, agent = "claude", title = null, agentStatus = status,
            sessionAgent = null, sessionKind = null, turnTitle = title,
        )
        val cards = listOf(
            Triple("alma", pane("/Users/me/workspace/projects/alma", "修复右侧竖排图标栏重叠", AgentStatus.Working), false),
            Triple("alma", pane("/Users/me/workspace/projects/alma-wt-chip-herdr", "Fix the session chip opening the wrong herdr pane after a reconnect", AgentStatus.Done), false),
            Triple("alma-native-desktop-rewrite", pane("/Users/me/.cache/alma-native-desktop-mygo-rewrite", "把设置页面和 Electron 版本逐项对齐", AgentStatus.Idle), false),
            Triple("alma", pane("/Users/me/workspace/projects/alma", "Closed one", AgentStatus.Unknown), true),
        )
        val heights = IntArray(cards.size)
        rule.setContent {
            CompositionLocalProvider(LocalDark provides dark, LocalApp provides app) { ProvideGlass {
                Column(
                    Modifier.fillMaxSize().background(Theme.Personal.page).statusBarsPadding().padding(16.dp),
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    cards.forEachIndexed { i, (workspace, pane, gone) ->
                        Box(Modifier.onSizeChanged { heights[i] = it.height }) {
                            HerdrCardFace(HerdrChatMade("p$i", "claude", workspace, reused = false), pane, gone)
                        }
                    }
                }
            } }
        }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("herdr-card-compact-$scheme")
        }
        val density = InstrumentationRegistry.getInstrumentation().targetContext.resources.displayMetrics.density
        val dp = heights.map { it / density }
        assertTrue("heights $dp", dp.all { it in 51f..57f })
    }
}
