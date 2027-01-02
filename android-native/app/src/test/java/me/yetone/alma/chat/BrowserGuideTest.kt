package me.yetone.alma.chat

import kotlinx.coroutines.runBlocking
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.networking.HttpResponse
import me.yetone.alma.relay.RelayResponseHead
import me.yetone.alma.relay.TunnelBody
import me.yetone.alma.support.DefaultsKeyValue
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.KeyValue
import me.yetone.alma.support.L10n
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import java.io.File

/** The rules are the desktop's (desktop-native/internal/app/browser_guide_test.go) and iOS's (AlmaTests/BrowserGuideTests.swift). */
class BrowserGuideTest {
    private class MemoryStore : KeyValue {
        val m = HashMap<String, String?>()
        override fun get(key: String) = m[key]
        override fun set(key: String, value: String?) { m[key] = value }
        override fun contains(key: String) = key in m
    }

    @Before fun setUp() { BrowserGuide.Closed.store = MemoryStore() }
    @After fun tearDown() { BrowserGuide.Closed.store = DefaultsKeyValue }

    private var calls = 0
    private fun message(id: String, role: String, vararg parts: Map<String, Any>) = ChatMessage.from(JsonValue.of(
        "id" to id, "threadId" to "t", "createdAt" to "2026-12-25T10:00:00Z", "message" to mapOf("role" to role, "parts" to parts.toList()),
    ))!!

    private fun call(command: String, output: Any? = null, error: String? = null, name: String = "Bash"): Map<String, Any> = buildMap {
        put("type", "tool-$name"); put("toolCallId", "c${calls++}")
        put("state", if (error == null) "output-available" else "output-error")
        put("input", mapOf("command" to command))
        if (output != null) put("output", output)
        if (error != null) put("errorText", error)
    }

    private val text = mapOf("type" to "text", "text" to "I need your browser.")
    private val install = "EXTENSION_NOT_INSTALLED: not in a browser yet.\nThe chat shows how."

    private fun want(vararg parts: Map<String, Any>) =
        BrowserGuide.want(listOf(message("u", "user", text), message("a", "assistant", *parts, text)))?.need

    @Test fun aTurnThatStoppedOnTheExtension() {
        assertEquals(BrowserGuide.Need.Install, want(call("alma browser open x", mapOf("stdout" to "", "stderr" to install, "exitCode" to 1))))
        assertEquals(BrowserGuide.Need.Away, want(call("alma browser tabs", "Exit code 1\nEXTENSION_AWAY: its browser isn't open.")))
        assertEquals(BrowserGuide.Need.Outdated, want(call("alma browser tabs", error = "EXTENSION_OUTDATED: an old one.")))
        assertEquals(BrowserGuide.Need.Install, want(call("alma browser tabs", listOf(mapOf("type" to "content", "content" to mapOf("type" to "text", "text" to install))))))
        assertEquals(BrowserGuide.Need.Install, want(call("", error = "Chrome extension is not connected", name = "ChromeRelayListTabs")))
        assertEquals("a", BrowserGuide.want(listOf(message("a", "assistant", call("alma browser tabs", install))))?.messageId)
    }

    @Test fun aTurnThatDidNot() {
        val stopped = call("alma browser tabs", install)
        assertNull("it got through after all", want(stopped, call("alma browser tabs", "1 tab")))
        assertNull("the chat went on", BrowserGuide.want(listOf(message("a", "assistant", stopped), message("u", "user", text))))
        assertNull("another command printed it", want(call("cat bin/alma", install)))
        assertNull("in the middle of a line", want(call("alma browser read", "the page says EXTENSION_AWAY: nothing")))
        assertNull("still running", want(call("alma browser tabs")))
        assertNull(want())
        assertNull(BrowserGuide.want(emptyList()))
    }

