// Whether the phone's picture of the computer stands still while the
// computer is still sending: a frozen picture (postmortem 351; the iOS
// ScreenFreezeWatch.swift, kept the same). It used to look exactly like a
// still screen; nothing said the picture was old, and nothing brought it back.
//
// The computer says it is alive once a second ({type:'pulse'}): the JPEG
// frames it has sent (seq) and, with video, the frames its encoder sent.
//   - JPEG: a frame it sent that is not drawn FREEZE_AFTER later, with no
//     picture drawn meanwhile, is a freeze;
//   - video: its frame count grew between two pulses that both came well
//     after the last frame drawn (the count is the bridge's, every 2 s),
//     so frames were sent that never arrived;
//   - no pulse for PULSE_GONE on a socket that had them: the link under it
//     is stuck.
// A freeze shows on the picture, and one that lasts REBUILD_AFTER rebuilds
// what carries it (the model: the video, or the socket). Times in ms.

package me.yetone.alma.artifacts

import java.util.concurrent.atomic.AtomicInteger

class ScreenFreezeWatch {
    companion object {
        const val FREEZE_AFTER = 2_000L
        const val PULSE_GONE = 3_500L
        const val REBUILD_AFTER = 6_000L
        /** A bridge count measured this long before the pulse that carried it, at most. */
        const val VIDEO_COUNT_LAG = 3_500L
    }

    enum class Cause(val text: String) { NotDrawn("not drawn"), VideoLost("video lost"), Quiet("no pulse") }

    /** since: when the picture stopped (quiet: or the last pulse, if later). */
    data class State(val cause: Cause, val since: Long)

    var pictureAt: Long? = null
        private set
    var pulseAt: Long? = null
        private set
    var pictures = 0
        private set
    var drawnSeq = 0
        private set
    private var pendingSeq = 0
    private var pendingAt: Long? = null
    private val counts = ArrayList<Pair<Long, Int>>()
    var state: State? = null
        private set
    var freezes = 0
        private set
    var worstFreeze = 0L
        private set
    private var checkedAt: Long? = null

    /** A new socket: nothing is owed yet. */
    fun reset(now: Long) {
        pulseAt = null
        pendingSeq = 0
        pendingAt = null
        counts.clear()
        drawnSeq = 0
        end(now)
        pictureAt = now
    }

    /** A picture was drawn: a JPEG (its seq) or a video frame (null). */
    fun drew(seq: Int?, now: Long) {
        pictures += 1
        pictureAt = now
        counts.clear()
        if (seq != null) {
            drawnSeq = maxOf(drawnSeq, seq)
            if (drawnSeq >= pendingSeq) pendingAt = null
        } else {
            pendingAt = null
        }
        end(now)
    }

    /** The computer's pulse. */
    fun pulse(mode: String, seq: Int, frames: Int?, now: Long) {
        pulseAt = now
        if (state?.cause == Cause.Quiet) end(now)
        if (mode == "jpeg") {
            counts.clear()
            if (seq > drawnSeq && pendingAt == null) {
                pendingSeq = seq
                pendingAt = now
            }
        } else {
            // The stills stopped: only the video is owed.
            pendingAt = null
            if (frames != null) {
                if (counts.isNotEmpty() && frames < counts.last().second) counts.clear() // a new video
                counts.add(now to frames)
                if (counts.size > 8) counts.removeAt(0)
            } else {
                counts.clear()
            }
        }
    }

    /** One look, every half second or so. Returns the freeze, if any. */
    fun check(now: Long): State? {
        // The app was away (the socket and the timers with it): start over
        // from now rather than call the time away a freeze.
        val c = checkedAt
        if (c != null && now - c > 2_000) {
            pictureAt = now
            if (pulseAt != null) pulseAt = now
            pendingAt = null
            counts.clear()
            end(now)
        }
        checkedAt = now
        val picture = pictureAt ?: now
        val p = pulseAt
        val at = pendingAt
        val cause = when {
            p != null && now - p >= PULSE_GONE -> Cause.Quiet
            at != null && now - at >= FREEZE_AFTER && now - picture >= FREEZE_AFTER -> Cause.NotDrawn
            videoLost(picture) -> Cause.VideoLost
            else -> null
        }
        if (cause == null) {
            end(now)
            return null
        }
        val s = state
        state = if (s == null) {
            freezes += 1
            State(cause, if (cause == Cause.Quiet) maxOf(picture, p ?: picture) else picture)
        } else {
            s.copy(cause = cause)
        }
        return state
    }

