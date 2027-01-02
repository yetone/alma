package me.yetone.alma.chat

import java.io.File
import java.nio.file.Files
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.networking.HttpResponse
import me.yetone.alma.relay.RelayResponseHead
import me.yetone.alma.relay.TunnelBody
import me.yetone.alma.support.DiskCache
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** A file in a reply is its own first page (ReplySheets.kt). Port of
 *  ReplySheetsTests.swift. */
class ReplySheetsTest {
    // MARK: shapes

    /** Sheets are as large as one another, whatever their shape. */
    @Test fun sheetsHaveOneSize() {
        val a4 = SheetShape.fit(FileFaces.A4, 132f)
        assertEquals(132f, a4.height, 0f)
        for (ratio in listOf(0.71f, 1f, 4f / 3, 16f / 9)) {
            val s = SheetShape.fit(ratio, 132f)
            assertEquals("$ratio", a4.width * a4.height, s.width * s.height, a4.width * a4.height * 0.03f)
            assertTrue(s.height <= 132f)
        }
    }

    @Test fun aShelfFitsItsWidth() {
        for (width in listOf(288f, 361f, 398f, 700f)) for (n in 1..8) {
            val ratios = List(n) { if (it % 3 == 1) 16f / 9 else FileFaces.A4 }
            val shelf = SheetShape.shelf(ratios, width)
            assertEquals("all of them, in order", (0 until n).toList(), shelf.rows.flatten())
            for (row in shelf.rows) {
                val w = row.sumOf { SheetShape.cell(ratios[it], shelf.tall).toDouble() } + shelf.gap * (row.size - 1)
                assertTrue("$n in $width", w <= width + 0.5)
            }
        }
        assertEquals("three pages stand in one row on a phone", 1, SheetShape.shelf(List(3) { FileFaces.A4 }, 361f).rows.size)
    }

    /** What was said of a file has room under its sheet. */
    @Test fun wordsHaveRoomUnderTheSheet() {
        fun rows(n: Int, width: Float, said: Boolean = false, large: Boolean = false) =
            SheetShape.shelf(List(n) { FileFaces.A4 }, width, SheetShape.words(n, said, large)).rows
        assertEquals(listOf(listOf(0)), rows(1, 361f))
        assertEquals("two with a caption stand side by side on a phone", listOf(listOf(0, 1), listOf(2)), rows(3, 361f, said = true))
        assertEquals(listOf(listOf(0), listOf(1)), rows(2, 288f, said = true))
        assertEquals("large words have a row each", listOf(listOf(0), listOf(1)), rows(2, 361f, large = true))
        assertEquals(SheetShape.TALLEST.toFloat(), SheetShape.shelf(listOf(FileFaces.A4), 361f, Float.POSITIVE_INFINITY).tall, 0f)
    }

    // MARK: a note's page

    @Test fun aNotesFirstLines() {
        val lines = NotePage.lines("---\ntitle: x\n---\n# Plan\n\n- **one**\n- two\n\n```\n  code\n```\n---\nEnd", "md")
        assertEquals(listOf("Plan", "•  one", "•  two", "code", "End"), lines.map { it.text })
        assertTrue(lines.first { it.text == "Plan" }.bold)
        assertTrue(lines.first { it.text == "code" }.mono)
        assertTrue(NotePage.lines("a\n".repeat(400), "txt").size <= 24)
        assertTrue(NotePage.lines("", "md").isEmpty())
    }

    // MARK: what is kept

    @Test fun aFaceIsKeptAsItCame() {
        val body = byteArrayOf(1, 2, 3)
        val blob = FileFaces.pack(body, "pdf", note = false, bytes = 1_234_567)
        assertEquals(1_234_567L, FileFaces.bytes(blob))
        val (kind, kept) = FileFaces.unpack(blob)!!
        assertEquals("pdf", kind)
        assertArrayEquals(body, kept)
        assertEquals("a file without a face is its size", 0, FileFaces.unpack(FileFaces.pack(ByteArray(0), "zip", note = false, bytes = 9))!!.second.size)
        assertNull(FileFaces.unpack(byteArrayOf(1, 2, 3)))
        assertEquals(0L, FileFaces.bytes(byteArrayOf(1, 2, 3)))
        assertEquals("PDF · 1.2 MB", sheetMeta("pdf", 1_234_567))
        assertEquals("PDF", sheetMeta("pdf", 0))
    }

    private fun faces(disk: DiskCache, faceless: Set<String> = emptySet(), kept: (Set<String>) -> Unit = {}) =
        FileFaces(disk, faceless, kept, CoroutineScope(Dispatchers.Unconfined), drawing = { null })

