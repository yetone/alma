package me.yetone.alma.threads

import me.yetone.alma.chat.ChatThread
import me.yetone.alma.chat.ThreadGroup
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.random.Random

/** The hairlines between a chat and those filed under it: which of them each
 *  row draws, for the rows the list really shows; iOS ChatNestTests. */
class ChatNestTest {
    private fun t(id: String, lead: String? = null, group: String? = null): ChatThread {
        val meta = buildMap<String, Any?> {
            if (lead != null) put("leadParentId", lead)
            if (group != null) put("threadGroup", mapOf("id" to group, "name" to "G $group"))
        }
        return ChatThread.from(JsonValue.of("id" to id, "updatedAt" to "2026-01-01T00:00:00Z", "createdAt" to "2026-01-01T00:00:00Z", "metadata" to meta))!!
    }

    /** Chats by depth, in the list's order. */
    private fun rows(vararg depths: Int): List<GroupedRow> =
        depths.mapIndexed { i, d -> GroupedRow.Thread(ThreadGrouping.NestedThread(t("t$i"), d), 0) }

    /** One row's lines as they look: a column per step, then ╷ when its own
     *  chats hang under it. */
    private fun draw(n: ChatNest) = (1..n.depth).joinToString("") { d ->
        when {
            d == n.depth -> if (n.last) "└" else "├"
            d in n.through -> "│"
            else -> " "
        }
    } + if (n.opens) "╷" else "·"

    private fun draw(vararg depths: Int) = ChatNest.of(rows(*depths)).map(::draw)

    private fun draw(rows: List<GroupedRow>) = rows.zip(ChatNest.of(rows)) { r, n ->
        when (r) {
            is GroupedRow.Header -> "[${r.group.id}]"
            is GroupedRow.Thread -> (if (r.indent > 0) ">" else "") + draw(n) + r.item.thread.id
        }
    }

    @Test fun flatListDrawsNothing() {
        assertEquals(listOf("·", "·", "·"), draw(0, 0, 0))
        assertTrue(ChatNest.of(rows(0, 0)).none { it.draws })
        assertEquals(emptyList<String>(), draw())
    }

    @Test fun oneChild() {
        assertEquals(listOf("╷", "└·", "·"), draw(0, 1, 0))
        assertEquals("the last row of the list too", listOf("╷", "└·"), draw(0, 1))
    }

    @Test fun severalChildren() {
        assertEquals(listOf("╷", "├·", "├·", "└·", "·"), draw(0, 1, 1, 1, 0))
        assertEquals("each chat has its own", listOf("╷", "└·", "╷", "├·", "└·"), draw(0, 1, 0, 1, 1))
    }

    @Test fun outerLineRunsPastDeeperRows() {
        assertEquals(listOf("╷", "├╷", "│├·", "│└·", "└·"), draw(0, 1, 2, 2, 1))
        assertEquals(listOf("╷", "├╷", "│├╷", "││├·", "││└·", "│└·", "└·"), draw(0, 1, 2, 3, 3, 2, 1))
    }

    @Test fun outerLineStopsAtItsLast() {
        assertEquals(listOf("╷", "├·", "└╷", " └·", "·"), draw(0, 1, 1, 2, 0))
        assertEquals(listOf("╷", "└╷", " └╷", "  └·", "╷", "└·"), draw(0, 1, 2, 3, 0, 1))
        assertEquals(listOf("╷", "└╷", " ├╷", " │└·", " └·"), draw(0, 1, 2, 3, 2))
    }

    /** A fourth step stands at the third, as one more of its chats. */
    @Test fun deeperThanTheListStepsIn() =
        assertEquals(listOf("╷", "├╷", "│└╷", "│ ├·", "│ └·", "└·"), draw(0, 1, 2, 3, 4, 1))

    /** Whatever the shape: a step's line leaves a row's foot exactly when the
     *  next row has it at its top. */
    @Test fun everyLineMeetsTheRowsOverAndUnderIt() {
        val dice = Random(7)
        repeat(400) {
            val depths = ArrayList<Int>().apply { add(0) }
            repeat(12) { depths += dice.nextInt(depths.last() + 2) }
            val out = ChatNest.of(rows(*depths.toIntArray()))
            out.forEachIndexed { i, n ->
                val foot = buildSet { addAll(n.through); if (n.depth > 0 && !n.last) add(n.depth); if (n.opens) add(n.depth + 1) }
                val under = out.getOrNull(i + 1) ?: ChatNest()
                val top = buildSet { addAll(under.through); if (under.depth > 0) add(under.depth) }
                assertEquals("$depths row $i", top, foot)
            }
        }
    }

    // MARK: What the list leaves out

    @Test fun foldedLead() {
        val list = ThreadGrouping.nested(listOf(t("lead"), t("a", "lead"), t("b", "lead"), t("x")))
        fun shown(folded: Boolean, open: String? = null, keep: Set<String> = emptySet()) =
            draw(ThreadGrouping.foldLeads(list, { folded }, open, keep).map { GroupedRow.Thread(it, 0) })
        assertEquals(listOf("╷lead", "├·a", "└·b", "·x"), shown(false))
        assertEquals("no stub to chats that aren't there", listOf("·lead", "·x"), shown(true))
        assertEquals("the open one stays, as the only one", listOf("╷lead", "└·a", "·x"), shown(true, "a"))
        assertEquals("so does one that waits for you", listOf("╷lead", "└·b", "·x"), shown(true, keep = setOf("b")))
    }

    @Test fun foldThatKeepsAGrandchild() {
        val list = ThreadGrouping.nested(listOf(t("lead"), t("sub", "lead"), t("kid", "sub"), t("x")))
        val kept = ThreadGrouping.foldLeads(list, { true }, null, setOf("kid"))
        assertEquals("it hangs on the nearest one in sight", listOf("╷lead", "└·kid", "·x"), draw(kept.map { GroupedRow.Thread(it, 0) }))
    }

    /** "lead" was cut by the limit and "kid" waits for an answer: it must not
     *  read as x's. */
    @Test fun cutThatLeavesAParentOut() {
        val list = ThreadGrouping.nested(listOf(t("x"), t("lead"), t("kid", "lead")))
        assertEquals(listOf(0, 0), releveled(list.filter { it.thread.id != "lead" }, list).map { it.depth })
        assertEquals(listOf(0, 0, 1), releveled(list, list).map { it.depth })
    }

    /** A heading's chats are no one's children; a chat's own under it are. */
    @Test fun threadGroups() {
        val list = gatherThreadGroups(ThreadGrouping.nested(listOf(
            t("a", group = "g"), t("lead", group = "g"), t("k1", "lead"), t("k2", "lead"), t("x"), t("y", "x"),
        )))
        fun shown(folded: Boolean, open: String? = null) = draw(threadGroupRows(list, threadGroupCounts(list), { folded }, open))
        assertEquals(listOf("[g]", ">·a", ">╷lead", ">├·k1", ">└·k2", "╷x", "└·y"), shown(false))
        assertEquals(listOf("[g]", "╷x", "└·y"), shown(true))
        assertEquals("its Lead is folded away: no line", listOf("[g]", ">·k2", "╷x", "└·y"), shown(true, "k2"))
    }

    @Test fun headingBetweenChatsEndsTheLines() {
        val all = rows(0, 1) + GroupedRow.Header(ThreadGroup("g", "G"), 1, true) + rows(0, 1, 1)
        assertEquals(listOf("╷", "└·", "·", "╷", "├·", "└·"), ChatNest.of(all).map(::draw))
    }
}
