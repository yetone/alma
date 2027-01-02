// Speech recognition on the phone, by sherpa-onnx, with models the reader
// downloads once from Settings → Voice Input (as on iOS: nothing is bundled;
// the app carries only sherpa-onnx's runtime, app/libs/*.aar). Three
// engines, mirroring iOS LocalASR.swift:
//
// - SenseVoice-Small (240 MB): Chinese, English, Japanese, Korean and
//   Cantonese, with punctuation. It hears a whole stretch of audio at a
//   time rather than a stream, so while the reader talks the stretch so far
//   is decoded again every moment, and a long dictation is cut at a pause.
// - Streaming Paraformer (bilingual Chinese/English, 237 MB): a true
//   streaming model, so words appear as they are spoken, the way the Doubao
//   keyboard types. It writes no punctuation, so at each pause the finished
//   sentence goes through CT-Transformer (294 MB).
// - FireRedASR-AED-L (1.7 GB): the most accurate Mandarin model here, and
//   the slowest; it is decoded like SenseVoice, in shorter stretches, and
//   punctuated like Paraformer.
//
// No number-formatting rule (sherpa-onnx's itn_zh_number.fst): it turns
// 一下 into 1下 and 第一种 into 第1种, which reads worse than 二零二六.

package me.yetone.alma.artifacts

import android.content.ComponentCallbacks2
import android.content.res.Configuration
import com.k2fsa.sherpa.onnx.EndpointConfig
import com.k2fsa.sherpa.onnx.EndpointRule
import com.k2fsa.sherpa.onnx.FeatureConfig
import com.k2fsa.sherpa.onnx.OfflineFireRedAsrModelConfig
import com.k2fsa.sherpa.onnx.OfflineModelConfig
import com.k2fsa.sherpa.onnx.OfflinePunctuation
import com.k2fsa.sherpa.onnx.OfflinePunctuationConfig
import com.k2fsa.sherpa.onnx.OfflinePunctuationModelConfig
import com.k2fsa.sherpa.onnx.OfflineRecognizer
import com.k2fsa.sherpa.onnx.OfflineRecognizerConfig
import com.k2fsa.sherpa.onnx.OfflineSenseVoiceModelConfig
import com.k2fsa.sherpa.onnx.OnlineModelConfig
import com.k2fsa.sherpa.onnx.OnlineParaformerModelConfig
import com.k2fsa.sherpa.onnx.OnlineRecognizer
import com.k2fsa.sherpa.onnx.OnlineRecognizerConfig
import com.k2fsa.sherpa.onnx.OnlineStream
import java.io.File
import java.util.concurrent.Executors
import kotlin.coroutines.cancellation.CancellationException
import kotlin.math.sqrt
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.asCoroutineDispatcher
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import me.yetone.alma.support.Platform
import me.yetone.alma.support.sharedStateMapOf

// MARK: - The model files

/** One model's files on Hugging Face (and ModelScope, which carries the
 *  same ones) and where they live on the phone. */
