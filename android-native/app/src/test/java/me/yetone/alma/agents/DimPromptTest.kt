package me.yetone.alma.agents

import me.yetone.alma.support.JsonValue
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/** Dim's recorded screens, and what the server reads off them
 *  (server-go/internal/herdr/dimprompt_test.go): every client reads the same. */
class DimPromptTest {
    private val dir: File = generateSequence(File("").absoluteFile) { it.parentFile }
        .map { File(it, "server-go/internal/herdr/testdata/dimscreens") }
        .first { it.isDirectory }

    private fun keys(v: JsonValue?): List<List<String>>? = v?.array?.map { g -> g.array.orEmpty().map { it.string!! } }

    @Test
    fun readsWhatTheServerReads() {
        val list = JsonValue.parse(File(dir, "want.json").readText())!!.array!!
        assertTrue("${list.size} screens", list.size > 30)
        for (c in list) {
            val name = c["name"]!!.string!!
            val screen = c["screen"]?.string ?: File(dir, "$name.txt").readText()
            val p = PendingPrompt.parse(screen)
            val w = c["want"]?.takeIf { it["question"] != null }
            if (w == null) {
                assertEquals(name, null, p)
                continue
            }
            assertTrue("$name: a dialog", PendingPrompt.screenDialog(screen))
            assertFalse("$name: read as the input box", PendingPrompt.inputBoxShows(screen))
            assertEquals(name, w["question"]?.string, p?.question)
            assertEquals(name, w["title"]?.string.orEmpty(), p!!.context?.title.orEmpty())
            assertEquals(name, w["command"]?.string, p.context?.command)
            assertEquals(name, w["detail"]?.array.orEmpty().map { it.string }, p.context?.detail.orEmpty())
            assertEquals(name, w["submit"]?.string, p.submit?.first)
            assertEquals(name, keys(w["submitKeys"]), p.submitKeys)
            val want = w["options"]!!.array!!.map { o ->
                val done = keys(o["done"])
                PendingPrompt.Option(
                    number = o["number"]!!.string!!, label = o["label"]!!.string!!, selected = o["selected"]?.bool == true,
                    checked = o["checked"]?.bool, detail = o["detail"]?.string, keys = keys(o["keys"]),
                    write = done?.let { PendingPrompt.Write(o["erase"]?.int ?: 0, it) },
                )
            }
            assertEquals(name, want, p.options)
            assertEquals(name, want.indexOfLast { it.selected }.takeIf { it >= 0 }, p.cursor)
            p.options.forEachIndexed { i, o -> assertEquals("$name: ${o.label}", o.write != null, p.isFreeText(i)) }
        }
    }
}
