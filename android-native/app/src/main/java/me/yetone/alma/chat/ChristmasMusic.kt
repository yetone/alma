// The Christmas music, as on iOS (Chat/ChristmasMusic.swift) and desktop
// (cvXmasMusic in chatview_christmas.go): while it is Christmas and a chat
// with a stocking is on screen, Jingle Bells goes round, and the stocking has
// its switch. A phone is asked for less than a computer: by itself the music
// keeps to a silenced ringer and never starts over another app's; only a tap
// on the switch does.

package me.yetone.alma.chat

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.media.MediaMetadataRetriever
import android.media.MediaPlayer
import android.net.ConnectivityManager
import android.os.Handler
import android.os.Looper
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import java.io.File
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.async
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import me.yetone.alma.artifacts.Dictation
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.Log
import me.yetone.alma.support.Platform
import okhttp3.OkHttpClient
import okhttp3.Request

/** When it plays. Everything here is on the main thread. */
internal class ChristmasMusic(internal var world: World, private val scope: CoroutineScope, private val christmas: () -> Boolean = { Christmas.isOn() }) {
    /** What it asks of the phone; a test has its own. */
    interface World {
        /** The reader's choice, kept. */
        var muted: Boolean
        /** Something else is to be heard, or, unless [asked], nothing is. */
        fun occupied(asked: Boolean): Boolean
        /** Alma itself is reading, playing or listening; snapshot state. */
        fun busy(): Boolean
        /** The tune, fetched once; null when it can't be now. */
        suspend fun file(asked: Boolean): File?
        val playing: Boolean
        fun play(file: File)
        /** [waiting]: the phone says when to go on ([resume]). */
        fun pause(waiting: Boolean = false)
    }

    private var muted by mutableStateOf(world.muted)
    /** Not now, until the switch is tapped or the chat is opened again:
     *  another app was playing, or the headphones came out. */
    private var held by mutableStateOf(false)

    /** The switch on the stocking: whether it plays, or is about to. */
    val isOn: Boolean get() = !muted && !held

    /** The app is on screen. */
    var front = true
        set(v) {
            if (field == v) return
            field = v
            looked = false
            // Taken in another app, a call isn't said to be over.
            if (interrupted) held = false
            interrupted = false
            watch()
            refresh()
        }

    private val chats = HashSet<Any>()
    /** Turned on by hand: played with the ringer silenced, too. */
    private var asked = false
    /** Held by a call, which gives it back. */
    private var interrupted = false
    /** Nothing else was playing when it began. Not asked again until the chat
     *  or the app is back: the phone would name Alma's own last sound, too. */
    private var looked = false
    private var starting: Job? = null
    private var watching: Job? = null

    /** A chat with a stocking in it came on screen, or left it. */
    fun show(chat: Any, on: Boolean) {
        if (!(if (on) chats.add(chat) else chats.remove(chat))) return
        if (chats.isEmpty()) {
            held = false
            interrupted = false
            looked = false
        }
        watch()
        refresh()
    }

    /** The switch. */
    fun toggle() {
        if (isOn) {
            muted = true
            asked = false
        } else {
            muted = false
            held = false
            interrupted = false
            asked = true
        }
        world.muted = muted
        refresh(tapped = true)
    }

    private val wanted: Boolean get() = chats.isNotEmpty() && isOn && front && christmas()
    private val clear: Boolean get() = wanted && !world.busy()

    /** Plays or stops, as things are now. */
    fun refresh(tapped: Boolean = false) {
        // The phone is still asked for the sound, to hear the call end.
        if (interrupted) return
        if (!clear) return stop()
        if (world.playing || !tapped && starting?.isActive == true) return
        starting?.cancel()
        starting = scope.launch {
            // The page slides in first, and another sound of Alma's ends.
            if (!tapped) delay(PATIENCE_MS)
            val look = !tapped && !looked
            if (look && world.occupied(asked)) return@launch hold()
            val file = world.file(asked) ?: return@launch
            if (!isActive || !clear) return@launch
            // Fetching it took a while.
            if (look && world.occupied(asked)) return@launch hold()
            looked = true
            world.play(file)
        }
    }

