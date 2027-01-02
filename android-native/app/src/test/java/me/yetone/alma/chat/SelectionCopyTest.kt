package me.yetone.alma.chat

import org.junit.Assert.assertEquals
import org.junit.Test

/** Select Text copies just the passage selected, letter for letter
 *  (GitHub #1294, X: @heyiwei5). */
class SelectionCopyTest {
    @Test fun aPassageIsCopiedLetterForLetter() {
        val shown = SelectableTextStyle.plain("First.\n\n```\nif x {\n    run()\n}\n```\n\nLast.")
        val at = shown.indexOf("    run()\n")
        val picked = QuotedSelection("run()", at, at + "    run()\n".length)
        assertEquals("    run()\n", picked.exact(shown))
        assertEquals("run()", QuotedSelection("run()").exact(shown))
        assertEquals("gone", QuotedSelection("gone", 900, 904).exact(shown))
    }
}
