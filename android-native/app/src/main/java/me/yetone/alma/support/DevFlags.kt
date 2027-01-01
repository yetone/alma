// Debug-only switches so headless screenshot runs can reach states that
// normally need a tap. Port of Support/DevFlags.swift. iOS reads them from
// the process environment; an Android app has no launch environment, so
// they come from the launch intent's string extras
// (`adb shell am start -n me.yetone.alma/.app.MainActivity -e ALMA_DEV_EXPAND 1`),
// falling back to the process environment. All off in release builds.

package me.yetone.alma.support

import android.content.Intent
import me.yetone.alma.BuildConfig
import java.io.File

object DevFlags {
    private val extras = HashMap<String, String>()

    /** MainActivity hands over its launch intent before anything reads a flag. */
    fun load(intent: Intent?) {
        if (!BuildConfig.DEBUG) return
        val b = intent?.extras ?: return
        for (k in b.keySet()) {
            if (!k.startsWith("ALMA_DEV_")) continue
            @Suppress("DEPRECATION")
            val v = b.get(k) ?: continue
            extras[k] = v.toString()
        }
    }

    /** Launched with any `ALMA_DEV_*` extra (a headless screenshot run). */
    val isDevLaunch: Boolean get() = BuildConfig.DEBUG && extras.isNotEmpty()

    /** The raw value of a dev switch (`ProcessInfo.processInfo.environment[key]` under DEBUG). */
    fun env(key: String): String? {
        if (!BuildConfig.DEBUG) return null
        return extras[key] ?: System.getenv(key)
    }

    private fun on(key: String) = env(key) == "1"
    private fun number(key: String) = env(key)?.toDoubleOrNull() ?: 0.0
    /** The paths as given (the Mac's, which the simulator reads), else the same names pushed to /data/local/tmp. */
    private fun files(key: String): List<File> = (env(key) ?: "").split(':').filter { it.isNotEmpty() }.map { p ->
        File(p).takeIf { it.canRead() } ?: File("/data/local/tmp", File(p).name)
    }

