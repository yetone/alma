// The phone's window onto the Mac's in-app browser. `/ws/iab/<threadId>`
// streams the sidebar browser's screencast as JPEG frames and takes taps,
// scrolls and typing back; this model keeps the latest decoded frame and
// the page's address, and speaks the socket's small JSON protocol.
//
// Frames are decoded off the main thread one at a time. A frame that lands
// while another is decoding replaces the one waiting, never queues behind
// it, so a slow link shows a late picture rather than a growing backlog.
//
// Once the socket is bound the model asks the Mac for a WebRTC upgrade: the
// same picture then arrives as an H.264 video track (BrowserRTC) and input
// goes out on its data channel, with the JPEG path kept warm underneath so
// a failed or dropped peer connection just falls back to it.

package me.yetone.alma.artifacts

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Paint
import android.util.Base64
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import java.net.URI
import kotlin.math.pow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import me.yetone.alma.app.AppModel
import me.yetone.alma.networking.BackendSocket
import me.yetone.alma.relay.SocketMessage
import me.yetone.alma.support.DevFlags
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.Log
import org.webrtc.VideoTrack

class BrowserLiveModel(private val app: AppModel) {
    /** The most recent frame, ready to draw. */
    var frame: ImageBitmap?
        get() = frameState
        private set(v) {
            frameState = v
            if (hasFrame != (v != null)) hasFrame = v != null
        }
    private var frameState: ImageBitmap? by mutableStateOf(null)

    /** Whether there is a frame: what views that only need to know read
     *  (`frame` changes many times a second, and every reader recomposes). */
    var hasFrame by mutableStateOf(false)
        private set
    /** CSS-pixel size of the page viewport the frame covers. */
    var frameSize: Size by mutableStateOf(Size.Zero)
        private set

    /** The page moved under the finger before the computer's frame shows it
     *  (`offset`, read by the view's draw, never by composition). */
    val pageScroll = BrowserPageScroll()

    /** The frame's top and bottom row colours (ARGB): what shows where the
     *  page has been moved past the frame's edge. */
    var frameEdges: Pair<Int, Int>? = null
        private set
    var url: String by mutableStateOf("")
        private set
    var title: String by mutableStateOf("")
        private set
    var loading by mutableStateOf(false)
        private set
    /** The Mac has a browser tab bound for this thread's workspace. */
    var bound by mutableStateOf(false)
        private set
    /** The socket is open (frames can arrive). */
    var connected by mutableStateOf(false)
        private set
    var lastError: String? by mutableStateOf(null)
        private set

    /** The sidebar's tab strip on the Mac; the page shown is always the
     *  active tab's. Empty until the Mac publishes one (no sidebar browser). */
    var tabs: List<BrowserTabInfo> by mutableStateOf(emptyList())
        private set
    var activeTabId: String by mutableStateOf("")
        private set
    val activeTab: BrowserTabInfo? get() = tabs.firstOrNull { it.id == activeTabId }
    /** The active tab exists but has no page yet (a fresh "+" tab). */
    val activeTabIsBlank: Boolean get() = activeTab?.url?.isEmpty() ?: false

    /** The WebRTC video track carrying the page, once the peer connection is
     *  up; the view draws it instead of `frame` after the first video frame. */
    var videoTrack: VideoTrack? by mutableStateOf(null)
        private set
    /** RTCPeerConnection state as reported by either side ("idle" before any attempt). */
    var rtcState: String by mutableStateOf("idle")
        private set
    /** The view has drawn at least one video frame, so the JPEG can go. */
    var videoReady by mutableStateOf(false)
    /**
     * Bumped with each page the Mac turns to (status): the views make their
     * video surface again, since it keeps showing the last frame it got, the
     * page before's, until the new page's video moves (Discord: EC — a new
     * tab still showed the last tab's page).
     */
    var videoEpoch by mutableStateOf(0)
        private set
    val rtcActive: Boolean get() = rtcState == "connected" && videoTrack != null && videoReady
    /**
     * After the Mac turns to a page, video waits for that page's first
     * JPEG: frames already on their way were the page before's (the Mac's
     * encoder kept refining its last picture), and the new surface took the
     * first of them for the new page (Discord: EC).
     */
    private var awaitingStill = false
    private var stillWait: Job? = null

    /** The video surface drew its first frame. */
    fun videoDrew() {
        if (awaitingStill) return
        videoReady = true
    }