data class ASRModel(
    val id: String,
    val title: String,
    val repo: String,
    /** Its name on ModelScope. */
    val mirror: String,
    val folder: String,
    /** Smallest first: a partial download is resumed file by file, and the
     *  big file arriving last means "done". */
    val files: List<File>,
) {
    data class File(val name: String, val size: Long, val sha256: String)

    val downloadSize: Long get() = files.sumOf { it.size }
    /** Kept out of backups (`isExcludedFromBackup` on iOS). */
    val directory: java.io.File get() = java.io.File(Platform.context.noBackupFilesDir, folder)
    fun path(name: String): String = java.io.File(directory, name).path
    val isInstalled: Boolean get() = files.isNotEmpty() && files.all { java.io.File(directory, it.name).exists() }

    companion object {
        /** The July 2024 export: the September 2025 one drops punctuation and
         *  number formatting, and clips the first syllable. */
        val senseVoice = ASRModel(
            id = "senseVoice", title = "SenseVoice-Small",
            repo = "csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17",
            mirror = "pengzhendong/sherpa-onnx-sense-voice-zh-en-ja-ko-yue",
            folder = "SenseVoice/int8-2024-07-17",
            files = listOf(
                File("tokens.txt", 315_894, "f449eb28dc567533d7fa59be34e2abca8784f771850c78a47fb731a31429a1dc"),
                File("model.int8.onnx", 239_233_841, "c71f0ce00bec95b07744e116345e33d8cbbe08cef896382cf907bf4b51a2cd51"),
            ),
        )

        val paraformer = ASRModel(
            id = "paraformer", title = "Streaming Paraformer",
            repo = "csukuangfj/sherpa-onnx-streaming-paraformer-bilingual-zh-en",
            mirror = "pengzhendong/sherpa-onnx-streaming-paraformer-bilingual-zh-en",
            folder = "Paraformer/streaming-bilingual-zh-en-int8",
            files = listOf(
                File("tokens.txt", 75_756, "59aba8873a2ed1e122c25fee421e25f283b63290efbde85c1f01a853d83cb6e6"),
                File("decoder.int8.onnx", 71_664_561, "f3cca9f77bb9d93c8fcbfb63ae617b6b1ee96818df3aa3b151c40658fe38594f"),
                File("encoder.int8.onnx", 165_462_184, "81a70226a8934e6ed92aa1d4fc486b428b5398e2f2619ed4897b7294cab90e9a"),
            ),
        )

        val fireRed = ASRModel(
            id = "fireRed", title = "FireRedASR-AED-L",
            repo = "csukuangfj/sherpa-onnx-fire-red-asr-large-zh_en-2025-02-16",
            mirror = "csukuangfj/sherpa-onnx-fire-red-asr-large-zh_en-2025-02-16",
            folder = "FireRedASR/large-zh_en-int8-2025-02-16",
            files = listOf(
                File("tokens.txt", 71_448, "6907215aeb034f6926b26bf8abfd650f756781622480a2342ec1f29b2072cafe"),
                File("decoder.int8.onnx", 445_469_383, "c08b9d0297ed17ad84087085e27a4adedcc4e8b3ef14770369f1665681cc507d"),
                File("encoder.int8.onnx", 1_293_430_814, "e60cfef737a0ea324846a64eca8b9dae35898f353f4e34b62ad7e536e2d86add"),
            ),
        )

        val punctuation = ASRModel(
            id = "punctuation", title = "CT-Transformer Punctuation",
            repo = "csukuangfj/sherpa-onnx-punct-ct-transformer-zh-en-vocab272727-2024-04-12",
            mirror = "csukuangfj/sherpa-onnx-punct-ct-transformer-zh-en-vocab272727-2024-04-12",
            folder = "Punctuation/ct-transformer-zh-en-2024-04-12",
            files = listOf(File("model.onnx", 294_372_519, "e93593a6dbd69a07f8734ef269dbe861a379755f8d1c8354719432116f2c44bd")),
        )
    }
}

/** Downloads of the model files, and what each model's state is. */
object ASRDownloads {
    sealed class Status {
        data object Missing : Status()
        data class Downloading(val fraction: Double) : Status()
        data object Ready : Status()
        data class Failed(val message: String) : Status()
    }

    private val states = sharedStateMapOf<String, Status>()
    private val tasks = mutableMapOf<String, Job>()
    private val main = MainScope()

    private val fetch by lazy { ModelFetch() }

    fun status(model: ASRModel): Status =
        states[model.id] ?: (if (model.isInstalled) Status.Ready else Status.Missing)

