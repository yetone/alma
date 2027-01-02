package me.yetone.alma.artifacts

import java.io.File
import java.io.IOException
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.security.MessageDigest
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import kotlin.concurrent.thread
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/** The speech models' download over sites that answer, don't, or answer
 *  with something else (iOS ModelFetchTests). */
class ModelFetchTest {
    @get:Rule val tmp = TemporaryFolder()

    private enum class Manner { Well, Silent, Refuses, SignInPage, WholeAlways, RangeAs200, Damaged }

    /** One site, on this machine: what it has, and how it behaves. */
    private class Site(private val files: Map<String, ByteArray>, @Volatile var manner: Manner) {
        private val socket = ServerSocket(0, 16, InetAddress.getByName("127.0.0.1"))
        val port get() = socket.localPort
        /** "<file> <range>", the probes left out. */
        val asked = CopyOnWriteArrayList<String>()
        /** The next answer longer than this ends there. */
        val breakAfter = AtomicInteger(0)

        init {
            thread(isDaemon = true) {
                while (true) {
                    val s = try { socket.accept() } catch (_: IOException) { break }
                    thread(isDaemon = true) { runCatching { s.use { serve(it) } } }
                }
            }
        }

        fun end() = socket.close()

        private fun serve(s: Socket) {
            val input = s.getInputStream().bufferedReader(Charsets.ISO_8859_1)
            val name = (input.readLine() ?: return).split(' ')[1].removePrefix("/")
            var range: String? = null
            while (true) {
                val h = input.readLine() ?: return
                if (h.isEmpty()) break
                if (h.startsWith("Range: bytes=")) range = h.removePrefix("Range: bytes=")
            }
            if (range != "0-0") asked += "$name ${range ?: "-"}"
            fun say(status: String, headers: String, body: ByteArray) {
                val out = s.getOutputStream()
                out.write("HTTP/1.1 $status\r\n${headers}Content-Length: ${body.size}\r\nConnection: close\r\n\r\n".toByteArray())
                val cut = breakAfter.get()
                if (cut > 0 && body.size > cut) {
                    breakAfter.set(0)
                    out.write(body, 0, cut)
                } else {
                    out.write(body)
                }
                out.flush()
            }
            val file = files.getValue(name).copyOf()
            val from = range?.substringBefore('-')?.toInt() ?: 0
            val to = range?.substringAfter('-')?.toIntOrNull() ?: (file.size - 1)
            val said = "Content-Range: bytes $from-$to/${file.size}\r\n"
            when (manner) {
                Manner.Silent -> input.read() // until the other side gives up
                Manner.Refuses -> say("503 Service Unavailable", "", ByteArray(0))
                Manner.SignInPage -> say("200 OK", "Content-Type: text/html\r\n", "<html>Sign in</html>".toByteArray())
                Manner.WholeAlways -> say("200 OK", "", file)
                Manner.RangeAs200 -> say("200 OK", if (range == null) "" else said, file.copyOfRange(from, to + 1))
                Manner.Well, Manner.Damaged -> {
                    if (manner == Manner.Damaged) file[file.size / 2] = (file[file.size / 2].toInt() xor 1).toByte()
                    if (range == null) say("200 OK", "", file) else say("206 Partial Content", said, file.copyOfRange(from, to + 1))
                }
            }
        }
    }

    private val files = linkedMapOf(
        "tokens.txt" to ByteArray(5_000) { (it * 7).toByte() },
        "model.onnx" to ByteArray(700_000) { ((it * 31) xor (it shr 8)).toByte() },
    )
    private val model = ASRModel("t", "T", "", "", "", files.map { (name, data) ->
        ASRModel.File(name, data.size.toLong(), MessageDigest.getInstance("SHA-256").digest(data).joinToString("") { "%02x".format(it) })
    })
    private var all = emptyList<Site>()
    @After fun end() = all.forEach { it.end() }

    private fun sites(vararg manners: Manner): List<Site> = manners.map { Site(files, it) }.also { all = all + it }

    private suspend fun fetch(sites: List<Site>, answer: Long = 3_000, stall: Long = 2_000, progress: (Double) -> Unit = {}) =
        ModelFetch(answer, stall) { _, file -> sites.map { "http://127.0.0.1:${it.port}/${file.name}" } }
            .fetch(model, tmp.root, progress)

