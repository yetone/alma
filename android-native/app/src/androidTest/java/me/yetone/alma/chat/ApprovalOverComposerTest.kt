package me.yetone.alma.chat

import android.accessibilityservice.AccessibilityServiceInfo
import android.graphics.Rect
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.runtime.CompositionLocalProvider
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import me.yetone.alma.app.AlmaActivity
import me.yetone.alma.app.AppModel
import me.yetone.alma.app.LocalApp
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.networking.PendingApproval
import me.yetone.alma.networking.ThreadEvent
import me.yetone.alma.personal.LocalPersonalChat
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.time.Instant

/**
 * What a chat waits on can be allowed in it, whichever tool asked: an ACP
 * agent's request in the personal chat, which draws no steps, and one whose
 * call is on no row of an ordinary chat (postmortem/540).
 */
@RunWith(AndroidJUnit4::class)
class ApprovalOverComposerTest {
    private val automation by lazy {
        InstrumentationRegistry.getInstrumentation().uiAutomation.also { a ->
            a.serviceInfo = a.serviceInfo.apply { flags = flags or AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS }
        }
    }

    @Test fun anAgentsRequestInThePersonalChat() = check("personal", personal = true, state = "input-available", call = "c1")

    @Test fun aCommandInThePersonalChat() = check("command", personal = true, state = "approval-requested", call = "c1")

    @Test fun aSubagentsRequestInAChat() = check("subagent", personal = false, state = "input-available", call = "not-here")

    /** Longer than the screen: it scrolls inside, Allow and Deny stay in reach. */
    @Test fun aLongOneStaysOnTheScreen() {
        val body = (1..80).joinToString("\n") { "echo 'line $it of a very long command waiting for approval'" }
        check(
            "long",
            personal = true,
            state = "approval-requested",
            call = "c1",
            approval = PendingApproval("r1", "long", "c1", "Allow Bash Command?", body, "Execute: $body", false),
        )
    }

    private fun check(
        id: String,
        personal: Boolean,
        state: String,
        call: String,
        approval: PendingApproval = PendingApproval("r1", id, call, "Allow ACP Tool Permission?", null, null, false, "ACP requested permission for tool: Write"),
    ) {
        val app = AppModel()
        val model = ThreadModel.draft(id, null, app, lazy = true)
        fun add(m: String, role: String, parts: String) = model.handle(
            ThreadEvent.local(
                "message_added",
                JsonValue.parse("""{"id":"$m","threadId":"$id","createdAt":"${Instant.now()}","metadata":{},"message":{"role":"$role","parts":$parts}}""")!!,
            ),
        )
        add("u", "user", """[{"type":"text","text":"Write the file","state":"done"}]""")
        add("a", "assistant", """[{"type":"tool-Bash","toolCallId":"c1","state":"$state","input":{"command":"ls"}}]""")
        model.handle(ThreadEvent.local("thread_generating", JsonValue.parse("""{"isGenerating":true}""")!!))
        app.seedApprovalsForTesting(listOf(approval))
        ActivityScenario.launch(AlmaActivity::class.java).use { scenario ->
            scenario.onActivity { a ->
                a.setContent {
                    CompositionLocalProvider(LocalApp provides app, LocalPersonalChat provides personal) { ProvideGlass { ChatView(app, model) } }
                }
            }
            val end = SystemClock.uptimeMillis() + 15_000
            while (field() == null && SystemClock.uptimeMillis() < end) Thread.sleep(200)
            Thread.sleep(2500)
            val title = all { it.text?.toString() == approval.title }
            val allow = all { it.text?.toString() == "Allow" }
            val deny = all { it.text?.toString() == "Deny" }
            val composer = field()
            println("APPROVAL $id title=${title.map { it.toShortString() }} allow=${allow.map { it.toShortString() }} field=${composer?.toShortString()}")
            assertEquals("one card", 1, title.size)
            assertEquals("allow button visible", 1, allow.size)
            assertEquals("deny button visible", 1, deny.size)
            assertTrue("allow over the composer", allow[0].bottom < composer!!.top)
            assertTrue("deny over the composer", deny[0].bottom < composer.top)
            val density = InstrumentationRegistry.getInstrumentation().targetContext.resources.displayMetrics.density
            assertTrue("clear of the header", title[0].top > 54 * density)
            scenario.onActivity { app.seedApprovalsForTesting(emptyList()) }
            Thread.sleep(800)
            assertTrue("gone once answered", all { it.text?.toString() == "Allow" }.isEmpty())
        }
    }

    private fun field() = all { it.isEditable }.firstOrNull()

    private fun all(match: (AccessibilityNodeInfo) -> Boolean): List<Rect> {
        val out = ArrayList<Rect>()
        fun walk(n: AccessibilityNodeInfo?, d: Int) {
            if (n == null || d > 50) return
            if (match(n)) out.add(Rect().also(n::getBoundsInScreen))
            for (c in 0 until n.childCount) walk(n.getChild(c), d + 1)
        }
        if (android.os.Build.VERSION.SDK_INT >= 34) automation.clearCache()
        automation.windows.forEach { walk(it.root, 0) }
        return out
    }
}