    /** Another app plays now, or the headphones came out: not until the
     *  reader asks. A sound of Alma's own only pauses it. */
    fun hold() {
        if (!clear) return
        held = true
        asked = false
        stop()
    }

    /** A call: until it is over. */
    fun interrupt() {
        if (!clear) return
        interrupted = true
        held = true
        starting?.cancel()
        world.pause(waiting = true)
    }

    fun resume() {
        if (!interrupted) return
        interrupted = false
        held = false
        refresh()
    }

    private fun stop() {
        starting?.cancel()
        starting = null
        world.pause()
    }

    /** While a chat is on screen: Alma's own sounds, and the clock, by which
     *  Christmas begins and ends and a tune that couldn't be fetched is tried
     *  again. */
    private fun watch() {
        if (chats.isEmpty() || !front) {
            watching?.cancel()
            watching = null
        } else if (watching == null) {
            watching = scope.launch {
                launch { snapshotFlow { world.busy() }.drop(1).collect { refresh() } }
                while (isActive) {
                    delay(60_000)
                    refresh()
                }
            }
        }
    }

    companion object {
        const val PATIENCE_MS = 800L
        val shared: ChristmasMusic by lazy {
            val phone = ChristmasPhone()
            ChristmasMusic(phone, MainScope()).also { phone.music = it }
        }
    }
}

/** MediaPlayer, the audio focus and the headphones. */
private class ChristmasPhone : ChristmasMusic.World {
    lateinit var music: ChristmasMusic
    private val audio = Platform.context.getSystemService(Context.AUDIO_SERVICE) as AudioManager
    private val scope = MainScope()
    private var player: MediaPlayer? = null
    private var prepared = false
    private var fade: Job? = null
    /** Where it was left. */
    private var at = 0
    private var focused = false
    private var listening = false

    override var muted: Boolean
        get() = Defaults.bool(MUTED)
        set(v) = Defaults.set(MUTED, v)

    override fun occupied(asked: Boolean): Boolean =
        audio.isMusicActive || !asked && audio.ringerMode != AudioManager.RINGER_MODE_NORMAL

    override fun busy(): Boolean = VoiceOut.activeId != null || VoicePlayback.playing || VoicePlayback.loading ||
        Dictation.anyActive || FileViewer.shown is FileViewer.Video

    override suspend fun file(asked: Boolean): File? = ChristmasTune.file(asked)

    override var playing = false
        private set

    private val attributes = AudioAttributes.Builder()
        .setUsage(AudioAttributes.USAGE_MEDIA)
        .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
        .build()

    private val focus = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
        .setAudioAttributes(attributes)
        .setOnAudioFocusChangeListener({ change ->
            when (change) {
                AudioManager.AUDIOFOCUS_LOSS -> music.hold()
                AudioManager.AUDIOFOCUS_LOSS_TRANSIENT -> music.interrupt()
                AudioManager.AUDIOFOCUS_GAIN -> music.resume()
            }
        }, Handler(Looper.getMainLooper()))
        .build()

