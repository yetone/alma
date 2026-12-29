package me.yetone.alma.chat

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import me.yetone.alma.agents.AgentError
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.L10n
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.net.SocketTimeoutException

@OptIn(ExperimentalCoroutinesApi::class)
class AttachmentSaveTest {
    @After fun resetChildLongPress() = ChildLongPress.reset()

    @Test fun sanitizeFileNameCleansTraversalReservedCharsAndAddsMimeExtension() {
        assertEquals("report.pdf", AttachmentSave.sanitizeFileName("../../report.pdf", "application/pdf"))
        assertEquals("a_b_c.txt", AttachmentSave.sanitizeFileName("""C:\dir\a:b*c.txt""", "text/plain"))
        assertEquals("notes.md", AttachmentSave.sanitizeFileName("  notes\u0000\u0007  ", "text/markdown; charset=utf-8"))
        assertEquals("File.pdf", AttachmentSave.sanitizeFileName("..", "application/pdf"))
        assertEquals("File", AttachmentSave.sanitizeFileName("   ", null))
    }

    @Test fun suggestedFileNamePreservesSourceExtensionWhenTitleOmitsIt() {
        assertEquals(
            "Q3 Report.pdf",
            AttachmentSave.suggestedFileName("Q3 Report", "/Users/me/out/q3-report.pdf"),
        )
        assertEquals(
            "demo.mp4",
            AttachmentSave.suggestedFileName("demo.mp4", "http://localhost:23001/api/gallery/cache/abc.mov"),
        )
        assertEquals(
            "report.pdf",
            AttachmentSave.suggestedFileName(null, "http://localhost:23001/api/gallery/cache/report.pdf?v=1"),
        )
        assertEquals(
            "File.pdf",
            AttachmentSave.suggestedFileName(null, "data:application/pdf;base64,AAAA", "application/pdf"),
        )
        assertEquals(
            "Summary.txt",
            AttachmentSave.suggestedFileName("Summary", "data:text/plain,hello", "text/plain; charset=utf-8"),
        )
    }

    @Test fun mimeTypeResolvesExplicitThenExtensionThenDefault() {
        assertEquals("application/pdf", AttachmentSave.mimeType("report", "application/pdf; charset=binary"))
        assertEquals("text/markdown", AttachmentSave.mimeType("README.md", "application/octet-stream"))
        assertEquals("video/mp4", AttachmentSave.mimeType("clip.MP4", "*/*"))
        assertEquals("application/json", AttachmentSave.mimeType("data.json", null))
        assertEquals(AttachmentSave.DEFAULT_MIME, AttachmentSave.mimeType("blob.unknownext", null))
    }

    @Test fun copyStreamCopiesAcrossMultipleChunksAndHonorsCancellation() {
        val payload = ByteArray(AttachmentSave.COPY_BUFFER_BYTES * 3 + 123) { (it * 31).toByte() }
        val out = ByteArrayOutputStream()
        var checks = 0
        val copied = AttachmentSave.copyStream(ByteArrayInputStream(payload), out) { checks++ }
        assertEquals(payload.size.toLong(), copied)
        assertArrayEquals(payload, out.toByteArray())
        assertTrue("multiple chunk checks expected", checks >= 4)

        val partial = ByteArrayOutputStream()
        var stopAfter = 0
        val thrown = runCatching {
            AttachmentSave.copyStream(ByteArrayInputStream(payload), partial) {
                stopAfter++
                if (stopAfter == 3) throw CancellationException("cancelled mid-copy")
            }
        }.exceptionOrNull()
        assertTrue("CancellationException propagated", thrown is CancellationException)
        assertTrue("stopped before copying whole stream", partial.size() < payload.size)
    }

    @Test fun executeSaveCleansUpOnFailureAndCancellationButNotSuccess() = runTest {
        val dummy = File("/tmp/dummy.pdf")
        var cleaned = 0
        val ok = AttachmentSave.executeSave(
            fetch = { dummy },
            write = { assertEquals(dummy, it) },
            cleanup = { cleaned++ },
        )
        assertEquals(SaveOutcome.Saved, ok)
        assertEquals(0, cleaned)

        val fetchFail = AttachmentSave.executeSave(
            fetch = { throw ChatFileParts.Failure("This file is no longer on your computer.") },
            write = { error("write should not run") },
            cleanup = { cleaned++ },
        )
        assertEquals(SaveOutcome.Failed("This file is no longer on your computer."), fetchFail)
        assertEquals(1, cleaned)

        val agentFail = AttachmentSave.executeSave(
            fetch = { throw AgentError("No longer on the computer") },
            write = { error("write should not run") },
            cleanup = { cleaned++ },
        )
        assertEquals(SaveOutcome.Failed("No longer on the computer"), agentFail)
        assertEquals(2, cleaned)

        val permFail = AttachmentSave.executeSave(
            fetch = { dummy },
            write = { throw SecurityException("denied") },
            cleanup = { cleaned++ },
        )
        assertEquals(SaveOutcome.Failed(AttachmentSave.PERMISSION_DENIED_ERROR), permFail)
        assertEquals(3, cleaned)

        val timeoutFail = AttachmentSave.executeSave(
            fetch = { throw SocketTimeoutException("read timed out") },
            write = {},
            cleanup = { cleaned++ },
        )
        assertEquals(SaveOutcome.Failed("The request timed out."), timeoutFail)
        assertEquals(4, cleaned)

        val writeIoFail = AttachmentSave.executeSave(
            fetch = { dummy },
            write = { throw IOException("disk full") },
            cleanup = { cleaned++ },
        )
        assertEquals(SaveOutcome.Failed("disk full"), writeIoFail)
        assertEquals(5, cleaned)

        val gate = CompletableDeferred<Unit>()
        var cancelledCleanup = false
        val job = async {
            AttachmentSave.executeSave(
                fetch = { dummy },
                write = { gate.await() },
                cleanup = { cancelledCleanup = true },
            )
        }
        runCurrent()
        job.cancel()
        advanceUntilIdle()
        assertTrue("cleanup ran inside NonCancellable on cancel", cancelledCleanup)
    }

