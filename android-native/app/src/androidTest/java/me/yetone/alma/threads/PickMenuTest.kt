package me.yetone.alma.threads

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import me.yetone.alma.app.AppModel
import me.yetone.alma.app.LocalApp
import me.yetone.alma.chat.ChatThread
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.networking.HttpResponse
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.JsonValue
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.time.Instant
import java.util.concurrent.CopyOnWriteArrayList

/** A picked chat's long-press menu acts on every picked chat, as the bar at
 *  the foot of the list does. */
@RunWith(AndroidJUnit4::class)
class PickMenuTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val now = Instant.now()
    private val asked = CopyOnWriteArrayList<String>()

    private inner class Mac : Backend {
        override val displayName = "test"
        override val isEncrypted = false
        override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?): HttpResponse {
            asked += "$method $path"
            return HttpResponse(200, emptyMap(), "{}".toByteArray())
        }
        override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?) = throw IllegalStateException("offline")
        override suspend fun socket(path: String): BackendSocket = throw IllegalStateException("offline")
        override suspend fun shutdown() {}
    }

    private fun chat(i: Int) = ChatThread.from(JsonValue.of(
        "id" to "t$i", "title" to "Chat $i",
        "createdAt" to now.minusSeconds(90_000).toString(), "updatedAt" to now.minusSeconds((i + 1) * 60L).toString(),
        "metadata" to emptyMap<String, Any?>(),
    ))!!

    private fun shown(text: String) = rule.onAllNodesWithText(text).fetchSemanticsNodes().isNotEmpty()

    private fun open(): AppModel {
        Defaults.set("home.personal", "false")
        Defaults.set("threads.layout", "recents")
        val app = AppModel()
        app.useBackendForTesting(Mac())
        app.devSeedThreads((0 until 9).map(::chat), emptyList())
        rule.setContent { CompositionLocalProvider(LocalApp provides app) { ProvideGlass { ThreadsView(app) } } }
        rule.waitUntil(8_000) { shown("Chat 2") }
        return app
    }

    private fun choose(row: Int, item: String) {
        rule.onAllNodesWithText("Chat $row").onLast().performTouchInput { longClick(durationMillis = 1_000) }
        rule.waitUntil(3_000) { shown(item) }
        rule.waitForIdle()
        rule.onAllNodesWithText(item).onLast().performClick()
        // Every menu here ends in Delete: until it has left, it takes the next touch.
        rule.waitUntil(5_000) { !shown("Delete") }
        rule.waitForIdle()
    }

    private fun pick(a: Int, b: Int) {
        choose(a, "Select")
        rule.onAllNodesWithText("Chat $b").onLast().performClick()
        rule.waitUntil(3_000) { shown("2 selected") }
    }

    /** Once [ids] are off the list: is Undo on offer, and which are deleted already. */
    private fun left(vararg ids: Int): Pair<Boolean, Int> {
        rule.waitUntil(3_000) { ids.none { shown("Chat $it") } }
        Thread.sleep(500)
        return shown("Undo") to ids.count { "DELETE /api/threads/t$it" in asked }
    }

    @After fun clean() {
        Defaults.remove("home.personal")
        Defaults.remove("threads.layout")
    }

    @Test fun deletesAsTheBarDoes() {
        open()
        pick(2, 3)
        rule.onAllNodesWithContentDescription("Delete").onLast().performClick()
        val bar = left(2, 3)
        pick(4, 5)
        choose(5, "Delete")
        assertEquals(bar, left(4, 5))
        rule.waitUntil(8_000) { (2..5).all { "DELETE /api/threads/t$it" in asked } }
        assertTrue(shown("Chat 6"))
    }

    @Test fun archivesEveryPickedChat() {
        val app = open()
        pick(2, 3)
        choose(3, "Archive")
        rule.waitUntil(3_000) { !shown("Chat 2") && !shown("Chat 3") }
        assertEquals(setOf("t2", "t3"), app.threads.filter { it.isArchived }.map { it.id }.toSet())
        assertTrue(asked.none { it.startsWith("DELETE") })
    }

    @Test fun favoritesEveryPickedChat() {
        val app = open()
        pick(2, 3)
        choose(3, "Favorite")
        rule.waitUntil(3_000) { app.threads.filter { app.isFavorited(it) }.map { it.id }.toSet() == setOf("t2", "t3") }
    }
}