    /** How long the current freeze has lasted. */
    fun frozenFor(now: Long): Long = state?.let { now - it.since } ?: 0

    private fun videoLost(picture: Long): Boolean {
        // Counts measured after the last picture for certain, the later one
        // at least two frames up: those frames never came.
        val after = counts.filter { it.first - picture >= VIDEO_COUNT_LAG }
        if (after.size < 2) return false
        return after.last().second - after.first().second >= 2
    }

    private fun end(now: Long) {
        val s = state ?: return
        worstFreeze = maxOf(worstFreeze, now - s.since)
        state = null
    }
}

/**
 * Tracks whether inputs sent to the computer are acknowledged (`input_ack`
 * or `pulse.inputSeq`). Catches silent WebRTC DataChannel black holes
 * (bypassing the channel and rebuilding WebRTC) and half-open WebSockets
 * (reconnecting the socket) automatically. Stays inert against older servers
 * that do not include `inputSeq` in `pulse`. Times in ms.
 */
class ScreenInputWatch {
    companion object {
        const val RTC_ACK_TIMEOUT = 1_800L
        const val SOCKET_ACK_TIMEOUT = 3_500L
    }

    enum class Action {
        /** An input sent over WebRTC DataChannel was not acknowledged in time. */
        BypassAndRebuildRTC,
        /** An input sent over WebSocket was not acknowledged in time. */
        ReconnectSocket,
    }

    data class Pending(val seq: Int, val viaRTC: Boolean, var sentAt: Long)

    var supported = false
        private set
    var rtcInputBypassed = false
        private set
    var lastAckedSeq = 0
        private set
    var pending: Pending? = null
        private set
    private var checkedAt: Long? = null

    fun resetForSocket() {
        supported = false
        rtcInputBypassed = false
        lastAckedSeq = 0
        pending = null
        checkedAt = null
    }

    fun resetForRTC() {
        rtcInputBypassed = false
        if (pending?.viaRTC == true) pending = null
    }

    fun noteServerSupported() {
        supported = true
    }

    fun noteSent(seq: Int, viaRTC: Boolean, now: Long) {
        if (seq <= lastAckedSeq) return
        val cur = pending
        // Keep the earliest unacked input on the same transport so rapid clicks
        // do not repeatedly postpone recovery.
        if (cur != null && cur.viaRTC == viaRTC) return
        pending = Pending(seq, viaRTC, now)
    }

    fun noteAck(seq: Int) {
        supported = true
        if (seq > lastAckedSeq) lastAckedSeq = seq
        val cur = pending
        if (cur != null && lastAckedSeq >= cur.seq) pending = null
    }

    fun check(now: Long): Action? {
        val c = checkedAt
        if (c != null && now - c > 2_000L) {
            pending?.let { it.sentAt = now }
        }
        checkedAt = now
        val p = pending
        if (!supported || p == null) return null
        val elapsed = now - p.sentAt
        return if (p.viaRTC) {
            if (elapsed < RTC_ACK_TIMEOUT) return null
            rtcInputBypassed = true
            pending = null
            Action.BypassAndRebuildRTC
        } else {
            if (elapsed < SOCKET_ACK_TIMEOUT) return null
            pending = null
            Action.ReconnectSocket
        }
    }
}

/** Counts the video frames the phone actually put on screen: handed to a
 *  video surface that is attached, has its texture, and is not hidden under
 *  the still. It used to count the frames the track received, and a picture
 *  stuck on the phone while those kept coming read as a moving picture:
 *  nothing said frozen and nothing rebuilt it, until the Screen page was
 *  left and opened again (2026-12-20). Surfaces call in on WebRTC's thread. */
class ScreenVideoCounter {
    private val n = AtomicInteger()
    private val up = java.util.Collections.newSetFromMap(java.util.concurrent.ConcurrentHashMap<Any, Boolean>())
    /** Frames shown so far. */
    val count: Int get() = n.get()
    /** Surfaces on screen now (shown or under the still). */
    val surfacesUp: Int get() = up.size
    fun shown() { n.incrementAndGet() }
    fun surface(id: Any, isUp: Boolean) { if (isUp) up.add(id) else up.remove(id) }
    /** What a surface shows right now, for the one that takes over from it. */
    fun still(): android.graphics.Bitmap? = up.firstNotNullOfOrNull { (it as? ScreenStill)?.still() }
}

/** A surface whose picture can be read back. Main thread. */
interface ScreenStill { fun still(): android.graphics.Bitmap? }
