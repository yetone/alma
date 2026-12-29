package me.yetone.alma.networking

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import me.yetone.alma.agents.AgentError
import me.yetone.alma.agents.HerdrSent
import me.yetone.alma.artifacts.fileBytes
import me.yetone.alma.chat.ChatFileParts
import me.yetone.alma.relay.RelayError
import me.yetone.alma.relay.RelayResponseHead
import me.yetone.alma.relay.TunnelBody
import me.yetone.alma.support.DiskCache
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.io.File
import java.nio.file.Files
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong
import java.util.zip.GZIPOutputStream

class DownloadProgressTest {
    private val tempDir: File = Files.createTempDirectory("DownloadProgressTest").toFile()

    @After fun tearDown() {
        tempDir.deleteRecursively()
    }

    private fun gzip(bytes: ByteArray): ByteArray {
        val out = ByteArrayOutputStream()
        GZIPOutputStream(out).use { it.write(bytes) }
        return out.toByteArray()
    }

    private fun streamOf(
        chunks: List<ByteArray>,
        onCancel: () -> Unit = {},
    ): TunnelBody {
        val ch = Channel<ByteArray>(Channel.UNLIMITED)
        for (c in chunks) ch.trySend(c)
        ch.close()
        return TunnelBody(ch, onCancel)
    }

    @Test fun progressFormattingAndClamping() {
        val mid = DownloadProgress(received = 1_500_000L, total = 3_000_000L, compressed = false)
        assertEquals(0.5f, mid.fraction!!, 0.0001f)
        assertEquals(50, mid.percent)
        assertEquals("1.5 MB / 3 MB · 50%", mid.label())
        assertEquals("50%", mid.shortLabel())

        // Overshoot is clamped to 100%.
        val over = DownloadProgress(received = 4_000L, total = 3_000L, compressed = false)
        assertEquals(1f, over.fraction!!, 0.0001f)
        assertEquals(100, over.percent)

        // Gzip-compressed transfer shows percent only (never compressed wire bytes as file size).
        val gz = DownloadProgress(received = 250_000L, total = 1_000_000L, compressed = true)
        assertEquals(0.25f, gz.fraction!!, 0.0001f)
        assertEquals("25%", gz.label())
        assertEquals("25%", gz.shortLabel())

        // Gzip-compressed transfer with unknown length avoids showing compressed byte count.
        val gzChunked = DownloadProgress(received = 50_000L, total = null, compressed = true)
        assertNull(gzChunked.fraction)
        assertEquals("Downloading…", gzChunked.label())
        assertNull(gzChunked.shortLabel())

        // Plain chunked transfer with unknown total shows received bytes once > 0.
        val unknownZero = DownloadProgress(received = 0L, total = null, compressed = false)
        assertEquals("Downloading…", unknownZero.label())
        assertNull(unknownZero.shortLabel())

        val unknownBytes = DownloadProgress(received = 250_000L, total = null, compressed = false)
        assertEquals("250 KB", unknownBytes.label())
        assertEquals("250 KB", unknownBytes.shortLabel())
    }

    @Test fun reporterThrottlesSubPercentRapidChunksAndAlwaysEmitsCompletion() {
        val clock = AtomicLong(1_000L)
        val events = mutableListOf<DownloadProgress>()
        val reporter = ProgressReporter(
            onProgress = { events += it },
            minIntervalMs = 50L,
            nowMs = { clock.get() },
        )
        reporter.emit(DownloadProgress(0, 10_000))
        // Rapid tiny chunks within the same millisecond & same 0% integer bucket are coalesced.
        reporter.report(DownloadProgress(10, 10_000))
        reporter.report(DownloadProgress(20, 10_000))
        assertEquals(1, events.size)

        // Crossing a 1% boundary emits immediately even without clock advance.
        reporter.report(DownloadProgress(100, 10_000))
        assertEquals(2, events.size)
        assertEquals(1, events.last().percent)

        // Advancing clock past minIntervalMs emits even within the same percent bucket.
        clock.addAndGet(60L)
        reporter.report(DownloadProgress(120, 10_000))
        assertEquals(3, events.size)

        // Completion always emits.
        reporter.finish(DownloadProgress(10_000, 10_000))
        assertEquals(4, events.size)
        assertEquals(100, events.last().percent)
    }

