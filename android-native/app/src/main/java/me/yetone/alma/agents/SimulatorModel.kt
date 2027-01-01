// An iOS Simulator or Android emulator on the computer, on the phone: its
// screen edge to edge and the phone's finger as its finger, so app work can
// go on away from the desk. Talks to `/ws/simulator/<udid>` (simulator-live.ts): a `status`
// (booting, live, gone), JPEG `frame`s each time the simulator's screen
// changes until a WebRTC upgrade carries them as video, and `touch`,
// `button`, `key` and `text` going up. Positions are fractions (0…1) of the
// simulator's screen.

package me.yetone.alma.agents

import android.graphics.BitmapFactory
import android.os.SystemClock
import android.util.Base64
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import kotlin.math.pow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import me.yetone.alma.app.AppModel
import me.yetone.alma.artifacts.BrowserRTC
import me.yetone.alma.networking.Backend
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.relay.SocketMessage
import me.yetone.alma.support.DevFlags
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.Log
import org.webrtc.VideoTrack

/** One simulator the Mac can run (`GET /api/simulators`). */
data class SimulatorDevice(
    val udid: String,
    val name: String,
    val state: String,
    val runtime: String = "",
    val family: String = "other",
) {
    val booted: Boolean get() = state == "Booted"
    /** Android emulators come as `android:<avd>` and take Back, not Siri or Shake. */
    val android: Boolean get() = udid.startsWith("android:")
    val symbol: String get() = if (android) "smartphone" else if (family == "iPad") "ipad" else "iphone"

    companion object {
        fun from(json: JsonValue): SimulatorDevice? {
            val udid = json["udid"]?.string ?: return null
            val name = json["name"]?.string ?: return null
            return SimulatorDevice(
                udid = udid,
                name = name,
                state = json["state"]?.string ?: "",
                runtime = json["runtime"]?.string ?: "",
                family = json["family"]?.string ?: "other",
            )
        }
    }
}

object SimulatorAPI {
    suspend fun list(backend: Backend): List<SimulatorDevice> {
        val r = backend.get("/api/simulators")
        val devices = r.json?.get("devices")?.array
        if (!r.isOK || devices == null) {
            throw IllegalStateException(r.json?.get("error")?.string ?: "The computer has no simulators")
        }
        return devices.mapNotNull { SimulatorDevice.from(it) }
    }

    suspend fun shutdown(backend: Backend, udid: String) {
        backend.post("/api/simulators/$udid/shutdown", JsonValue.of())
    }
}

class SimulatorLiveModel(private val app: AppModel, val device: SimulatorDevice) {
    /** "connecting", "booting", "waiting" (booted, no screen yet), "live", "gone", "error". */
    var state: String by mutableStateOf("connecting")
        private set
    var frame: ImageBitmap? by mutableStateOf(null)
        private set
    /** The simulator's screen in frame pixels: the coordinate space of input. */
    var screenSize: Size by mutableStateOf(Size.Zero)
        private set
    var lastError: String? by mutableStateOf(null)
        private set
    /** Frames drawn over the last second. */
    var fps: Int by mutableStateOf(0)
        private set

    var videoTrack: VideoTrack? by mutableStateOf(null)
        private set
    var rtcState: String by mutableStateOf("idle")
        private set
    var videoReady by mutableStateOf(false)
    val rtcActive: Boolean get() = rtcState == "connected" && videoTrack != null && videoReady
    val hasPicture: Boolean get() = frame != null || rtcActive

    private var rtc: BrowserRTC? = null
    private var rtcAttempts = 0
    private var rtcStats: Int? = null
    private var videoWatchdog: Job? = null
    private var socket: BackendSocket? = null
    private var socketLoop: Job? = null
    private var decoding = false
    private var pendingFrame: ByteArray? = null
    private var framesThisSecond = 0
    private var fpsTimer: Job? = null
    private var routeWatch: Job? = null
    private var backoff: Job? = null
    private var lastMoveAt = 0L
    private var redialedAt = 0L

    // MARK: - Lifetime