    /** Main thread. `quietly`: started by a dictation rather than a tap,
     *  so only on Wi-Fi (or another network that isn't metered), and a
     *  failure leaves the model missing, to be tried again by the next
     *  dictation, rather than showing an error in Settings. */
    fun start(model: ASRModel, quietly: Boolean = false) {
        if (tasks[model.id] != null || status(model) == Status.Ready) return
        if (quietly && !unmetered()) return
        states[model.id] = Status.Downloading(0.0)
        tasks[model.id] = main.launch {
            try {
                withContext(Dispatchers.IO) {
                    model.directory.mkdirs()
                }
                fetch.fetch(model, model.directory) { fraction ->
                    main.launch {
                        if (states[model.id] is Status.Downloading) states[model.id] = Status.Downloading(fraction)
                    }
                }
                states[model.id] = Status.Ready
            } catch (e: CancellationException) {
                // What came stays for the next try, unless the reader gave it up.
                model.files.forEach { java.io.File(model.path(it.name + ".part")).delete() }
                states[model.id] = if (model.isInstalled) Status.Ready else Status.Missing
            } catch (e: Throwable) {
                states[model.id] = when {
                    quietly -> if (model.isInstalled) Status.Ready else Status.Missing
                    e is ModelFetch.Unreachable -> Status.Failed("Couldn't reach the download server")
                    else -> Status.Failed(e.message ?: "The download failed.")
                }
            }
            tasks.remove(model.id)
        }
    }

    fun cancel(model: ASRModel) {
        tasks[model.id]?.cancel()
    }

    private fun unmetered(): Boolean {
        val cm = Platform.context.getSystemService(android.content.Context.CONNECTIVITY_SERVICE) as? android.net.ConnectivityManager ?: return false
        return cm.activeNetwork != null && !cm.isActiveNetworkMetered
    }

    fun remove(model: ASRModel) {
        tasks[model.id]?.cancel()
        LocalRecognizers.unloadAll()
        model.directory.deleteRecursively()
        states[model.id] = Status.Missing
    }
}

// MARK: - Loaded models

/** Loaded models, shared by every dictation: loading one takes a second or
 *  more and hundreds of MB, so it stays until memory runs short, a model is
 *  removed, or another recognizer is loaded (only one at a time, beside the
 *  punctuation model). */
object LocalRecognizers {
    private val lock = Any()
    private val cache = mutableMapOf<String, Any>()
    private var memoryWatch: ComponentCallbacks2? = null

    /** Slow on first use: call off the main thread. */
    @Suppress("UNCHECKED_CAST")
    fun <T : Any> get(model: ASRModel, recognizer: Boolean = true, make: () -> T): T = synchronized(lock) {
        (cache[model.id] as? T)?.let { return it }
        if (recognizer) {
            val evicted = cache.filterKeys { it != ASRModel.punctuation.id }
            evicted.keys.forEach { cache.remove(it) }
            evicted.values.forEach(::dispose)
        }
        val made = try {
            make()
        } catch (e: Throwable) {
            throw IllegalStateException("The ${model.title} model couldn't be loaded. Download it again in Settings → Voice Input.")
        }
        cache[model.id] = made
        if (memoryWatch == null) {
            val watch = object : ComponentCallbacks2 {
                override fun onTrimMemory(level: Int) {
                    if (level >= ComponentCallbacks2.TRIM_MEMORY_RUNNING_LOW) unloadAll()
                }
                override fun onConfigurationChanged(newConfig: Configuration) {}
                @Deprecated("Deprecated in Java")
                override fun onLowMemory() = unloadAll()
            }
            Platform.context.registerComponentCallbacks(watch)
            memoryWatch = watch
        }
        made
    }

    fun unloadAll() {
        val all = synchronized(lock) { cache.values.toList().also { cache.clear() } }
        all.forEach(::dispose)
    }

    /** Per model, the dictations using it now. */
    private val holds = mutableMapOf<String, Int>()

    /** A dictation is about to use the model: keep it while it does. */
    fun hold(model: ASRModel) = synchronized(lock) { holds[model.id] = (holds[model.id] ?: 0) + 1 }