    @Test fun relayGzipTracksWireBytesWithoutOverflowAndUnpacksBody() = runBlocking {
        val plainText = ("# Alma Markdown Report\nLine with repeated content for strong gzip compression.\n").repeat(300)
        val plainBytes = plainText.toByteArray(Charsets.UTF_8)
        val packed = gzip(plainBytes)
        assertTrue("gzip payload should be much smaller than plain", packed.size * 4 < plainBytes.size)

        val chunks = packed.toList().chunked(maxOf(1, packed.size / 4)).map { it.toByteArray() }
        val events = mutableListOf<DownloadProgress>()
        val seenHeaders = mutableListOf<Map<String, String>>()
        val etagCache = RelayETagCache()

        val response = RelayBackend.executeRequest(
            method = "GET",
            path = "/api/workspaces/w1/files-binary/report.md",
            headers = emptyMap(),
            etagCache = etagCache,
            onProgress = { events += it },
            minIntervalMs = 0L,
        ) { reqHeaders ->
            seenHeaders += reqHeaders
            RelayResponseHead(
                status = 200,
                headers = mapOf(
                    "content-type" to "text/markdown; charset=utf-8",
                    "content-encoding" to "gzip",
                    "content-length" to packed.size.toString(),
                    "etag" to """W/"report-v1"""",
                ),
            ) to streamOf(chunks)
        }

        assertEquals("1", seenHeaders.single()[RelayBackend.GZIP_HEADER])
        assertEquals("1", seenHeaders.single()[RelayBackend.ETAG_HEADER])
        assertEquals(200, response.status)
        assertArrayEquals(plainBytes, response.body)
        assertNull(response.headers["content-encoding"])
        assertNull(response.headers["content-length"])

        // Every intermediate progress event tracked compressed wire bytes against compressed Content-Length.
        assertTrue("expected multiple progress updates, got $events", events.size >= 3)
        assertTrue("all wire events must mark compressed=true", events.all { it.compressed })
        assertTrue("wire bytes must never exceed compressed Content-Length", events.all { it.received <= packed.size.toLong() })
        assertTrue("fraction must remain in 0..1", events.all { it.fraction != null && it.fraction!! in 0f..1f })
        assertEquals(packed.size.toLong(), events.last().received)
        assertEquals(packed.size.toLong(), events.last().total)
        assertEquals(100, events.last().percent)
    }

