package me.yetone.alma.markdown

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.random.Random

class CodeSheetTest {
    private val bits = listOf("a", "let x = 1", "\t", "\n", "\n\n", " ", "// 注释", "你好", "🙂", "\r\n", "\"text\"", "0x1f", "é", "→", "func f() {", "}", "```", "~~", "x".repeat(300))

    private fun some(r: Random, n: Int) = (0 until n).joinToString("") { bits[r.nextInt(bits.size)] }

    private fun check(page: CodePage, code: String) {
        val rows = expandTabs(code).split("\n")
        assertEquals(rows, (0 until page.count).map { page.text.substring(page.start(it), page.end(it)) })
        val plain = rows.filter { row -> row.all { it.code < 0x300 } }
        assertEquals(maxOf(1, plain.maxOfOrNull { it.length } ?: 0), page.columns)
        val weight = { row: String -> row.length + row.count { it.code >= 0x300 } * 0.7f }
        val mixed = rows.filter { row -> row.any { it.code >= 0x300 } }.maxOfOrNull(weight) ?: 0f
        assertEquals(mixed, if (page.mixed.isEmpty()) 0f else weight(page.text.substring(page.mixed)), 0.01f)
        for (r in 0 until page.count) assertEquals(r, page.row(page.start(r)))
    }

    @Test fun rowsAreTheLines() {
        val r = Random(1)
        for (code in listOf("", "\n", "a", "a\n", "\ta\n\tb")) check(CodePage.of(code), code)
        repeat(300) { some(r, r.nextInt(40)).let { check(CodePage.of(it), it) } }
    }

    @Test fun codeBeingWrittenIsCutAsTheWholeOfIt() {
        val r = Random(2)
        repeat(60) {
            val pages = CodePages()
            var code = ""
            repeat(40) {
                // Now and then it is another text altogether.
                code = if (r.nextInt(20) == 0) some(r, 5) else code + some(r, r.nextInt(5))
                val page = pages.of(code)
                val rows = expandTabs(code).split("\n")
                assertEquals(rows, (0 until page.count).map { page.text.substring(page.start(it), page.end(it)) })
                val whole = CodePage.of(code)
                assertEquals(whole.text, page.text)
                assertTrue(page.columns >= whole.columns)
                assertEquals(whole.mixed.isEmpty(), page.mixed.isEmpty())
                assertTrue(page === pages.of(code))
            }
        }
    }

    /** Every [n] letters, as a font that isn't the code's might. */
    private val every = { n: Int -> { from: Int, to: Int -> generateSequence(minOf(from + n, to)) { if (it < to) minOf(it + n, to) else null }.toList().toIntArray() } }

    private fun checkFold(fold: CodeFold, flat: CodePage, columns: Int) {
        val page = fold.page
        var line = 0
        var at = 0
        for (r in 0 until page.count) {
            assertEquals(at, page.start(r))
            val end = page.end(r)
            val row = page.text.substring(at, end)
            val plain = page.text.substring(flat.start(line), flat.end(line)).all { it.code < 0x300 }
            if (plain) assertTrue(row, row.trimEnd().length <= columns)
            assertEquals(r, page.row(at))
            val last = end == flat.end(line)
            assertEquals(last, page.breaks(r))
            // A word is only cut if it has a row to itself.
            if (!last && plain && !row.endsWith(" ")) assertEquals(row, -1, row.trimStart().indexOf(' '))
            at = if (last) end + 1 else end
            if (last) line++
        }
        assertEquals(flat.count, line)
    }

    @Test fun wrappedRowsFitAndLoseNothing() {
        val r = Random(5)
        repeat(300) {
            val flat = CodePage.of(some(r, r.nextInt(60)))
            val columns = 4 + r.nextInt(30)
            checkFold(CodeFold.of(flat, 100, columns, null, every(5)), flat, columns)
        }
        val flat = CodePage.of("let name = value + other\n    return veryLongWordThatHasNoRoom\n\nend")
        val page = CodeFold.of(flat, 100, 12, null, every(5)).page
        assertEquals(
            listOf("let name = ", "value + ", "other", "    return ", "veryLongWord", "ThatHasNoRoo", "m", "", "end").joinToString("|"),
            (0 until page.count).joinToString("|") { page.text.substring(page.start(it), page.end(it)) },
        )
    }

