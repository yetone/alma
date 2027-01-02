package me.yetone.alma.lead

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import me.yetone.alma.app.AppModel
import me.yetone.alma.app.LocalApp
import me.yetone.alma.design.LocalDark
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.design.Theme
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.networking.HttpResponse
import me.yetone.alma.networking.LeadApi
import me.yetone.alma.networking.LeadJson
import me.yetone.alma.networking.LeadLinksReply
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

/** The Lead strip, panel and banners from a fixture, and the Hand off
 *  dialog over a computer that offers three agents and two computers;
 *  light and dark. */
@RunWith(AndroidJUnit4::class)
class LeadShotTest {
    @get:Rule val rule = createComposeRule()

    private val dir: File
        get() = InstrumentationRegistry.getInstrumentation().targetContext.getExternalFilesDir("lead-shots")!!

    private fun save(name: String) {
        rule.mainClock.advanceTimeBy(1_000)
        rule.waitForIdle()
        Thread.sleep(900)
        val bmp = InstrumentationRegistry.getInstrumentation().uiAutomation.takeScreenshot()
        File(dir, "$name.png").outputStream().use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private object Computer : Backend {
        /** The thread's row now, and the last answer sent. */
        var asking = "{}"
        var answered = ""
        /** The linked conversations Hand off offers. */
        var back = "[]"
        override val displayName = "test"
        override val isEncrypted = false
        override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?): HttpResponse {
            val json = when {
                path.startsWith("/api/lead/targets") -> """
                    {"agents":[{"id":"alma","label":"Alma","installed":true},{"id":"claude","label":"Claude Code","installed":true},
                      {"id":"codex","label":"Codex","installed":true},{"id":"pi","label":"pi","installed":false},{"id":"agy","label":"agy","installed":false}],
                     "computers":[{"id":"a1b2c3d4e5f60718","label":"MacBook Pro","state":"online"},{"id":"ffff000011112222","label":"Mac mini","state":"online"}],
                     "cwd":"/Users/me/src/site","projectId":null,"defaultAgent":"claude","back":$back}
                """
                path.startsWith("/api/lead/detail") -> """{"child":$asking,"says":${JsonValue.Str(SAYS).text},"pr":${JsonValue.parse(asking)?.get("pr")?.text ?: PR}}"""
                path == "/api/lead/answer" -> {
                    answered = String(body!!)
                    """{"ref":"$P9","n":2,"agent":"claude","kind":"herdr","computer":{"id":"ffff000011112222","label":"Mac mini"},"title":"Redirects for old docs URLs",
                        "origin":"spawn","state":"working","updatedAt":${System.currentTimeMillis()},"archived":false,"open":{"pane":"p9"}}""".also { asking = it }
                }
                else -> return HttpResponse(404, emptyMap(), "{}".toByteArray())
            }
            return HttpResponse(200, mapOf("content-type" to "application/json"), json.toByteArray())
        }
        override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?) = throw IllegalStateException("offline")
        override suspend fun socket(path: String): BackendSocket = throw IllegalStateException("offline")
        override suspend fun shutdown() {}
    }

    @Test fun stripPanelBanners() {
        val now = System.currentTimeMillis()
        val reply = LeadJson.links(JsonValue.parse(leadFixture(now))) as LeadLinksReply.Full
        val model = LeadLinksModel("alma:t1")
        model.apply(reply.links)
        val app = AppModel()
        var dark by mutableStateOf(false)
        rule.mainClock.autoAdvance = false
        rule.setContent {
            CompositionLocalProvider(LocalDark provides dark, LocalApp provides app) {
                ProvideGlass {
                    Column(Modifier.fillMaxSize().background(Theme.Surface.background).statusBarsPadding()) {
                        Spacer(Modifier.height(8.dp))
                        LeadBanners(model.links, {})
                        Box(Modifier.padding(horizontal = 16.dp, vertical = 12.dp)) { LeadStrip(model.links!!) {} }
                        LeadPanel(model, LeadApi(Computer), modeSwitch = true, onOpen = {}, Modifier.fillMaxWidth().weight(1f))
                    }
                }
            }
        }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("lead-panel-$scheme")
        }
    }

    private fun row(ask: String) = """{"ref":"$P9","n":2,"agent":"claude","kind":"herdr","computer":{"id":"ffff000011112222","label":"Mac mini"},
        "title":"Redirects for old docs URLs","origin":"spawn","state":"needs_you","updatedAt":${System.currentTimeMillis() - 180_000},"archived":false,
        "open":{"pane":"p9","computer":{"id":"ffff000011112222","label":"Mac mini"}},"ask":$ask}"""

    private fun showPanel(model: LeadLinksModel, dark: () -> Boolean) {
        val app = AppModel()
        rule.setContent {
            CompositionLocalProvider(LocalDark provides dark(), LocalApp provides app) {
                ProvideGlass {
                    Column(Modifier.fillMaxSize().background(Theme.Surface.background).statusBarsPadding()) {
                        LeadPanel(model, LeadApi(Computer), modeSwitch = true, onOpen = {}, Modifier.fillMaxWidth().weight(1f))
                    }
                }
            }
        }
    }

    private fun links(ask: String): LeadLinksModel {
        Computer.asking = row(ask)
        val reply = LeadJson.links(JsonValue.parse(leadFixture(System.currentTimeMillis()))) as LeadLinksReply.Full
        return LeadLinksModel("alma:t1").also {
            it.apply(reply.links)
            it.take(LeadJson.child(JsonValue.parse(Computer.asking))!!)
        }
    }

    /** The card says what the thread asks; a tap opens the thread in the
     *  panel, and an option there answers it. */
    @Test fun threadAnswered() {
        val model = links(QUESTION)
        var dark by mutableStateOf(false)
        showPanel(model) { dark }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("lead-list-ask-$scheme")
        }
        rule.onNodeWithText("Where should /docs/v1/* go?").performClick()
        rule.waitUntil(10_000) { rule.onAllNodes(hasTestTag("leadPR")).fetchSemanticsNodes().isNotEmpty() }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("lead-thread-question-$scheme")
        }
        rule.onNodeWithText("The docs home").performClick()
        rule.waitUntil(10_000) { rule.onAllNodes(hasTestTag("leadAsk")).fetchSemanticsNodes().isEmpty() }
        save("lead-thread-answered")
        val sent = JsonValue.parse(Computer.answered)
        assertEquals(JsonValue.parse("""{"lead":"alma:t1","child":"$P9","ask":"q1","answers":[{"selected":[2]}]}"""), sent)
    }

    @Test fun threadOwnWords() {
        val model = links(MULTI)
        var dark by mutableStateOf(false)
        showPanel(model) { dark }
        rule.onNodeWithText("Redirects for old docs URLs").performClick()
        rule.waitUntil(10_000) { rule.onAllNodes(hasTestTag("leadAsk")).fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithTag("leadAskSubmit").assertIsNotEnabled()
        rule.onAllNodes(hasTestTag("leadAskOwn"))[0].performTextInput("A page of its own")
        rule.onNodeWithText("German").performClick()
        save("lead-thread-multi-light")
        rule.onNodeWithTag("leadAskSubmit").performClick()
        rule.waitUntil(10_000) { rule.onAllNodes(hasTestTag("leadAsk")).fetchSemanticsNodes().isEmpty() }
        assertEquals(
            JsonValue.parse("""{"lead":"alma:t1","child":"$P9","ask":"m1","answers":[{"selected":[],"text":"A page of its own"},{"selected":[1,2]}]}"""),
            JsonValue.parse(Computer.answered),
        )
    }

    @Test fun threadApproval() {
        val model = links(APPROVAL)
        var dark by mutableStateOf(false)
        showPanel(model) { dark }
        rule.onNodeWithText("Redirects for old docs URLs").performClick()
        rule.waitUntil(10_000) { rule.onAllNodes(hasTestTag("leadPR")).fetchSemanticsNodes().isNotEmpty() }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("lead-thread-approval-$scheme")
        }
    }

    /** Threads at rest say where their pull requests stand, and one whose CI
     *  still fails waits on the person. */
    @Test fun pullRequests() {
        val reply = LeadJson.links(JsonValue.parse(pullsFixture(System.currentTimeMillis()))) as LeadLinksReply.Full
        val model = LeadLinksModel("alma:t1").also { it.apply(reply.links) }
        Computer.asking = JsonValue.parse(pullsFixture(System.currentTimeMillis()))!!["children"]!!.array!![0].text
        val app = AppModel()
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalDark provides dark, LocalApp provides app) {
                ProvideGlass {
                    Column(Modifier.fillMaxSize().background(Theme.Surface.background).statusBarsPadding()) {
                        Box(Modifier.padding(horizontal = 16.dp, vertical = 12.dp)) { LeadStrip(model.links!!) {} }
                        LeadPanel(model, LeadApi(Computer), modeSwitch = true, onOpen = {}, Modifier.fillMaxWidth().weight(1f))
                    }
                }
            }
        }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("lead-pulls-$scheme")
        }
        rule.onNodeWithText("Fix the flaky upload test").performClick()
        rule.waitUntil(10_000) { rule.onAllNodes(hasTestTag("leadPR")).fetchSemanticsNodes().isNotEmpty() }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("lead-pull-thread-$scheme")
        }
    }

    @Test fun handOff() {
        val app = AppModel()
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalDark provides dark, LocalApp provides app) {
                ProvideGlass {
                    Box(Modifier.fillMaxSize().background(Theme.Surface.background))
                    HandOffSheet(Computer, "herdr:p1", onDismiss = {}, onDone = {})
                }
            }
        }
        rule.waitUntil(10_000) { rule.onAllNodes(hasText("Claude Code")).fetchSemanticsNodes().isNotEmpty() }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("lead-handoff-$scheme")
        }
    }

    /** A conversation handed off before: it can go back to the other one. */
    @Test fun handBack() {
        Computer.back = """[{"ref":"herdr:p6","agent":"claude","kind":"herdr","computer":null,"title":"Fix the upload test","at":2,"open":{"pane":"p6"}},
            {"ref":"herdr:ffff000011112222/p2","agent":"codex","kind":"herdr","computer":{"id":"ffff000011112222","label":"Mac mini"},
             "title":"Measure how long the first picture takes on a slow line","at":1,"open":{"pane":"p2"}}]"""
        val app = AppModel()
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalDark provides dark, LocalApp provides app) {
                ProvideGlass {
                    Box(Modifier.fillMaxSize().background(Theme.Surface.background))
                    HandOffSheet(Computer, "herdr:p1", onDismiss = {}, onDone = {})
                }
            }
        }
        rule.waitUntil(10_000) { rule.onAllNodes(hasText("Fix the upload test")).fetchSemanticsNodes().isNotEmpty() }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("lead-handback-new-$scheme")
        }
        rule.onNodeWithText("Fix the upload test").performClick()
        rule.waitUntil(10_000) { rule.onAllNodes(hasText("Claude Code")).fetchSemanticsNodes().isEmpty() }
        for (scheme in listOf("light", "dark")) {
            dark = scheme == "dark"
            save("lead-handback-$scheme")
        }
        Computer.back = "[]"
    }
}

