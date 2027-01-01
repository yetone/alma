// A computer's picture out of its page: in the system's Picture in Picture,
// over Alma and every other app, or in a window of its own beside them
// (split screen, a tablet, desktop windowing). Both are ScreenWindowActivity,
// a task of its own showing the very ScreenLiveModel the page showed, so the
// stream and its sound go on and Alma stays usable underneath.

package me.yetone.alma.artifacts

import android.app.Activity
import android.app.ActivityManager
import android.app.ActivityOptions
import android.app.AppOpsManager
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Process
import androidx.compose.runtime.snapshotFlow
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import me.yetone.alma.app.AlmaFront
import me.yetone.alma.support.Haptics
import me.yetone.alma.support.Log

typealias ScreenOuting = ScreenOutBoard.Out<ScreenLiveModel>

object ScreenOut {
    private const val SCHEME = "alma-screen"
    /** How long the stream is kept for the page that takes it back. */
    private const val HAND_OVER_MS = 3000L
    /** A window that hasn't come up by now isn't coming. */
    private const val ARRIVES_MS = 6000L

    private val watches = HashMap<String, Job>()

    private val board = ScreenOutBoard<ScreenLiveModel>(
        hold = { it.retain() },
        letGo = { live, later ->
            // A model whose page shows another computer by now has no page to wait for.
            if (later && live.pageKey == live.computerKey) live.scope.launch { delay(HAND_OVER_MS); live.release() }
            else live.release()
        },
        ended = { out ->
            watches.remove(out.id)?.cancel()
            out.live.floating = false
            out.live.unpin()
            Log.view.info("screen out: over")
        },
    )

    fun of(key: String): ScreenOuting? = board.of(key)
    fun of(live: ScreenLiveModel): ScreenOuting? = board.of(live.computerKey)
    fun find(intent: Intent?): ScreenOuting? = board.find(intent?.data?.takeIf { it.scheme == SCHEME }?.schemeSpecificPart)
    fun pageOpened(key: String) = board.pageOpened(key)
    fun pageClosed(key: String) = board.pageClosed(key)
    fun arrived(out: ScreenOuting) = board.arrived(out)
    fun move(out: ScreenOuting, place: ScreenPlace) = board.move(out, place)
    fun expanded(out: ScreenOuting): Boolean {
        out.live.keepStill()
        return board.expanded(out)
    }
    fun rest(out: ScreenOuting) = board.rest(out)
    fun wake(out: ScreenOuting) = board.wake(out)
    fun close(out: ScreenOuting) {
        if (!out.over) out.live.keepStill()
        board.close(out, seen = AlmaFront.shown)
        out.live.leaveIfUnheld()
    }
    fun end(out: ScreenOuting, later: Boolean = false) {
        if (!out.over) out.live.keepStill()
        board.end(out, later)
    }

    /** This device has Picture in Picture (some low-memory phones don't). */
    fun hasPip(c: Context): Boolean = c.packageManager.hasSystemFeature(PackageManager.FEATURE_PICTURE_IN_PICTURE)

    /** Android keeps its windows side by side, and a second one of an app in
     *  recents, from every phone but the low-memory ones. */
    fun hasWindows(c: Context): Boolean = c.getSystemService(ActivityManager::class.java)?.isLowRamDevice != true

    /** The user may switch Picture in Picture off for an app. */
    private fun pipAllowed(c: Context): Boolean {
        val ops = c.getSystemService(AppOpsManager::class.java) ?: return true
        @Suppress("DEPRECATION")
        val mode = if (Build.VERSION.SDK_INT >= 29) ops.unsafeCheckOpNoThrow(AppOpsManager.OPSTR_PICTURE_IN_PICTURE, Process.myUid(), c.packageName)
        else ops.checkOpNoThrow(AppOpsManager.OPSTR_PICTURE_IN_PICTURE, Process.myUid(), c.packageName)
        return mode == AppOpsManager.MODE_ALLOWED || mode == AppOpsManager.MODE_DEFAULT
    }

    /** True when it may go into Picture in Picture; switched off for Alma,
     *  the button opens the system's switch for it instead. */
    fun askPip(from: Activity): Boolean {
        if (pipAllowed(from)) return true
        runCatching {
            from.startActivity(Intent("android.settings.PICTURE_IN_PICTURE_SETTINGS", Uri.fromParts("package", from.packageName, null)))
        }
        return false
    }

    /** Take the picture out of its page. */
    fun start(from: Activity, live: ScreenLiveModel, place: ScreenPlace) {
        if (place == ScreenPlace.Pip && !askPip(from)) return
        Haptics.selection()
        live.fullBarShown = false
        live.setLocalInput(false)
        live.setKeyboard(false)
        live.keepStill()
        val out = board.start(live.computerKey, live, place)
        live.pin()
        watch(out)
        Log.view.info("screen out: $place")
        val intent = Intent(from, ScreenWindowActivity::class.java)
            .setData(Uri.fromParts(SCHEME, out.id, null))
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_MULTIPLE_TASK)
        // Beside Alma where there is room for two, or where two already are.
        if (place == ScreenPlace.Window && (from.isInMultiWindowMode || from.resources.configuration.smallestScreenWidthDp >= 600)) {
            intent.addFlags(Intent.FLAG_ACTIVITY_LAUNCH_ADJACENT)
        }
        // It comes up as the page's own picture, in its place, and shrinks from there.
        if (place == ScreenPlace.Pip) intent.addFlags(Intent.FLAG_ACTIVITY_NO_ANIMATION)
        val options = if (place == ScreenPlace.Pip) ActivityOptions.makeCustomAnimation(from, 0, 0) else ActivityOptions.makeBasic()
        runCatching { from.startActivity(intent, options.toBundle()) }.onFailure {
            Log.view.error("screen out: no window: $it")
            end(out, later = true)
        }
    }

    private fun watch(out: ScreenOuting) {
        val live = out.live
        watches[out.id] = live.scope.launch {
            launch {
                // Alma switched to this computer, or away from it: the
                // connection it came through is gone with the other.
                var at = live.dialed
                snapshotFlow { live.dialed }.collect { now ->
                    if (now != null && now !== at) {
                        at = now
                        live.reconnect()
                    }
                }
            }
            launch {
                snapshotFlow { live.stillPaired }.first { !it }
                end(out)
            }
            launch {
                delay(ARRIVES_MS)
                if (!out.arrived) end(out, later = true)
            }
        }
    }
}

/** The activity a view's context belongs to. */
internal tailrec fun Context.activity(): Activity? = when (this) {
    is Activity -> this
    is ContextWrapper -> baseContext.activity()
    else -> null
}
