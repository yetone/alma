package me.yetone.alma.chat

import java.net.URI
import java.net.URLDecoder
import me.yetone.alma.markdown.Favicons
import me.yetone.alma.markdown.MarkdownParse
import me.yetone.alma.networking.AlmaApi
import org.commonmark.node.AbstractVisitor
import org.commonmark.node.Code
import org.commonmark.node.Text
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** A reply that names a file by where it is says its name, and hands the file
 *  over (ReplyPaths.kt). iOS's ReplyPathsTests. */
class ReplyPathsTest {
    private val cwd = "/Users/me/workspace/app"

    private fun files(text: String) = ReplyPaths.read(text, cwd).files

    /** What a reply says on the screen. */
    private fun words(text: String) = buildString {
        MarkdownParse.parse(ReplyPaths.read(text, cwd).text).accept(object : AbstractVisitor() {
            override fun visit(text: Text) { append(text.literal) }
            override fun visit(code: Code) { append(code.literal) }
        })
    }

    /** The shape of the message this was made for: a list, each path as code
     *  after what it is, with spaces, Chinese and full-width brackets in it. */
    @Test
    fun aListOfLongPaths() {
        val text = """
            三份都导出来了：

            - 正式版：`/Users/me/Documents/年度 计划/2027 年度计划（终稿）v2.pdf`
            - 一页摘要：`/Users/me/Documents/年度 计划/摘要.pdf`
            - 源文件：`~/Documents/年度 计划/计划.pptx`
        """.trimIndent()
        val read = ReplyPaths.read(text, cwd)
        assertEquals(
            listOf(
                "/Users/me/Documents/年度 计划/2027 年度计划（终稿）v2.pdf",
                "/Users/me/Documents/年度 计划/摘要.pdf",
                "~/Documents/年度 计划/计划.pptx",
            ),
            read.files,
        )
        assertTrue(read.pictures.isEmpty())
        val shown = words(text)
        assertTrue(shown, "2027 年度计划（终稿）v2.pdf" in shown)
        assertFalse(shown, "/Users/me" in shown)
        assertFalse(shown, "~/" in shown)
        assertTrue(shown, "正式版：" in shown)
    }

    @Test
    fun everyWayToNameAFile() {
        assertEquals(listOf("/tmp/out/report.pdf"), files("Saved to /tmp/out/report.pdf."))
        assertEquals(listOf("/tmp/报告.docx"), files("已生成：/tmp/报告.docx，请看"))
        assertEquals(listOf("/tmp/my files/a b.xlsx"), files("Open \"/tmp/my files/a b.xlsx\" first"))
        assertEquals("a line that is a path", listOf("/tmp/my files/a b.xlsx"), files("/tmp/my files/a b.xlsx"))
        assertEquals(listOf("/tmp/report.pdf"), files("See [the report](/tmp/report.pdf)"))
        assertEquals(listOf("/tmp/a b.pdf"), files("See [the report](</tmp/a b.pdf>)"))
        assertEquals("a block that is a path", listOf("/tmp/a b.zip"), files("```\n/tmp/a b.zip\n```"))
        assertEquals("from the agent's folder", listOf("$cwd/out/deck.pptx"), files("`out/deck.pptx`"))
        assertEquals("once each, in order", listOf("/tmp/a.pdf", "/tmp/b.pdf"), files("/tmp/a.pdf and /tmp/b.pdf, then /tmp/a.pdf"))
    }

    @Test
    fun whatIsNotHandedOver() {
        val none = emptyList<String>()
        assertEquals("source, and a document the agent works on", none, files("Changed `src/main.go:42` and `/Users/me/workspace/app/README.md`"))
        assertEquals("a command", none, files("```sh\ncat /tmp/a.pdf\n```"))
        assertEquals(none, files("See https://example.com/files/a.pdf"))
        assertEquals(none, files("a/b tests, 3/4 done"))
        assertEquals("is shown as one", none, files("A picture: /tmp/a.png"))
        assertEquals(listOf("/tmp/my shots/a b.png"), ReplyPaths.read("`/tmp/my shots/a b.png`", cwd).pictures)
        // A document outside the folder was made for the person.
        assertEquals(listOf("/Users/me/Desktop/notes.md"), files("`/Users/me/Desktop/notes.md`"))
    }

    @Test
    fun theWordsKeepWhatTheySay() {
        assertEquals("No path here.", ReplyPaths.read("No path here.", cwd).text)
        val source = "Fixed in `src/a/b.go:42` (see https://example.com/a/b.html)."
        assertEquals(source, ReplyPaths.read(source, cwd).text)
        assertTrue("the agent's own words for it stay", "Q3, final" in words("[Q3, final](/tmp/q3.pdf) is out"))
        assertTrue("README says nothing by itself", "app/README.md" in words("`/tmp/app/README.md`"))
        assertTrue("marks in a name are its own", "a_b_" in words("`/tmp/a_b_*c*.pdf`"))
        assertTrue("brackets in a name are its own", "报告[终稿].pdf" in words("`/tmp/报告[终稿].pdf`"))
        val block = "```\nls /tmp/a.pdf\n```"
        assertEquals(block, ReplyPaths.read(block, cwd).text)
    }

    /** A name is a link to the file, and comes back as the path it was. */
    @Test
    fun theAddressIsTheWayBack() {
        for (path in listOf("/tmp/a b.pdf", "/Users/me/年度 计划/终稿（1）.pdf", "~/Documents/a b.pdf", "/tmp/100% #1 & more?.pdf", "/tmp/a(b).pdf", "/tmp/a%20b.pdf")) {
            assertEquals(path, FileViewer.linkPath(ReplyPaths.address(path)))
        }
    }

    @Test
    fun theRouteCarriesAnyPath() {
        for (path in listOf("/tmp/a b.pdf", "~/Documents/年度.pdf", "/tmp/a+b&c=d#e?f%20g.pdf")) {
            val route = AlmaApi.fileRoute(path)
            assertFalse("+" in route)
            val uri = URI("http://x$route")
            assertEquals("/api/files-abs-binary", uri.path)
            assertEquals(path, URLDecoder.decode(uri.rawQuery.removePrefix("path="), "UTF-8"))
            assertEquals(route, AlmaApi.backendImagePath(route))
        }
    }

    /** The icon is drawn here, never asked of the web. */
    @Test
    fun theIconIsOurs() {
        assertEquals("film", ReplyPaths.symbol("mp4.file.alma"))
        assertNotNull(ReplyPaths.symbol("pdf.file.alma"))
        assertNull(ReplyPaths.symbol("github.com"))
        assertNotNull(Favicons.cached("pdf.file.alma"))
        assertNull(Favicons.cached("no-such-site.example"))
        assertEquals("pdf.file.alma", ReplyPaths.host(ReplyPaths.address("/tmp/a b.pdf")))
    }

    /** Every reply on the screen is read as it is drawn. */
    @Test
    fun aLongReplyIsReadInAMoment() {
        val line = "- 改了 `/Users/me/out/plan 2.pdf`，见 https://example.com/a/b 与 src/a/b.go:12 and /tmp/x.csv then *more* words\n"
        val text = line.repeat(24_000 / line.toByteArray().size)
        ReplyPaths.read(line.repeat(20), cwd)
        val start = System.nanoTime()
        val read = ReplyPaths.read(text, cwd)
        val took = (System.nanoTime() - start) / 1_000_000
        assertEquals(listOf("/Users/me/out/plan 2.pdf", "/tmp/x.csv"), read.files)
        println("reading 24 KB of paths took $took ms")
        assertTrue("$took ms on a busy Mac", took < 120)
    }
}
