package me.yetone.alma.agents

import kotlinx.coroutines.runBlocking
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** Alma's picker sends Codex the model by name, and Codex switches at once:
 *  the chat flipped to the terminal for it (X: @Tomyu_2034). As on iOS
 *  (AgentScreenTests). */
class CodexModelSwitchTest {
    private val codex = HerdrPane.from(JsonValue.parse("""{"pane_id":"w1:p1","workspace_id":"w1","tab_id":"w1:t1","agent":"codex","agent_session":{"agent":"codex","kind":"id","value":"s1"}}""")!!)!!

    @Test fun aSwitchStaysInTheChat() {
        val picked = AgentSessionPick.modelCommand("codex", "gpt-5.5", false)!!
        val level = AgentSessionPick.effortCommand("codex", "high", "gpt-5.5")!!
        val bareLevel = AgentSessionPick.effortCommand("codex", "low", null)!!
        for (m in listOf(picked, level, bareLevel, " /model gpt-5.5", "/fast", " /fast ")) {
            assertTrue(m, codex.commandShowsOnScreen(m))
            assertFalse(m, codex.commandOpensScreen(m))
        }
        for (m in listOf("/model", "/model ", "/models x", "/review", "/status", "/faster")) assertTrue(m, codex.commandOpensScreen(m))
    }

    @Test fun modelByItselfOpensAlmasList() {
        for (a in listOf("codex", "agy")) assertTrue(a, AgentSessionPick.opensPicker(" /model ", a))
        assertFalse(AgentSessionPick.opensPicker("/model gpt-5.5", "codex"))
        for (a in listOf("claude", "pi", "omp", "grok", null)) assertFalse("$a", AgentSessionPick.opensPicker("/model", a))
    }

    private val box = "› Ask Codex to do anything\n"
    private val changed = "• Model changed to gpt-5.5 medium for this session only\n\n"
    private val unknown = "■ Model 'no-such-model' is unavailable. Use /model to see\navailable models.\n\n"
    private val argument = "■ Unexpected argument 'high'. Use '--reasoning=<level>' or\n'--speed=<tier>'.\n\n"
    private val unknownWords = CodexModelSwitch.Answer.Refused("Model 'no-such-model' is unavailable. Use /model to see available models.")

    /** Codex 0.180's own screen, 60 columns wide, after each command. */
    @Test fun codexsAnswersAreReadOffItsScreen() {
        val fresh = "  /model - choose what model and reasoning effort to use\n  /review - review any changes and find issues\n\n$box\n  GPT-6 Sol medium · ~/proj\n"
        assertEquals(emptyList<CodexModelSwitch.Answer>(), CodexModelSwitch.answers(fresh))
        assertEquals(CodexModelSwitch.Answer.Changed("Model changed to gpt-5.5 medium for this session only"), CodexModelSwitch.answer(fresh, changed + box))
        assertEquals(unknownWords, CodexModelSwitch.answer(changed + box, changed + unknown + box))
        // The first notice has scrolled away by now.
        assertEquals(
            CodexModelSwitch.Answer.Refused("Unexpected argument 'high'. Use '--reasoning=<level>' or '--speed=<tier>'."),
            CodexModelSwitch.answer(changed + unknown + box, unknown + argument + box),
        )
        assertNull(CodexModelSwitch.answer(changed + unknown + box, changed + unknown + box))
        assertNull(CodexModelSwitch.answer(changed + box, changed + "■ Conversation interrupted - use /feedback if something went\nwrong\n\n" + box))
        // The same refusal once more is a new one.
        assertEquals(unknownWords, CodexModelSwitch.answer(changed + unknown + box, changed + unknown + unknown + box))
    }

    @Test fun aRefusalIsWaitedFor() = runBlocking {
        suspend fun ask(vararg screens: String?): Pair<String?, Int> {
            var looks = 0
            val words = CodexModelSwitch.refusal(box, everyMs = 1, looks = 4) { screens[minOf(looks++, screens.lastIndex)] }
            return words to looks
        }
        assertEquals("Unexpected argument 'high'. Use '--reasoning=<level>' or '--speed=<tier>'." to 3, ask(box, null, argument + box))
        assertEquals(null to 1, ask(changed + box, argument + box))
        assertEquals(null to 4, ask(box))
    }

    /** A refused pick leaves the model as it was, and only what was
     *  assumed: a newer reading stays. */
    @Test fun aRefusedPickIsTakenBack() {
        val chat = AgentChatModel("w1:p1")
        chat.assume(model = "gpt-6-sol", effort = "medium")
        var refuse: () -> Unit = {}
        val sent = ArrayList<String>()
        val pick = AgentSessionPick({ null }, chat, agent = "codex") { command, takeBack ->
            sent += command
            refuse = takeBack
        }
        pick.chooseModel("gpt-5.5")
        assertEquals("gpt-5.5", chat.settings.model)
        refuse()
        assertEquals("gpt-6-sol", chat.settings.model)
        assertEquals("medium", chat.settings.effort)
        pick.chooseEffort("high")
        assertEquals("high", chat.settings.effort)
        chat.assume(effort = "low")
        refuse()
        assertEquals("low", chat.settings.effort)
        assertEquals(listOf("/model gpt-5.5", "/model gpt-6-sol --reasoning=high"), sent)
    }
}