private const val P9 = "herdr:ffff000011112222/p9"

private const val SAYS = "The old site has 140 pages under `/docs/v1`. 122 have a page with the same slug in the new docs; the other 18 were merged.\n\n" +
    "- Redirects for the 122 are written and tested.\n- The 18 need a target, and there is no page that covers all of them.\n\nChecked with `make test-redirects`: 122 of 122 answer 301."

private const val PR = """{"number":412,"url":"https://github.com/acme/site/pull/412","title":"Redirect the old docs","state":"OPEN","draft":false,"branch":"docs-redirects","base":"main","checks":"pending"}"""

private const val QUESTION = """{"id":"q1","source":"question","title":"","detail":"","code":"","questions":[
  {"header":"Target","question":"Where should /docs/v1/* go?","multi":false,"custom":true,"options":[
    {"label":"The matching page (Recommended)","description":"Needs a map of 140 pages; 18 have no match and go to the docs home."},
    {"label":"The docs home","description":"One rule. Old deep links lose their place."}]}]}"""

private const val MULTI = """{"id":"m1","source":"question","title":"","detail":"","code":"","questions":[
  {"header":"","question":"Where do the 18 merged pages go?","multi":false,"custom":true,"options":[{"label":"The docs home","description":""},{"label":"The changelog","description":""}]},
  {"header":"","question":"Which languages?","multi":true,"custom":false,"options":[{"label":"English","description":"","checked":true},{"label":"German","description":""}]}]}"""

