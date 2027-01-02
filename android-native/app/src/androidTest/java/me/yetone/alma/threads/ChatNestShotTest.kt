package me.yetone.alma.threads

import android.graphics.Bitmap
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.toPixelMap
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import me.yetone.alma.app.AppModel
import me.yetone.alma.app.LocalApp
import me.yetone.alma.chat.ChatThread
import me.yetone.alma.chat.Workspace
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.time.Instant

/** Chats under chats in the list: the lines at their left, in each layout,
 *  light and dark, left to right and the other way. */
@RunWith(AndroidJUnit4::class)
class ChatNestShotTest {
    @get:Rule val rule = createComposeRule()

    private val now = Instant.now()
    private fun t(id: String, title: String, minutesAgo: Long, lead: String? = null, group: String? = null) = ChatThread.from(JsonValue.of(
        "id" to id, "title" to title, "workspaceId" to "w1",
        "createdAt" to now.minusSeconds(minutesAgo * 60 + 3600).toString(), "updatedAt" to now.minusSeconds(minutesAgo * 60).toString(),
        "metadata" to buildMap<String, Any?> {
            put("gtdStatus", "in_progress")
            if (lead != null) put("leadParentId", lead)
            if (group != null) put("threadGroup", mapOf("id" to group, "name" to group))
        },
    ))!!

    private val threads = listOf(
        t("c1", "Plan the spring release", 1),
        t("c2", "Engineer: the archive on CI", 2, "c1"),
        t("c3", "Smoke test", 3, "c2"),
        t("c4", "Flaky UI tests on the Mac mini", 4, "c2"),
        t("c5", "Writer: notes for the release", 5, "c1"),
        t("c6", "Landing page hero copy", 6),
        t("c7", "Reviewer: read it once more", 7, "c6"),
        t("c8", "Weekend trip to Hakone", 8),
        t("g1", "Trains and passes", 9, group = "Travel"),
        t("g2", "Compare the two lines", 10, "g1", "Travel"),
        t("g3", "Hotels near the lake", 11, "g1", "Travel"),
        t("g4", "Tax receipts for October", 12, group = "Travel"),
    )

    private val dir: File get() = InstrumentationRegistry.getInstrumentation().targetContext.getExternalFilesDir("nest-shots")!!

    private fun save(name: String) {
        rule.mainClock.advanceTimeBy(1_000)
        rule.waitForIdle()
        Thread.sleep(600)
        val bmp = InstrumentationRegistry.getInstrumentation().uiAutomation.takeScreenshot()
        File(dir, "$name.png").outputStream().use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test fun linesInTheList() {
        Defaults.set("home.personal", "false")
        Defaults.setStringList("threads.collapsedProjects", emptyList())
        val app = AppModel()
        app.devSeedThreads(threads, listOf(Workspace("w1", "alma", "/Users/me/alma", false, false, false, null, 4)))
        var dark by mutableStateOf(false)
        var rtl by mutableStateOf(false)
        var round by mutableIntStateOf(0)
        var open by mutableStateOf<String?>(null)
        rule.setContent {
            CompositionLocalProvider(LocalDark provides dark, LocalApp provides app, LocalLayoutDirection provides if (rtl) LayoutDirection.Rtl else LayoutDirection.Ltr, LocalSidebarSelection provides open) {
                ProvideGlass { key(round) { ThreadsView(app) } }
            }
        }
        for ((layout, scheme, mirrored) in listOf(
            Triple("recents", "light", false), Triple("recents", "dark", false), Triple("projects", "dark", false),
            Triple("gtd", "light", false), Triple("smart", "dark", false), Triple("recents", "dark", true),
        )) {
            Defaults.set("threads.layout", layout)
            dark = scheme == "dark"
            rtl = mirrored
            round++
            save("nest-$layout-$scheme${if (mirrored) "-rtl" else ""}")
            if (layout == "recents") unbroken(mirrored)
        }
        // A tablet's list beside the open chat: its capsule over the line.
        rtl = false
        for (scheme in listOf("light", "dark")) {
            open = "c2"
            dark = scheme == "dark"
            round++
            save("nest-open-$scheme")
            unbroken(false)
        }
        // In select mode the line drops from the checks.
        open = null
        rule.onNodeWithText("Weekend trip to Hakone", useUnmergedTree = true).performTouchInput { longClick() }
        rule.mainClock.advanceTimeBy(1_000)
        rule.onNodeWithText("Select").performClick()
        save("nest-select-dark")
    }

    /** One column of pixels, from the first chat's foot to its last one's
     *  branch: the line's ink in every one of them. */
    private fun unbroken(rtl: Boolean) {
        val first = rule.onNodeWithText("Plan the spring release", useUnmergedTree = true).getBoundsInRoot()
        val last = rule.onNodeWithText("Writer: notes for the release", useUnmergedTree = true).getBoundsInRoot()
        val px = rule.onRoot().captureToImage().toPixelMap()
        with(rule.density) {
            val x = (if (rtl) first.right - ChatNestMetrics.trunk else first.left + ChatNestMetrics.trunk).roundToPx().let { if (rtl) it - 1 else it }
            val page = px[(if (rtl) first.right + 6.dp else first.left - 6.dp).roundToPx(), first.bottom.roundToPx()]
            val from = (first.bottom + 6.dp).roundToPx()
            val to = ((last.top + last.bottom) / 2 - 8.dp).roundToPx()
            val bare = (from..to).filter { px[x, it] == page }
            assertTrue("${bare.size} of ${to - from} rows have no line: ${bare.take(5)}", bare.isEmpty() && to > from)
        }
    }
}