    @Test fun relayETag304ResolvesCachedBodyAndEmitsCleanCompletion() = runBlocking {
        val plainBytes = ("Cached binary or text content ".repeat(120)).toByteArray(Charsets.UTF_8)
        val packed = gzip(plainBytes)
        val etag = """W/"etag-abc123""""
        val etagCache = RelayETagCache()

        // 1st GET: gzipped 200 with ETag -> unpacked body cached in RelayETagCache.
        val first = RelayBackend.executeRequest(
            method = "GET",
            path = "/api/files-abs-binary?path=%2Ftmp%2Fnotes.md",
            headers = emptyMap(),
            etagCache = etagCache,
            onProgress = {},
            minIntervalMs = 0L,
        ) {
            RelayResponseHead(
                status = 200,
                headers = mapOf(
                    "content-type" to "text/markdown",
                    "content-encoding" to "gzip",
                    "content-length" to packed.size.toString(),
                    "etag" to etag,
                ),
            ) to streamOf(listOf(packed))
        }
        assertEquals(200, first.status)
        assertArrayEquals(plainBytes, first.body)

        // 2nd GET: sends If-None-Match -> server answers 304 with empty body & no Content-Length.
        val secondEvents = mutableListOf<DownloadProgress>()
        val secondReqHeaders = mutableListOf<Map<String, String>>()
        val second = RelayBackend.executeRequest(
            method = "GET",
            path = "/api/files-abs-binary?path=%2Ftmp%2Fnotes.md",
            headers = emptyMap(),
            etagCache = etagCache,
            onProgress = { secondEvents += it },
            minIntervalMs = 0L,
        ) { reqHeaders ->
            secondReqHeaders += reqHeaders
            RelayResponseHead(
                status = 304,
                headers = mapOf("etag" to etag),
            ) to streamOf(emptyList())
        }

        assertEquals(etag, secondReqHeaders.single()["If-None-Match"])
        assertEquals(200, second.status)
        assertArrayEquals(plainBytes, second.body)
        // Must NOT emit a bogus 0/null event on 304; emits a single completion with decoded byte count.
        assertEquals(
            listOf(DownloadProgress(plainBytes.size.toLong(), plainBytes.size.toLong(), compressed = false)),
            secondEvents,
        )
    }

