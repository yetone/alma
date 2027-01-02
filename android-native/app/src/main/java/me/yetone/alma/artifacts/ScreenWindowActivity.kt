// The window a computer's picture has outside its page (ScreenOut): small, in
// the system's Picture in Picture, it is the picture alone; full, it is the
// whole remote desktop, as its page is, in a task of its own beside Alma's.
// Both draw the page's own ScreenLiveModel, so nothing reconnects.
//
// It is nothing without its outing. The system can bring the window back
// after the process died (from recents, after an update): there is no picture
// to show then, and it goes at once.

package me.yetone.alma.artifacts

import android.app.ActivityManager
import android.app.PendingIntent
import android.app.PictureInPictureParams
import android.app.RemoteAction
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.res.Configuration
import android.graphics.Rect
import android.graphics.drawable.Icon
import android.os.Build
import android.os.Bundle
import android.util.Rational
import android.view.KeyEvent
import android.view.MotionEvent
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.WindowInsetsSides
import androidx.compose.foundation.layout.displayCutout
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.only
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.material3.LocalContentColor
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.withResumed
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import me.yetone.alma.R
import me.yetone.alma.app.AlmaActivity
import me.yetone.alma.app.AlmaApplication
import me.yetone.alma.app.AlmaLook
import me.yetone.alma.app.LocalApp
import me.yetone.alma.design.KeyboardAsLeft
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.design.Spinner
import me.yetone.alma.design.Sym
import me.yetone.alma.design.Theme
import me.yetone.alma.design.ambientKeyboardOf
import me.yetone.alma.design.ambientTouched
import me.yetone.alma.support.HighRefresh
import me.yetone.alma.support.L10n
import me.yetone.alma.support.Log
import me.yetone.alma.support.OrientationLock

/** The window of its own a remote desktop is drawn in; null in Alma's. */
class ScreenWindow(val out: ScreenOuting, val toPip: () -> Unit)

val LocalScreenWindow = staticCompositionLocalOf<ScreenWindow?> { null }

