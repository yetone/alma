package me.yetone.alma.agents

import androidx.compose.ui.text.TextRange
import org.junit.Assert.assertEquals
import org.junit.Test

class AgentFieldDraftTest {
    @Test fun consecutivePartialsAreTheDraftWithoutWaitingForAFrame() {
        val draft = AgentFieldDraft()
        val field = draft.state
        field.edit { replace(0, length, "明天") }
        assertEquals("明天", draft.text)
        field.edit { replace(0, length, "明天下午") }
        assertEquals("明天下午", draft.text)
        field.edit { replace(2, length, "上午") }
        assertEquals("明天上午", draft.text)
    }

    @Test fun onlyAnActualReplacementMovesTheCaret() {
        val draft = AgentFieldDraft()
        draft.text = "hello"
        draft.state.edit { selection = TextRange(1, 3) }
        draft.text = "hello"
        assertEquals(TextRange(1, 3), draft.state.selection)
        draft.text = "another"
        assertEquals("another", draft.state.text.toString())
        assertEquals(TextRange(7), draft.state.selection)
        draft.text = ""
        assertEquals("", draft.state.text.toString())
        assertEquals(TextRange.Zero, draft.state.selection)
    }
}