    @Test fun howThingsStandNow() {
        val s = BrowserExtensionStatus()
        fun now(need: BrowserGuide.Need, status: BrowserExtensionStatus?, again: Boolean = false) = BrowserGuide.now(need, status, again)
        assertEquals(BrowserGuide.Need.Install, now(BrowserGuide.Need.Install, null))
        assertEquals(BrowserGuide.Need.Away, now(BrowserGuide.Need.Away, null))
        assertEquals(BrowserGuide.Need.Install, now(BrowserGuide.Need.Away, s))
        assertEquals(BrowserGuide.Need.Away, now(BrowserGuide.Need.Install, s.copy(seen = true)))
        assertEquals(BrowserGuide.Need.Install, now(BrowserGuide.Need.Install, s.copy(seen = true), again = true))
        assertEquals(BrowserGuide.Need.Ready, now(BrowserGuide.Need.Install, s.copy(connected = true), again = true))
        assertEquals(BrowserGuide.Need.Outdated, now(BrowserGuide.Need.Install, s.copy(connected = true, outdated = true)))
    }

    @Test fun statusAndNames() {
        assertEquals(
            BrowserExtensionStatus(connected = true, desktop = true, browser = "Chrome"),
            BrowserExtensionStatus.from(JsonValue.of("connected" to true, "browser" to "Google Chrome", "desktop" to true)),
        )
        assertEquals("Edge", BrowserGuide.shortName("Microsoft Edge"))
        assertEquals("Arc", BrowserGuide.shortName("Arc"))
        // A server from before the phone's guide says nothing of the desktop.
        assertFalse(BrowserExtensionStatus.from(JsonValue.of("connected" to false, "attachedTabs" to 0)).desktop)
    }

    // The card's state

