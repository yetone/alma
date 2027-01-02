package me.yetone.alma.app

import android.app.ActivityManager
import android.app.ApplicationExitInfo
import android.content.Intent
import android.os.Build
import android.os.Bundle
import kotlinx.coroutines.launch
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.design.Theme
import me.yetone.alma.design.ambientKeyboardOf
import me.yetone.alma.design.ambientTouched
import me.yetone.alma.pairing.PairingLink
import me.yetone.alma.support.Defaults
import me.yetone.alma.support.DevFlags
import me.yetone.alma.support.Log
import me.yetone.alma.support.OrientationLock
import me.yetone.alma.support.sharedStateOf

/** The theme setting (`appearance`): "system", "light" or "dark". */
object Appearance {
    var raw by sharedStateOf(Defaults.string("appearance") ?: "system")
        private set

    fun set(v: String) { raw = v; Defaults.set("appearance", v) }

    /** Screenshot runs: this launch only, never saved, so a later run
     *  without the flag doesn't inherit it (iOS's simulator follows its
     *  own system appearance the same way). */
    fun pin(v: String) { raw = v }
}

/** Alma's own window is on show. Its process can be in front without it: a
 *  computer's screen floats in Picture in Picture over another app, and a
 *  reply that lands then is worth its notification. */
object AlmaFront {
    @Volatile var shown = false
        internal set
}

class AlmaActivity : ComponentActivity() {
    private val app get() = AlmaApplication.app

    override fun onConfigurationChanged(newConfig: android.content.res.Configuration) {
        super.onConfigurationChanged(newConfig)
        OrientationLock.configurationChanged(this)
        me.yetone.alma.support.HighRefresh.apply(this)
    }

    override fun onWindowFocusChanged(hasFocus: Boolean) {
        super.onWindowFocusChanged(hasFocus)
        if (hasFocus) ambientTouched() else me.yetone.alma.support.HighRefresh.focusLost(this)
    }

    override fun onStart() {
        super.onStart()
        AlmaFront.shown = true
    }

    /** In front again, maybe from behind a computer's screen in a window of
     *  its own: what follows the window in use follows this one. */
    override fun onResume() {
        super.onResume()
        OrientationLock.front(this)
        me.yetone.alma.support.HighRefresh.attach(this)
        ambientKeyboardOf(window.decorView)
    }

    override fun onStop() {
        super.onStop()
        AlmaFront.shown = false
    }

    // Any use of the phone has the small marks at full pace again.
    override fun dispatchTouchEvent(ev: android.view.MotionEvent): Boolean {
        ambientTouched()
        me.yetone.alma.chat.HeldPassage.touched(ev, window.decorView)
        return super.dispatchTouchEvent(ev)
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        DevFlags.load(intent)
        me.yetone.alma.support.LaunchGuard.begin()
        PushCenter.attach(this)
        ReplyKeepAlive.watch(app, this)
        AgentsOngoing.watch(app, this)
        OrientationLock.attach(this)
        me.yetone.alma.support.HighRefresh.attach(this)
        ambientKeyboardOf(window.decorView)
        val firstCreate = !processCreated
        processCreated = true
        val fromHistory = ((intent?.flags ?: 0) and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY) != 0
        if (me.yetone.alma.threads.NavRestore.shouldHandleLaunchIntent(savedInstanceState != null, fromHistory)) {
            handle(intent)
        } else if (!fromHistory) {
            // PushCenter removes its extra once consumed, so only a fresh
            // notification tap arriving on a recreated activity opens here.
            PushCenter.handleTap(app, intent)
        }
        if (savedInstanceState == null && firstCreate &&
            !me.yetone.alma.support.LaunchGuard.safeMode && !DevFlags.isDevLaunch &&
            me.yetone.alma.threads.NavRestore.shouldRestoreExit(lastProcessExitKind(), fromHistory)
        ) {
            app.armNavRestore()
        }
        (DevFlags.env("ALMA_DEV_THREAD") ?: DevFlags.env("ALMA_DEV_OPEN_THREAD") ?: DevFlags.env("ALMA_DEV_NOTIFY_THREAD"))?.let { id ->
            // Headless runs: open a chat 2s in, like a notification tap (iOS parity).
            app.scope.launch { kotlinx.coroutines.delay(2000); app.requestedThreadId = id }
        }
        // `ALMA_DEV_APPEARANCE=light|dark` pins the theme for screenshot runs.
        // A dev launch without it follows the system, not whatever an
        // earlier run pinned.
        if (DevFlags.isDevLaunch) Appearance.pin(DevFlags.env("ALMA_DEV_APPEARANCE") ?: "system")
        setContent {
            val system = isSystemInDarkTheme()
            val dark = when (Appearance.raw) { "light" -> false; "dark" -> true; else -> system }
            AlmaLook(this, app, dark, Theme.P.background.resolve(dark)) {
                // ALMA_DEV_INK: stills of the working indicator, for comparing with iOS.
                if (DevFlags.env("ALMA_DEV_INK") != null) me.yetone.alma.agents.InkStills()
                else ProvideGlass { RootView(app) }
            }
        }
    }