    @Test fun relayCallerConditional304EmitsNoProgressAndHandlesStrayGzipHeader() = runBlocking {
        val events = mutableListOf<DownloadProgress>()
        val etagCache = RelayETagCache()
        val seenHeaders = mutableListOf<Map<String, String>>()

        val r = RelayBackend.executeRequest(
            method = "GET",
            path = "/api/threads",
            headers = mapOf("If-None-Match" to """W/"caller-tag""""),
            etagCache = etagCache,
            onProgress = { events += it },
            minIntervalMs = 0L,
        ) { reqHeaders ->
            seenHeaders += reqHeaders
            RelayResponseHead(
                status = 304,
                headers = mapOf("etag" to """W/"caller-tag"""", "content-encoding" to "gzip"),
            ) to streamOf(emptyList())
        }

        assertNull("caller conditional request must not inject x-alma-etag", seenHeaders.single()[RelayBackend.ETAG_HEADER])
        assertEquals(304, r.status)
        assertEquals(0, r.body.size)
        assertTrue("304 passed through to caller must not emit progress", events.isEmpty())
    }

    @Test fun relayDropMidTransferResetsProgressOnRetryWithoutOverflow() = runBlocking {
        val payload = ByteArray(400) { (it % 251).toByte() }
        val events = mutableListOf<DownloadProgress>()
        val attempts = AtomicInteger(0)

        val response = RelayBackend.executeRequest(
            method = "GET",
            path = "/api/workspaces/w1/files-binary/doc.pdf",
            headers = emptyMap(),
            etagCache = RelayETagCache(),
            backoffMs = 1L,
            log = {},
            onProgress = { events += it },
            minIntervalMs = 0L,
        ) {
            if (attempts.incrementAndGet() == 1) {
                val ch = Channel<ByteArray>(Channel.UNLIMITED)
                ch.trySend(payload.copyOfRange(0, 200))
                ch.close(RelayError.Closed("link dropped mid-stream"))
                RelayResponseHead(200, mapOf("content-length" to payload.size.toString())) to TunnelBody(ch) {}
            } else {
                RelayResponseHead(200, mapOf("content-length" to payload.size.toString())) to streamOf(
                    listOf(payload.copyOfRange(0, 200), payload.copyOfRange(200, 400)),
                )
            }
        }

        assertEquals(2, attempts.get())
        assertEquals(200, response.status)
        assertArrayEquals(payload, response.body)
        assertTrue("progress must never exceed Content-Length across retries", events.all { it.received <= payload.size.toLong() })
        assertEquals(DownloadProgress(400L, 400L, compressed = false), events.last())
    }

    @Test fun writeStreamToFileUnpacksGzipStreamAndReportsWireProgress() = runBlocking {
        val original = ("Hello Alma file download progress!\n").repeat(200).toByteArray(Charsets.UTF_8)
        val packed = gzip(original)
        val chunks = packed.toList().chunked(maxOf(1, packed.size / 3)).map { it.toByteArray() }
        val events = mutableListOf<DownloadProgress>()
        val dir = File(tempDir, "gz-file")
        val target = File(dir, "notes.txt")

        val out = HttpDownload.writeStreamToFile(
            head = RelayResponseHead(
                status = 200,
                headers = mapOf(
                    "content-type" to "text/plain",
                    "content-encoding" to "gzip",
                    "content-length" to packed.size.toString(),
                ),
            ),
            body = streamOf(chunks),
            dir = dir,
            target = target,
            onProgress = { events += it },
            minIntervalMs = 0L,
        )

        assertEquals(target, out)
        assertArrayEquals(original, target.readBytes())
        assertFalse(File(dir, ".notes.txt.part").exists())
        assertFalse(File(dir, ".notes.txt.gz.part").exists())
        assertTrue(events.isNotEmpty())
        assertTrue(events.all { it.compressed && it.received <= packed.size.toLong() })
        assertEquals(100, events.last().percent)
    }

    @Test fun writeStreamToFileCleansUpTempFilesAndCancelsStreamOnCancellation() = runBlocking {
        val ch = Channel<ByteArray>(Channel.UNLIMITED)
        ch.trySend(ByteArray(128) { 1 })
        val cancels = AtomicInteger(0)
        val dir = File(tempDir, "cancel-file")
        val target = File(dir, "big.bin")

        val job = async {
            HttpDownload.writeStreamToFile(
                head = RelayResponseHead(200, mapOf("content-length" to "1024")),
                body = TunnelBody(ch) { cancels.incrementAndGet() },
                dir = dir,
                target = target,
                onProgress = {},
                minIntervalMs = 0L,
            )
        }
        delay(50)
        job.cancel()
        try {
            job.await()
            fail("expected cancellation")
        } catch (_: CancellationException) {
        }
        assertEquals(1, cancels.get())
        assertFalse(target.exists())
        assertFalse(File(dir, ".big.bin.part").exists())
        assertFalse(File(dir, ".big.bin.gz.part").exists())
    }

    @Test fun chatFilePartsFetchFromBackendReportsProgressAndHandles404() = runBlocking {
        val payload = ByteArray(300) { (it % 127).toByte() }
        val events = mutableListOf<DownloadProgress>()
        val cancels = AtomicInteger(0)
        val backend = object : Backend {
            var status = 200
            override val displayName = "fake"
            override val isEncrypted = true
            override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?) =
                HttpResponse(status, emptyMap(), payload)
            override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?): Pair<RelayResponseHead, TunnelBody> {
                return if (status == 200) {
                    RelayResponseHead(200, mapOf("content-length" to payload.size.toString())) to streamOf(
                        listOf(payload.copyOfRange(0, 100), payload.copyOfRange(100, 300)),
                    ) { cancels.incrementAndGet() }
                } else {
                    RelayResponseHead(status, emptyMap()) to streamOf(emptyList()) { cancels.incrementAndGet() }
                }
            }
            override suspend fun socket(path: String): BackendSocket = throw UnsupportedOperationException()
            override suspend fun shutdown() {}
        }

        val dir = File(tempDir, "chat-fetch")
        val file = File(dir, "clip.mp4")
        ChatFileParts.fetchFromBackend(backend, "/api/gallery/cache/clip.mp4", dir, file) { events += it }
        assertArrayEquals(payload, file.readBytes())
        assertTrue(events.any { it.percent == 33 })
        assertEquals(100, events.last().percent)

        // 404 cancels stream and throws user-friendly Failure.
        backend.status = 404
        try {
            ChatFileParts.fetchFromBackend(backend, "/api/gallery/cache/gone.mp4", dir, File(dir, "gone.mp4")) {}
            fail("expected 404 Failure")
        } catch (e: ChatFileParts.Failure) {
            assertEquals("This file is no longer on your computer.", e.message)
        }
        assertEquals(1, cancels.get())
    }