    /**
     * The new page's still is in (or never came, from a Mac that sends none
     * while video is up): video made from here on is that page's, on a
     * surface made again so its first frame counts.
     */
    private fun stillArrived() {
        if (!awaitingStill) return
        awaitingStill = false
        stillWait?.cancel()
        stillWait = null
        videoEpoch++
        videoReady = false
    }

    private var rtc: BrowserRTC? = null
    private var rtcAttempts = 0
    private var rtcRetry: Job? = null
    private var socket: BackendSocket? = null
    private var socketLoop: Job? = null
    private var connectedFor: String? = null
    /** Views showing the page right now; the socket lives while any does. */
    private var holders = 0
    private var releaseTimer: Job? = null
    private var decoding = false
    private class PendingFrame(val data: ByteArray, val size: Size, val scrolled: Int?, val sy: Float?) {
        /** frameEpoch when it came in. */
        var epoch = 0
    }
    private var pendingFrame: PendingFrame? = null
    /** Bumped whenever the computer says which page is watched (status): a
     *  frame of the page before, still being decoded, is dropped instead of
     *  landing under the new tab's address (Discord: EC). */
    private var frameEpoch = 0
    private var scrollRemainder = Offset.Zero

    val host: String
        get() {
            val h = try { URI(url).host } catch (_: Throwable) { null } ?: return url
            return if (h.startsWith("www.")) h.drop(4) else h
        }

    // MARK: - Socket

    private fun pathFor(threadId: String) = "/ws/iab/$threadId"

    /** A view is showing the page: open the socket if it isn't. The Browser
     *  tab and the floating thumbnail share one connection, counted here,
     *  so handing the page from one to the other never drops it. */
    fun retain(threadId: String) = retainPath(pathFor(threadId))

    /** The same for any socket speaking this wire: a workspace's sidebar
     *  browser (`/ws/iab/<thread>`) or a tab of the computer's own Chrome
     *  (`/ws/chrome?tab=<id>`, the Remote Browser). */
    fun retainPath(path: String) {
        holders += 1
        releaseTimer?.cancel()
        releaseTimer = null
        connectPath(path)
    }

    /** A view stopped showing the page. The socket closes a moment later
     *  if nothing else holds it — long enough for the thumbnail to hand
     *  over to the tab (whose appear can land after the other's disappear). */
    fun release() {
        holders = maxOf(0, holders - 1)
        if (holders != 0) return
        releaseTimer?.cancel()
        releaseTimer = app.scope.launch {
            delay(600)
            if (!isActive || holders != 0) return@launch
            disconnect()
        }
    }

    fun connect(threadId: String) = connectPath(pathFor(threadId))