    /** Ctrl (or Meta) with N, K, F or 1–9 (KeyCommands.kt), when nothing on
     *  screen took the key first: a terminal or a computer's screen keeps
     *  its own Ctrl keys. */
    override fun dispatchKeyEvent(event: android.view.KeyEvent): Boolean {
        ambientTouched()
        // A game controller plays the computer's keys (the full screen's
        // Games: Controller) before anything else can take its buttons.
        if (me.yetone.alma.artifacts.ScreenGameController.onKey(event)) return true
        if (super.dispatchKeyEvent(event)) return true
        if (event.action != android.view.KeyEvent.ACTION_DOWN || event.repeatCount != 0 || app.pairing == null) return false
        val command = KeyCommands.command(event.keyCode, event.isCtrlPressed, event.isMetaPressed, event.isShiftPressed, event.isAltPressed) ?: return false
        app.keyRequest = KeyRequest(command)
        return true
    }

    /** A controller's stick and hat, for the full screen's Games. */
    override fun dispatchGenericMotionEvent(event: android.view.MotionEvent): Boolean {
        ambientTouched()
        return me.yetone.alma.artifacts.ScreenGameController.onMotion(event) || super.dispatchGenericMotionEvent(event)
    }

    /** Meta+/ lists them, as holding ⌘ does on an iPad. */
    override fun onProvideKeyboardShortcuts(data: MutableList<android.view.KeyboardShortcutGroup>, menu: android.view.Menu?, deviceId: Int) {
        super.onProvideKeyboardShortcuts(data, menu, deviceId)
        if (app.pairing == null) return
        data.addAll(KeyCommands.shortcutGroups(app.recentChats, paired = true))
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    private fun handle(intent: Intent?) {
        if (PushCenter.handleTap(app, intent)) return
        me.yetone.alma.chat.ShareIntent.parse(intent)?.let { app.pendingShare = it; return }
        AlmaShortcuts.parse(intent)?.let { action ->
            Log.app.info("shortcut $action")
            app.pendingIntent = PendingShortcut(action)
            return
        }
        val data = intent?.dataString ?: return
        PairingLink.parse(data)?.let { app.pendingPairingLink = it; return }
        AlmaWidgetRoute.parse(data)?.let { action ->
            Log.app.info("widget $action")
            app.pendingIntent = PendingShortcut(action)
            return
        }
        me.yetone.alma.support.ComposeLink.parse(data)?.let { app.composeLink = it; return }
        // An `alma://thread/<id>` link from outside the app; one tapped in
        // a message opens through the LocalUriHandler, over its page.
        me.yetone.alma.support.threadLinkId(data)?.let { app.requestedThreadId = it }
    }

    private fun lastProcessExitKind(): me.yetone.alma.threads.ProcessExitKind {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return me.yetone.alma.threads.ProcessExitKind.Unknown
        val reason = runCatching {
            getSystemService(ActivityManager::class.java)
                ?.getHistoricalProcessExitReasons(packageName, 0, 1)
                ?.firstOrNull()
                ?.reason
        }.getOrNull() ?: return me.yetone.alma.threads.ProcessExitKind.Unknown
        return when (reason) {
            ApplicationExitInfo.REASON_LOW_MEMORY,
            ApplicationExitInfo.REASON_EXCESSIVE_RESOURCE_USAGE,
            ApplicationExitInfo.REASON_SIGNALED,
            ApplicationExitInfo.REASON_DEPENDENCY_DIED,
            ApplicationExitInfo.REASON_OTHER,
            ApplicationExitInfo.REASON_FREEZER,
            -> me.yetone.alma.threads.ProcessExitKind.BackgroundKill
            ApplicationExitInfo.REASON_CRASH,
            ApplicationExitInfo.REASON_CRASH_NATIVE,
            ApplicationExitInfo.REASON_ANR,
            ApplicationExitInfo.REASON_INITIALIZATION_FAILURE,
            -> me.yetone.alma.threads.ProcessExitKind.Crash
            ApplicationExitInfo.REASON_USER_REQUESTED,
            ApplicationExitInfo.REASON_USER_STOPPED,
            ApplicationExitInfo.REASON_EXIT_SELF,
            ApplicationExitInfo.REASON_PERMISSION_CHANGE,
            ApplicationExitInfo.REASON_PACKAGE_STATE_CHANGE,
            ApplicationExitInfo.REASON_PACKAGE_UPDATED,
            -> me.yetone.alma.threads.ProcessExitKind.UserOrClean
            else -> me.yetone.alma.threads.ProcessExitKind.Unknown
        }
    }

    companion object {
        private var processCreated = false
    }
}