    @Test fun almaApiFileBytesReportsProgressOnMissAndSkipsNetworkOnDiskCacheHit() = runBlocking {
        val payload = ByteArray(256) { 9 }
        val gets = AtomicInteger(0)
        val backend = object : Backend {
            override val displayName = "fake"
            override val isEncrypted = true
            override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?): HttpResponse {
                gets.incrementAndGet()
                return HttpResponse(200, mapOf("content-length" to payload.size.toString()), payload)
            }
            override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?) =
                throw UnsupportedOperationException()
            override suspend fun socket(path: String): BackendSocket = throw UnsupportedOperationException()
            override suspend fun shutdown() {}
        }

        val api = AlmaApi(backend, "mac-1", DiskCache(File(tempDir, "cache"), 1L shl 20))
        val missEvents = mutableListOf<DownloadProgress>()
        val first = api.fileBytes("w1", "report.pdf", "256@1") { missEvents += it }
        assertArrayEquals(payload, first)
        assertEquals(1, gets.get())
        assertEquals(listOf(DownloadProgress(256L, 256L)), missEvents)

        val hitEvents = mutableListOf<DownloadProgress>()
        val second = api.fileBytes("w1", "report.pdf", "256@1") { hitEvents += it }
        assertArrayEquals(payload, second)
        assertEquals(1, gets.get())
        assertTrue("disk cache hit should not emit network progress", hitEvents.isEmpty())
    }

    @Test fun herdrSentDownloadReportsProgressUnpacksGzipAndMapsErrors() = runBlocking {
        val text = ("Agent report line\n").repeat(120).toByteArray(Charsets.UTF_8)
        val packed = gzip(text)
        val events = mutableListOf<DownloadProgress>()
        var mode = "gzip"
        val backend = object : Backend {
            override val displayName = "fake"
            override val isEncrypted = true
            override suspend fun request(method: String, path: String, headers: Map<String, String>, body: ByteArray?) =
                throw UnsupportedOperationException()
            override suspend fun stream(method: String, path: String, headers: Map<String, String>, body: ByteArray?): Pair<RelayResponseHead, TunnelBody> {
                return when (mode) {
                    "gzip" -> RelayResponseHead(
                        200,
                        mapOf("content-encoding" to "gzip", "content-length" to packed.size.toString()),
                    ) to streamOf(packed.toList().chunked(maxOf(1, packed.size / 2)).map { it.toByteArray() })
                    else -> RelayResponseHead(
                        413,
                        mapOf("content-type" to "application/json"),
                    ) to streamOf(listOf("""{"error":"too big"}""".toByteArray()))
                }
            }
            override suspend fun socket(path: String): BackendSocket = throw UnsupportedOperationException()
            override suspend fun shutdown() {}
        }

        val dir = File(tempDir, "herdr-sent")
        val saved = HerdrSent.downloadToDir(dir, backend, "/api/herdr/sent?pane=p1&path=/tmp/out.md", "/tmp/out.md") {
            events += it
        }
        assertEquals("out.md", saved.name)
        assertArrayEquals(text, saved.readBytes())
        assertTrue(events.isNotEmpty())
        assertTrue(events.all { it.compressed && it.received <= packed.size.toLong() })
        assertEquals(100, events.last().percent)

        mode = "413"
        try {
            HerdrSent.downloadToDir(dir, backend, "/api/herdr/sent?pane=p1&path=/tmp/huge.zip", "/tmp/huge.zip") {}
            fail("expected 413 AgentError")
        } catch (e: AgentError) {
            assertEquals("Too large to open here", e.message)
        }
    }
}
