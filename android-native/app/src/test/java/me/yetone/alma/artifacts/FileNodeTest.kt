package me.yetone.alma.artifacts

import java.text.Collator
import kotlin.math.sign
import kotlin.random.Random
import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Test

class FileNodeTest {
    // What /api/herdr/files answers from Alma on Windows (path.join): the
    // folders below the top level must still list their files
    // (X: @LinChristi58144).
    @Test fun windowsPathsFindNestedFolders() {
        val json = JsonValue.parse(
            """
            [{"name": "docs", "path": "docs", "type": "directory", "children": [
              {"name": "notes", "path": "docs\\notes", "type": "directory", "children": [
                {"name": "meeting.md", "path": "docs\\notes\\meeting.md", "type": "file", "size": 12},
                {"name": "todo.txt", "path": "docs\\notes\\todo.txt", "type": "file", "size": 34}]},
              {"name": "guide.md", "path": "docs\\guide.md", "type": "file"}]}]
            """
        )!!
        val files = (json.array ?: emptyList()).mapNotNull { FileNode.from(it) }
        assertEquals(listOf("notes", "guide.md"), FileNode.find("docs", files)?.children?.map { it.name })
        assertEquals(
            listOf("docs/notes/meeting.md", "docs/notes/todo.txt"),
            FileNode.find("docs/notes", files)?.children?.map { it.path },
        )
        assertEquals("todo.txt", FileNode.find("docs/notes/todo.txt", files)?.name)
    }

    private fun node(name: String, dir: Boolean = false) = FileNode(name, name, dir, null, null, emptyList())

    // Finder order: folders first, then names case-insensitively, with digit
    // runs compared by value.
    @Test fun foldersFirstThenCaseInsensitiveNumericOrder() {
        val nodes = listOf(
            node("file10.txt"), node("File2.txt"), node("b.md"), node("A.md"), node("zeta"),
            node("folder", dir = true), node("Alpha", dir = true),
        )
        assertEquals(
            listOf("Alpha", "folder", "A.md", "b.md", "File2.txt", "file10.txt", "zeta"),
            FileNode.sorted(nodes).map { it.name },
        )
    }

    @Test fun punctuationAndDigitsFollowLocaleOrder() {
        val collator = Collator.getInstance().apply { strength = Collator.SECONDARY }
        val expected = collator.compare(".", "1").sign
        assertEquals(expected, localizedStandardCompare(".env", "1.txt").sign)
        assertEquals(expected, localizedStandardCompare("foo.txt", "foo1.txt").sign)
    }

    @Test(timeout = 10_000) fun largeDirectorySortsWithinBudget() {
        val expected = (1..1500).map { "report-$it.txt" }
        val nodes = expected.shuffled(Random(42)).map { node(it) }
        assertEquals(expected, FileNode.sorted(nodes).map { it.name })
    }
}
