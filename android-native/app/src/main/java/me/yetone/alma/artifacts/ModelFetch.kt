// The speech models' files, fetched from whichever site that carries them
// answers from where the phone is. A site that is blocked drops what is sent
// to it instead of refusing: asked first and for every file, as it was, it
// held the download at 0 % for a long while each time (GitHub:
// alma-releases#1198). The Android twin of ModelFetch.swift; keep in sync.

package me.yetone.alma.artifacts

import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import okhttp3.Call
import okhttp3.Callback
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response

internal class ModelFetch(
    /** How long all the sites together get to answer. */
    answerLimitMs: Long = 15_000,
    /** How long a site may send nothing before another is asked. */
    stallLimitMs: Long = 20_000,
    private val sites: (ASRModel, ASRModel.File) -> List<String> = ::sites,
) {
    /** No site has the file to give, for now. */
    class Unreachable(message: String, cause: Throwable? = null) : IOException(message, cause)

    companion object {
        /** Every site's files are the same, byte for byte ([ASRModel.File.sha256]). */
        fun sites(model: ASRModel, file: ASRModel.File): List<String> = listOf(
            "https://huggingface.co/${model.repo}/resolve/main/${file.name}",
            "https://modelscope.cn/models/${model.mirror}/resolve/master/${file.name}",
            "https://hf-mirror.com/${model.repo}/resolve/main/${file.name}",
        )
    }

    private val client = OkHttpClient.Builder()
        .connectTimeout(answerLimitMs, TimeUnit.MILLISECONDS)
        .readTimeout(stallLimitMs, TimeUnit.MILLISECONDS)
        .build()
    private val asking = client.newBuilder().callTimeout(answerLimitMs, TimeUnit.MILLISECONDS).build()

    /** The files of `model` that `directory` is still without. */
    suspend fun fetch(model: ASRModel, directory: File, progress: (Double) -> Unit) = withContext(Dispatchers.IO) {
        val missing = model.files.filter { !File(directory, it.name).exists() }
        // The big one is asked for: a site can have the small ones at hand
        // and keep that one behind another that is out of reach.
        val biggest = missing.maxByOrNull { it.size } ?: return@withContext
        val total = maxOf(model.downloadSize, 1L).toDouble()
        var order = answering(sites(model, biggest))
        var done = model.downloadSize - missing.sumOf { it.size }
        for (file in missing) {
            val part = File(directory, file.name + ".part")
            val before = done
            var misses = 0
            while (true) {
                ensureActive()
                val had = part.length()
                try {
                    pull(sites(model, file)[order[0]], part, file.size) { progress((before + it) / total) }
                    if (part.length() != file.size || sha256(part) != file.sha256) {
                        part.delete()
                        throw Unreachable("The file came damaged.")
                    }
                    if (!part.renameTo(File(directory, file.name))) throw IOException("Couldn't save the model.")
                    break
                } catch (e: Unreachable) {
                    if (part.length() > had) {
                        // It was coming, and stopped (the phone slept, or
                        // changed networks): on from there, from whichever
                        // site answers now.
                        misses = 0
                        order = answering(sites(model, biggest))
                    } else {
                        misses += 1
                        if (misses == order.size) throw e
                        order = order.drop(1) + order.first()
                    }
                }
            }
            done += file.size
        }
    }

    /** The sites by number, the first to answer in front. */
    private suspend fun answering(urls: List<String>): List<Int> {
        val answers = Channel<Int?>(urls.size)
        val calls = urls.mapIndexed { i, url ->
            // One byte, and not even that is read.
            asking.newCall(request(url, "bytes=0-0")).apply {
                enqueue(object : Callback {
                    override fun onFailure(call: Call, e: IOException) {
                        answers.trySend(null)
                    }

                    override fun onResponse(call: Call, response: Response) {
                        val has = response.code == 200 || response.code == 206
                        answers.trySend(if (has) i else null)
                        response.close()
                    }
                })
            }
        }
        try {
            repeat(urls.size) {
                val first = answers.receive()
                if (first != null) return listOf(first) + (urls.indices - first)
            }
        } finally {
            calls.forEach { it.cancel() }
        }
        throw Unreachable("No site answered.")
    }

    /** The rest of the file after what `part` has. */
    private suspend fun pull(url: String, part: File, size: Long, progress: (Long) -> Unit) = coroutineScope {
        val had = part.length()
        if (had >= size) return@coroutineScope
        val call = client.newCall(request(url, if (had > 0) "bytes=$had-" else null))
        // Given up, a read that waits for the site ends at once.
        val watch = launch(start = CoroutineStart.UNDISPATCHED) {
            try {
                awaitCancellation()
            } finally {
                call.cancel()
            }
        }
        /** What the site does wrong; a full disk is not that. */
        fun <T> fromSite(work: () -> T): T = try {
            work()
        } catch (e: IOException) {
            ensureActive()
            throw Unreachable("The download stopped.", e)
        }
        try {
            fromSite { call.execute() }.use { response ->
                val body = response.body
                var at = when {
                    // By the range it says, not by 206: ModelScope sends the
                    // rest of a small file as 200.
                    response.isSuccessful && response.header("Content-Range") == "bytes $had-${size - 1}/$size" -> had
                    // A site that sends the whole file whatever is asked; not
                    // a sign-in page standing in for it.
                    response.code == 200 && body?.contentLength() == size -> 0L
                    else -> throw Unreachable("The server answered ${response.code}.")
                }
                val input = body!!.byteStream()
                FileOutputStream(part, at > 0).use { out ->
                    val buf = ByteArray(64 * 1024)
                    var reported = -1L
                    while (true) {
                        ensureActive()
                        val n = fromSite { input.read(buf) }
                        if (n < 0) break
                        out.write(buf, 0, n)
                        at += n
                        if (reported < 0 || at - reported >= size / 200 || at == size) {
                            reported = at
                            progress(at)
                        }
                    }
                }
            }
        } finally {
            watch.cancel()
        }
    }

    private fun request(url: String, range: String?): Request = Request.Builder().url(url)
        // Packed, the bytes wouldn't be counted as the file's.
        .header("Accept-Encoding", "identity")
        .apply { if (range != null) header("Range", range) }
        .build()

    private suspend fun sha256(file: File): String = coroutineScope {
        val hash = MessageDigest.getInstance("SHA-256")
        file.inputStream().use { input ->
            val buf = ByteArray(1 shl 20)
            while (true) {
                ensureActive()
                val n = input.read(buf)
                if (n < 0) break
                hash.update(buf, 0, n)
            }
        }
        hash.digest().joinToString("") { "%02x".format(it) }
    }
}