class ScreenWindowActivity : ComponentActivity() {
    private var out: ScreenOuting? = null
    /** The system has it in Picture in Picture. */
    private var inPip by mutableStateOf(false)
    /** Where the picture is, in the window at its full size: what it shrinks
     *  from, and grows back to. */
    private var picture by mutableStateOf(Rect())
    private var shrinking: Job? = null
    private var resting: Job? = null
    /** Alma's page takes the picture back: this window stays under it until
     *  it is out of sight. */
    private var handing = false
    private var sound: BroadcastReceiver? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val out = ScreenOut.find(intent)
        if (out == null) {
            Log.view.info("screen out: a window with no picture left goes")
            finishAndRemoveTask()
            return
        }
        this.out = out
        inPip = isInPictureInPictureMode
        OrientationLock.inherit(this)
        if (Build.VERSION.SDK_INT >= 28) window.attributes = window.attributes.apply {
            layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES
        }
        WindowCompat.getInsetsController(window, window.decorView).run {
            systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
            if (!isInMultiWindowMode) hide(WindowInsetsCompat.Type.statusBars() or WindowInsetsCompat.Type.navigationBars())
        }
        listenForSound(out)
        lifecycleScope.launch {
            snapshotFlow { out.over }.first { it }
            if (!handing) finishAndRemoveTask()
        }
        lifecycleScope.launch {
            // The picture's shape, its sound and its place, as they change.
            snapshotFlow { Following(ScreenPipShape.of(out.live.pictureAspect), Rect(picture), out.live.audioTrack != null, out.live.soundMuted) }
                .collect { if (!out.over) runCatching { setPictureInPictureParams(params(out, it)) } }
        }
        val window = ScreenWindow(out, ::toPip)
        setContent {
            AlmaLook(this, AlmaApplication.app, dark = true, ground = Color.Black) {
                ProvideGlass {
                    CompositionLocalProvider(
                        LocalContentColor provides Theme.Text.primary, LocalApp provides AlmaApplication.app, LocalScreenWindow provides window,
                    ) { Content(out) }
                }
            }
        }
        when {
            out.place == ScreenPlace.Window -> lifecycleScope.launch {
                withTimeoutOrNull(FIRST_LOOK_MS) { snapshotFlow { looked }.first { it } }
                ScreenOut.arrived(out)
            }
            !inPip -> shrink(out, from = null)
        }
    }

    /** Its first frame is on screen. */
    private var looked by mutableStateOf(false)

    @Composable
    private fun Content(out: ScreenOuting) {
        val live = out.live
        KeyboardAsLeft()
        LaunchedEffect(live.computerName) {
            val name = live.computerName.ifEmpty { L10n.tr("Remote Desktop") }
            title = name
            @Suppress("DEPRECATION")
            setTaskDescription(ActivityManager.TaskDescription(name))
        }
        LaunchedEffect(Unit) {
            repeat(2) { androidx.compose.runtime.withFrameNanos {} }
            looked = true
        }
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            if (out.place == ScreenPlace.Pip) {
                ScreenFloat(live, inPip) { r -> if (!isInPictureInPictureMode) picture = r }
            } else {
                // A desktop's title bar is one of the bars.
                Box(Modifier.fillMaxSize().besideBars().testTag("screen.window")) {
                    ScreenFullBody(live) { finishAndRemoveTask() }
                }
            }
        }
    }

    // MARK: - Picture in Picture

    /** The Session sheet's button, in the window of its own. */
    private fun toPip() {
        val out = out ?: return
        if (out.over || inPip || !ScreenOut.askPip(this)) return
        out.live.fullBarShown = false
        out.live.setLocalInput(false)
        out.live.setKeyboard(false)
        out.live.keepStill()
        picture = Rect()
        ScreenOut.move(out, ScreenPlace.Pip)
        shrink(out, from = ScreenPlace.Window)
    }

    /** Into Picture in Picture; or, refused, back to where it came from
     *  (null: its page), which says so. */
    private fun shrink(out: ScreenOuting, from: ScreenPlace?) {
        shrinking?.cancel()
        shrinking = lifecycleScope.launch {
            val done = enter(out)
            if (done || out.over) return@launch
            Log.view.error("screen out: no picture in picture")
            if (from != null) ScreenOut.move(out, from)
            else {
                handing = true
                ScreenOut.end(out, later = true)
                showAlma()
            }
            out.live.notePipFailed()
        }
    }

    /** The system takes it only from a window it holds resumed, which it may
     *  say a moment after this window says so itself. */
    private suspend fun enter(out: ScreenOuting): Boolean {
        withTimeoutOrNull(FIRST_LOOK_MS) { snapshotFlow { looked && !picture.isEmpty }.first { it } }
        repeat(ENTER_TRIES) {
            if (out.over) return false
            if (lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) {
                val taken = runCatching { enterPictureInPictureMode(params(out)) }
                    .onFailure { Log.view.error("screen out: picture in picture: $it") }.getOrDefault(false)
                if (taken) {
                    ScreenOut.arrived(out)
                    return withTimeoutOrNull(ENTERS_MS) { snapshotFlow { inPip }.first { it } } != null
                }
            }
            delay(60)
        }
        return false
    }

    private data class Following(val shape: Pair<Int, Int>, val picture: Rect, val sound: Boolean, val muted: Boolean)

    private fun params(
        out: ScreenOuting,
        now: Following = Following(ScreenPipShape.of(out.live.pictureAspect), picture, out.live.audioTrack != null, out.live.soundMuted),
    ): PictureInPictureParams = PictureInPictureParams.Builder().apply {
        setAspectRatio(Rational(now.shape.first, now.shape.second))
        if (!now.picture.isEmpty) setSourceRectHint(now.picture)
        setActions(if (now.sound) listOf(soundAction(out, now.muted)) else emptyList())
        if (Build.VERSION.SDK_INT >= 31) {
            // Only ever by its button, never by leaving the window.
            setAutoEnterEnabled(false)
            setSeamlessResizeEnabled(true)
        }
    }.build()

    private fun soundName(out: ScreenOuting) = "me.yetone.alma.screen.sound.${out.id}"

    private fun soundAction(out: ScreenOuting, muted: Boolean): RemoteAction {
        val title = L10n.tr(if (muted) "Unmute" else "Mute")
        val tap = PendingIntent.getBroadcast(this, 0, Intent(soundName(out)).setPackage(packageName), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        return RemoteAction(Icon.createWithResource(this, if (muted) R.drawable.pip_sound_off else R.drawable.pip_sound_on), title, title, tap)
    }

    private fun listenForSound(out: ScreenOuting) {
        sound = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) { if (!out.over) out.live.toggleSound() }
        }.also { ContextCompat.registerReceiver(this, it, IntentFilter(soundName(out)), ContextCompat.RECEIVER_NOT_EXPORTED) }
    }

    override fun onPictureInPictureModeChanged(isInPictureInPictureMode: Boolean, newConfig: Configuration) {
        super.onPictureInPictureModeChanged(isInPictureInPictureMode, newConfig)
        inPip = isInPictureInPictureMode
        val out = out ?: return
        if (isInPictureInPictureMode) {
            // Brought back while it was still shrinking: the page has it already.
            if (!out.over) out.live.floating = true
            return
        }
        out.live.floating = false
        // Out of sight already: it was closed (its ×, or another app's took
        // its place). Otherwise it was opened up.
        if (!lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)) {
            finishAndRemoveTask()
            return
        }
        lifecycleScope.launch {
            // The page takes it once it has grown over it: in sight already,
            // the page would show the picture under the one still growing.
            delay(GROWS_MS)
            lifecycle.withResumed {
                if (out.over || inPip) return@withResumed
                handing = true
                if (ScreenOut.expanded(out)) showAlma() else handing = false
            }
        }
    }

    /** Alma's page comes up over this window, in its place, and this window
     *  goes from under it. */
    private fun showAlma() {
        runCatching {
            startActivity(Intent(this, AlmaActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_NO_ANIMATION))
        }.onFailure { Log.view.error("screen out: back to the page: $it") }
        lifecycleScope.launch {
            delay(HANDS_OVER_MS)
            finishAndRemoveTask()
        }
    }

    // MARK: - Lifecycle

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        if (ScreenOut.find(intent) == null) finishAndRemoveTask()
    }

    override fun onStart() {
        super.onStart()
        resting?.cancel()
        out?.let {
            ScreenOut.wake(it)
            // The full page says so itself (ScreenStage).
            if (it.place == ScreenPlace.Pip && !it.over) it.live.noteBackground(false)
        }
    }

    override fun onResume() {
        super.onResume()
        if (isInPictureInPictureMode) return
        OrientationLock.front(this)
        HighRefresh.attach(this)
        ambientKeyboardOf(window.decorView)
    }

    /** Going for good (Close, back): Alma's page takes the picture back now,
     *  not once the window is gone. */
    override fun onPause() {
        super.onPause()
        if (isFinishing) out?.let(ScreenOut::close)
    }

    override fun onStop() {
        super.onStop()
        if (handing) { finishAndRemoveTask(); return }
        val out = out ?: return
        if (out.over) return
        if (out.place == ScreenPlace.Pip) out.live.noteBackground(true)
        resting = lifecycleScope.launch {
            delay(RESTS_MS)
            val playing = out.live.audioTrack != null && !out.live.soundMuted
            if (!playing) ScreenOut.rest(out)
        }
    }

    override fun onDestroy() {
        sound?.let { runCatching { unregisterReceiver(it) } }
        out?.let {
            // Dropped by the system to be brought back later, or the window
            // remade: the outing goes on. Swiped out of recents: it is over.
            if (isFinishing) ScreenOut.close(it) else if (!isChangingConfigurations) ScreenOut.rest(it)
        }
        super.onDestroy()
    }

    // MARK: - As Alma's own window (AlmaActivity)

    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        if (isInPictureInPictureMode) return
        OrientationLock.configurationChanged(this)
        HighRefresh.apply(this)
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) ambientTouched() else HighRefresh.focusLost(this)
    }

    override fun dispatchTouchEvent(ev: MotionEvent): Boolean {
        ambientTouched()
        return super.dispatchTouchEvent(ev)
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        ambientTouched()
        return ScreenGameController.onKey(event) || super.dispatchKeyEvent(event)
    }

    override fun dispatchGenericMotionEvent(event: MotionEvent): Boolean {
        ambientTouched()
        return ScreenGameController.onMotion(event) || super.dispatchGenericMotionEvent(event)
    }

    private companion object {
        const val FIRST_LOOK_MS = 1500L
        const val ENTER_TRIES = 30
        const val ENTERS_MS = 2000L
        const val GROWS_MS = 450L
        const val HANDS_OVER_MS = 600L
        const val RESTS_MS = 120_000L
    }
}