private const val APPROVAL = """{"id":"a1","source":"approval","title":"Allow Bash Command?","detail":"Publishes the redirect rules to the staging site.","code":"wrangler deploy --env staging --config infra/redirects.toml","danger":false,"questions":[
  {"header":"","question":"","multi":false,"custom":false,"options":[
    {"label":"Allow","description":"","kind":"allow_once"},{"label":"Allow in This Chat","description":"","kind":"allow_always"},{"label":"Deny","description":"","kind":"deny"}]}]}"""

private fun pullsFixture(now: Long): String {
    fun child(n: Int, agent: String, title: String, state: String, phase: String?, ago: Int, number: Int?, checks: String?, reply: String): String {
        val pr = number?.let {
            """{"number":$it,"url":"https://github.com/acme/alma/pull/$it","title":"$title","state":"${if (phase == "settled") "MERGED" else "OPEN"}","draft":false,"checks":${checks?.let { c -> "\"$c\"" }}}"""
        }
        return """{"ref":"herdr:p$n","n":$n,"agent":"$agent","kind":"herdr","computer":null,"title":"$title","origin":"spawn","state":"$state",
            "phase":${phase?.let { "\"$it\"" }},"pr":$pr,"lastReply":"$reply","updatedAt":${now - ago * 1000L},"archived":false,"open":{"pane":"p$n"}}"""
    }
    val children = listOf(
        child(1, "claude", "Fix the flaky upload test", "done", "ci_failed", 120, 412, "failure", "It passes alone but fails in the full suite."),
        child(2, "codex", "Port the ledger tests to Go", "done", "review", 600, 414, "success", "All 42 ledger tests pass in Go."),
        child(3, "claude", "Dark mode for the docs", "idle", "review", 1500, 415, "pending", "The docs follow the system's theme now."),
        child(4, "pi", "Bump the dependencies", "done", "merging", 2400, 416, "success", "Set to merge once the last check passes."),
        child(5, "claude", "Changelog screenshots", "done", null, 3000, null, null, "The six screenshots are in docs/shots."),
        child(6, "codex", "Drop the old importer", "done", "settled", 7200, 409, "success", "Merged; nothing uses it any more."),
    )
    return """{"etag":"p1","ref":"alma:t1","lead":{"ref":"alma:t1","title":"Close the release","goal":"Get the open work for the next release merged.","active":true,
        "createdAt":${now - 9_000_000},"open":{"threadId":"t1"}},"children":[${children.joinToString(",")}],"ledBy":null,"handoffFrom":null,"handoffTo":[]}"""
}