    private fun there(name: String) = File(tmp.root, name)
    private fun assertWhole() {
        for ((name, data) in files) {
            assertArrayEquals(name, data, there(name).readBytes())
            assertFalse(there("$name.part").exists())
        }
    }

    /** The one that is blocked says nothing; the next has it, at once. */
    @Test fun aSiteThatNeverAnswersCostsNoWaiting() = runBlocking {
        val s = sites(Manner.Silent, Manner.Well, Manner.Refuses)
        var last = 0.0
        val began = System.nanoTime()
        fetch(s, answer = 20_000, stall = 20_000) { last = it }
        assertTrue((System.nanoTime() - began) / 1e9 < 5)
        assertWhole()
        assertEquals(listOf("tokens.txt -", "model.onnx -"), s[1].asked)
        assertEquals(1.0, last, 1e-9)
    }

    @Test fun aBrokenDownloadGoesOnWhereItStopped() = runBlocking {
        for (manner in listOf(Manner.Well, Manner.RangeAs200)) {
            val s = sites(manner)
            s[0].breakAfter.set(300_000)
            fetch(s)
            assertWhole()
            assertEquals("${s[0].asked}", 3, s[0].asked.size)
            assertTrue("the rest only: ${s[0].asked}", s[0].asked.last().let { it.startsWith("model.onnx ") && it != "model.onnx -" })
            files.keys.forEach { there(it).delete() }
        }
    }

    /** Asked for the rest, it sends everything: not put behind what is here. */
    @Test fun aSiteWithoutRangesStartsOver() = runBlocking {
        val s = sites(Manner.WholeAlways)
        s[0].breakAfter.set(300_000)
        fetch(s)
        assertWhole()
    }

    /** A wrong file, or a page to sign in on, is not the model. */
    @Test fun whatIsNotTheFileIsNotKept() = runBlocking {
        val s = sites(Manner.Damaged, Manner.SignInPage, Manner.Well)
        fetch(s)
        assertWhole()
        assertTrue("model.onnx -" in s[2].asked)
    }

    @Test fun noSiteAnswersAndWhatIsHereStays() = runBlocking {
        val s = sites(Manner.Silent, Manner.Silent)
        there("tokens.txt").writeBytes(files.getValue("tokens.txt"))
        there("model.onnx.part").writeBytes(files.getValue("model.onnx").copyOf(200_000))
        try {
            fetch(s, answer = 1_000)
            fail("no site answered")
        } catch (_: ModelFetch.Unreachable) {}
        assertEquals(200_000L, there("model.onnx.part").length())
        s[0].manner = Manner.Well
        fetch(s)
        assertWhole()
        assertEquals("model.onnx 200000-", s[0].asked.last())
    }

    @Test fun everySiteFailsOnce() = runBlocking {
        val s = sites(Manner.Damaged, Manner.Damaged)
        try {
            fetch(s)
            fail("damaged everywhere")
        } catch (_: ModelFetch.Unreachable) {}
        assertFalse(there("tokens.txt").exists())
        assertEquals(listOf(1, 1), s.map { it.asked.size })
    }

    /** Cancelled while a site says nothing: it ends at once. */
    @Test fun cancelledItStops() = runBlocking {
        val s = sites(Manner.Silent)
        val job = launch { fetch(s, answer = 60_000, stall = 60_000) }
        delay(300)
        withTimeout(3_000) { job.cancel(); job.join() }
    }

    @Test fun everySiteHasItsAddress() {
        for (m in listOf(ASRModel.senseVoice, ASRModel.paraformer, ASRModel.fireRed, ASRModel.punctuation)) for (f in m.files) {
            assertEquals(64, f.sha256.length)
            val urls = ModelFetch.sites(m, f)
            assertEquals(listOf("huggingface.co", "modelscope.cn", "hf-mirror.com"), urls.map { it.removePrefix("https://").substringBefore('/') })
            assertTrue(urls[1].endsWith("/models/${m.mirror}/resolve/master/${f.name}"))
        }
    }
}
