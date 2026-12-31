package me.yetone.alma.agents

import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test

class BackgroundEventTest {
    @Test fun parsesOmpAsyncResultEvents() {
        val agent = BackgroundEvent.parse("""Agent "Wave1Systemd" finished""")
        assertNotNull(agent)
        assertEquals(BackgroundEvent.Source.Agent, agent!!.source)
        assertEquals("Wave1Systemd", agent.title)
        assertEquals(BackgroundEvent.Outcome.Done, agent.outcome)
        assertNull(agent.exitCode)

        val taskFailed = BackgroundEvent.parse("""Background task "Send real-time Discord ack replies" failed""")
        assertNotNull(taskFailed)
        assertEquals(BackgroundEvent.Source.Task, taskFailed!!.source)
        assertEquals("Send real-time Discord ack replies", taskFailed.title)
        assertEquals(BackgroundEvent.Outcome.Failed, taskFailed.outcome)

        val cmdFailed = BackgroundEvent.parse("""Background command "xcodebuild" failed (exit code 2)""")
        assertNotNull(cmdFailed)
        assertEquals(BackgroundEvent.Source.Command, cmdFailed!!.source)
        assertEquals(BackgroundEvent.Outcome.Failed, cmdFailed.outcome)
        assertEquals(2, cmdFailed.exitCode)

        val stopped = BackgroundEvent.parse("""Background command "gh run watch" stopped""")
        assertNotNull(stopped)
        assertEquals(BackgroundEvent.Source.Command, stopped!!.source)
        assertEquals(BackgroundEvent.Outcome.Stopped, stopped.outcome)

        val matched = BackgroundEvent.parse("""Monitor "srv /ERROR/" matched 5 lines""")
        assertNotNull(matched)
        assertEquals(BackgroundEvent.Source.Monitor, matched!!.source)
        assertEquals("srv /ERROR/", matched.title)
        assertEquals(BackgroundEvent.Outcome.Ended, matched.outcome)
        assertEquals("matched 5 lines", matched.detail)
    }
    /** The row's icon says done and failed; the rest is said in words, with
     *  who the subagent was. */
    @Test fun saysWhatTheIconCannot() {
        val agent = HerdrToolCall("t", "Task", null, mapOf("agent" to JsonValue.Str("explore"), "model" to JsonValue.Str("anthropic/claude-haiku-5-5")), null, emptyList(), false, true)
        assertEquals("", BackgroundEvent.parse("""Background command "x" completed (exit code 0)""")!!.place(null))
        assertEquals("Stopped", BackgroundEvent.parse("""Background command "x" stopped""")!!.place(null))
        assertEquals("explore · claude-haiku-5-5", BackgroundEvent.parse("""Agent "x" finished""")!!.place(agent))
        assertEquals("matched 5 lines", BackgroundEvent.parse("""Monitor "srv" matched 5 lines""")!!.place(null))
        assertEquals("Failed · exit 2", BackgroundEvent.parse("""Background command "x" failed (exit code 2)""")!!.said)
    }

    /** A name one line may cut opens to all of it, a short one has nothing to open to. */
    @Test fun aLongNameOpens() {
        fun long(name: String) = BackgroundEvent.parse("Background command \"$name\" stopped")!!.longTitle
        assertEquals(false, long("Run the phone tests"))
        assertEquals(true, long("Build the Android release and sign it"))
        assertEquals("Chinese is two letters wide", true, long("在手机上把所有测试再跑一遍吧"))
    }

    /** One subagent looked in on four times was four identical cards. */
    @Test fun supersededWaitingNotices() {
        fun item(id: String, kind: HerdrChatItem.Kind, text: String) =
            HerdrChatItem(id = id, kind = kind, text = text, images = emptyList(), tool = null, queued = false)
        val wait1 = """Agent "chunk 1" is waiting on its own background work"""
        val n = HerdrChatItem.Kind.Notice
        val items = listOf(
            item("w1", n, wait1),
            item("a1", HerdrChatItem.Kind.Assistant, "Still waiting."),
            item("w2", n, wait1),
            item("o1", n, """Agent "chunk 2" is waiting on its own background work"""),
            item("w3", n, wait1),
            item("c1", n, """Background command "chunk 1" completed (exit code 0)"""),
            item("d1", n, """Agent "chunk 3" finished"""),
            item("d2", n, """Agent "chunk 3" finished"""),
        )
        assertEquals(setOf("w1", "w2"), BackgroundEvent.superseded(items))
        assertEquals(emptySet<String>(), BackgroundEvent.superseded(items.take(1)))
        assertEquals(listOf("a1", "o1", "w3", "c1", "d1", "d2"), AgentChatGroup.grouping(items).map { it.items[0].id })
    }
}
