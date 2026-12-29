// Transfer progress and safe streaming helpers for Android file downloads.
// Handles two subtleties of Alma's transport layers:
// 1. Relay gzip (`x-alma-gzip: 1` / `Content-Encoding: gzip`): progress tracks
//    wire bytes against the compressed `Content-Length` (never exceeding 100%)
//    while the written file or returned body is decompressed cleanly.
// 2. ETag 304 (`x-alma-etag: 1` / `If-None-Match`): a 304 Not Modified carries
//    no body or `Content-Length`, so progress tracking ignores non-2xx frames
//    and `RelayBackend` emits completion once it resolves the cached body.

package me.yetone.alma.networking

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.withContext
import me.yetone.alma.relay.RelayResponseHead
import me.yetone.alma.relay.TunnelBody
import me.yetone.alma.support.ByteCount
import java.io.ByteArrayOutputStream
import java.io.File
import java.net.HttpURLConnection
import java.net.URL
import java.util.zip.GZIPInputStream

/**
 * Snapshot of an in-flight file transfer.
 *
 * When [compressed] is true (e.g. a `Content-Encoding: gzip` response),
 * [received] and [total] count wire-encoded transfer bytes rather than the
 * final uncompressed file size.
 */
data class DownloadProgress(
    val received: Long,
    val total: Long?,
    val compressed: Boolean = false,
) {
    /** Transfer fraction in `0f..1f` when [total] is known and positive; null when indeterminate. */
    val fraction: Float?
        get() = total?.takeIf { it > 0L }?.let { (received.toDouble() / it.toDouble()).toFloat().coerceIn(0f, 1f) }

    /** Whole percentage in `0..100` when [fraction] is known. */
    val percent: Int?
        get() = fraction?.let { (it * 100f).toInt().coerceIn(0, 100) }

    /**
     * Compact status line for file chips, attachment rows, and preview loaders.
     * For gzip-compressed transfers, only the percentage is shown so wire byte
     * counts are never mistaken for the uncompressed file size.
     */
    fun label(): String = when {
        total != null && total > 0L && !compressed ->
            "${ByteCount.file(received.coerceAtLeast(0L))} / ${ByteCount.file(total)} · ${percent ?: 0}%"
        percent != null -> "$percent%"
        received > 0L && !compressed -> ByteCount.file(received)
        else -> "Downloading…"
    }

    /** Single-token progress (`"42%"` or `"1.2 MB"`) for tight rows and chips. */
    fun shortLabel(): String? = when {
        percent != null -> "$percent%"
        received > 0L && !compressed -> ByteCount.file(received)
        else -> null
    }
}

/**
 * Throttles chunk-level progress callbacks so high-throughput LAN downloads do
 * not flood Compose recomposition on every 4–64 KB chunk while still emitting
 * the first update, every >=1% step or [minIntervalMs] tick, and completion.
 */
internal class ProgressReporter(
    private val onProgress: (DownloadProgress) -> Unit,
    private val minIntervalMs: Long = DEFAULT_INTERVAL_MS,
    private val nowMs: () -> Long = { System.nanoTime() / 1_000_000L },
) {
    private var emitted = false
    private var lastEmitAt = 0L
    private var lastPercent: Int? = null
    private var lastReported: DownloadProgress? = null

    fun emit(progress: DownloadProgress) {
        emitted = true
        lastEmitAt = nowMs()
        lastPercent = progress.percent
        lastReported = progress
        onProgress(progress)
    }

    fun report(progress: DownloadProgress) {
        val now = nowMs()
        val pct = progress.percent
        val shouldEmit = when {
            !emitted -> true
            progress.total != null && progress.total > 0L && progress.received >= progress.total -> true
            pct != null && lastPercent != null && pct != lastPercent -> true
            now - lastEmitAt >= minIntervalMs -> true
            else -> false
        }
        if (shouldEmit && progress != lastReported) {
            emitted = true
            lastEmitAt = now
            lastPercent = pct
            lastReported = progress
            onProgress(progress)
        }
    }

    fun finish(progress: DownloadProgress) {
        if (progress != lastReported) {
            emitted = true
            lastEmitAt = nowMs()
            lastPercent = progress.percent
            lastReported = progress
            onProgress(progress)
        }
    }

    companion object {
        const val DEFAULT_INTERVAL_MS = 50L
    }
}