    fun connectPath(path: String) {
        if (connectedFor == path) return
        val backend = app.api?.backend ?: return
        disconnect()
        connectedFor = path
        lastError = null
        pageScroll.reset()
        socketLoop = app.scope.launch {
            // The Mac restarting (or the relay hiccupping) drops the socket;
            // while the tab is open, keep coming back so the page reappears
            // on its own instead of leaving a stale frame behind.
            var attempt = 0
            while (isActive) {
                try {
                    val s = backend.socket(path)
                    socket = s
                    connected = true
                    pageScroll.reset()
                    lastError = null
                    attempt = 0
                    sendViewSize()
                    pendingAddress?.let { pendingAddress = null; navigate(it) }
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
                if (connectedFor != path || !isActive) return@launch
                connected = false
                bound = false
                tabs = emptyList()
                stopRTC("closed")
                rtcAttempts = 0
                attempt += 1
                val wait = minOf(8.0, 1.0 * 1.6.pow((attempt - 1).toDouble()))
                delay((wait * 1000).toLong())
            }
        }
    }

    fun disconnect() {
        socketLoop?.cancel()
        socketLoop = null
        stopRTC("closed")
        rtcAttempts = 0
        socket?.let { s -> app.scope.launch { try { s.close() } catch (_: Throwable) {} } }
        socket = null
        connectedFor = null
        connected = false
        tabs = emptyList()
    }

    /** A stand-in page for headless runs: the hidden Mac instance never
     *  paints, so no screencast frame ever arrives and the touch surface
     *  (which only exists over a frame) could not be exercised. */
    private fun seedFakeFrame() {
        val bmp = Bitmap.createBitmap(1024, 768, Bitmap.Config.ARGB_8888)
        val c = Canvas(bmp)
        c.drawColor(android.graphics.Color.WHITE)
        val p = Paint().apply { color = android.graphics.Color.GRAY; strokeWidth = 1f }
        var y = 40
        while (y < 768) { c.drawLine(40f, y.toFloat(), 1024f - 40f, y.toFloat(), p); y += 80 }
        frame = bmp.asImageBitmap()
        frameSize = Size(1024f, 768f)
    }

    private fun handle(json: JsonValue) {
        when (json["type"]?.string) {
            "status" -> {
                frameEpoch++
                pendingFrame = null
                videoEpoch++
                videoReady = false
                bound = json["bound"]?.bool ?: false
                // The page before's picture goes too; the Mac sends the new
                // page's first one as a JPEG (k3_iablive.go still).
                if (bound) frame = null
                json["url"]?.string?.let { url = it }
                json["title"]?.string?.let { title = it }
                loading = json["loading"]?.bool ?: false
                json["error"]?.string?.let { lastError = it }
                if (!bound) { frame = null; frameSize = Size.Zero }
                stillWait?.cancel()
                awaitingStill = bound
                stillWait = if (bound) app.scope.launch {
                    delay(2_000)
                    stillArrived()
                } else null
                if (bound) requestRTC()
                if (bound && frame == null && DevFlags.browserFakeFrame) seedFakeFrame()
                noteVisit()
            }
            "page" -> {
                json["url"]?.string?.let { url = it }
                json["title"]?.string?.let { title = it }
                loading = json["loading"]?.bool ?: false
                noteVisit()
            }
            "frame" -> {
                val b64 = json["data"]?.string ?: return
                val data = try { Base64.decode(b64, Base64.DEFAULT) } catch (_: Throwable) { return }
                val size = Size((json["width"]?.double ?: 0.0).toFloat(), (json["height"]?.double ?: 0.0).toFloat())
                // Asked for (`ack=1`): the computer sends the next frame once
                // this one is here, so frames never pile up in the relay.
                if (connectedFor?.startsWith("/ws/chrome") == true) {
                    val seq = json["seq"]?.double ?: 0.0
                    if (seq > 0) sendOnSocket(JsonValue.of("type" to "frame_ack", "seq" to seq))
                }
                if (!bound) {
                    bound = true
                    requestRTC()
                }
                enqueue(PendingFrame(data, size, json["scrolled"]?.double?.toInt(), json["sy"]?.double?.toFloat()))
            }
            "scrolled" -> json["id"]?.double?.let { pageScroll.scrolled(it.toInt()) }
            "extent" -> json["maxY"]?.double?.let { pageScroll.extent(it.toFloat()) }
            "tabs" -> {
                tabs = (json["tabs"]?.array ?: emptyList()).mapNotNull { BrowserTabInfo.from(it) }
                val previousActive = activeTabId
                activeTabId = json["activeId"]?.string ?: ""
                // Switching tabs: the address bar follows the tab at once (a blank
                // "+" tab has nothing bound, so no status/page message would).
                val t = activeTab
                if (activeTabId != previousActive && t != null) {
                    url = t.url
                    title = t.title
                    loading = t.loading
                }
            }
            "viewport" -> {
                val size = Size((json["width"]?.double ?: 0.0).toFloat(), (json["height"]?.double ?: 0.0).toFloat())
                if (size.width > 0 && size.height > 0 && size != frameSize) frameSize = size
            }
            "rtc_offer" -> {
                val sdp = json["sdp"]?.string ?: return
                val rtc = rtc ?: return
                rtc.accept(sdp, json["iceServers"], DevFlags.rtcRelayOnly)
            }
            "rtc_ice" -> json["candidate"]?.let { rtc?.add(it) }
            "rtc" -> {
                // The Mac's view of the peer connection; a failure on its side
                // ends the attempt even if ours still looks alive.
                val state = json["state"]?.string ?: ""
                if (state == "failed" || state == "closed" || state == "unavailable") stopRTC(state)
            }
            "error" -> lastError = json["message"]?.string
        }
    }

    // MARK: - WebRTC upgrade

    private fun requestRTC() {
        if (DevFlags.rtcDisabled || rtc != null || rtcRetry != null || !connected || socket == null) return
        // Only Alma's own browser has a video track to offer; Chrome's tab
        // streams its screencast frames and nothing else.
        if (connectedFor?.startsWith("/ws/iab/") != true) return
        // Three tries per socket: a network that cannot carry WebRTC keeps
        // the JPEGs instead of renegotiating forever.
        if (rtcAttempts >= 3) return
        rtcAttempts += 1
        videoReady = false
        rtcState = "connecting"
        val peer = BrowserRTC { event ->
            when (event) {
                is BrowserRTC.Event.Answer -> sendOnSocket(JsonValue.of("type" to "rtc_answer", "sdp" to event.sdp))
                is BrowserRTC.Event.Ice -> sendOnSocket(JsonValue.of("type" to "rtc_ice", "candidate" to event.json))
                is BrowserRTC.Event.State -> {
                    Log.view.debug("[BrowserLive] rtc ${event.name}")
                    rtcState = event.name
                    if (event.name == "failed" || event.name == "closed") {
                        stopRTC(event.name)
                        scheduleRTCRetry()
                    }
                }
                is BrowserRTC.Event.Track -> videoTrack = event.track
                is BrowserRTC.Event.InputChannelOpen -> {}
            }
        }
        rtc = peer
        sendOnSocket(JsonValue.of("type" to "rtc_start", "relayOnly" to DevFlags.rtcRelayOnly))
    }

    private fun scheduleRTCRetry() {
        if (rtcRetry != null || rtcAttempts >= 3) return
        rtcRetry = app.scope.launch {
            delay((6.0 * rtcAttempts * 1000).toLong())
            if (!isActive) return@launch
            rtcRetry = null
            if (bound) requestRTC()
        }
    }

    private fun stopRTC(state: String) {
        rtcRetry?.cancel()
        rtcRetry = null
        val had = rtc != null
        rtc?.close()
        rtc = null
        videoTrack = null
        videoReady = false
        rtcState = if (had) state else "idle"
        if (had) sendOnSocket(JsonValue.of("type" to "rtc_stop"))
    }

    private fun enqueue(f: PendingFrame) {
        f.epoch = frameEpoch
        pendingFrame = f
        if (decoding) return
        decoding = true
        app.scope.launch { drainFrames() }
    }

    private suspend fun drainFrames() {
        while (true) {
            val f = pendingFrame ?: break
            pendingFrame = null
            val decoded = withContext(Dispatchers.Default) {
                try {
                    BitmapFactory.decodeByteArray(f.data, 0, f.data.size)?.let { it.prepareToDraw(); it to edgesOf(it) }
                } catch (_: Throwable) { null }
            }
            if (decoded != null && f.epoch == frameEpoch) {
                val (image, edges) = decoded
                if (edges != null) frameEdges = edges
                frame = image.asImageBitmap()
                val size = if (f.size.width > 0 && f.size.height > 0) f.size else Size(image.width.toFloat(), image.height.toFloat())
                if (size != frameSize) frameSize = size
                pageScroll.viewHeight = size.height
                pageScroll.frameShown(f.scrolled, f.sy)
                stillArrived()
            }
        }
        decoding = false
    }

    // MARK: - Input (page coordinates in CSS pixels)

    /** Input rides the data channel when the peer connection is up (no relay
     *  hop, no head-of-line wait behind a frame); the socket otherwise. */
    private fun send(msg: JsonValue) {
        val rtc = rtc
        if (rtc != null && rtcState == "connected" && rtc.send(msg)) return
        sendOnSocket(msg)
    }

    private fun sendOnSocket(msg: JsonValue) {
        val socket = socket ?: return
        app.scope.launch { try { socket.send(msg.text) } catch (_: Throwable) {} }
    }

    /** The room the page has on this phone, in dp: the computer's Chrome
     *  lays the tab out at that size (a phone-shaped page that fills the
     *  screen, not the desktop window's wide strip). Only /ws/chrome takes
     *  it; the Mac's own sidebar browser keeps its size. */
    private var viewSize: Pair<Int, Int>? = null

    fun setViewSize(width: Int, height: Int) {
        if (width < 240 || height < 240 || viewSize == width to height) return
        viewSize = width to height
        sendViewSize()
    }

    private fun sendViewSize() {
        val (w, h) = viewSize ?: return
        // 2×: sharp on a phone, and frames half the size of 3×'s.
        sendOnSocket(JsonValue.of("type" to "view_size", "width" to w.toDouble(), "height" to h.toDouble(), "scale" to 2.0))
    }

    fun tap(at: Offset) {
        send(JsonValue.of("type" to "tap", "x" to Math.rint(at.x.toDouble()), "y" to Math.rint(at.y.toDouble())))
    }

    /** A finger dragging the page by (dx, dy) CSS px scrolls it the other way. */
    fun scroll(at: Offset, by: Offset) {
        scrollRemainder += by
        val dx = truncate(scrollRemainder.x)
        val dy = truncate(scrollRemainder.y)
        if (dx == 0f && dy == 0f) return
        scrollRemainder -= Offset(dx, dy)
        // Numbered, so the page can move here before the computer's frame
        // shows it (the computer says which of them each frame shows).
        val id = pageScroll.send(dy)
        send(JsonValue.of("type" to "scroll", "x" to Math.rint(at.x.toDouble()), "y" to Math.rint(at.y.toDouble()), "dx" to dx.toDouble(), "dy" to dy.toDouble(), "id" to id.toDouble()))
    }

    fun type(text: String) {
        if (text.isEmpty()) return
        send(JsonValue.of("type" to "text", "text" to text))
    }

    fun key(name: String) {
        send(JsonValue.of("type" to "key", "key" to name))
    }

    /** The page shown, into the recent pages (BrowserHistory), unless it is the agent's tab. */
    private fun noteVisit() {
        if (!bound || activeTab?.agent == true) return
        BrowserHistory.shared.note(url, title)
    }

    fun navigate(address: String) {
        val a = address.trim()
        if (a.isEmpty()) return
        lastError = null
        loading = true
        send(JsonValue.of("type" to "navigate", "url" to a))
    }

    /** An address to open from elsewhere on the phone (a workspace page from
     *  Files): sent now if the socket is up, else as soon as it connects,
     *  since the Browser tab that opens the socket appears with it. */
    private var pendingAddress: String? = null

    fun open(address: String) {
        if (socket != null) return navigate(address)
        pendingAddress = address
        lastError = null
        loading = true
    }

    // MARK: - Tabs (applied by the Mac's tab store; the strip comes back)

    fun viewTab(id: String) {
        if (id == activeTabId) return
        send(JsonValue.of("type" to "tab", "action" to "view", "id" to id))
    }

    fun closeTab(id: String) {
        send(JsonValue.of("type" to "tab", "action" to "close", "id" to id))
    }

    fun newTab(url: String? = null) {
        if (!url.isNullOrEmpty()) send(JsonValue.of("type" to "tab", "action" to "new", "url" to url))
        else send(JsonValue.of("type" to "tab", "action" to "new"))
    }

    fun back() = send(JsonValue.of("type" to "back"))
    fun forward() = send(JsonValue.of("type" to "forward"))
    fun reload() = send(JsonValue.of("type" to "reload"))
}

internal fun truncate(v: Float): Float = if (v < 0) kotlin.math.ceil(v) else kotlin.math.floor(v)

data class BrowserTabInfo(
    val id: String,
    val url: String,
    val title: String,
    val loading: Boolean,
    val pinned: Boolean,
    /** The agent's own tab (the one `alma iab` drives). */
    val agent: Boolean,
) {
    /** What the chip says: the page title, else its host, else "New Tab". */
    val label: String
        get() {
            if (title.isNotEmpty()) return title
            if (url.isEmpty()) return "New Tab"
            val h = try { URI(url).host } catch (_: Throwable) { null } ?: return url
            return if (h.startsWith("www.")) h.drop(4) else h
        }

    companion object {
        fun from(j: JsonValue): BrowserTabInfo? {
            val id = j["id"]?.string ?: return null
            return BrowserTabInfo(
                id = id,
                url = j["url"]?.string ?: "",
                title = j["title"]?.string ?: "",
                loading = j["loading"]?.bool ?: false,
                pinned = j["pinned"]?.bool ?: false,
                agent = j["agent"]?.bool ?: false,
            )
        }
    }
}

/** The average colour of a bitmap's top and bottom rows (ARGB): the page's
 *  background where it runs past the frame. Off the main thread. */
private fun edgesOf(b: android.graphics.Bitmap): Pair<Int, Int>? {
    if (b.width <= 0 || b.height <= 2) return null
    fun row(y: Int): Int {
        val n = minOf(b.width, 32)
        var r = 0L; var g = 0L; var bl = 0L
        for (i in 0 until n) {
            val c = b.getPixel(i * b.width / n, y)
            r += (c shr 16) and 0xff; g += (c shr 8) and 0xff; bl += c and 0xff
        }
        return (0xff shl 24) or ((r / n).toInt() shl 16) or ((g / n).toInt() shl 8) or (bl / n).toInt()
    }
    return row(1) to row(b.height - 2)
}