/** The picture alone, where its page has it: first over the page it leaves,
 *  then in Picture in Picture, which is its shape. [onPlace]: its bounds in
 *  the window. */
@Composable
internal fun ScreenFloat(live: ScreenLiveModel, inPip: Boolean, onPlace: (Rect) -> Unit) {
    BoxWithConstraints(
        Modifier.fillMaxSize()
            .then(if (inPip) Modifier else Modifier.windowInsetsPadding(WindowInsets.displayCutout.only(WindowInsetsSides.Horizontal + WindowInsetsSides.Top)))
            .testTag("screen.float"),
        contentAlignment = Alignment.Center,
    ) {
        if (!live.hasPicture) {
            val small = if (inPip) 20.dp else 28.dp
            when {
                live.unlockAtComputer -> Sym("lock.fill", small, Color.White.copy(alpha = 0.7f))
                live.lastError != null -> Sym("wifi.exclamationmark", small, Color.White.copy(alpha = 0.7f))
                else -> Spinner(color = Color.White)
            }
            return@BoxWithConstraints
        }
        val fit = screenStageFit(live.pictureAspect, Size(maxWidth.value, maxHeight.value))
        val density = LocalDensity.current
        // The computer sends no more than shows.
        LaunchedEffect(fit, inPip, density.density) {
            if (inPip) live.noteView(fit.width * density.density, fit.height * density.density)
        }
        Box(
            Modifier.size(fit.width.dp, fit.height.dp).clipToBounds().onGloballyPositioned {
                val r = it.boundsInWindow()
                onPlace(Rect(Math.round(r.left), Math.round(r.top), Math.round(r.right), Math.round(r.bottom)))
            },
        ) {
            ScreenLayers(live)
            if (ScreenPointerMode.mouse && live.phoneDrawsPointer) {
                val at = screenCursorSpot(live.cursor, live.displaySize, fit, PageZoom())
                // Its own size would cover what it points at in a picture this small.
                val k = if (inPip) 0.6f else 1f
                CompositionLocalProvider(LocalDensity provides Density(density.density * k, density.fontScale)) {
                    ScreenCursor(at / k, live.cursorShape)
                }
            }
        }
    }
}
