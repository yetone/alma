package me.yetone.alma.chat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** What a chat shows between its words is one row with one look
 *  (ReplyRows.kt): neighbours of a kind share a surface. */
class ReplyRowsTest {
    private fun runs(s: String) = ReplyRow.runs(s.toList()) { it.isLowerCase() }.map { String(it.items.toCharArray()) to it.rows }

    @Test fun neighboursShareASurfaceAndPicturesStandAlone() {
        assertEquals(listOf("ab" to true, "P" to false, "Q" to false, "c" to true), runs("abPQc"))
        assertEquals(emptyList<Pair<String, Boolean>>(), runs(""))
    }

    /** The name says what it is; only one without an ending needs the word. */
    @Test fun aFileSaysItsKindOnce() {
        assertNull(fileKind("report.pdf", "application/pdf"))
        assertEquals("PDF", fileKind("report", "application/pdf"))
        assertEquals("PLAIN", fileKind(".env", "text/plain"))
        assertNull(fileKind("report", ""))
    }

    @Test fun aPageWithNoTitleIsItsAddress() {
        assertEquals("alma.now/docs", EndResource.address("https://alma.now/docs/"))
        assertEquals("alma.now", EndResource.address("http://alma.now"))
    }
}