    val expandAll: Boolean get() = on("ALMA_DEV_EXPAND")
    val openFirstTool: Boolean get() = on("ALMA_DEV_OPEN_TOOL")
    /**
     * Which workspace tab a screenshot run should open on: the raw value of
     * `WorkspaceSheet.Tab` (files, changes, browser, terminal, screen);
     * "files" unless set to one of those.
     */
    val workspaceTab: String
        get() = env("ALMA_DEV_WORKSPACE_TAB")?.takeIf { it in setOf("files", "changes", "browser", "terminal", "screen") } ?: "files"
    /** Files to drop into the composer on launch (colon-separated paths). */
    val attachFiles: List<File> get() = files("ALMA_DEV_ATTACH")
    /** Files to hand the composer as a drag-and-drop on launch (colon-separated paths). */
    val dropFiles: List<File> get() = files("ALMA_DEV_DROP")
    /** Reserve this much bottom inset under the composer, standing in for a keyboard the run never shows. */
    val keyboardInset: Double get() = number("ALMA_DEV_KEYBOARD_INSET")
    /** Make the post-send hold this much taller than the reading area, the way a real keyboard's inset can. */
    val holdExtra: Double get() = number("ALMA_DEV_HOLD_EXTRA")
    /** Raise this much bottom inset while the composer has focus, with the keyboard's timing. */
    val fakeKeyboard: Double get() = number("ALMA_DEV_FAKE_KEYBOARD")
    /** Open a simulator on launch from the agents' home: its udid, or "list" for the picker. */
    val simulator: String get() = env("ALMA_DEV_SIMULATOR") ?: ""
    /** Show the simulator's control panel as soon as it opens. */
    val simulatorPanel: Boolean get() = on("ALMA_DEV_SIMULATOR_PANEL")
    /** Force the live browser's WebRTC stream through TURN (relay-only ICE). */
    val rtcRelayOnly: Boolean get() = on("ALMA_DEV_RTC_RELAY_ONLY")
    /** Keep the live browser on JPEG frames (never ask for WebRTC). */
    val rtcDisabled: Boolean get() = on("ALMA_DEV_RTC_DISABLED")
    /** Open the live browser already zoomed this much (about its centre). */
    val browserZoom: Double get() = number("ALMA_DEV_BROWSER_ZOOM")
    /** Show a drawn stand-in page as soon as the Mac browser binds. */
    val browserFakeFrame: Boolean get() = on("ALMA_DEV_BROWSER_FAKE_FRAME")
    /** Once a reply starts streaming, type this into the composer and send it a few seconds later. */
    val steerText: String get() = env("ALMA_DEV_STEER_TEXT") ?: ""
    /** Type this and send it once the launch attachments are in. */
    val autoSendText: String get() = env("ALMA_DEV_AUTOSEND") ?: ""
    /** Show a drawn stand-in desktop as soon as the Mac screen binds. */
    val screenFakeFrame: Boolean get() = on("ALMA_DEV_SCREEN_FAKE_FRAME")
    /** Treat the Mac as sitting behind its lock screen (the unlock card). */
    val screenLocked: Boolean get() = on("ALMA_DEV_SCREEN_LOCKED")
    /** Offer the Screen page's window picker with a made-up window list and
     *  open it: "1" (windows), "loading" (placeholders) or "empty". */
    val screenWindows: String get() = env("ALMA_DEV_SCREEN_WINDOWS")?.takeIf { it != "0" } ?: ""
    /** Start the Screen page in mouse mode, its gestures card up. */
    val screenMouse: Boolean get() = on("ALMA_DEV_SCREEN_MOUSE")
    /** Float the Mac-screen thumbnail over the chat from the start. */
    val screenPIP: Boolean get() = on("ALMA_DEV_SCREEN_PIP")
    /** Float the sidebar-browser thumbnail over the chat from the start. */
    val browserPIP: Boolean get() = on("ALMA_DEV_BROWSER_PIP")
    /** Open the full-screen Mac screen as soon as the chat is up. */
    val screenFull: Boolean get() = on("ALMA_DEV_SCREEN_FULL")
    /** The full-screen page with its bar already down. */
    val screenChrome: Boolean get() = on("ALMA_DEV_SCREEN_CHROME")
    /** Turn the full-screen Mac screen on its side ("landscape") once it is up. */
    val screenLandscape: Boolean get() = env("ALMA_DEV_ORIENTATION") == "landscape"
    /** Open the thread's first image in the lightbox, already annotating. */
    val annotate: Boolean get() = on("ALMA_DEV_ANNOTATE")
    /** Seed the annotator with a few labelled marks and a note. */
    val annotateSample: Boolean get() = on("ALMA_DEV_ANNOTATE_SAMPLE")
    /** The microphone plays back a scripted transcript. */
    val dictationSample: Boolean get() = on("ALMA_DEV_DICTATION_SAMPLE")
    /** Pretend the Mac pushed its clipboard over shortly after the Screen page opens. */
    val clipboardSample: Boolean get() = on("ALMA_DEV_CLIPBOARD_SAMPLE")
    /** Open the chat's subagents: "list", or "detail" for the newest one. */
    val subagents: String get() = env("ALMA_DEV_SUBAGENTS") ?: ""

    private var toolAutoOpened = false
    /** ALMA_DEV_OPEN_TOOL opens one sheet per run: true for the first caller only. */
    fun claimToolAutoOpen(): Boolean { if (toolAutoOpened) return false; toolAutoOpened = true; return true }
    fun releaseToolAutoOpen() { toolAutoOpened = false; toolAutoOpenEpoch.intValue++ }
    /** Bumped on release, so the groups still on screen try again. */
    val toolAutoOpenEpoch = sharedIntStateOf(0)
}