    private fun folder(test: (DiskCache) -> Unit) {
        val dir: File = Files.createTempDirectory("faces").toFile()
        try { test(DiskCache(dir, 1L shl 20)) } finally { dir.deleteRecursively() }
    }

    /** A path read from words is shown once the computer has said it is there,
     *  and at once when its chat is opened again. */
    @Test fun aGuessWaitsForTheComputer() = folder { disk ->
        val guess = ReplyFile("a.zip", AlmaApi.fileRoute("/tmp/a.zip"), "/tmp/a.zip", guessed = true)
        val first = faces(disk)
        assertFalse(first.isThere(guess, "mac"))
        assertTrue("one the agent sent is there", first.isThere(guess.copy(guessed = false), "mac"))
        disk.store(FileFaces.pack(ByteArray(0), "zip", note = false, bytes = 9), DiskCache.key("mac", "/tmp/a.zip", "face"))
        val again = faces(disk)
        assertTrue(again.isThere(guess, "mac"))
        assertFalse("another computer's is another file", again.isThere(guess, "other"))
        assertFalse(again.isSheet(guess, "mac"))
    }

    // MARK: what the computer says

    private class Computer(val answer: (String) -> Pair<Int, String>) : Backend {
        val asked = ArrayList<String>()
        override val displayName = "Mac"
        override val isEncrypted = false
        override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?): HttpResponse {
            asked += path
            val (status, text) = answer(path)
            return HttpResponse(status, emptyMap(), text.toByteArray())
        }
        override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?): Pair<RelayResponseHead, TunnelBody> = error("unused")
        override suspend fun socket(path: String): BackendSocket = error("unused")
        override suspend fun shutdown() {}
    }

    @Test fun aKindTheComputerCantDrawIsALine() = folder { disk ->
        val none = ArrayList<Set<String>>()
        val faces = faces(disk, kept = { none += it })
        val doc = ReplyFile("b.docx", AlmaApi.fileRoute("/tmp/b.docx"), "/tmp/b.docx", guessed = true)
        assertTrue("a sheet as far as is known", faces.isSheet(doc, "mac"))
        val computer = Computer { path ->
            if (path.startsWith("/api/files-abs-face")) (404 to """{"error":"No preview of this file"}""")
            else (200 to """{"content":"x","size":2048}""")
        }
        runBlocking { faces.load("/tmp/b.docx", "docx", true, "mac", computer) }
        assertTrue("it is there", faces.isThere(doc, "mac"))
        assertFalse(faces.isSheet(doc, "mac"))
        assertEquals(2048L, faces.face("/tmp/b.docx", "mac").bytes)
        assertEquals(1, none.size)
        val other = ReplyFile("c.docx", AlmaApi.fileRoute("/tmp/c.docx"), "/tmp/c.docx")
        assertFalse("the next one is a line from the start", faces.isSheet(other, "mac"))
        assertTrue("on that computer", faces.isSheet(other, "other"))
        runBlocking { faces.load("/tmp/b.docx", "docx", true, "mac", computer) }
        assertEquals("not asked again a moment later", 2, computer.asked.size)
    }

    @Test fun aPathThatNamesNothingShowsNothing() = folder { disk ->
        val faces = faces(disk)
        val doc = ReplyFile("gone.pdf", AlmaApi.fileRoute("/tmp/gone.pdf"), "/tmp/gone.pdf", guessed = true)
        runBlocking { faces.load("/tmp/gone.pdf", "pdf", true, "mac", Computer { (404 to """{"error":"File not found"}""") }) }
        assertFalse(faces.isThere(doc, "mac"))
        // Busy is not "has none".
        val busy = ReplyFile("busy.pdf", AlmaApi.fileRoute("/tmp/busy.pdf"), "/tmp/busy.pdf")
        runBlocking { faces.load("/tmp/busy.pdf", "pdf", false, "mac", Computer { (503 to "") }) }
        assertTrue(faces.isSheet(busy, "mac"))
    }

    /** An Alma from before faces still says whether the file is there. */
    @Test fun anOlderComputerHasTheFile() = folder { disk ->
        val faces = faces(disk)
        val doc = ReplyFile("d.pdf", AlmaApi.fileRoute("/tmp/d.pdf"), "/tmp/d.pdf", guessed = true)
        runBlocking {
            faces.load("/tmp/d.pdf", "pdf", true, "mac", Computer { path ->
                if (path.startsWith("/api/files-abs-face")) (404 to """{"error":"Route not found"}""")
                else (200 to """{"content":"x","size":7}""")
            })
        }
        assertTrue(faces.isThere(doc, "mac"))
        assertFalse(faces.isSheet(doc, "mac"))
        assertEquals(7L, faces.face("/tmp/d.pdf", "mac").bytes)
    }
}