    /** A computer that keeps what it was asked and answers from a script. */
    private class Computer(
        var status: Map<String, Any> = mapOf("connected" to false, "desktop" to true),
        val look: Map<String, Any> = mapOf("success" to true, "browsers" to listOf(mapOf("id" to "chrome", "name" to "Chrome"), mapOf("id" to "edge", "name" to "Edge"))),
        val press: Map<String, Any> = mapOf("success" to true),
    ) : Backend {
        val asked = mutableListOf<String>()
        override val displayName = "Test"
        override val isEncrypted = true
        override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?): HttpResponse {
            var json = status
            if (path == "/api/chrome-relay/guide") {
                val b = JsonValue.parse(body!!.decodeToString())
                val action = b?.get("action")?.string.orEmpty()
                asked += listOfNotNull(action, b?.get("browser")?.string).joinToString(" ")
                json = if (action == "look") look else press
            }
            return HttpResponse(200, mapOf("content-type" to "application/json"), JsonValue.wrap(json).encoded())
        }
        override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?): Pair<RelayResponseHead, TunnelBody> = throw UnsupportedOperationException()
        override suspend fun socket(path: String): BackendSocket = throw UnsupportedOperationException()
        override suspend fun shutdown() {}
    }

    private fun guide(c: Computer, need: BrowserGuide.Need = BrowserGuide.Need.Install): BrowserGuideModel {
        val api = AlmaApi(c)
        return BrowserGuideModel(BrowserGuide.Want(need, "m1")) { api }
    }

    @Test fun theButtonsArePressedOnTheComputer() = runBlocking {
        val c = Computer()
        val g = guide(c)
        assertFalse(g.settled)
        g.refresh()
        g.refresh()
        assertTrue(g.settled)
        assertTrue(g.canHelp)
        assertEquals("Chrome", g.browserName)
        assertEquals("the browsers are asked for once", listOf("look"), c.asked)
        g.pick("edge")
        assertTrue(g.openExtensions())
        assertTrue(g.opened)
        assertEquals("extensions edge", c.asked.last())
        g.pick("chrome")
        assertFalse("another browser's page isn't open", g.opened)
        assertFalse("a computer that says nothing of the store has the steps by hand", g.viaStore)
        assertEquals(null, g.otherWay)

        c.status = mapOf("connected" to true, "desktop" to true, "browser" to "Microsoft Edge")
        g.refresh()
        assertEquals(BrowserGuide.Need.Ready, g.state)
        assertEquals("Edge", g.browserName)
        assertEquals(1, g.connectedHere)

        // Opened again with the extension there all along: nothing just happened.
        val later = guide(c)
        later.refresh()
        assertEquals(BrowserGuide.Need.Ready, later.state)
        assertEquals(0, later.connectedHere)
    }

    @Test fun theStoreAndByHand() = runBlocking {
        val c = Computer(look = mapOf("success" to true, "store" to true, "browsers" to listOf(mapOf("id" to "chrome", "name" to "Chrome"), mapOf("id" to "edge", "name" to "Edge"))))
        val g = guide(c)
        g.refresh()
        assertTrue(g.viaStore)
        assertEquals(BrowserGuideModel.Way.ByHand, g.otherWay)
        g.pick("edge")
        assertTrue(g.openStore())
        assertTrue(g.opened)
        assertEquals("store edge", c.asked.last())

        g.turn(BrowserGuideModel.Way.ByHand)
        assertFalse(g.viaStore)
        assertFalse("the other way's page isn't open", g.opened)
        assertEquals(BrowserGuideModel.Way.Store, g.otherWay)
        assertEquals("the browser picked stays", "Edge", g.browserName)
        assertTrue(g.openExtensions())
        assertEquals("extensions edge", c.asked.last())

        g.turn(BrowserGuideModel.Way.Store)
        assertTrue(g.viaStore)
        g.close()
        assertEquals("what an earlier press left there goes too", "close", c.asked.last())
    }

    @Test fun awayOpensTheBrowserItWasIn() = runBlocking {
        val c = Computer(status = mapOf("connected" to false, "seen" to true, "desktop" to true, "browser" to "Microsoft Edge"))
        val g = guide(c, BrowserGuide.Need.Away)
        g.refresh()
        assertEquals(BrowserGuide.Need.Away, g.state)
        g.openBrowser()
        assertEquals("browser edge", c.asked.last())
        g.addAgain()
        assertEquals(BrowserGuide.Need.Install, g.state)
    }

    @Test fun aPressThatFailsSaysWhy() = runBlocking {
        val g = guide(Computer(press = mapOf("success" to false, "code" to "busy", "error" to "Try again.")))
        g.refresh()
        assertFalse(g.openExtensions())
        assertFalse(g.opened)
        assertEquals("Try again.", g.failure)
        assertFalse(g.pressing)
    }

    @Test fun computersThatCannotHelp() = runBlocking {
        // An Alma from before the phone's guide: no `desktop`, and never asked.
        val old = Computer(status = mapOf("connected" to false, "attachedTabs" to 0))
        val g = guide(old)
        g.refresh()
        assertTrue(g.settled)
        assertFalse(g.canHelp)
        assertEquals(emptyList<String>(), old.asked)

        val f = guide(Computer(look = mapOf("success" to false, "code" to "elsewhere", "error" to "Alma is on another computer")))
        f.refresh()
        assertFalse(f.canHelp)

        val n = guide(Computer(look = mapOf("success" to false, "code" to "no_browser", "error" to "none")))
        n.refresh()
        assertTrue(n.canHelp)
        assertTrue(n.noBrowser)
    }

    @Test fun notNowStays() = runBlocking {
        val c = Computer()
        val g = guide(c)
        g.refresh()
        g.openExtensions()
        g.close()
        assertTrue("m1" in BrowserGuide.Closed.ids)
        assertEquals("the folder on the computer goes too", "close", c.asked.last())
    }

    @Test fun theWordsAreInChinese() {
        val t = L10n.Table().apply { load(File("src/main/assets/l10n/zh-Hans.strings").readText()) }
        for ((en, zh) in mapOf(
            "Let Alma use your browser" to "让 Alma 用你的浏览器",
            "Open" to "打开",
            "Open in Chrome" to "在 Chrome 中打开",
            "Copy and Open Edge" to "复制并打开 Edge",
            "Add to Chrome" to "添加到 Chrome",
            "Add by Hand" to "手动添加",
            "Paste edge://extensions into the address bar" to "把 edge://extensions 粘贴到地址栏",
            "Open Chrome to go on" to "打开 Chrome 就能继续",
            "Connected to Chrome" to "已连接 Chrome",
            "Get Chrome on your computer, or another browser built on it" to "先在电脑上装一个 Chrome 或同内核的浏览器",
            "Waiting for the extension…" to "正在等待扩展连接…",
            "The browser extension is connected now. Please go on." to "浏览器扩展已经连上了，请继续。",
        )) assertEquals(zh, t.lookup(en))
    }
}