    /** The dictation is over: the model goes as soon as nothing holds it
     *  (onnxruntime keeps about 900 MB for SenseVoice). */
    fun release(model: ASRModel) {
        val gone = synchronized(lock) {
            val left = maxOf((holds[model.id] ?: 0) - 1, 0)
            holds[model.id] = left
            if (left == 0) cache.remove(model.id) else null
        }
        gone?.let(::dispose)
    }

    fun isLoaded(model: ASRModel): Boolean = synchronized(lock) { cache[model.id] != null }

    private fun dispose(o: Any) {
        runCatching {
            when (o) {
                is OfflineASR -> o.release()
                is Punctuator -> o.release()
                is StreamingASR -> o.release()
            }
        }
    }
}

/** A model that hears a whole stretch of audio at once. */
class OfflineASR private constructor(private val recognizer: OfflineRecognizer) {
    companion object {
        private fun make(threads: Int, model: OfflineModelConfig): OfflineASR =
            OfflineASR(
                OfflineRecognizer(
                    null,
                    OfflineRecognizerConfig(
                        featConfig = FeatureConfig(sampleRate = 16000, featureDim = 80),
                        modelConfig = model.apply {
                            numThreads = threads
                            provider = "cpu"
                            debug = false
                        },
                        decodingMethod = "greedy_search",
                    ),
                ),
            )

        fun senseVoice(): OfflineASR {
            val m = ASRModel.senseVoice
            return LocalRecognizers.get(m) {
                make(2, OfflineModelConfig(
                    senseVoice = OfflineSenseVoiceModelConfig(
                        model = m.path("model.int8.onnx"),
                        language = "auto",
                        useInverseTextNormalization = true,
                    ),
                    tokens = m.path("tokens.txt"),
                ))
            }
        }

        fun fireRed(): OfflineASR {
            val m = ASRModel.fireRed
            return LocalRecognizers.get(m) {
                make(4, OfflineModelConfig(
                    fireRedAsr = OfflineFireRedAsrModelConfig(
                        encoder = m.path("encoder.int8.onnx"),
                        decoder = m.path("decoder.int8.onnx"),
                    ),
                    tokens = m.path("tokens.txt"),
                ))
            }
        }

        /** FireRedASR writes English in capitals (昨天是 MONDAY TODAY IS…):
         *  lower-case an all-capital word unless it reads as an acronym (PR,
         *  E S, API), that is, up to three letters, not a common word, and not
         *  inside a run of words being lower-cased (THE DAY AFTER). */
        fun lowercasingShouts(text: String): String {
            // Words and what lies between them, alternating, starting with a gap.
            val gaps = mutableListOf(StringBuilder())
            val words = mutableListOf<StringBuilder>()
            for (ch in text) {
                if (ch.code < 128 && ch.isLetter()) {
                    if (words.size < gaps.size) words.add(StringBuilder())
                    words.last().append(ch)
                } else {
                    if (gaps.size == words.size) gaps.add(StringBuilder())
                    gaps.last().append(ch)
                }
            }
            val w = words.map { it.toString() }
            val g = gaps.map { it.toString() }
            val shouting = w.map { it == it.uppercase() }
            val lower = BooleanArray(w.size) { shouting[it] && (w[it].length >= 4 || w[it] in commonShort) }
            // Spread along a phrase: neighbours apart by spaces alone.
            var changed = true
            while (changed) {
                changed = false
                for (i in w.indices) {
                    if (lower[i] || !shouting[i]) continue
                    val joinedBefore = i > 0 && lower[i - 1] && g[i].all { it == ' ' }
                    val joinedAfter = i + 1 < w.size && lower[i + 1] && g[i + 1].all { it == ' ' }
                    if (joinedBefore || joinedAfter) {
                        lower[i] = true
                        changed = true
                    }
                }
            }
            val out = StringBuilder()
            for (i in g.indices) {
                out.append(g[i])
                if (i < w.size) out.append(if (lower[i]) w[i].lowercase() else w[i])
            }
            return out.toString()
        }

        private val commonShort = setOf(
            "A", "I", "AN", "AM", "AS", "AT", "BE", "BY", "DO", "GO", "HE", "IF", "IN", "IS", "IT", "ME", "MY", "NO",
            "OF", "OK", "ON", "OR", "SO", "TO", "UP", "US", "WE", "AND", "ARE", "BUT", "CAN", "DID", "FOR", "GET",
            "HAS", "HOW", "ITS", "LET", "NOT", "NOW", "OUR", "OUT", "SEE", "SHE", "THE", "TOO", "TRY", "USE", "WAS",
            "WHO", "WHY", "YES", "YOU",
        )
    }

