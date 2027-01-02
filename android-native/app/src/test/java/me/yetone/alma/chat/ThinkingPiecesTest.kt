package me.yetone.alma.chat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/** Thinking is drawn in pieces: what is written stays as it is while more comes. */
class ThinkingPiecesTest {
    private val long = "先把要看的东西列出来：每一帧做了什么，哪一步随着文字变长而变慢。Then check the numbers.\n\n".repeat(140)

    @Test fun piecesHoldEveryWord() {
        for (text in listOf(long, "one line", "a\n\nb\n", "\n\nopens with room", "no line end ".repeat(300), "😀\n$long")) {
            for (size in listOf(ThinkingPieces.SIZE, ThinkingPieces.WHOLE)) {
                val pieces = ThinkingPieces.cut(text, size)
                assertEquals(text.trimEnd('\n'), pieces.joinToString("\n"))
                assertTrue(pieces.dropLast(1).all { it.length >= size })
            }
        }
        assertEquals(emptyList<String>(), ThinkingPieces.cut(""))
        assertEquals(emptyList<String>(), ThinkingPieces.cut("\n\n"))
    }

    @Test fun writtenPiecesNeverChange() {
        var last = emptyList<String>()
        for (n in 1 until 4000 step 7) {
            val pieces = ThinkingPieces.cut(long.take(n))
            assertTrue(pieces.size >= last.size)
            assertEquals(last.dropLast(1), pieces.take(maxOf(0, last.size - 1)))
            last = pieces
        }
    }
}