internal fun leadFixture(now: Long): String = """
{"etag":"e7","ref":"alma:t1",
 "lead":{"ref":"alma:t1","title":"Ship the v2 site","goal":"Move the marketing site to the new design, with pricing and docs, and keep the old links working.","active":true,"createdAt":${now - 3_600_000},"open":{"threadId":"t1"}},
 "children":[
   {"ref":"alma:t2","n":1,"agent":"alma","kind":"alma","computer":null,"title":"Pricing page copy","origin":"spawn","state":"working",
    "lastReply":"Drafting the three tiers. The Team tier needs a seat count; I used 5 for now.","updatedAt":${now - 60_000},"archived":false,"open":{"threadId":"t2"}},
   {"ref":"herdr:ffff000011112222/p9","n":2,"agent":"claude","kind":"herdr","computer":{"id":"ffff000011112222","label":"Mac mini"},
    "title":"Redirects for old docs URLs","origin":"spawn","state":"needs_you","lastReply":"Should /docs/v1/* go to the new docs home, or to the matching page where one exists? The second needs a map of 140 pages.",
    "updatedAt":${now - 180_000},"archived":false,"open":{"pane":"p9","computer":{"id":"ffff000011112222","label":"Mac mini"}}},
   {"ref":"herdr:p4","n":3,"agent":"codex","kind":"herdr","computer":null,"title":"Port the header to the new tokens","origin":"spawn","state":"done",
    "lastReply":"Done. The header uses the new tokens; the old CSS variables are gone and the visual diff is clean.","updatedAt":${now - 1_500_000},"archived":false,"open":{"pane":"p4"}},
   {"ref":"herdr:p5","n":4,"agent":"pi","kind":"herdr","computer":null,"title":"Lighthouse pass","origin":"attach","state":"starting",
    "lastReply":null,"updatedAt":${now - 5_000},"archived":false,"open":{"pane":"p5"}},
   {"ref":"herdr:p3","n":5,"agent":"claude","kind":"herdr","computer":null,"title":"Old spike","origin":"spawn","state":"stopped",
    "lastReply":"Stopped.","updatedAt":${now - 86_400_000},"archived":true,"open":{"pane":"p3"}}
 ],
 "ledBy":null,
 "handoffFrom":{"ref":"herdr:p0","agent":"claude","kind":"herdr","computer":null,"title":"Site redesign notes","at":${now - 7_200_000},"open":{"pane":"p0"}},
 "handoffTo":[]
}
""".trimIndent()