    fun release() = recognizer.release()

    /** 16 kHz mono samples in, words out. */
    fun transcribe(samples: FloatArray): String {
        val stream = recognizer.createStream()
        try {
            stream.acceptWaveform(samples, 16000)
            recognizer.decode(stream)
            return recognizer.getResult(stream).text.trim()
        } finally {
            stream.release()
        }
    }
}

/** Punctuation for a model that writes none. */
class Punctuator private constructor(private val punctuation: OfflinePunctuation) {
    companion object {
        fun shared(): Punctuator = LocalRecognizers.get(ASRModel.punctuation, recognizer = false) {
            Punctuator(
                OfflinePunctuation(
                    null,
                    OfflinePunctuationConfig(
                        OfflinePunctuationModelConfig(
                            ctTransformer = ASRModel.punctuation.path("model.onnx"),
                            numThreads = 1,
                            debug = false,
                            provider = "cpu",
                        ),
                    ),
                ),
            )
        }
    }

    fun release() = punctuation.release()

    fun punctuate(text: String): String =
        if (text.isEmpty()) text else runCatching { punctuation.addPunctuation(text) }.getOrDefault(text)
}

/** A streaming model: audio goes in as it arrives, words come out as they
 *  are recognized, and it says where a sentence ends. */
class StreamingASR private constructor(val recognizer: OnlineRecognizer) {
    companion object {
        fun shared(): StreamingASR = LocalRecognizers.get(ASRModel.paraformer) {
            val m = ASRModel.paraformer
            StreamingASR(
                OnlineRecognizer(
                    null,
                    OnlineRecognizerConfig(
                        featConfig = FeatureConfig(sampleRate = 16000, featureDim = 80),
                        modelConfig = OnlineModelConfig(
                            paraformer = OnlineParaformerModelConfig(
                                encoder = m.path("encoder.int8.onnx"),
                                decoder = m.path("decoder.int8.onnx"),
                            ),
                            tokens = m.path("tokens.txt"),
                            numThreads = 2,
                            provider = "cpu",
                            debug = false,
                        ),
                        // A sentence ends at a pause of over a second after
                        // speech; a long run without a pause is cut at 20 s.
                        endpointConfig = EndpointConfig(
                            rule1 = EndpointRule(false, 2.4f, 0f),
                            rule2 = EndpointRule(true, 1.2f, 0f),
                            rule3 = EndpointRule(false, 0f, 20f),
                        ),
                        enableEndpoint = true,
                        decodingMethod = "greedy_search",
                    ),
                ),
            )
        }
    }

    fun release() = recognizer.release()
}

/** Stretches of Chinese run together; stretches of a spaced language get a
 *  space between them. */
internal fun joinStretches(a: String, b: String): String {
    if (a.isEmpty()) return b
    if (b.isEmpty()) return a
    val spaced = a.last().code < 128 && b.first().code < 128
    return if (spaced) "$a $b" else a + b
}

// MARK: - Whole-stretch pipe (SenseVoice, FireRedASR)