    @Test fun codeBeingWrittenIsWrappedAsTheWholeOfIt() {
        val r = Random(6)
        repeat(60) {
            val pages = CodePages()
            var code = ""
            var fold: CodeFold? = null
            repeat(40) {
                code = if (r.nextInt(20) == 0) some(r, 5) else code + some(r, r.nextInt(5))
                val flat = pages.of(code)
                val before = fold
                val next = CodeFold.of(flat, 100, 9, before, every(5))
                val whole = CodeFold.of(flat, 100, 9, null, every(5)).page
                assertEquals((0 until whole.count).map { whole.start(it) to whole.end(it) }, (0 until next.page.count).map { next.page.start(it) to next.page.end(it) })
                for (i in 0 until next.same) assertEquals(before!!.page.start(i) to before.page.end(i), whole.start(i) to whole.end(i))
                fold = next
            }
        }
    }

    @Test fun aPieceHasTheColoursOfTheWhole() {
        val r = Random(3)
        for (language in listOf("swift", "json", "markdown", "diff", "xml", "bash", "")) repeat(6) {
            val code = some(r, 400)
            val page = CodePage.of(code)
            val all = Highlighter.styled(page.text, language, false)
            val paint = CodePaint.make(Triple(code, language, false), page)
            repeat(40) {
                val a = r.nextInt(page.text.length)
                val b = minOf(page.text.length, a + 1 + r.nextInt(400))
                val cut = paint.cut(page, a, b)
                assertEquals(page.text.substring(a, b), cut.text)
                for (i in a until b step 7) assertEquals(
                    all.spanStyles.filter { i >= it.start && i < it.end }.map { it.item },
                    cut.spanStyles.filter { i - a >= it.start && i - a < it.end }.map { it.item },
                )
            }
        }
    }

    /** The colours of the text so far, on the one that goes on from it. */
    @Test fun coloursEndWhereTheirTextEnds() {
        val code = "let a = 1\nlet b"
        val paint = CodePaint.make(Triple(code, "swift", false), CodePage.of(code))
        val page = CodePage.of("$code = 2\nlet c = 3")
        assertTrue(paint.cut(page, 10, 22).spanStyles.all { it.end <= 5 })
        assertTrue(paint.cut(page, 20, 29).spanStyles.isEmpty())
    }

    @Test fun theFenceIsReadAsBefore() {
        fun before(source: String): Pair<String, String> {
            val lines = source.split("\n").toMutableList()
            val lang = lines.first().dropWhile { it == '`' || it == '~' || it == ' ' }.trim { it == ' ' || it == '\t' }
            lines.removeAt(0)
            val last = lines.lastOrNull()
            if (last != null && last.trim { it == ' ' || it == '\t' }.all { it == '`' || it == '~' } && last.isNotEmpty()) lines.removeAt(lines.size - 1)
            return lang to lines.joinToString("\n")
        }
        val r = Random(4)
        val more = bits + listOf("```swift\n", "\n```", "\n~~~ ", "\n   ", "\n\t`")
        for (s in listOf("", "```", "```\n", "```\n```", "```swift\na\n```", "```\na\n", "```\na\n``` \t", "\n", "\n\n")) assertEquals(before(s), parseFence(s))
        repeat(3_000) { val s = (0 until r.nextInt(12)).joinToString("") { more[r.nextInt(more.size)] }; assertEquals(before(s), parseFence(s)) }
    }

    @Test fun longCodeIsColouredInReasonableTime() {
        val swift = (1..3_600).joinToString("\n") { "    let row$it = Row(id: $it, title: \"Row $it\") // $it" }.take(200_000)
        val json = "[" + (1..5_000).joinToString(",") { "{\"id\":$it,\"name\":\"row $it\"}" }.take(199_000) + "]"
        val md = (1..5_000).joinToString("\n") { "- **row** $it with `code` and _words_ [link](http://a.b/$it)" }.take(200_000)
        for ((l, c) in listOf("swift" to swift, "json" to json, "markdown" to md, "xml" to "<a b=\"c\">d</a>\n".repeat(12_000))) {
            Highlighter.styled(c.take(5_000), l, true)
            val t = System.nanoTime()
            val made = CodePaint(c, l, true, Highlighter.styled(c, l, true).spanStyles)
            println("$l ${c.length} characters ${(System.nanoTime() - t) / 1_000_000} ms")
            assertTrue(made.text === c)
        }
    }
}