object HttpDownload {
    /** Case-insensitive lookup for an HTTP response header. */
    fun header(headers: Map<String, String>, name: String): String? =
        headers.entries.firstOrNull { it.key.equals(name, ignoreCase = true) }?.value

    /** Positive `Content-Length` in bytes, or null when absent / non-positive / invalid. */
    fun contentLength(headers: Map<String, String>): Long? =
        header(headers, "content-length")?.trim()?.toLongOrNull()?.takeIf { it > 0L }

    /** True when `Content-Encoding` indicates gzip compression. */
    fun isGzip(headers: Map<String, String>): Boolean =
        header(headers, "content-encoding")?.trim()?.equals("gzip", ignoreCase = true) == true

    /**
     * Reads [body] into memory while reporting wire transfer progress for 2xx
     * responses. Non-2xx responses (including `304 Not Modified` and errors)
     * are drained without emitting misleading transfer progress.
     *
     * Returns raw wire bytes so callers such as [RelayBackend] can run
     * [RelayBackend.unpacked] afterwards without mismatching compressed wire
     * `Content-Length` against decompressed byte counts.
     */
    suspend fun readBody(
        head: RelayResponseHead,
        body: TunnelBody,
        onProgress: ((DownloadProgress) -> Unit)? = null,
        minIntervalMs: Long = ProgressReporter.DEFAULT_INTERVAL_MS,
        nowMs: () -> Long = { System.nanoTime() / 1_000_000L },
    ): ByteArray {
        val track = onProgress != null && head.status in 200..299
        val total = if (track) contentLength(head.headers) else null
        val compressed = isGzip(head.headers)
        val reporter = if (track) ProgressReporter(onProgress!!, minIntervalMs, nowMs) else null
        if (reporter != null && total != null) {
            reporter.emit(DownloadProgress(0L, total, compressed = compressed))
        }
        val out = ByteArrayOutputStream()
        var received = 0L
        try {
            for (chunk in body.chunks) {
                currentCoroutineContext().ensureActive()
                OwnTraffic.heard()
                out.write(chunk)
                received += chunk.size
                reporter?.report(DownloadProgress(received, total, compressed = compressed))
            }
            currentCoroutineContext().ensureActive()
        } catch (e: CancellationException) {
            runCatching { body.cancel() }
            throw e
        } catch (e: Throwable) {
            runCatching { body.cancel() }
            throw e
        }
        reporter?.finish(DownloadProgress(received, total ?: received.takeIf { it > 0L }, compressed = compressed))
        return out.toByteArray()
    }

    /**
     * Streams [body] to [target] (atomically via a `.part` temp file) while
     * reporting wire progress.
     *
     * If [head] carries `Content-Encoding: gzip`, wire chunks are buffered to a
     * temporary `.gz.part` file while reporting accurate compressed transfer
     * progress, then decompressed into `.part` via [GZIPInputStream] before
     * renaming to [target] so the saved file is never corrupt gzip bytes.
     */
    suspend fun writeStreamToFile(
        head: RelayResponseHead,
        body: TunnelBody,
        dir: File,
        target: File,
        onProgress: ((DownloadProgress) -> Unit)? = null,
        minIntervalMs: Long = ProgressReporter.DEFAULT_INTERVAL_MS,
        nowMs: () -> Long = { System.nanoTime() / 1_000_000L },
    ): File {
        val total = contentLength(head.headers)
        val compressed = isGzip(head.headers)
        val reporter = onProgress?.let { ProgressReporter(it, minIntervalMs, nowMs) }
        if (reporter != null && total != null) {
            reporter.emit(DownloadProgress(0L, total, compressed = compressed))
        }
        val tmp = File(dir, ".${target.name}.part")
        val gzTmp = if (compressed) File(dir, ".${target.name}.gz.part") else null
        val wireDest = gzTmp ?: tmp
        var received = 0L
        try {
            withContext(Dispatchers.IO) {
                dir.mkdirs()
                wireDest.outputStream().use { out ->
                    for (chunk in body.chunks) {
                        currentCoroutineContext().ensureActive()
                        OwnTraffic.heard()
                        out.write(chunk)
                        received += chunk.size
                        reporter?.report(DownloadProgress(received, total, compressed = compressed))
                    }
                }
                currentCoroutineContext().ensureActive()
                if (gzTmp != null) {
                    GZIPInputStream(gzTmp.inputStream().buffered()).use { input ->
                        tmp.outputStream().buffered().use { out ->
                            val buf = ByteArray(16 * 1024)
                            while (true) {
                                currentCoroutineContext().ensureActive()
                                val n = input.read(buf)
                                if (n < 0) break
                                if (n > 0) out.write(buf, 0, n)
                            }
                        }
                    }
                    gzTmp.delete()
                }
                if (!tmp.renameTo(target)) {
                    tmp.copyTo(target, overwrite = true)
                    tmp.delete()
                }
            }
        } catch (e: Throwable) {
            runCatching { body.cancel() }
            gzTmp?.delete()
            tmp.delete()
            throw e
        }
        reporter?.finish(DownloadProgress(received, total ?: received.takeIf { it > 0L }, compressed = compressed))
        return target
    }