class OfflinePipe private constructor(
    /** How often the stretch so far is decoded again; a pass still running
     *  when the next is due skips it, so a slow model simply updates less
     *  often. A slow model also gets shorter stretches, so the last one,
     *  decoded after the reader stops, comes back soon. */
    private val intervalMs: Long,
    softCut: Double,
    hardCut: Double,
    private val tidy: (String) -> String = { it },
    private val load: () -> Pair<OfflineASR, Punctuator?>,
) : DictationPipe {
    companion object {
        private const val RATE = 16000
        /** One decoder thread for every pipe: passes queue behind each other. */
        private val decoder = Executors.newSingleThreadExecutor { Thread(it, "alma-offline-asr") }.asCoroutineDispatcher()

        fun senseVoice() = OfflinePipe(600, softCut = 12.0, hardCut = 25.0) { OfflineASR.senseVoice() to null }

        fun fireRed() = OfflinePipe(900, softCut = 7.0, hardCut = 15.0, tidy = OfflineASR::lowercasingShouts) {
            OfflineASR.fireRed() to Punctuator.shared()
        }

        /** The last third of a second is near silence: a place to cut. */
        private fun endsQuiet(s: FloatArray): Boolean {
            val n = RATE / 3
            if (s.size <= n) return false
            var sum = 0.0
            for (i in s.size - n until s.size) sum += s[i] * s[i]
            return sqrt(sum / n) < 0.01
        }
    }

    /** A stretch longer than this is closed at the next pause… */
    private val softCut = (softCut * RATE).toInt()
    /** …and at this length regardless (the models are trained on short clips). */
    private val hardCut = (hardCut * RATE).toInt()
    private val mic = MicTap()
    private val lock = Any()
    private var recognizer: OfflineASR? = null
    private var punctuator: Punctuator? = null
    /** The current stretch, and what is settled before it. */
    private var samples = FloatArray(RATE * 4)
    private var count = 0
    private var settled = ""
    private var decodedCount = 0
    private var decoding = false
    private var ticker: Job? = null
    private var onText: ((String) -> Unit)? = null
    @Volatile private var stopped = false
    private val scope = CoroutineScope(Dispatchers.Default)

    override suspend fun start(onText: (String) -> Unit, onLevel: (Double) -> Unit, onError: (String) -> Unit) {
        this.onText = onText
        val (r, p) = withContext(decoder) { load() }
        recognizer = r
        punctuator = p
        if (stopped) return
        mic.start(onLevel) { buf, n ->
            synchronized(lock) {
                if (count + n > samples.size) samples = samples.copyOf(maxOf(samples.size * 2, count + n))
                for (i in 0 until n) samples[count + i] = buf[i] / 32768f
                count += n
            }
        }
        ticker = scope.launch {
            while (isActive) {
                delay(intervalMs)
                tick()
            }
        }
    }

    private fun words(recognizer: OfflineASR, samples: FloatArray): String {
        val text = tidy(runCatching { recognizer.transcribe(samples) }.getOrDefault(""))
        return punctuator?.punctuate(text) ?: text
    }

    /** Decode the stretch so far, unless a pass is already running. */
    private fun tick() {
        val snapshot: FloatArray
        val recognizer: OfflineASR
        synchronized(lock) {
            val r = this.recognizer
            if (stopped || decoding || r == null || count <= decodedCount || count < RATE / 3) return
            recognizer = r
            decoding = true
            snapshot = samples.copyOf(count)
        }
        scope.launch(decoder) {
            val text = words(recognizer, snapshot)
            val shown: String
            synchronized(lock) {
                decoding = false
                if (stopped) return@launch
                decodedCount = snapshot.size
                val cut = snapshot.size >= hardCut || (snapshot.size >= softCut && endsQuiet(snapshot))
                if (cut) {
                    settled = joinStretches(settled, text)
                    // Drop the decoded stretch; what arrived during the pass stays.
                    val rest = count - snapshot.size
                    System.arraycopy(samples, snapshot.size, samples, 0, rest)
                    count = rest
                    decodedCount = 0
                }
                shown = if (cut) settled else joinStretches(settled, text)
            }
            onText?.invoke(shown)
        }
    }

    override suspend fun finish(): String? {
        mic.stop()
        ticker?.cancel()
        ticker = null
        val (snapshot, settled, recognizer) = synchronized(lock) { Triple(samples.copyOf(count), this.settled, this.recognizer) }
        recognizer ?: return null
        // Behind any pass still running, on the same thread.
        return withContext(decoder) {
            val tail = if (snapshot.size >= RATE / 5) words(recognizer, snapshot) else ""
            joinStretches(settled, tail)
        }
    }

    override fun stop() {
        synchronized(lock) { stopped = true }
        mic.stop()
        ticker?.cancel()
        ticker = null
    }
}

