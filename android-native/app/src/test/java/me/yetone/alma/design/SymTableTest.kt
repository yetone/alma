package me.yetone.alma.design

import java.io.File
import me.yetone.alma.artifacts.FileKind
import me.yetone.alma.chat.ReplyPaths
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/** A name with no drawing shows as a question mark, and nothing else says so:
 *  a video's name in a reply and "Update all devices" both did. */
class SymTableTest {
    private fun missing(names: Iterable<String>) = names.filter { it != "questionmark.circle" && symbol(it) === SymIcons.CircleHelp }

    @Test
    fun everyKindOfFileHasItsIcon() {
        assertEquals(emptyList<String>(), missing(FileKind.entries.map { it.symbol }))
        val kinds = listOf("mp4", "mov", "pdf", "pptx", "xlsx", "docx", "zip", "md", "csv", "txt", "png", "kt", "css", "json")
        assertEquals(emptyList<String>(), missing(kinds.map { ReplyPaths.symbol("$it.file.alma")!! }))
    }

    @Test
    fun everyNameInTheCodeHasAnIcon() {
        val call = Regex("""\bSym\("([a-z0-9.]+)"""")
        val names = File("src/main/java").walkTopDown().filter { it.extension == "kt" && it.name != "Sym.kt" }
            .flatMap { f -> call.findAll(f.readText()).map { it.groupValues[1] } }.toSortedSet()
        assertTrue("found ${names.size}", names.size > 100)
        assertEquals(emptyList<String>(), missing(names))
    }
}