    /** The headphones came out: not into the room. */
    private val noisy = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) = music.hold()
    }

    override fun play(file: File) {
        if (audio.requestAudioFocus(focus) != AudioManager.AUDIOFOCUS_REQUEST_GRANTED) return
        focused = true
        val p = MediaPlayer()
        try {
            p.setAudioAttributes(attributes)
            p.setDataSource(file.path)
            p.isLooping = true
            p.setVolume(0f, 0f)
            p.setOnPreparedListener {
                if (player !== it) return@setOnPreparedListener
                prepared = true
                if (at > 0) it.seekTo(at)
                it.start()
                fade = scope.launch {
                    for (i in 1..12) {
                        delay(50)
                        runCatching { it.setVolume(VOLUME * i / 12, VOLUME * i / 12) }
                    }
                }
            }
            p.setOnErrorListener { it, what, extra ->
                Log.chat.error("christmas music: $what $extra")
                if (player === it) {
                    // Fetched again, next time.
                    file.delete()
                    at = 0
                    pause()
                }
                true
            }
            p.prepareAsync()
        } catch (e: Exception) {
            Log.chat.error("christmas music: ${e.message}")
            p.release()
            file.delete()
            return pause()
        }
        player = p
        playing = true
        Platform.context.registerReceiver(noisy, IntentFilter(AudioManager.ACTION_AUDIO_BECOMING_NOISY))
        listening = true
    }

    override fun pause(waiting: Boolean) {
        fade?.cancel()
        player?.let { p ->
            if (prepared) runCatching { at = p.currentPosition }
            p.release()
        }
        player = null
        prepared = false
        playing = false
        if (listening) Platform.context.unregisterReceiver(noisy)
        listening = false
        if (focused && !waiting) {
            focused = false
            audio.abandonAudioFocusRequest(focus)
        }
    }

    private companion object {
        const val MUTED = "christmas-music-muted"
        const val VOLUME = 0.7f
    }
}

/** The tune: the desktop's (see chatview_christmas.go), three megabytes, kept
 *  in the caches. */
internal object ChristmasTune {
    const val URL = "https://assets.alma.now/audios/jingle-bells.m4a"
    private val scope = MainScope()
    private var fetching: Deferred<File?>? = null

    /** [asked]: with Data Saver on, too. */
    suspend fun file(asked: Boolean): File? {
        val file = place(Platform.context.cacheDir)
        if (file.exists()) return file
        val net = Platform.context.getSystemService(Context.CONNECTIVITY_SERVICE) as? ConnectivityManager
        if (!asked && net?.isActiveNetworkMetered == true && net.restrictBackgroundStatus == ConnectivityManager.RESTRICT_BACKGROUND_STATUS_ENABLED) return null
        val job = fetching?.takeIf { it.isActive } ?: scope.async(Dispatchers.IO) { fetch(file) }.also { fetching = it }
        return job.await()
    }

    /** Where the tune is kept. Versions before 2027 kept another recording, as
     *  "jingle-bells.m4a": that one goes. */
    fun place(caches: File): File {
        val dir = File(caches, "christmas")
        File(dir, "jingle-bells.m4a").delete()
        return File(dir, "music-box.m4a")
    }

    private fun fetch(file: File): File? {
        val part = File(file.path + ".part")
        return try {
            file.parentFile?.mkdirs()
            val client = OkHttpClient.Builder().callTimeout(5, TimeUnit.MINUTES).build()
            client.newCall(Request.Builder().url(URL).build()).execute().use { r ->
                if (r.code != 200) return null
                part.outputStream().use { out -> r.body!!.byteStream().copyTo(out) }
            }
            // A login page of some Wi-Fi also answers 200.
            val sound = MediaMetadataRetriever().run {
                try {
                    setDataSource(part.path)
                    extractMetadata(MediaMetadataRetriever.METADATA_KEY_HAS_AUDIO) != null
                } finally {
                    release()
                }
            }
            file.takeIf { sound && part.renameTo(it) }
        } catch (e: Exception) {
            Log.chat.error("christmas music: not fetched: ${e.message}")
            null
        } finally {
            part.delete()
        }
    }
}

/** Plays while it is composed and the app is on screen. */
@Composable
internal fun ChristmasPlays() {
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    DisposableEffect(lifecycle) {
        val music = ChristmasMusic.shared
        val ear = Any()
        // Told, not composed: nothing recomposes once the app has left.
        val observer = LifecycleEventObserver { _, e ->
            if (e == Lifecycle.Event.ON_START) music.front = true else if (e == Lifecycle.Event.ON_STOP) music.front = false
        }
        lifecycle.addObserver(observer)
        music.show(ear, true)
        onDispose {
            lifecycle.removeObserver(observer)
            music.show(ear, false)
        }
    }
}