// MARK: - Streaming pipe (Paraformer)

/** Audio is fed to the stream as it arrives, on one thread that owns the
 *  stream and the words; each sentence is punctuated once it ends. */
class StreamingPipe : DictationPipe {
    private companion object {
        const val RATE = 16000
    }

    private val mic = MicTap()
    private val executor = Executors.newSingleThreadExecutor { Thread(it, "alma-streaming-asr") }
    private val queue = executor.asCoroutineDispatcher()
    @Volatile private var stopped = false
    // Owned by `queue`.
    private var recognizer: StreamingASR? = null
    private var punctuator: Punctuator? = null
    private var stream: OnlineStream? = null
    private var settled = ""
    private var shown = ""
    private var onText: ((String) -> Unit)? = null

    override suspend fun start(onText: (String) -> Unit, onLevel: (Double) -> Unit, onError: (String) -> Unit) {
        withContext(queue) {
            val r = StreamingASR.shared()
            punctuator = Punctuator.shared()
            stream = r.recognizer.createStream("")
            recognizer = r
            this@StreamingPipe.onText = onText
        }
        if (stopped) return
        mic.start(onLevel) { buf, n ->
            // The tap reuses its buffer: copy before handing it over.
            val chunk = FloatArray(n) { buf[it] / 32768f }
            runCatching { executor.execute { feed(chunk) } }
        }
    }

    /** On `queue`: take audio, decode what is ready, and close the sentence
     *  at a pause. */
    private fun feed(chunk: FloatArray) {
        val recognizer = recognizer ?: return
        val stream = stream ?: return
        if (stopped) return
        stream.acceptWaveform(chunk, RATE)
        decode(recognizer, stream)
        val text = current(recognizer, stream)
        if (recognizer.recognizer.isEndpoint(stream)) {
            if (text.isNotEmpty()) settled = joinStretches(settled, punctuator?.punctuate(text) ?: text)
            recognizer.recognizer.reset(stream)
            report(settled)
        } else {
            report(joinStretches(settled, text))
        }
    }

    private fun decode(recognizer: StreamingASR, stream: OnlineStream) {
        while (recognizer.recognizer.isReady(stream)) recognizer.recognizer.decode(stream)
    }

    private fun current(recognizer: StreamingASR, stream: OnlineStream): String =
        recognizer.recognizer.getResult(stream).text.trim()

    private fun report(text: String) {
        if (text == shown) return
        shown = text
        onText?.invoke(text)
    }

    override suspend fun finish(): String? {
        mic.stop()
        return withContext(queue) {
            val recognizer = recognizer ?: return@withContext null
            val stream = stream ?: return@withContext null
            // Paraformer looks ahead: a little silence lets it emit the last
            // words before the input closes.
            stream.acceptWaveform(FloatArray(RATE * 4 / 5), RATE)
            stream.inputFinished()
            decode(recognizer, stream)
            val text = current(recognizer, stream)
            if (text.isEmpty()) settled else joinStretches(settled, punctuator?.punctuate(text) ?: text)
        }
    }

    override fun stop() {
        stopped = true
        mic.stop()
        runCatching {
            executor.execute {
                runCatching { stream?.release() }
                stream = null
                recognizer = null
            }
            executor.shutdown()
        }
    }
}
