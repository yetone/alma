package me.yetone.alma.agents

import me.yetone.alma.networking.LeadJson
import me.yetone.alma.networking.LeadLinks
import me.yetone.alma.networking.LeadLinksReply
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** The bars over a herdr chat's composer, and when a phone folds them into
 *  one pill (alma-releases#1177). Mirrors iOS's AgentStripsTests. */
class AgentStripsTest {
    private fun plan(done: Int, of: Int) =
        AgentPlan((0 until of).map { AgentPlan.Step("step $it", if (it < done) "completed" else "pending") })

    private fun swarm(blocked: Boolean): SwarmSnap = (Swarm.decode(JsonValue.parse("""
        {"etag":"e1","total":0,"swarm":{"id":"s1","title":"Ship it","done":null,"counts":{"working":1}},
         "members":[{"name":"coordinator","role":"coordinator","state":"waiting"},
                    {"name":"api","parent":"coordinator","state":"${if (blocked) "blocked" else "working"}"},
                    {"name":"old","parent":"coordinator","state":"killed"}],
         "posts":[],"edges":[]}
    """)) as SwarmReply.Full).snap

    private fun lead(vararg states: String): LeadLinks {
        val rows = states.mapIndexed { i, s ->
            """{"ref":"herdr:p${i + 1}","n":${i + 1},"agent":"claude","kind":"herdr","computer":null,"title":"t$i","state":"$s","archived":false,"open":{"pane":"p${i + 1}"}}"""
        }
        return (LeadJson.links(JsonValue.parse("""{"etag":"1","ref":"herdr:p0","children":[${rows.joinToString(",")}]}""")) as LeadLinksReply.Full).links
    }

    @Test fun eachSaysItsNumber() {
        val parts = AgentStrips.parts(plan(1, 5), swarm(blocked = false), null, lead("working", "idle"))
        assertEquals(listOf(AgentStrips.Kind.Tasks, AgentStrips.Kind.Swarm, AgentStrips.Kind.Lead), parts.map { it.kind })
        // The killed member is not counted.
        assertEquals(listOf("1/5", "2", "2"), parts.map { it.words })
        assertFalse(parts.any { it.needsYou })
    }

    @Test fun whatWaitsOnThePersonShowsOnThePill() {
        val parts = AgentStrips.parts(null, swarm(blocked = true), null, lead("needs_you"))
        assertEquals(listOf(true, true), parts.map { it.needsYou })
    }

    @Test fun aPhoneKeepsOneBarOverItsComposer() {
        val one = AgentStrips.parts(plan(1, 5), null, null, null)
        val two = AgentStrips.parts(plan(1, 5), null, null, lead("working"))
        assertFalse(AgentStrips.folds(emptyList(), workingRow = true, roomy = false))
        // One bar alone stays as it is.
        assertFalse(AgentStrips.folds(one, workingRow = false, roomy = false))
        assertTrue(AgentStrips.folds(one, workingRow = true, roomy = false))
        assertTrue(AgentStrips.folds(two, workingRow = false, roomy = false))
        // A tablet has the height to spare.
        assertFalse(AgentStrips.folds(two, workingRow = true, roomy = true))
    }

    @Test fun aTapOpensTheStripsOrTheOnlyPage() {
        val tasks = AgentStrips.parts(plan(0, 2), null, null, null)
        val threads = AgentStrips.parts(null, null, null, lead("working"))
        assertTrue(AgentStrips.opens(tasks))
        assertFalse(AgentStrips.opens(threads))
        assertTrue(AgentStrips.opens(tasks + threads))
    }
}