    @Test fun attachmentSaverHandlesCancelOfflineSuccessFailureAndCancellation() = runTest {
        val launched = mutableListOf<SaveDocumentRequest>()
        val savedToasts = mutableListOf<Unit>()
        val errorToasts = mutableListOf<String>()
        val impacts = mutableListOf<Unit>()
        val notifies = mutableListOf<Haptics.Notify>()
        var online = false
        var nextSave: suspend (String) -> SaveOutcome = { SaveOutcome.Saved }

        val saver = AttachmentSaver<String>(
            scope = this,
            launchPicker = { launched += it },
            canFetch = { online },
            unavailableMessageProvider = { "Not connected to your computer." },
            fileNameProvider = { "Q3 Report.pdf" },
            mediaTypeProvider = { "application/pdf" },
            saveToUri = { nextSave(it) },
            onSavedToast = { savedToasts += Unit },
            onErrorToast = { errorToasts += it },
            onImpact = { impacts += Unit },
            onNotify = { notifies += it },
        )

        // Menu open/dismiss
        saver.openMenu()
        assertTrue(saver.menuExpanded)
        assertEquals(1, impacts.size)
        saver.dismissMenu()
        assertFalse(saver.menuExpanded)

        // Offline: reports error + toast, does not launch system picker
        saver.saveToDevice()
        assertTrue(launched.isEmpty())
        assertEquals("Not connected to your computer.", saver.error)
        assertEquals(listOf("Not connected to your computer."), errorToasts)
        assertEquals(listOf(Haptics.Notify.Error), notifies)

        // Online: launches system Save-As picker with sanitized name and MIME
        online = true
        saver.saveToDevice()
        assertNull(saver.error)
        assertEquals(listOf(SaveDocumentRequest("Q3 Report.pdf", "application/pdf")), launched)

        // User cancels system picker (uri == null): quiet, no error/toast/haptic
        val notifyCount = notifies.size
        saver.onDestinationPicked(null)
        advanceUntilIdle()
        assertFalse(saver.busy)
        assertNull(saver.error)
        assertNull(saver.status)
        assertEquals(notifyCount, notifies.size)
        assertTrue(savedToasts.isEmpty())

        // User picks destination -> success shows Saved + toast, then clears after 1600ms
        val gate = CompletableDeferred<SaveOutcome>()
        nextSave = { gate.await() }
        saver.onDestinationPicked("content://docs/1")
        assertTrue(saver.busy)
        // Menu stays blocked while busy
        saver.openMenu()
        assertFalse(saver.menuExpanded)
        gate.complete(SaveOutcome.Saved)
        runCurrent()
        assertFalse(saver.busy)
        assertEquals(AttachmentSave.SAVED_LABEL, saver.status)
        assertNull(saver.error)
        assertEquals(1, savedToasts.size)
        assertEquals(Haptics.Notify.Success, notifies.last())

        advanceTimeBy(1600)
        runCurrent()
        assertNull(saver.status)

        // Failure sets error + error toast + error haptic
        nextSave = { SaveOutcome.Failed("No longer on the computer") }
        saver.onDestinationPicked("content://docs/2")
        advanceUntilIdle()
        assertFalse(saver.busy)
        assertEquals("No longer on the computer", saver.error)
        assertEquals("No longer on the computer", errorToasts.last())
        assertEquals(Haptics.Notify.Error, notifies.last())
    }

    @Test fun childLongPressClaimsOnlyMatchingPointerAndTimestamp() {
        ChildLongPress.claim(pointerId = 7L, downUptimeMs = 1234L)
        assertTrue(ChildLongPress.claimed(7L, 1234L))
        assertFalse(ChildLongPress.claimed(8L, 1234L))
        assertFalse(ChildLongPress.claimed(7L, 1235L))
        ChildLongPress.reset()
        assertFalse(ChildLongPress.claimed(7L, 1234L))
    }

    @Test fun attachmentSaveStringsAreLocalizedAcrossAllAndroidTables() {
        val keys = listOf(
            AttachmentSave.ACTION_LABEL,
            AttachmentSave.SAVING_LABEL,
            AttachmentSave.SAVED_LABEL,
            AttachmentSave.FALLBACK_ERROR,
            AttachmentSave.NO_FILE_MANAGER_ERROR,
            AttachmentSave.PERMISSION_DENIED_ERROR,
            "Not connected to your computer.",
        )
        for (lang in listOf("zh-Hans", "zh-Hant", "ko")) {
            val table = L10n.Table().apply {
                load(File("src/main/assets/l10n/$lang.strings").readText())
                load(File("src/main/assets/l10n/$lang.android.strings").readText())
            }
            for (k in keys) {
                assertNotNull("missing $lang translation for: $k", table.lookup(k))
            }
        }
    }
}