    /**
     * Streams an open-web HTTP(S) [url] to [target] with progress reporting and
     * gzip awareness, avoiding buffering the entire file in heap memory.
     */
    suspend fun downloadUrlToFile(
        url: String,
        dir: File,
        target: File,
        onProgress: ((DownloadProgress) -> Unit)? = null,
        minIntervalMs: Long = ProgressReporter.DEFAULT_INTERVAL_MS,
        nowMs: () -> Long = { System.nanoTime() / 1_000_000L },
    ): File = withContext(Dispatchers.IO) {
        val conn = (URL(url).openConnection() as HttpURLConnection).apply {
            connectTimeout = 30_000
            readTimeout = 30_000
            instanceFollowRedirects = true
        }
        val tmp = File(dir, ".${target.name}.part")
        val gzTmp = File(dir, ".${target.name}.gz.part")
        val watch = currentCoroutineContext()[Job]?.invokeOnCompletion { if (it != null) runCatching { conn.disconnect() } }
        try {
            val status = conn.responseCode
            if (status !in 200..299) throw java.io.IOException("HTTP $status")
            val total = conn.contentLengthLong.takeIf { it > 0L }
            val compressed = conn.contentEncoding?.trim()?.equals("gzip", ignoreCase = true) == true
            val reporter = onProgress?.let { ProgressReporter(it, minIntervalMs, nowMs) }
            if (reporter != null && total != null) {
                reporter.emit(DownloadProgress(0L, total, compressed = compressed))
            }
            dir.mkdirs()
            val wireDest = if (compressed) gzTmp else tmp
            var received = 0L
            conn.inputStream.use { input ->
                wireDest.outputStream().buffered().use { out ->
                    val buf = ByteArray(16 * 1024)
                    while (true) {
                        currentCoroutineContext().ensureActive()
                        val n = input.read(buf)
                        if (n < 0) break
                        if (n > 0) {
                            out.write(buf, 0, n)
                            received += n
                            reporter?.report(DownloadProgress(received, total, compressed = compressed))
                        }
                    }
                }
            }
            if (compressed) {
                GZIPInputStream(gzTmp.inputStream().buffered()).use { input ->
                    tmp.outputStream().buffered().use { out ->
                        val buf = ByteArray(16 * 1024)
                        while (true) {
                            currentCoroutineContext().ensureActive()
                            val n = input.read(buf)
                            if (n < 0) break
                            if (n > 0) out.write(buf, 0, n)
                        }
                    }
                }
                gzTmp.delete()
            }
            if (!tmp.renameTo(target)) {
                tmp.copyTo(target, overwrite = true)
                tmp.delete()
            }
            reporter?.finish(DownloadProgress(received, total ?: received.takeIf { it > 0L }, compressed = compressed))
            target
        } catch (e: Throwable) {
            gzTmp.delete()
            tmp.delete()
            if (e is java.io.IOException) currentCoroutineContext().ensureActive()
            throw e
        } finally {
            watch?.dispose()
            conn.disconnect()
        }
    }
}