    fun start() {
        if (socketLoop != null) return
        val backend = app.api?.backend ?: return
        lastError = null
        // iOS hangs this on `app.onRedial`; here the tunnel's route is
        // observable state, so a change of it (relay ⇄ LAN, or back from
        // nothing) is the same signal without touching AppModel.
        routeWatch = app.scope.launch {
            snapshotFlow { app.route }.drop(1).collect { tunnelMoved() }
        }
        val udid = device.udid
        socketLoop = app.scope.launch {
            var attempt = 0
            while (isActive) {
                try {
                    val s = backend.socket("/ws/simulator/$udid")
                    socket = s
                    attempt = 0
                    for (m in s.messages) {
                        val text = (m as? SocketMessage.Text)?.text ?: continue
                        val json = JsonValue.parse(text) ?: continue
                        handle(json)
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Throwable) {
                    lastError = me.yetone.alma.support.ErrorText.of(e, e.toString())
                }
                if (!isActive) return@launch
                socket = null
                stopRTC("closed")
                rtcAttempts = 0
                if (state == "gone") return@launch
                state = "connecting"
                // A socket closed by the tunnel moving redials straight away.
                if (SystemClock.elapsedRealtime() - redialedAt < 3000) {
                    redialedAt = 0
                    attempt = 0
                    continue
                }
                attempt += 1
                val wait = minOf(8.0, 1.6.pow((attempt - 1).toDouble()))
                val sleeper = launch { delay((wait * 1000).toLong()) }
                backoff = sleeper
                sleeper.join()
                backoff = null
            }
        }
        fpsTimer = app.scope.launch {
            while (isActive) {
                delay(1000)
                fps = if (rtcActive) (rtcStats ?: fps) else framesThisSecond
                framesThisSecond = 0
            }
        }
    }

    /** The tunnel came back or moved between the relay and the LAN: a socket
     *  waiting out its backoff dials now. */
    private fun tunnelMoved() {
        redialedAt = SystemClock.elapsedRealtime()
        backoff?.cancel()
    }

    fun stop() {
        routeWatch?.cancel()
        routeWatch = null
        backoff?.cancel()
        socketLoop?.cancel()
        socketLoop = null
        fpsTimer?.cancel()
        fpsTimer = null
        stopRTC("closed")
        socket?.let { s -> app.scope.launch { try { s.close() } catch (_: Throwable) {} } }
        socket = null
    }

    fun reconnect() {
        stop()
        state = "connecting"
        start()
    }

    private fun handle(json: JsonValue) {
        when (json["type"]?.string) {
            "status" -> {
                state = json["state"]?.string ?: state
                val err = json["error"]?.string
                if (err != null) lastError = err else if (state == "live") lastError = null
                if (state == "live") requestRTC()
            }
            "viewport" -> {
                val w = json["width"]?.double
                val h = json["height"]?.double
                if (w != null && h != null && w > 0 && h > 0) screenSize = Size(w.toFloat(), h.toFloat())
            }
            "frame" -> {
                val b64 = json["data"]?.string ?: return
                val data = try { Base64.decode(b64, Base64.DEFAULT) } catch (_: Throwable) { return }
                enqueue(data)
            }
            "rtc_offer" -> {
                val sdp = json["sdp"]?.string ?: return
                val rtc = rtc ?: return
                rtc.accept(sdp, json["iceServers"], DevFlags.rtcRelayOnly)
            }
            "rtc_ice" -> json["candidate"]?.let { rtc?.add(it) }
            "rtc" -> {
                val s = json["state"]?.string ?: ""
                if (s == "failed" || s == "closed" || s == "unavailable") stopRTC(s)
            }
            "rtc_stats" -> rtcStats = json["fps"]?.int
            "error" -> lastError = json["message"]?.string
        }
    }

    // MARK: - WebRTC upgrade (the relay can't carry 60 JPEGs a second)

    private fun requestRTC() {
        if (DevFlags.rtcDisabled || rtc != null || socket == null || rtcAttempts >= 3) return
        rtcAttempts += 1
        videoReady = false
        rtcState = "connecting"
        rtc = BrowserRTC { event ->
            when (event) {
                is BrowserRTC.Event.Answer -> sendOnSocket(JsonValue.of("type" to "rtc_answer", "sdp" to event.sdp))
                is BrowserRTC.Event.Ice -> sendOnSocket(JsonValue.of("type" to "rtc_ice", "candidate" to event.json))
                is BrowserRTC.Event.State -> {
                    Log.view.debug("[SimulatorLive] rtc ${event.name}")
                    rtcState = event.name
                    if (event.name == "connected") watchForVideo()
                    if (event.name == "failed" || event.name == "closed") stopRTC(event.name)
                }
                is BrowserRTC.Event.Track -> videoTrack = event.track
                is BrowserRTC.Event.InputChannelOpen -> {}
            }
        }
        sendOnSocket(JsonValue.of("type" to "rtc_start", "relayOnly" to DevFlags.rtcRelayOnly))
    }

    /** No first video frame soon after connecting: stay on stills. */
    private fun watchForVideo() {
        videoWatchdog?.cancel()
        videoWatchdog = app.scope.launch {
            delay(5000)
            if (!isActive || rtcState != "connected" || videoReady) return@launch
            rtcAttempts = 3
            stopRTC("failed")
        }
    }

    private fun stopRTC(s: String) {
        videoWatchdog?.cancel()
        videoWatchdog = null
        val had = rtc != null
        rtc?.close()
        rtc = null
        videoTrack = null
        videoReady = false
        rtcStats = null
        rtcState = if (had) s else "idle"
        if (had) sendOnSocket(JsonValue.of("type" to "rtc_stop"))
    }

    // MARK: - Frames

    private fun enqueue(data: ByteArray) {
        pendingFrame = data
        if (decoding) return
        decoding = true
        app.scope.launch { drainFrames() }
    }

    private suspend fun drainFrames() {
        while (true) {
            val data = pendingFrame ?: break
            pendingFrame = null
            val image = withContext(Dispatchers.Default) {
                try { BitmapFactory.decodeByteArray(data, 0, data.size)?.also { it.prepareToDraw() } } catch (_: Throwable) { null }
            }
            if (image != null) {
                frame = image.asImageBitmap()
                framesThisSecond += 1
                if (screenSize == Size.Zero) screenSize = Size(image.width.toFloat(), image.height.toFloat())
                if (state != "live") state = "live"
            }
        }
        decoding = false
    }

    // MARK: - Input

    private fun send(msg: JsonValue) {
        val rtc = rtc
        if (rtc != null && rtcState == "connected" && rtc.send(msg)) return
        sendOnSocket(msg)
    }

    private fun sendOnSocket(msg: JsonValue) {
        val socket = socket ?: return
        app.scope.launch { try { socket.send(msg.text) } catch (_: Throwable) {} }
    }

    private fun round4(v: Float): Double = Math.rint(v.coerceIn(0f, 1f).toDouble() * 10_000) / 10_000

    /** A finger at `p`, a fraction (0…1) of the simulator's screen, and a
     *  second one at `p2` for a pinch. Moves go at most 60 a second: the
     *  simulator draws no faster. */
    fun touch(phase: String, p: Offset, p2: Offset? = null) {
        if (phase == "move") {
            val now = SystemClock.uptimeMillis()
            if (now - lastMoveAt < 1000 / 60) return
            lastMoveAt = now
        }
        val pairs = mutableListOf<Pair<String, Any?>>("type" to "touch", "phase" to phase, "x" to round4(p.x), "y" to round4(p.y))
        if (p2 != null) {
            pairs += "x2" to round4(p2.x)
            pairs += "y2" to round4(p2.y)
        }
        send(JsonValue.of(*pairs.toTypedArray()))
    }

    fun button(name: String) = send(JsonValue.of("type" to "button", "name" to name))

    /** Typed text goes in by pasting, so the simulator's own input method
     *  (pinyin, say) never rewrites what the phone's keyboard produced. */
    fun type(text: String) {
        if (text.isEmpty()) return
        send(JsonValue.of("type" to "text", "text" to text))
    }

    /** A key by its HID usage (40 Return, 42 Delete, 43 Tab, 79…82 arrows). */
    fun key(usage: Int, mods: List<Int> = emptyList()) =
        send(JsonValue.of("type" to "key", "usage" to usage, "mods" to mods))

    fun appearance(dark: Boolean) = send(JsonValue.of("type" to "appearance", "value" to if (dark) "dark" else "light"))

    /** A quarter turn to the left; the picture comes back turned, its viewport too. */
    fun rotate() = send(JsonValue.of("type" to "rotate", "dir" to "left"))

    fun shake() = send(JsonValue.of("type" to "shake"))
}
