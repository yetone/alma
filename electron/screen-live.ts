/**
 * Live view + remote control of the Mac's screen for the phone: `/ws/screen`.
 * On Linux (X11, Wayland) screen-linux.ts stands in for the helper, on
 * Windows screen-windows.ts (the native app's grabs and SendInput).
 *
 * The phone can watch the whole desktop while the agent drives the computer
 * (Computer Use) and take over with its own finger: taps, drags, scrolls and
 * typing come back over the same socket (or the WebRTC data channel) and are
 * posted through the helper's global HID tap — the real cursor moves, exactly
 * like a mouse and keyboard plugged into the Mac. Coordinates on the wire are
 * 0…1 fractions of the display, so neither side needs the other's pixel size.
 *
 * Picture, best first:
 *   1. WebRTC H.264 video of the display captured by Chromium itself (needs
 *      the app's Screen Recording grant; the bridge window does the capture).
 *   2. WebRTC video painted from helper screenshots (no app grant needed, the
 *      helper has its own; ~8 fps).
 *   3. JPEG frames on this socket (before the peer connection is up, or when
 *      it fails) — same screenshots, so the phone is never blank.
 *
 * Diagnostics: GET /api/screen-live/diag prints every number at once.
 *
 * Wire (JSON text frames):
 *   mac -> phone : {type:'status', bound, displayId, width, height, scale, mode, locked?, error?, displays?}
 *                  locked: the Mac sits behind its lock screen (the picture is the lock screen;
 *                  the phone may send {type:'unlock'})
 *                  displays: [{id, name, width, height, scale, primary}] — the monitors the phone
 *                  may pick from (reconnect with ?display=<id>); absent where it can't choose
 *                  windows: true — the phone may control one window instead (reconnect with ?window=<id>)
 *                  windowClose: 'mac' | 'windows' — the phone may close a window ({type:'close_window', id}),
 *                  its x where that computer puts it
 *                  windowFocus: true — the phone's dock may bring an app forward ({type:'focus_window', id}),
 *                  onto the phone's own display when that is the picture
 *                  window: {id, app, title, bundleId?} — the picture is that window alone; width/height
 *                  are then the window's, and input fractions are of the window (absent while locked)
 *                  windowClosed: true — the requested window is gone; this is the whole display again
 *                  phoneDisplay: bool — (macOS) the picture is the display made at the phone's shape
 *                  (screen-phone-display.ts); present where the phone may ask for it
 *                  phoneDisplayError: why the last ask failed (the picture stayed the Mac's own display)
 *                  {type:'windows', windows:[{id, pid, app, bundleId?, title, width, height, displayId,
 *                  focused?, icon?, thumb?, thumbWidth?, thumbHeight?}], error?}   // reply to {type:'windows'}
 *                  {type:'frame', data, width, height, seq}   // with ack=1 the viewer answers
 *                  {type:'frame_ack', frame: seq} once it has drawn it; only the newest frames go out while
 *                  older ones are on their way (screen-frame-flow.ts)
 *                  {type:'pulse', mode, seq, frames?, captureAgeMs?}   // every second: the Mac is alive;
 *                  seq: JPEG frames sent; frames: video frames sent (mode 'video'). A viewer whose
 *                  picture stands still while these climb, or that hears no pulse, is frozen
 *                  {type:'viewport', width, height}   // pixel size of the JPEG frames
 *                  {type:'error', message}
 *                  {type:'rtc', state:'failed', retry:true}   // the Mac dropped a video that stopped: start again
 *                  {type:'rtc_offer', sdp, iceServers, motion?}   // motion: open the negotiated
 *                  'motion' data channel (id 100, unordered, no retransmits) and send the pointer's
 *                  moves there; every input message may carry seq (rising), and a move older than
 *                  the newest seq taken is dropped | {type:'rtc_ice', candidate} | {type:'rtc', state}
 *                  {type:'unlock_result', ok, outcome:'unlocked'|'not_locked'|'still_locked'|'error', error?}
 *                  {type:'rtc_stats', width, height, fps, kbps, targetKbps, qp, rttMs, codec, profile, encoder, path, limit,
 *                  frames, captureAgeMs?, captureRestarts?}   // the native bridge's capture watchdog
 *                  (desktop-native sl_rtcwatch.go): how old the capture's last picture is, its restarts
 *                  {type:'scroll_info', value?, visible?}   // the scrollbar under the pointer, mouse mode (screen-scroll.ts)
 *   phone -> mac : {type:'pointer', action:'move'|'down'|'up'|'click'|'double'|'right'|'middle', x, y, button?}
 *                  {type:'scroll', x, y, dx, dy}       // dx/dy in Mac points, natural direction
 *                  {type:'scroll_to', x, y, value}     // the scroll area there to value (0 top … 1 bottom), macOS
 *                  {type:'text', text} | {type:'key', key}
 *                  {type:'unlock', password} | {type:'lock'}
 *                  {type:'windows', light?, icons?}   // the window picker's list (icons + snapshots;
 *                  light: no snapshots, for the window orb — the reply says light: true; icons: false
 *                  leaves the icons out too, once the phone has them)
 *                  {type:'focus_previous'}            // the window orb: the previous app's front window
 *                  comes forward (status windowOrb: true says this Mac takes it)
 *                  {type:'phone_display', size?:{w, h}}   // "Fit to phone screen": show a display made at
 *                  the phone's shape, for a picture shown in w×h points (sent again as that changes:
 *                  the keyboard, a fold); size absent goes back to the Mac's own. The display goes
 *                  the moment the phone leaves.
 *                  {type:'frame_ack', frame}          // with ack=1: frame `frame` (its seq) is drawn
 *                  {type:'viewer_stats', mode, fps, frames, freezes, worstFreezeMs, frozenMs?}   // every few
 *                  seconds: what the viewer drew; freezes counts stills of 2 s and more (GET /api/screen-live/diag).
 *                  A phone that sent one and then nothing for PHONE_SILENT_MS is taken for gone: its session ends.
 *                  {type:'rtc_start', relayOnly?, audio?, view?, quality?, codecs?} | {type:'rtc_answer', sdp} | {type:'rtc_ice', candidate} | {type:'rtc_stop'}
 *                  {type:'rtc_quality', view?, quality?, background?}   // while the video streams
 *                  view: {w, h} — device pixels the picture is shown in (zoom included): the
 *                  picture is no bigger than that (short edge at least 360), as Airhand's fit
 *                  quality: {fps?, kbps?, maxShort?} — the viewer's preset (maxShort 0: uncapped)
 *                  background: true — the viewer is not looking; 5 fps until it is again
 *                  Neither given: the old fixed limits (2560 box, 30 fps, 12 Mbit/s).
 */

import { desktopCapturer, powerSaveBlocker, screen, systemPreferences } from './headless/electron-shim';
import { createHash, randomBytes } from 'node:crypto';
import { promises as fs } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import type { WebSocket } from 'ws';
import { iabRtcBridge, type RtcDisplaySource, type RtcIceServer, type RtcSession, type VirtualDisplayInfo } from './iab-rtc-bridge';
import { parsePhoneSize, PHONE_DISPLAY_TAKEN, PhoneDisplayReclaim, PhoneDisplays } from './screen-phone-display';
import { MacChromeControl, type MacChrome } from './screen-mac-chrome';
import { WindowFits } from './screen-window-fit';
import { msSinceLastComputerUseAction } from './pip/computerUseActivityClock';
import {
    detectLinuxDesktop,
    linuxSessionLocked,
    lockLinuxSession,
    openLinuxScreen,
    type LinuxScreen,
    type ScreenDisplay,
    type ScreenWindowListing,
} from './screen-linux';
import { openWindowsScreen } from './screen-windows';
import { nativeScreenLock, nativeScreenPrivacy, nativeScreenState } from './window-capture-native-host';
import { PrivacyScreen } from './screen-privacy';
import { previousWindow } from './screen-previous-window';
import { screenCursorPlan } from './screen-cursor';
import { FrameFlow, LoopLagMonitor, type FlowSnapshot } from './screen-frame-flow';
import { foldScroll, parseScrollInfo, ScrollInfoWatch, type PendingScroll } from './screen-scroll';
import { readScreenLockSetting } from './screenLockSetting';
import { clipboardIsTransient, readClipboardText, writeClipboardText } from './system-clipboard';
import { computerUseManager, ComputerUseError, isRetryableComputerUseError, type RemoteInputArgs, type ScreenWindowRow } from './tools/computerUseManager';
import type { IabFrame } from './tools/iabManager';
import { parseVideoQuality, parseVideoView, videoLimits, viewerFrameWidth, type ScreenVideoQuality, type ScreenVideoView } from './screen-video-limits';

export interface ScreenLiveOptions {
    /** ICE servers for the WebRTC upgrade (TURN credentials come from the relay). */
    iceServers?: () => Promise<RtcIceServer[]>;
    /** CGDirectDisplayID to show; the main display when omitted. */
    displayId?: number;
    /** CGWindowID to show alone instead of the whole display (macOS). */
    windowId?: number;
    /**
     * "Fit to phone screen" asked with the socket itself (`?fit=WxH`, the
     * phone's points, as its `phone_display` ask): the display at the
     * phone's shape is made before the first status and picture, so the
     * screen opens fitted instead of showing the Mac's own display in black
     * bars for the 3–5 s the display takes, then jumping. At most
     * FIT_FIRST_WAIT_MS: past that the Mac's own display shows meanwhile.
     */
    fit?: { w: number; h: number };
    /** The viewer acks each frame it draws (`?ack=1`, screen-frame-flow.ts). */
    ack?: boolean;
    /** Send JPEG fallback frames as raw binary WS frames (`?bin=1`), avoiding 33% base64 bloat. */
    bin?: boolean;
    /**
     * Settings → Remote Access → "Lock the computer again when the phone
     * leaves" (screen-relock.ts), read when the re-lock is due. Off keeps a
     * computer the phone unlocked unlocked for the agents working on it.
     * Absent: locked again.
     */
    relockWhenPhoneLeaves?: () => boolean;
    /**
     * Settings → Remote Access → "Lock the computer when the phone leaves"
     * (screen-relock.ts), read when the lock is due: the computer is locked
     * when the phone's session ends even if the phone did not unlock it.
     * Absent: off.
     */
    lockWhenPhoneLeaves?: () => boolean;
}

/** How long a socket opened with `?fit=` waits for the phone's display before showing the Mac's own meanwhile. */
export const FIT_FIRST_WAIT_MS = 6_000;

/** Binary JPEG frame marker: `[0x01][seq u32 BE][width u16 BE][height u16 BE][jpeg bytes]`. */
export const SCREEN_BIN_FRAME_MARKER = 0x01;

export function encodeBinaryScreenFrame(seq: number, width: number, height: number, jpeg: Buffer): Buffer {
    const out = Buffer.allocUnsafe(9 + jpeg.byteLength);
    out[0] = SCREEN_BIN_FRAME_MARKER;
    out.writeUInt32BE(seq >>> 0, 1);
    out.writeUInt16BE(Math.min(0xffff, Math.max(0, Math.round(width))), 5);
    out.writeUInt16BE(Math.min(0xffff, Math.max(0, Math.round(height))), 7);
    jpeg.copy(out, 9);
    return out;
}

const FALLBACK_ICE_SERVERS: RtcIceServer[] = [{ urls: 'stun:stun.cloudflare.com:3478' }];

// Helper screenshots: each one is a ScreenCaptureKit grab plus a JPEG encode
// in the helper process. 8 fps reads as live for a desktop while leaving the
// helper free for the agent's own AX work.
// A live picture's shot normally takes well under a second. One the
// helper is still inside after this long is a ScreenCaptureKit capture
// that won't come back (macOS reconfiguring its displays when the phone's
// display comes, Discord: fengweilin): the connection is reset and the
// shot retried after 10 s, not after the 30 s an agent's shot gets.
const LIVE_SHOT_TIMEOUT_MS = 10_000;
const JPEG_INTERVAL_MS = 125;
const JPEG_MAX_WIDTH = 1280;
const JPEG_QUALITY = 0.55;
// Once WebRTC carries the picture the socket no longer sees these JPEGs
// (the bridge paints them onto its canvas and H.264 does the wire), so
// they can be the display's own size: the second lossy step then costs
// little sharpness. Their size and quality: grabCaptureParams (extending handedRtcFrame with JPEG tier-0 lift & rollback).
const JPEG_RTC_MAX_WIDTH = 1920;
const JPEG_RTC_QUALITY = 0.88;
const JPEG_RTC_HD_MAX_WIDTH = 2560;
const JPEG_RTC_HD_QUALITY = 0.92;
const JPEG_RTC_NATIVE_MAX_WIDTH = 3840;
const JPEG_RTC_NATIVE_QUALITY = 0.95;

/**
 * Capture width/quality for screenshot-fed desktops (Linux Wayland/X11/portal,
 * Windows fallback, macOS helper JPEG). Honors explicit HD / Native (Original)
 * viewer presets instead of hard-capping grabbed desktops at 1920@0.80 (RTC)
 * or 1280@0.55 (JPEG), while letting FrameFlow congestion tiers still step down
 * immediately whenever delivery slows.
 */
export function grabCaptureParams(opts: {
    rtcConnected: boolean;
    tier: { maxWidth: number; quality: number };
    viewerWidth: number;
    qualityPreset?: ScreenVideoQuality;
    legacyCaps?: boolean;
}): { maxWidth: number; quality: number } {
    const { rtcConnected, tier, viewerWidth, qualityPreset, legacyCaps } = opts;
    if (legacyCaps) {
        return {
            maxWidth: Math.min(rtcConnected ? JPEG_RTC_MAX_WIDTH : Math.min(JPEG_MAX_WIDTH, tier.maxWidth), viewerWidth),
            quality: rtcConnected ? 0.8 : Math.min(JPEG_QUALITY, tier.quality),
        };
    }
    const maxShort = qualityPreset?.maxShort;
    if (rtcConnected) {
        if (maxShort === 0) {
            return { maxWidth: Math.min(JPEG_RTC_NATIVE_MAX_WIDTH, viewerWidth), quality: JPEG_RTC_NATIVE_QUALITY };
        }
        if (maxShort !== undefined && maxShort >= 1440) {
            return { maxWidth: Math.min(JPEG_RTC_HD_MAX_WIDTH, viewerWidth), quality: JPEG_RTC_HD_QUALITY };
        }
        return { maxWidth: Math.min(JPEG_RTC_MAX_WIDTH, viewerWidth), quality: JPEG_RTC_QUALITY };
    }
    // JPEG mode over WS: only lift above FLOW_TIERS[0] when the link is healthy (top tier).
    // A held preset keeps its size on a slow link; the flow sends fewer pictures instead.
    if (maxShort !== undefined && (tier.maxWidth >= JPEG_MAX_WIDTH || qualityPreset?.hold)) {
        if (maxShort === 0) {
            return { maxWidth: Math.min(2560, viewerWidth), quality: 0.85 };
        }
        if (maxShort >= 1440) {
            return { maxWidth: Math.min(1920, viewerWidth), quality: 0.78 };
        }
        if (maxShort >= 1080) {
            return { maxWidth: Math.min(1600, viewerWidth), quality: 0.7 };
        }
    }
    return {
        maxWidth: Math.min(JPEG_MAX_WIDTH, tier.maxWidth, viewerWidth),
        quality: Math.min(JPEG_QUALITY, tier.quality),
    };
}
// The agent's AX traversals share the helper; right after one of its actions
// the capture steps aside (see pipFrameSources for the same rule).
const YIELD_TO_ACTION_MS = 400;
// The window picker's snapshots: enough to recognise a window on a phone card.
const WINDOW_THUMB_WIDTH = 400;
// While Chromium streams one window itself, a tiny capture now and then
// still notices it moving, resizing or closing.
const WINDOW_PROBE_WIDTH = 32;
const ERROR_THROTTLE_MS = 2_000;
/** The viewer hears the Mac is alive this often ({type:'pulse'}). */
const PULSE_MS = 1_000;
/**
 * A phone that says how it is doing (`viewer_stats`, every 5 s on iOS and
 * Android) and then says nothing for this long is gone: killed, frozen in
 * the background, or off the network with the socket left open behind a
 * relay. Its session ends as if the socket had closed, so nothing it held
 * (the display at its shape with the Mac's windows on it, the privacy
 * cover, keys held down, the hidden Dock) outlives it on the Mac
 * (X: @WeekitAlex, 2026-12-09: the Dock gone and a browser that would not
 * come forward until Alma was quit, after leaving the remote screen).
 */
export const PHONE_SILENT_MS = 20_000;
/**
 * The native bridge sends its stats every 2 s while its video is connected;
 * none for this long means the bridge's session is wedged: drop it and let
 * the viewer start a new one (the JPEG carries the picture meanwhile).
 */
const RTC_STATS_STALE_MS = 8_000;
const RTC_DISCONNECT_STALE_MS = 4_000;
const RTC_CONNECT_STALE_MS = 12_000;
/** How long a video request waits for the native app's bridge before the phone is told there is no video. */
const RTC_BRIDGE_WAIT_MS = 3_000;
/** A summary line in the log this often while a viewer watches. */
const SUMMARY_LOG_MS = 30_000;
/** Log the phone's input instead of posting it (testing against a live desktop). */
const INPUT_DRY_RUN = process.env.ALMA_SCREEN_INPUT_DRY_RUN === '1';
/** How often the keyboard focus is looked at between the phone's own clicks. */
const FOCUS_POLL_MS = 1_500;
/** How often the shown monitor's workspaces are read (a keyboard shortcut on the desk switches them too). */
const WORKSPACE_POLL_MS = 1_500;
/** Clipboard text longer than this stays on the machine it was copied on. */
const CLIPBOARD_MAX_CHARS = 64 * 1024;
const CLIPBOARD_POLL_MS = 1000;
// Each Windows read starts PowerShell: fewer of them.
const CLIPBOARD_POLL_MS_WIN = 2500;
const CLIPBOARD_TYPING_QUIET_MS = 1500;
/** How often the lock screen is checked while the phone watches. */
const LOCK_POLL_MS = 1500;
/** Wrong passwords in a row before unlocking pauses (macOS adds its own delays after a few). */
const UNLOCK_MAX_FAILURES = 3;
const UNLOCK_COOLDOWN_MS = 60_000;
/** How long a password typed into a Linux lock screen gets to bring the picture back. */
const LINUX_UNLOCK_WAIT_MS = 8_000;

/**
 * A Mac unlocked from the phone is locked again once the phone has been gone
 * this long (unless its lock screen is turned off: see screenLockSetting.ts). The grace covers a socket that reopens (another monitor picked,
 * a network blip, the app coming back from the background) without the desk
 * standing open after the phone is really gone.
 */
const RELOCK_GRACE_MS = 30_000;
/**
 * The phone closed the computer's page on purpose (it says `leave` first):
 * no socket is coming back, so the desk is locked again at once, not 30s
 * later while its owner looks at it unlocked (Discord: lucas).
 */
const RELOCK_LEAVE_MS = 1_500;
let relockTimer: NodeJS.Timeout | null = null;
/**
 * Whether the pending relockTimer exists because the phone unlocked the
 * computer (as opposed to only checking "Lock the computer when the phone
 * leaves" when the last socket closes).
 */
let relockTimerForUnlock = false;
/**
 * The Mac was unlocked from a phone that left while another socket was still
 * open (the phone back already, its old socket not yet given up on): it is
 * locked again when the last socket goes (Discord: Axel Burks).
 */
let relockOwed = false;

// ---- the Mac's own cursor ----
// In mouse mode the phone draws the pointer itself, at the finger, at once.
// The Mac's cursor in the picture would be a second one, trailing behind by
// the video's delay — and it is the one people end up aiming with. The
// picture leaves it out (screen-cursor.ts); a picture that cannot keeps it,
// and the phone draws none. Nothing hides it on the Mac any more; the hide
// below only lifts one an older build left. The helper lets a hide lapse
// unless renewed, so a crash never leaves the Mac without a cursor.
const CURSOR_RENEW_MS = 2_000;
const cursorHiders = new Set<symbol>();
let cursorRenewTimer: NodeJS.Timeout | null = null;
const applyCursorHidden = () => {
    if (process.platform !== 'darwin' || INPUT_DRY_RUN || !computerUseManager.isAvailable()) return;
    const hide = cursorHiders.size > 0;
    if (hide && !cursorRenewTimer) {
        cursorRenewTimer = setInterval(() => void computerUseManager.remoteCursor(true).catch(() => undefined), CURSOR_RENEW_MS);
    } else if (!hide && cursorRenewTimer) {
        clearInterval(cursorRenewTimer);
        cursorRenewTimer = null;
    }
    // An older helper without remote_cursor: the cursor just stays.
    void computerUseManager.remoteCursor(hide).catch(() => undefined);
};
const setCursorHiddenBy = (who: symbol, hidden: boolean) => {
    const had = cursorHiders.has(who);
    if (hidden === had) return;
    if (hidden) cursorHiders.add(who);
    else cursorHiders.delete(who);
    applyCursorHidden();
};

// ---- the Mac's cursor shape ----
// The pointer the phone draws in mouse mode takes the shape the Mac's
// cursor has now — an I-beam over text, a hand over a link, a resize arrow
// at a window's edge — or the phone's arrow claims a click does what it
// won't. The helper reads it (the Mac knows it even while hidden); it goes
// to the phone only when it changes.
const CURSOR_SHAPE_POLL_MS = 100;
/** Failed reads in a row (an older helper without the command) before polling stops. */
const CURSOR_SHAPE_MAX_FAILURES = 5;
type CursorShapeMsg = { type: 'cursor'; id: string; png: string; width: number; height: number; hot_x: number; hot_y: number; scale: number };
const cursorShapeWatchers = new Map<symbol, (msg: CursorShapeMsg) => void>();
let cursorShape: CursorShapeMsg | null = null;
let cursorShapeTimer: NodeJS.Timeout | null = null;
let cursorShapeReading = false;
let cursorShapeFailures = 0;
const readCursorShape = async () => {
    if (cursorShapeReading) return;
    cursorShapeReading = true;
    try {
        const r = await computerUseManager.remoteCursorShape(cursorShape?.id);
        if (!r.ok || !r.id) throw new Error('no cursor');
        cursorShapeFailures = 0;
        if (r.id === cursorShape?.id || !r.png) return;
        cursorShape = {
            type: 'cursor',
            id: r.id,
            png: r.png,
            width: Number(r.width) || 0,
            height: Number(r.height) || 0,
            hot_x: Number(r.hot_x) || 0,
            hot_y: Number(r.hot_y) || 0,
            // Accessibility's pointer size: the phone draws it as big as the Mac does.
            scale: Number(r.scale) || 1,
        };
        for (const deliver of cursorShapeWatchers.values()) deliver(cursorShape);
    } catch {
        cursorShapeFailures += 1;
        if (cursorShapeFailures >= CURSOR_SHAPE_MAX_FAILURES && cursorShapeTimer) {
            clearInterval(cursorShapeTimer);
            cursorShapeTimer = null;
        }
    } finally {
        cursorShapeReading = false;
    }
};
const watchCursorShape = (who: symbol, deliver: ((msg: CursorShapeMsg) => void) | null) => {
    if (process.platform !== 'darwin' || !computerUseManager.isAvailable()) return;
    if (deliver) {
        const fresh = !cursorShapeWatchers.has(who);
        cursorShapeWatchers.set(who, deliver);
        if (fresh && cursorShape) deliver(cursorShape);
    } else {
        cursorShapeWatchers.delete(who);
    }
    if (cursorShapeWatchers.size > 0 && !cursorShapeTimer) {
        cursorShapeFailures = 0;
        cursorShapeTimer = setInterval(() => void readCursorShape(), CURSOR_SHAPE_POLL_MS);
        void readCursorShape();
    } else if (cursorShapeWatchers.size === 0 && cursorShapeTimer) {
        clearInterval(cursorShapeTimer);
        cursorShapeTimer = null;
    }
};
let liveSockets = 0;
// The privacy screen over the computer's monitors while a phone that wants
// it is connected (screen-privacy.ts): Windows and macOS, through the
// native app (on macOS the helper's shot_display leaves it out too,
// computer-use Capture.swift).
const PRIVACY_SCREEN = process.platform === 'win32' || process.platform === 'darwin';
const privacyScreen = new PrivacyScreen(nativeScreenPrivacy);
/** Before the Dock is brought onto the phone's display: macOS may make a new display the main one a second or two after it comes. */
const PHONE_DOCK_AFTER_MS = 2_500;

// The menu bar and Dock the phone hid (screen-mac-chrome.ts): put back a
// moment after the last phone leaves, so one stepping out to the home
// screen and straight back doesn't make the Mac's bars jump.
const macChrome = new MacChromeControl();
let macChromeRestore: ReturnType<typeof setTimeout> | null = null;
const MAC_CHROME_RESTORE_MS = 20_000;
/** …and at once (as soon as macOS takes it) when the phone left on purpose or went silent. */
const MAC_CHROME_LEAVE_MS = 1_500;

// ---- diagnostics (GET /api/screen-live/diag) ----
const diagSessions = new Map<number, () => Record<string, unknown>>();
let diagNextId = 0;
const diagEvents: { at: string; session?: number; event: string }[] = [];
const noteDiag = (event: string, session?: number) => {
    diagEvents.push({ at: new Date().toISOString(), ...(session !== undefined ? { session } : {}), event });
    if (diagEvents.length > 100) diagEvents.shift();
};
// The main thread's stalls while a phone watches: every input, ack and
// frame waits behind them.
const loopLag = new LoopLagMonitor(st => {
    if (st.ms < 1_000) return;
    console.warn(`[screen-live] main thread stalled ${st.ms}ms`);
    noteDiag(`main thread stalled ${st.ms}ms`);
});

/** Every number of the Screen tab at once: GET /api/screen-live/diag. */
export async function screenLiveDiagnostics(): Promise<Record<string, unknown>> {
    let helperPing: Record<string, unknown> = { available: computerUseManager.isAvailable() };
    if (process.platform === 'darwin' && computerUseManager.isAvailable()) {
        const started = Date.now();
        try {
            const pong = await Promise.race([
                computerUseManager.ping(),
                new Promise<never>((_, reject) => setTimeout(() => reject(new Error('no answer in 3s')), 3_000).unref?.()),
            ]);
            helperPing = { available: true, ok: true, ms: Date.now() - started, version: pong.version, uptimeS: pong.uptime_s };
        } catch (e) {
            helperPing = { available: true, ok: false, ms: Date.now() - started, error: e instanceof Error ? e.message : String(e) };
        }
    }
    const used = process.memoryUsage();
    return {
        at: new Date().toISOString(),
        sessions: [...diagSessions.values()].map(f => f()),
        helper: helperPing,
        mainThread: loopLag.snapshot(),
        rss: used.rss,
        events: diagEvents.slice(-40),
    };
}

/** A screen socket opened: a pending re-lock now belongs to it. */
function claimPendingRelock(): boolean {
    if (!relockTimer) return false;
    clearTimeout(relockTimer);
    relockTimer = null;
    const forUnlock = relockTimerForUnlock;
    relockTimerForUnlock = false;
    return forUnlock;
}

function scheduleRelock(
    delayMs = RELOCK_GRACE_MS,
    forUnlock = true,
    relockWhenPhoneLeaves?: () => boolean,
    lockWhenPhoneLeaves?: () => boolean
) {
    if (relockTimer) clearTimeout(relockTimer);
    relockTimerForUnlock = forUnlock;
    relockTimer = setTimeout(() => {
        relockTimer = null;
        const owedForUnlock = relockTimerForUnlock;
        relockTimerForUnlock = false;
        if (liveSockets > 0) {
            if (owedForUnlock) relockOwed = true;
            return;
        }
        let shouldRelock = false;
        if (owedForUnlock) {
            // Its owner keeps it unlocked for the agents at work on it (X: @JasonLeeForOnly).
            shouldRelock = true;
            try {
                shouldRelock = relockWhenPhoneLeaves?.() ?? true;
            } catch (e) {
                console.warn('[screen-live] re-lock setting unreadable, locking again:', e instanceof Error ? e.message : e);
            }
        }
        // "Lock the computer when the phone leaves" defaults off: only an
        // explicit true locks, and unreadable settings keep it unlocked.
        let shouldAlwaysLock = false;
        if (lockWhenPhoneLeaves) {
            try {
                shouldAlwaysLock = lockWhenPhoneLeaves() === true;
            } catch (e) {
                console.warn('[screen-live] lock-when-phone-leaves setting unreadable, keeping unlocked:', e instanceof Error ? e.message : e);
            }
        }
        if (!shouldRelock && !shouldAlwaysLock) {
            if (owedForUnlock) {
                console.log('[screen-live] not re-locking: "Lock the computer again when the phone leaves" is off');
            }
            return;
        }
        const verb = owedForUnlock ? 're-lock' : 'lock';
        const notLockingVerb = owedForUnlock ? 'not re-locking' : 'not locking';
        if (process.platform === 'win32') {
            // Unlocked from the phone through the Alma Screen service: lock
            // it again, as a Mac is.
            void (async () => {
                if (!(await nativeScreenState()).locked) await nativeScreenLock();
            })().catch(e => console.warn(`[screen-live] ${verb} failed:`, e instanceof Error ? e.message : e));
            return;
        }
        if (process.platform === 'linux') {
            // Unlocked by the password the phone typed blind: lock it again.
            void (async () => {
                if (!(await linuxSessionLocked())) await lockLinuxSession();
            })().catch(e => console.warn(`[screen-live] ${verb} failed:`, e instanceof Error ? e.message : e));
            return;
        }
        void (async () => {
            // A Mac whose owner turned the lock screen off ("Require password
            // ... Never") never locks itself: leave it the way they keep it,
            // rather than turning every phone visit into a lock screen.
            if ((await readScreenLockSetting()) === 'off') {
                console.log(`[screen-live] ${notLockingVerb}: this Mac has its lock screen turned off`);
                return;
            }
            const s = await computerUseManager.sessionState();
            if (!s.locked) await computerUseManager.lockScreen();
        })().catch(e => console.warn(`[screen-live] ${verb} failed:`, e instanceof Error ? e.message : e));
    }, delayMs);
}

/** The display at the phone's shape (one for the Mac, see screen-phone-display.ts). */
export const phoneDisplays = new PhoneDisplays(iabRtcBridge);
/** Windows shown alone at the phone's shape, each put back once its phone has let it go. */
const windowFits = new WindowFits({
    fit: (id, w, h) => computerUseManager.fitWindow(id, w, h),
    place: (id, frame, expect) => computerUseManager.placeWindow(id, frame, expect),
});

function displayInfo(displayId?: number) {
    // The phone's display, before (and while) the Mac's list has it.
    const phone = phoneDisplays.current;
    if (phone && displayId === phone.id) return { id: phone.id, width: phone.width, height: phone.height, scale: phone.scale || 2 };
    const all = screen.getAllDisplays();
    const d = (displayId !== undefined ? all.find(x => x.id === displayId) : undefined) ?? screen.getPrimaryDisplay();
    return { id: d.id, width: d.bounds.width, height: d.bounds.height, scale: d.scaleFactor };
}

/** The Mac's displays for the phone's picker; the main display (menu bar) leads. */
function macDisplays(): ScreenDisplay[] {
    const primary = screen.getPrimaryDisplay().id;
    // The phone's display is not one to pick.
    return screen
        .getAllDisplays()
        .filter(d => !phoneDisplays.wasPhoneDisplay(d))
        .map((d, i) => ({
            id: d.id,
            name: d.label || (d.internal ? 'Built-in Display' : `Display ${i + 1}`),
            width: d.bounds.width,
            height: d.bounds.height,
            scale: d.scaleFactor || 1,
            primary: d.id === primary,
        }));
}

/** The display to show: the one the phone asked for while it still exists, else the primary. */
function pickDisplay(list: ScreenDisplay[], requested?: number): ScreenDisplay | undefined {
    return list.find(d => d.id === requested) ?? list.find(d => d.primary) ?? list[0];
}

/** The desktopCapturer source for a display — only when the app already holds Screen Recording (asking prompts on the user's screen). */
async function displaySource(display: ReturnType<typeof displayInfo>, edge: number): Promise<RtcDisplaySource | undefined> {
    // Windows (sl_wincapture_windows.go) and Linux Wayland wlroots
    // (sl_wlcapture_linux.go): the native app grabs the monitor directly and
    // feeds the encoder instead of the screenshot JPEG pump. On X11/GNOME/KDE
    // or older apps, getSources returns [] and the screenshot pump stays.
    if (process.platform !== 'darwin' && process.platform !== 'win32' && process.platform !== 'linux') return undefined;
    if (process.platform === 'linux' && process.env.ALMA_NO_LINUX_NATIVE_CAPTURE === '1') return undefined;
    if (systemPreferences.getMediaAccessStatus('screen') !== 'granted') return undefined;
    // Just made: the capture finds it by its id before the source list does.
    if (phoneDisplays.isPhoneDisplay(display.id)) return { kind: 'display', id: `screen:${display.id}:0`, maxWidth: edge, maxHeight: edge };
    try {
        const sources = await desktopCapturer.getSources({ types: ['screen'], thumbnailSize: { width: 0, height: 0 } });
        const match =
            sources.find(s => s.display_id === String(display.id)) ??
            (process.platform === 'linux' && display.name ? sources.find(s => s.name === display.name || s.name.startsWith(`${display.name} `)) : undefined) ??
            sources[0];
        if (!match) return undefined;
        return { kind: 'display', id: match.id, maxWidth: edge, maxHeight: edge };
    } catch (e) {
        console.warn('[screen-live] desktop sources unavailable:', e instanceof Error ? e.message : e);
        return undefined;
    }
}

/** The desktopCapturer source for one window (same Screen Recording rule as displaySource). */
async function windowSource(windowId: number, edge: number): Promise<RtcDisplaySource | undefined> {
    if (process.platform !== 'darwin') return undefined;
    if (systemPreferences.getMediaAccessStatus('screen') !== 'granted') return undefined;
    try {
        const sources = await desktopCapturer.getSources({ types: ['window'], thumbnailSize: { width: 0, height: 0 } });
        const match = sources.find(s => s.id.startsWith(`window:${windowId}:`));
        if (!match) return undefined;
        return { kind: 'display', id: match.id, maxWidth: edge, maxHeight: edge };
    } catch (e) {
        console.warn('[screen-live] window sources unavailable:', e instanceof Error ? e.message : e);
        return undefined;
    }
}

const isWindowClosed = (e: unknown) =>
    (e as { code?: unknown } | null)?.code === 'window_closed' || /window_closed/.test(e instanceof Error ? e.message : String(e));

/**
 * What the phone is told when a capture fails. `code` lets it tell a slow
 * capture (`timeout`, `connection_reset`: retry) from a helper that went away
 * (`helper_disconnected`); the message never carries the helper's internals.
 */
export function captureErrorFor(e: unknown): { message: string; code?: string; retryable?: boolean } {
    const raw = e instanceof Error ? e.message : String(e);
    if (e instanceof Error && e.name === 'DisplayAsleepError') return { message: raw, code: 'display_asleep' };
    // Windows behind its lock screen (the native app's NativeScreenError):
    // its own words, which say to unlock it at the computer (Discord: sukkk).
    if ((e as { code?: unknown } | null)?.code === 'locked') return { message: raw, code: 'locked' };
    // Linux: the X display gives only black (screen-linux.ts openX11Screen), in its own words.
    if ((e as { code?: unknown } | null)?.code === 'black') return { message: raw, code: 'black' };
    if (e instanceof ComputerUseError) {
        const retryable = e.retryable;
        switch (e.code) {
            case 'timeout':
                return { message: 'Screen capture timed out', code: e.code, retryable };
            case 'connection_reset':
                return { message: 'Screen capture was interrupted', code: e.code, retryable };
            case 'helper_disconnected':
                return { message: 'The screen helper on the computer stopped', code: e.code, retryable };
            default:
                return { message: `Screen capture failed: ${raw}`, code: e.code, retryable };
        }
    }
    return { message: `Screen capture failed: ${raw}` };
}

export function attachScreenLiveSocket(ws: WebSocket, options: ScreenLiveOptions = {}): void {
    let closed = false;
    let seq = 0;
    let rtc: RtcSession | null = null;
    // The viewer's picture size, preset and whether it is looking (rtc_start /
    // rtc_quality), and the pixel size of what the video captures.
    let videoView: ScreenVideoView | undefined;
    let videoQuality: ScreenVideoQuality | undefined;
    let videoBackground = false;
    // The video captures the screen itself (rtc_quality can resize it).
    let rtcCaptures = false;
    let rtcConnected = false;
    // The bridge captures the display itself: helper screenshots are not needed while it streams.
    let rtcNative = false;
    let rtcGeneration = 0;
    let viewportW = 0;
    let viewportH = 0;
    let latestFrame: IabFrame | null = null;
    let pumpTimer: NodeJS.Timeout | null = null;
    let pumpBusy = false;
    // `?fit=`: no status and no picture until the phone's display is made
    // (or FIT_FIRST_WAIT_MS has gone by).
    let fitFirst = false;
    let fitReady: Promise<void> | null = null;
    let captureFailures = 0;
    // The failure the log and the phone last heard of: another one is said
    // too, so the first (say, before the screen was open) never hides the
    // one that keeps the picture away.
    let reportedFailure: string | null = null;
    // Linux and Windows: why the desktop's screen could not be opened, kept
    // in every status while it stands.
    let openProblem: string | null = null;
    let lastErrorAt = 0;
    // The JPEG's flow: only the newest frames, as fast as the viewer draws them.
    const flow = new FrameFlow(Date.now, options.ack === true);
    const diagId = ++diagNextId;
    const openedAt = Date.now();
    // The bridge's last stats, and when they came (the video's own watchdog).
    let lastLive: (Record<string, unknown> & { frames?: number; captureAgeMs?: number; captureRestarts?: number }) | null = null;
    let lastLiveAt = 0;
    let rtcCreatedAt = 0;
    let rtcConnectedAt = 0;
    let rtcDisconnectedAt = 0;
    let rtcRebuilds = 0;
    let heldButton: { button: 'left' | 'right' | 'middle'; x: number; y: number; display_id?: number; window_id?: number } | null = null;
    // What the viewer last said it drew (viewer_stats).
    let viewer: Record<string, unknown> | null = null;
    let viewerFreezes = 0;
    let viewerLogAt = 0;
    let viewerLogs = 0;
    let pulseTimer: NodeJS.Timeout | null = null;
    /** When the phone was last heard from, once it has reported its stats (null: not watched for silence). */
    let heardAt: number | null = null;
    let summaryAt = Date.now();
    let inputQueue: Promise<void> = Promise.resolve();
    let clipTimer: NodeJS.Timeout | null = null;
    let clipReading = false;
    let lastClip: string | null = null;
    // When the phone last typed text: with an input method on the Mac, the
    // helper types through a transient paste and puts the clipboard back
    // after 0.8s (RemoteControl.swift).
    let lastTextAt = 0;
    // The lock screen: ScreenCaptureKit and Chromium's capture see nothing
    // behind it, so the helper's legacy capture carries the picture and the
    // phone can type the password (see LockScreen.swift).
    let locked = false;
    // Windows behind its lock screen (the native app's captures answer
    // `locked`): no app can see or type into it, so the phone is told to
    // unlock it at the computer — in every status for as long as it lasts,
    // not in one error the next status reads as over — and hears when it is
    // (X: @LinChristi58144). Its words, or null.
    let lockedAtComputer: string | null = null;
    let lockTimer: NodeJS.Timeout | null = null;
    let lockChecking = false;
    // This socket's claim on hiding the Mac's cursor (mouse mode on the phone).
    const cursorClaim = Symbol('screen-cursor');
    // The phone draws its own pointer (mouse mode): the Mac's stays out of
    // the picture (screen-cursor.ts). Whether the video capture and the
    // helper's screenshots can leave it out, as they said, and the cursor
    // last asked of the video.
    let phonePointer = false;
    let videoHidesCursor = false;
    let shotsHideCursor = false;
    let rtcCursorSent: boolean | undefined;
    let phoneDrawsSent: boolean | undefined;
    // Where the keyboard focus is: the phone raises its keyboard when a
    // click (or a key) lands in something that takes text, and puts it away
    // when the focus leaves — no separate input box to tap first.
    let focusTimer: NodeJS.Timeout | null = null;
    let focusChecking = false;
    let lastFocus: { editable: boolean; secure: boolean } | null = null;
    const focusFollowups: NodeJS.Timeout[] = [];
    // The shown monitor's workspaces (Hyprland, Sway): the phone draws a
    // button for each and switches with one tap, like the bar on the desk.
    let workspaceTimer: NodeJS.Timeout | null = null;
    let workspaceChecking = false;
    let lastWorkspaces = '[]';
    // The routine look waits while the phone is busy driving: it shares the
    // helper with the moves, and a pointer must never stutter for it.
    let lastInputAt = 0;
    // Cancels this socket's own helper requests when the phone leaves; the
    // shared helper connection stays up for everyone else.
    const session = new AbortController();
    let unlocking = false;
    let unlockFailures = 0;
    let unlockPausedUntil = 0;
    // This session unlocked the Mac: lock it again when the phone leaves,
    // so a remote unlock never leaves the desk open.
    let unlockedByPhone = claimPendingRelock();
    // The phone said it is leaving (its page closed, not a dropped network).
    let leaving = false;
    // A Linux desktop unlocked just after the phone typed into its lock
    // screen (the password, typed blind): the phone unlocked it, so it is
    // locked again when the phone leaves, as on a Mac (Discord: lucas).
    // Windows' lock screen takes no input from the phone without the Alma
    // Screen service (with it, checkLock notes the unlock): someone at the
    // desk unlocked it, and it stays theirs.
    const notePhoneUnlock = () => {
        if (process.platform === 'linux' && Date.now() - lastInputAt < 10_000) unlockedByPhone = true;
    };
    liveSockets += 1;
    if (macChromeRestore) {
        clearTimeout(macChromeRestore);
        macChromeRestore = null;
    }
    // Its keys held down (a game's), let go when the phone leaves.
    const heldKeys = new Set<string>();
    let macChromeState: MacChrome | null = null;
    if (process.platform === 'darwin' && !INPUT_DRY_RUN) {
        void macChrome
            .read()
            .then(now => {
                if (closed || !now || ownGrabs) return;
                macChromeState = now;
                // A window session holds its first status until shotWindow reports
                // the window's bounds (noteWindow); sending early announces desktop
                // dimensions without `window` and kicks off an early rtc_start.
                if (windowId === undefined || windowInfo !== null || locked) sendStatus();
            })
            .catch(() => undefined);
    }
    const tmpPath = path.join(os.tmpdir(), `alma-screen-${randomBytes(6).toString('hex')}.jpg`);
    // Linux settles which monitor once the desktop answers (Wayland has no primary of its own).
    let displayId = options.displayId;
    let display = displayInfo(displayId);
    let displays: ScreenDisplay[] | undefined;
    // One window instead of the whole display (macOS, and Windows through the
    // native app): the picture is that window alone and input fractions are
    // of it. Where it sits and how big it is come back with every capture.
    let windowId = process.platform === 'darwin' || process.platform === 'win32' ? options.windowId : undefined;
    let windowInfo: { app: string; title: string; bundleId?: string; width: number; height: number; displayId: number } | null = null;
    let windowsListing = false;
    let lightListing = false; // the orb's list, apart: it never holds back the picker's
    let lastLightWindowsHash: string | null = null;
    let focusSeq = 0;
    // "Fit to phone screen": the display made at the phone's shape while it
    // is shown, why the last ask failed, and what showed before it.
    let phoneShown: VirtualDisplayInfo | null = null;
    let phoneError: string | undefined;
    let beforePhone: { displayId?: number; windowId?: number } | null = null;
    // What the phone last started the video with (to start it again on another display).
    let rtcArgs: { relayOnly: boolean; audio: boolean; hevc444: boolean } | null = null;
    // Behind the lock screen there are no windows to show: the display is.
    const windowMode = () => windowId !== undefined && windowInfo !== null && !locked;
    // Linux and Windows have no helper: the desktop's own grabs and input
    // stand in for it (screen-linux.ts, screen-windows.ts).
    const ownGrabs = process.platform === 'linux' || process.platform === 'win32';
    let ownScreen: LinuxScreen | null = null;
    let helper = ownGrabs ? false : computerUseManager.isAvailable();
    // The phone is the only one using the computer, so the OS sees it as idle and would
    // blank or sleep it mid-session (Discord report). Hold it awake while the phone watches.
    const sleepBlocker = powerSaveBlocker.start('prevent-display-sleep');

    const send = (msg: Record<string, unknown>) => {
        if (closed || ws.readyState !== ws.OPEN) return;
        try {
            ws.send(JSON.stringify(msg));
        } catch {
            // closing
        }
    };

    const sendError = (message: string, force = false, detail: { code?: string; retryable?: boolean } = {}) => {
        const now = Date.now();
        if (!force && now - lastErrorAt < ERROR_THROTTLE_MS) return;
        lastErrorAt = now;
        send({ type: 'error', message, ...(detail.code ? { code: detail.code } : {}), ...(detail.retryable ? { retryable: true } : {}) });
    };

    const mode = () => (rtcConnected ? (rtcNative ? 'video' : 'video-jpeg') : 'jpeg');
    // The privacy screen's state as this phone last heard it: a change
    // (lifted at the computer, unsupported) is sent on its own.
    let privacySent: string | undefined;
    const unsubscribePrivacy = privacyScreen.subscribe(() => {
        if (privacySent === undefined || privacyScreen.stateFor(ws) === privacySent) return;
        if (windowId === undefined || windowInfo !== null || locked) sendStatus();
    });
    const sendStatus = (extra: Record<string, unknown> = {}) => {
        // `?fit=`: the first status is of the phone's display (begin sends it).
        if (fitFirst) return;
        const win = windowMode() ? windowInfo : null;
        const shown = win ? displayInfo(win.displayId) : display;
        send({
            type: 'status',
            bound: helper,
            displayId: shown.id,
            width: win ? win.width : display.width,
            height: win ? win.height : display.height,
            scale: shown.scale,
            mode: mode(),
            locked,
            platform: process.platform === 'win32' ? 'windows' : process.platform,
            ...(process.platform === 'linux'
                ? (() => {
                      const d = detectLinuxDesktop();
                      return d ? { desktop: d } : {};
                  })()
                : {}),
            ...(displays && displays.length > 0 ? { displays } : {}),
            ...((!ownGrabs && process.platform === 'darwin' && helper) || ownScreen?.windows ? { windows: true, windowOrb: true } : {}),
            ...(windowCloseKind() ? { windowClose: windowCloseKind() } : {}),
            ...(focusable() ? { windowFocus: true } : {}),
            ...(win && windowId !== undefined ? { window: { id: windowId, app: win.app, title: win.title, bundleId: win.bundleId } } : {}),
            ...(process.platform === 'darwin' && !ownGrabs ? { phoneDisplay: phoneShown !== null } : {}),
            // The helper sends the top row's sound, brightness and media keys.
            ...(process.platform === 'darwin' && !ownGrabs && helper ? { mediaKeys: true } : {}),
            ...(phoneError ? { phoneDisplayError: phoneError } : {}),
            // The menu bar and Dock, shown or auto-hidden (the phone's Session sheet).
            ...(macChromeState ? { macChrome: macChromeState } : {}),
            ...(ownGrabs ? { unlockAtComputer: lockedAtComputer !== null } : {}),
            // Linux's lock screen can't be captured, but keys still reach it:
            // the password typed blind unlocks it (Discord: tangcuyu).
            // typeUnlock: the phone may send {type:'unlock'} and the password
            // is typed in for it, so it can remember it as for a Mac.
            ...(ownGrabs && process.platform === 'linux' && lockedAtComputer !== null
                ? { typeToUnlock: true, ...(ownScreen ? { typeUnlock: true } : {}) }
                : {}),
            ...(lockedAtComputer ? { error: lockedAtComputer } : openProblem && !ownScreen ? { error: openProblem } : {}),
            ...(PRIVACY_SCREEN && !INPUT_DRY_RUN ? { privacyScreen: (privacySent = privacyScreen.stateFor(ws)) } : {}),
            ...extra,
        });
    };

    /** Where the shown window is now; the phone hears when its size or title changes. */
    const noteWindow = (w: { app: string; title: string; bundleId?: string; width: number; height: number; displayId: number }) => {
        const next = { app: w.app, title: w.title, bundleId: w.bundleId, width: Math.round(w.width), height: Math.round(w.height), displayId: w.displayId };
        const changed =
            !windowInfo ||
            windowInfo.width !== next.width ||
            windowInfo.height !== next.height ||
            windowInfo.title !== next.title ||
            windowInfo.displayId !== next.displayId;
        const resized = windowInfo
            ? windowInfo.width !== next.width || windowInfo.height !== next.height || windowInfo.displayId !== next.displayId
            : rtc !== null;
        windowInfo = next;
        if (changed) sendStatus();
        // The video was sized for the window as it was: refit it, or the
        // window is drawn into the old size, top-left, black beside it.
        if (resized) refitVideo(true);
    };

    /**
     * The shown display took another mode while the phone watched (a
     * resolution picked in System Settings or BetterDisplay). The capture
     * kept the old shape and fitted the new one into it, bars beside it,
     * while the phone's taps and its pointer landed by the display's new
     * size: the pointer on the phone and the Mac's drifted apart
     * (Discord: fengweilin). The phone hears the new size and the video
     * is sized for it.
     */
    const noteDisplayMode = () => {
        if ((windowId !== undefined && !locked) || phoneShown?.id === display.id) return;
        const now = displayInfo(display.id);
        if (now.id !== display.id) return; // gone: the next capture says
        // On Wayland/Linux, `displays` holds the compositor's real (fractional)
        // scale & logical size from hyprctl/swaymsg; don't overwrite it with
        // GTK3's integer scaleFactor when the underlying display didn't change.
        const listed = ownGrabs ? displays?.find(d => d.id === display.id) : undefined;
        const next = listed
            ? {
                  id: now.id,
                  width: now.width === display.width ? display.width : now.width,
                  height: now.height === display.height ? display.height : now.height,
                  scale: listed.scale > (now.scale || 1) ? listed.scale : now.scale,
              }
            : now;
        if (next.width === display.width && next.height === display.height && next.scale === display.scale) return;
        display = next;
        sendStatus();
        refitVideo(true);
    };

    /** The window is gone (closed, minimised, its app quit): back to the whole display. */
    const windowGone = () => {
        if (windowId === undefined) return;
        console.log('[screen-live] window closed, showing the display');
        windowFits.release(phoneKey, windowId);
        windowId = undefined;
        windowInfo = null;
        // Always bump rtcGeneration so an in-flight startRtc for this window aborts too.
        stopRtc('closed');
        sendStatus({ windowClosed: true });
        // Back on the desktop: at the phone's shape, if the phone asked for it.
        if (phoneWant && !phoneShown) void setPhoneDisplay(phoneWant);
    };

    /** The windows, front to back: with icons and snapshots of `thumbWidth` (0: none). */
    const windowRows = async (icons: boolean, thumbWidth: number): Promise<(ScreenWindowRow | ScreenWindowListing)[] | null> => {
        const own = ownScreen?.windows ? ownScreen : null;
        if (own?.windows) return own.windows({ icons, thumbWidth });
        if (ownGrabs || process.platform !== 'darwin' || !helper) return null;
        return (await computerUseManager.screenWindows({ icons, thumb_width: thumbWidth })).windows;
    };
    const focusOne = (wid: number) =>
        ownScreen?.focusWindow
            ? ownScreen.focusWindow(wid)
            : !ownGrabs && process.platform === 'darwin' && helper
              ? computerUseManager.focusWindow(wid)
              : undefined;
    const focusable = () => !!ownScreen?.focusWindow || (!ownGrabs && process.platform === 'darwin' && helper);
    /** Where windows can be closed from the phone: the corner its x sits in follows the computer's. */
    const windowCloseKind = (): 'mac' | 'windows' | undefined =>
        ownScreen?.closeWindow ? (process.platform === 'win32' ? 'windows' : 'mac') : !ownGrabs && process.platform === 'darwin' && helper ? 'mac' : undefined;
    const closeOne = (wid: number) =>
        ownScreen?.closeWindow
            ? ownScreen.closeWindow(wid)
            : !ownGrabs && process.platform === 'darwin' && helper
              ? computerUseManager.closeWindow(wid)
              : undefined;

    const listWindows = async (light = false, icons = true, fresh = false) => {
        if (light ? lightListing : windowsListing) return;
        if (light) lightListing = true;
        else windowsListing = true;
        const startFocusSeq = focusSeq;
        try {
            const rows = await windowRows(icons || !light, light ? 0 : WINDOW_THUMB_WIDTH);
            if (!rows) {
                send({ type: 'windows', windows: [], error: 'Choosing a window is only available on macOS and Windows', ...(light ? { light: true } : {}) });
                return;
            }
            const windows = rows.map(w => ({ ...w, width: Math.round(w.width), height: Math.round(w.height) }));
            if (light && options.bin && !fresh && focusSeq === startFocusSeq && process.env.ALMA_NO_SCREEN_WINDOWS_DEDUP !== '1') {
                const hash = createHash('sha256').update(JSON.stringify(windows)).digest('base64');
                if (hash === lastLightWindowsHash) {
                    send({ type: 'windows', light: true, unchanged: true });
                    return;
                }
                lastLightWindowsHash = hash;
            } else if (!light || focusSeq !== startFocusSeq) {
                lastLightWindowsHash = null;
            } else if (light && options.bin && fresh) {
                lastLightWindowsHash = createHash('sha256').update(JSON.stringify(windows)).digest('base64');
            }
            send({ type: 'windows', windows, ...(light ? { light: true } : {}) });
        } catch (e) {
            send({ type: 'windows', windows: [], error: e instanceof Error ? e.message : String(e), ...(light ? { light: true } : {}) });
        } finally {
            if (light) lightListing = false;
            else windowsListing = false;
        }
    };

    /**
     * Bring `wid` to the front, moving it onto the phone's virtual display when
     * active and re-raising it afterward so macOS separate Spaces don't leave
     * the moved window behind the display's previous front window. Clears light
     * window dedup so the client's optimistic reorder always resolves to truth.
     */
    const focusAndBring = async (wid: number): Promise<boolean> => {
        const req = focusOne(wid);
        if (!req) return false;
        const turn = ++focusSeq;
        lastLightWindowsHash = null;
        try {
            await req;
            if (closed || turn !== focusSeq) return false;
            if (phoneShown) {
                const moved = await phoneDisplays.bringWindow(phoneKey, wid);
                if (closed || turn !== focusSeq) return false;
                if (moved) {
                    await focusOne(wid);
                    if (closed || turn !== focusSeq) return false;
                }
            }
            followFocus('key');
            return true;
        } finally {
            lastLightWindowsHash = null;
        }
    };

    /** The window orb's lower half: back to the app the focus was in before. */
    const focusPrevious = async () => {
        try {
            const rows = await windowRows(false, 0);
            const prev = rows ? previousWindow(rows) : undefined;
            if (!prev) return;
            await focusAndBring(prev.id);
        } catch (e) {
            sendError(isWindowClosed(e) ? 'The window was closed' : e instanceof Error ? e.message : String(e));
        }
        // What the orb shows: the two apps the other way round now.
        void listWindows(true, false);
    };

    const announceViewport = (frame: IabFrame) => {
        if (frame.width === viewportW && frame.height === viewportH) return;
        viewportW = frame.width;
        viewportH = frame.height;
        send({ type: 'viewport', width: frame.width, height: frame.height });
    };

    let lastSentData = '';
    let lastSentW = 0;
    let lastSentH = 0;
    const dedupFrames = process.env.ALMA_NO_SCREEN_DEDUP !== '1';
    const sendFrame = (frame: IabFrame) => {
        if (closed) return;
        announceViewport(frame);
        if (rtcConnected) return;
        if (dedupFrames && frame.width === lastSentW && frame.height === lastSentH && frame.data === lastSentData) {
            return;
        }
        if (!flow.canSend(ws.bufferedAmount)) {
            flow.noteSkipped();
            return;
        }
        seq += 1;
        lastSentData = frame.data;
        lastSentW = frame.width;
        lastSentH = frame.height;
        if (options.bin && ws.readyState === 1) {
            const jpeg = Buffer.from(frame.data, 'base64');
            const pkt = encodeBinaryScreenFrame(seq, frame.width, frame.height, jpeg);
            flow.noteSent(seq, pkt.byteLength);
            try {
                ws.send(pkt, { binary: true });
            } catch {
                // close listener tears down
            }
            return;
        }
        flow.noteSent(seq, frame.data.length);
        send({ type: 'frame', data: frame.data, width: frame.width, height: frame.height, seq });
    };

    const onFrame = (frame: IabFrame) => {
        latestFrame = frame;
        if (rtc && !rtcNative) rtc.sendFrame(frame);
        if (rtcConnected) {
            announceViewport(frame);
            return;
        }
        sendFrame(frame);
    };

    // ---- one pointer (screen-cursor.ts) ----
    const cursorPlan = () => screenCursorPlan({ phonePointer, videoNative: rtcConnected && rtcNative, videoHidesCursor, shotsHideCursor });
    const applyCursorPlan = () => {
        const plan = cursorPlan();
        // Exactly one pointer: the phone's only while the picture has none.
        if (phoneDrawsSent !== plan.phoneDraws) {
            phoneDrawsSent = plan.phoneDraws;
            send({ type: 'pointer', phone: plan.phoneDraws });
        }
        if (rtc && rtcCaptures && rtcCursorSent !== plan.videoCursor) {
            rtcCursorSent = plan.videoCursor;
            rtc.update({ cursor: plan.videoCursor });
        }
    };
    /** What a screenshot said: whether such pictures can leave the cursor out. */
    const noteShotCursor = (canHide: boolean) => {
        if (canHide === shotsHideCursor) return;
        shotsHideCursor = canHide;
        applyCursorPlan();
    };

    // ---- helper screenshot pump (modes 2 and 3) ----
    const schedule = (ms: number) => {
        if (closed || pumpTimer) return;
        pumpTimer = setTimeout(
            () => {
                pumpTimer = null;
                void tick();
            },
            Math.max(ms, 0)
        );
    };

    const tick = async () => {
        if (closed || pumpBusy || fitFirst) return;
        // Linux and Windows capture through the desktop's own screen, never
        // the Mac's computer-use helper: until it is open (a phone's first
        // messages schedule the pump at once) there is nothing to grab, and
        // opening it schedules the pump. A screen that could not be opened
        // has its reason in the status instead (X: @shenggxhz: the phone
        // heard "computer-use is macOS only", and the real failure after it
        // was never said).
        if (ownGrabs && !ownScreen) return;
        if (rtcConnected && rtcNative) {
            // Chromium streams the display; wake up now and then in case the video path drops.
            if (!ownScreen && windowId !== undefined && !locked) {
                pumpBusy = true;
                try {
                    const r = await computerUseManager.shotWindow({ out: tmpPath, window_id: windowId, max_width: WINDOW_PROBE_WIDTH, quality: 0.3 });
                    noteWindow(r.window);
                } catch (e) {
                    if (isWindowClosed(e)) windowGone();
                } finally {
                    pumpBusy = false;
                }
            } else if (ownScreen && windowId === undefined) {
                // The app's own capture has nothing to grab behind Windows'
                // lock screen and just keeps the last picture: a tiny shot
                // tells the phone to unlock it at the computer, and when the
                // picture is back.
                pumpBusy = true;
                try {
                    await ownScreen.shot({ maxWidth: WINDOW_PROBE_WIDTH, quality: 0.3, displayId, cursor: false });
                    if (lockedAtComputer !== null) {
                        lockedAtComputer = null;
                        notePhoneUnlock();
                        noteDiag('unlocked at the computer', diagId);
                        sendStatus();
                    }
                } catch (e) {
                    const err = captureErrorFor(e);
                    if (err.code === 'locked' && lockedAtComputer === null && !locked) {
                        unlockedByPhone = relockOwed = false;
                        lockedAtComputer = err.message;
                        console.log('[screen-live] the computer is locked: the phone is told to unlock it there');
                        sendStatus();
                    }
                } finally {
                    pumpBusy = false;
                }
                schedule(lockedAtComputer !== null ? 1_000 : JPEG_INTERVAL_MS * 4);
                return;
            }
            schedule(JPEG_INTERVAL_MS * 4);
            return;
        }
        if (msSinceLastComputerUseAction() < YIELD_TO_ACTION_MS) {
            schedule(80);
            return;
        }
        if (!rtcConnected && !flow.canSend(ws.bufferedAmount)) {
            // The frames on their way are not drawn yet: capture once they
            // are, so what goes next is the screen as it is then.
            schedule(40);
            return;
        }
        pumpBusy = true;
        const startedAt = Date.now();
        try {
            // A slow link takes smaller pictures (screen-frame-flow.ts).
            const tier = flow.tier();
            // The viewer's preset and size hold here too: on a desktop whose
            // pictures are grabbed and handed over (Linux, Windows) nothing
            // else would ever make them smaller (Discord: tangcuyu's quality
            // switch did nothing).
            const src = videoSourceSize();
            const viewerWidth = viewerFrameWidth(src.w, src.h, videoView, videoQuality);
            const { maxWidth, quality } = grabCaptureParams({
                rtcConnected,
                tier,
                viewerWidth,
                qualityPreset: videoQuality,
                legacyCaps: process.env.ALMA_NO_LINUX_SHARP_CAPTURE === '1',
            });
            let frame: IabFrame;
            if (windowId !== undefined && !locked && !ownScreen) {
                const r = await computerUseManager.shotWindow(
                    { out: tmpPath, window_id: windowId, max_width: maxWidth, quality, inline: true },
                    { signal: session.signal, timeoutMs: LIVE_SHOT_TIMEOUT_MS }
                );
                const data = r.data ?? (await fs.readFile(r.path)).toString('base64');
                frame = { data, width: r.width, height: r.height };
                noteWindow(r.window);
                // A window's shot never has the cursor in it.
                noteShotCursor(true);
            } else if (windowId !== undefined && !locked && ownScreen?.shotWindow) {
                const r = await ownScreen.shotWindow({ windowId, maxWidth, quality, cursor: cursorPlan().shotCursor });
                frame = { data: r.data, width: r.width, height: r.height };
                noteWindow(r.window);
                if (ownScreen.honorsCursor) noteShotCursor(true);
            } else if (ownScreen) {
                frame = await ownScreen.shot({ maxWidth, quality, displayId, cursor: cursorPlan().shotCursor });
                if (ownScreen.honorsCursor) noteShotCursor(true);
            } else {
                const r = await computerUseManager.shotDisplay(
                    { out: tmpPath, max_width: maxWidth, quality, display_id: displayId, shows_cursor: cursorPlan().shotCursor, inline: true },
                    { signal: session.signal, timeoutMs: LIVE_SHOT_TIMEOUT_MS }
                );
                const data = r.data ?? (await fs.readFile(r.path)).toString('base64');
                frame = { data, width: r.width, height: r.height };
                // An older helper (or the lock screen's capture) never says: the cursor is in.
                noteShotCursor(typeof r.shows_cursor === 'boolean');
            }
            captureFailures = 0;
            reportedFailure = null;
            if (lockedAtComputer !== null) {
                lockedAtComputer = null;
                lastSentData = '';
                notePhoneUnlock();
                console.log('[screen-live] the computer was unlocked: the picture is back');
                noteDiag('unlocked at the computer', diagId);
                sendStatus();
            }
            onFrame(frame);
        } catch (e) {
            if (isWindowClosed(e)) {
                pumpBusy = false;
                windowGone();
                schedule(0);
                return;
            }
            if (closed || (e instanceof ComputerUseError && e.code === 'aborted')) {
                pumpBusy = false;
                return;
            }
            captureFailures += 1;
            const retryable = isRetryableComputerUseError(e);
            if (retryable && captureFailures === 1) {
                // A capture that timed out, or lost its turn to a connection
                // the manager rebuilt, says nothing about the next one: try
                // again at once before the phone hears of it.
                console.warn('[screen-live] capture failed, retrying:', e instanceof Error ? e.message : e);
                pumpBusy = false;
                schedule(0);
                return;
            }
            const err = captureErrorFor(e);
            const raw = e instanceof Error ? e.message : String(e);
            if (captureFailures === (retryable ? 2 : 1) || (captureFailures > 1 && raw !== reportedFailure)) {
                reportedFailure = raw;
                // A window that never captured has sent no status yet.
                if (windowId !== undefined && !windowInfo) sendStatus();
                // The phone shows the error; the desktop log should say it too.
                console.warn('[screen-live] capture failed:', raw);
                noteDiag(`capture failed: ${raw}`, diagId);
                sendError(err.message, true, err);
            }
            if (err.code === 'locked' && lockedAtComputer === null && !locked) {
                unlockedByPhone = relockOwed = false;
                lockedAtComputer = err.message;
                console.log('[screen-live] the computer is locked: the phone is told to unlock it there');
                sendStatus();
            }
            pumpBusy = false;
            // Locked: look again every second, so the picture is back as
            // soon as it is unlocked at the computer.
            schedule(lockedAtComputer !== null ? 1_000 : Math.min(5_000, 500 * captureFailures));
            return;
        }
        pumpBusy = false;
        schedule(JPEG_INTERVAL_MS - (Date.now() - startedAt));
    };

    // ---- input ----
    const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : 0);
    const frac = (v: unknown) => Math.min(1, Math.max(0, num(v)));
    /** `args` may be worked out when its turn comes (a folded scroll); null: nothing left to do. */
    // The pointer's moves: one waits at a time and a newer one replaces it,
    // so a finger that sends faster than the helper posts never builds a
    // backlog the cursor then trails behind (scroll steps fold the same
    // way). Anything else queued after it starts a new slot, so a move is
    // never posted after the click or key that came after it.
    let moveWaiting: { args: RemoteInputArgs } | null = null;
    const queueMove = (args: RemoteInputArgs) => {
        if (moveWaiting) {
            moveWaiting.args = args;
            lastInputAt = Date.now();
            return;
        }
        const slot = { args };
        moveWaiting = slot;
        remote(() => {
            if (moveWaiting === slot) moveWaiting = null;
            return slot.args;
        }, true);
    };
    // The phone's numbering of its input (seq, when it sends one): a move
    // on the unordered 'motion' channel older than anything already taken
    // is dropped, so a late one never pulls the cursor back.
    let lastSeq = 0;

    const remote = (input: RemoteInputArgs | (() => RemoteInputArgs | null), isMove = false) => {
        if (!isMove) moveWaiting = null;
        if (INPUT_DRY_RUN) {
            // A developer's own machine under test: log what the phone sent
            // instead of moving the mouse out from under them.
            const args = typeof input === 'function' ? input() : input;
            if (args) console.log('[screen-live] dry-run input', JSON.stringify(args));
            return;
        }
        lastInputAt = Date.now();
        inputQueue = inputQueue
            .then(async () => {
                const args = typeof input === 'function' ? input() : input;
                if (!args) return;
                if (ownScreen) {
                    if (args.kind !== 'scroll_to') await ownScreen.input(args);
                } else if (!ownGrabs) {
                    let r;
                    try {
                        r = await computerUseManager.remoteInput(args);
                    } catch (e) {
                        if (e instanceof ComputerUseError && (e.code === 'connection_reset' || e.code === 'helper_disconnected')) {
                            r = await computerUseManager.remoteInput(args);
                        } else {
                            throw e;
                        }
                    }
                    if (args.kind === 'scroll_to') scrollWatch.note(r?.scroll);
                }
            })
            .catch(e => {
                if (isWindowClosed(e)) windowGone();
                else sendError(e instanceof Error ? e.message : String(e));
            });
    };

    // ---- scrolling (screen-scroll.ts) ----
    // One step waiting at a time: the next adds to it (or, for the mirrored
    // bar, replaces it), so a fast finger never builds a backlog.
    let scrollWaiting: (PendingScroll & { display_id?: number; window_id?: number }) | null = null;
    let scrollToWaiting: { x: number; y: number; value: number; display_id?: number; window_id?: number } | null = null;
    const queueScroll = (step: PendingScroll & { display_id?: number; window_id?: number }) => {
        if (scrollWaiting) {
            scrollWaiting = { ...foldScroll(scrollWaiting, step), display_id: step.display_id, window_id: step.window_id };
            return;
        }
        scrollWaiting = step;
        remote(() => {
            const s = scrollWaiting;
            scrollWaiting = null;
            return s ? { kind: 'scroll', ...s } : null;
        });
    };
    const queueScrollTo = (to: { x: number; y: number; value: number; display_id?: number; window_id?: number }) => {
        const queued = scrollToWaiting !== null;
        scrollToWaiting = to;
        if (queued) return;
        remote(() => {
            const s = scrollToWaiting;
            scrollToWaiting = null;
            return s ? { kind: 'scroll_to', ...s } : null;
        });
    };
    // Where the phone's pointer is, for reading the scrollbar under it.
    let pointerAt = { x: 0.5, y: 0.5 };
    const scrollWatch = new ScrollInfoWatch(async () => {
        if (locked || !helper || ownGrabs || process.platform !== 'darwin') return null;
        const win = windowId !== undefined && !locked ? windowId : undefined;
        const raw = await computerUseManager.remoteScrollInfo({
            x: pointerAt.x,
            y: pointerAt.y,
            display_id: win !== undefined ? windowInfo?.displayId : displayId,
            window_id: win,
        });
        return parseScrollInfo(raw);
    }, send);
    const scrollMirrorAvailable = () => !ownGrabs && process.platform === 'darwin' && helper && !INPUT_DRY_RUN;

    // ---- clipboard ----
    // Text copied on the Mac while the phone watches goes to the phone;
    // the phone's clipboard comes over on request (optionally pasted at
    // once). Only changes after the socket opened travel: whatever was on
    // the Mac's clipboard beforehand is not the phone's business.
    const watchClipboard = () => {
        if (clipTimer || INPUT_DRY_RUN) return;
        const poll = async (first: boolean) => {
            if (clipReading || closed) return;
            // Text typed from the phone while the Mac has an input method on
            // goes in through a transient paste (RemoteControl.swift); it is
            // the phone's own typing, not a copy to sync back. Headless can't
            // see the transient mark, so it waits out the paste instead.
            if (!first && (clipboardIsTransient() || Date.now() - lastTextAt < CLIPBOARD_TYPING_QUIET_MS)) return;
            clipReading = true;
            const text = await readClipboardText().finally(() => (clipReading = false));
            if (text === null || closed) return;
            if (first) {
                lastClip ??= text;
                return;
            }
            if (text === lastClip) return;
            lastClip = text;
            if (text && text.length <= CLIPBOARD_MAX_CHARS) send({ type: 'clipboard', text });
        };
        void poll(true);
        clipTimer = setInterval(() => void poll(false), process.platform === 'win32' ? CLIPBOARD_POLL_MS_WIN : CLIPBOARD_POLL_MS);
    };
    const acceptClipboard = (msg: Record<string, unknown>) => {
        const text = typeof msg.text === 'string' ? msg.text : '';
        if (!text || text.length > CLIPBOARD_MAX_CHARS) return;
        if (INPUT_DRY_RUN) {
            console.log('[screen-live] dry-run clipboard', JSON.stringify({ chars: text.length, paste: msg.paste === true }));
            return;
        }
        lastClip = text; // not echoed back to the phone
        // In the input queue, so the paste below (and any key after it) waits
        // for the clipboard to hold the text.
        inputQueue = inputQueue
            .then(() => writeClipboardText(text))
            .catch(e => sendError(`Couldn't set the clipboard: ${e instanceof Error ? e.message : String(e)}`));
        if (msg.paste === true) remote({ kind: 'key', key: 'cmd+v', display_id: displayId });
    };

    // ---- keyboard focus (macOS) ----
    const focusAvailable = () => !ownGrabs && process.platform === 'darwin' && helper && !INPUT_DRY_RUN;
    /**
     * Ask where the focus is and tell the phone. `after` names what the
     * phone just did (a click, a key): then the answer goes out even when
     * unchanged, since clicking a field that already had the focus should
     * still bring the keyboard up. Otherwise only changes travel.
     */
    const checkFocus = async (after?: 'click' | 'key') => {
        if (closed || !focusAvailable() || locked) return;
        if (focusChecking) return;
        focusChecking = true;
        let f: { editable: boolean; secure: boolean };
        try {
            await inputQueue; // after the click itself has landed
            const r = await computerUseManager.remoteFocus();
            f = { editable: r.editable === true, secure: r.secure === true };
        } catch {
            return; // an older helper without remote_focus
        } finally {
            focusChecking = false;
        }
        if (closed) return;
        const changed = !lastFocus || lastFocus.editable !== f.editable || lastFocus.secure !== f.secure;
        lastFocus = f;
        if (changed || after) send({ type: 'focus', ...f, ...(after ? { after } : {}) });
    };
    /** Apps move the focus a moment after the click: look a few times. */
    const followFocus = (after: 'click' | 'key') => {
        if (!focusAvailable()) return;
        for (const t of focusFollowups.splice(0)) clearTimeout(t);
        for (const ms of [120, 400, 900]) {
            focusFollowups.push(setTimeout(() => void checkFocus(after), ms));
        }
    };
    const watchFocus = () => {
        if (focusTimer || !focusAvailable()) return;
        focusTimer = setInterval(() => {
            if (Date.now() - lastInputAt > FOCUS_POLL_MS) void checkFocus();
        }, FOCUS_POLL_MS);
    };

    // ---- workspaces (Linux: Hyprland, Sway) ----
    /** Tell the phone the shown monitor's workspaces when they change (or always, `force`). */
    const checkWorkspaces = async (force = false) => {
        const list = ownScreen?.workspaces;
        if (closed || !list || workspaceChecking) return;
        workspaceChecking = true;
        let next: Awaited<ReturnType<typeof list>>;
        try {
            next = await list(displayId);
        } catch {
            next = null;
        } finally {
            workspaceChecking = false;
        }
        if (closed || !next) return;
        const sig = JSON.stringify(next);
        if (sig === lastWorkspaces && !force) return;
        lastWorkspaces = sig;
        send({ type: 'workspaces', workspaces: next });
    };
    const watchWorkspaces = () => {
        if (workspaceTimer || !ownScreen?.workspaces) return;
        void checkWorkspaces(true);
        workspaceTimer = setInterval(() => void checkWorkspaces(), WORKSPACE_POLL_MS);
    };
    const switchWorkspace = (id: string) => {
        const sw = ownScreen?.switchWorkspace;
        if (!sw) return;
        if (INPUT_DRY_RUN) {
            console.log('[screen-live] dry-run workspace', JSON.stringify({ id }));
            return;
        }
        inputQueue = inputQueue
            .then(() => sw(id))
            .then(() => checkWorkspaces())
            .catch(e => sendError(`Couldn't switch workspace: ${e instanceof Error ? e.message : String(e)}`, true));
    };

    // ---- lock screen (macOS; Windows with the Alma Screen service) ----
    // Windows: the service shows the lock screen and types the password, so
    // the phone unlocks it as it does a Mac. Without the service the app's
    // shots fail with code 'locked' and the phone is told to unlock it at
    // the computer (lockedAtComputer).
    const winLock = () => (ownGrabs && process.platform === 'win32' && ownScreen?.sessionState && ownScreen.unlock ? ownScreen : null);
    const checkLock = async (wake = false) => {
        const win = winLock();
        if (closed || (ownGrabs ? !win : !helper)) return;
        // One poll at a time: they share the helper's queue with the
        // captures, and a pile of them only makes each one later.
        if (lockChecking) return;
        lockChecking = true;
        let now: boolean;
        try {
            if (win?.sessionState) {
                const st = await win.sessionState();
                // No service: never "locked" here, the shots say it.
                now = st.service && st.locked;
            } else {
                now = (await computerUseManager.sessionState(wake, { signal: session.signal })).locked === true;
            }
        } catch {
            return; // an older helper without session_state (an older app without /screen/state): never "locked"
        } finally {
            lockChecking = false;
        }
        if (closed) return;
        const changed = now !== locked;
        const clearedAtComputer = Boolean(win && now && lockedAtComputer !== null);
        if (!changed && !clearedAtComputer) return;
        locked = now;
        if (clearedAtComputer) lockedAtComputer = null;
        if (changed) {
            lastSentData = '';
            console.log(`[screen-live] session ${locked ? 'locked' : 'unlocked'}`);
        }
        if (win) {
            // The phone typed the password itself (its keyboard on the lock
            // screen, not the unlock card): it unlocked it.
            if (changed && !locked && Date.now() - lastInputAt < 10_000) unlockedByPhone = true;
            if (locked) unlockedByPhone = relockOwed = false;
            sendStatus();
            return;
        }
        if (locked) {
            // Locked again (by hand, or the Mac's own timeout): a later
            // unlock at the desk is not ours to undo when the phone leaves.
            unlockedByPhone = relockOwed = false;
            if (!wake) void computerUseManager.sessionState(true).catch(() => undefined);
        }
        // Chromium's display capture goes dark behind the lock screen and
        // comes back after it: renegotiate so the video uses whichever
        // source sees the screen now.
        if (rtc && (locked ? rtcNative : !rtcNative)) stopRtc('closed');
        sendStatus();
        if (pumpTimer) {
            clearTimeout(pumpTimer);
            pumpTimer = null;
        }
        schedule(0);
    };
    const watchLock = () => {
        if (lockTimer || (ownGrabs ? !winLock() : process.platform !== 'darwin' || !helper)) return;
        void checkLock(true);
        lockTimer = setInterval(() => void checkLock(), LOCK_POLL_MS);
    };

    /** Types the password into a Linux lock screen and waits for the
     *  picture to come back (the pump clears lockedAtComputer). */
    const typeUnlock = async (password: string): Promise<'unlocked' | 'not_locked' | 'still_locked'> => {
        if (lockedAtComputer === null) return 'not_locked';
        remote({ kind: 'text', text: password, display_id: displayId });
        remote({ kind: 'key', key: 'return', display_id: displayId });
        await inputQueue;
        const until = Date.now() + LINUX_UNLOCK_WAIT_MS;
        while (Date.now() < until && !closed) {
            await new Promise(r => setTimeout(r, 250));
            if (lockedAtComputer === null) return 'unlocked';
        }
        return lockedAtComputer === null ? 'unlocked' : 'still_locked';
    };

    const unlock = async (password: string) => {
        const result = (r: Record<string, unknown>) => send({ type: 'unlock_result', ...r });
        if (unlocking) return;
        if (INPUT_DRY_RUN) {
            console.log('[screen-live] dry-run unlock', JSON.stringify({ chars: password.length }));
            result({ ok: false, outcome: 'error', error: 'Input is in dry-run mode' });
            return;
        }
        const win = winLock();
        // A Linux lock screen can't be seen, but it takes keys: the password
        // is typed into it as the phone's keyboard would, then Return, and
        // the picture coming back says it took (Discord: tangcuyu).
        const typeIn = ownGrabs && !win && process.platform === 'linux' && !!ownScreen;
        if (ownGrabs ? !win && !typeIn : process.platform !== 'darwin' || !helper) {
            result({ ok: false, outcome: 'error', error: 'Unlocking is only available on macOS and Windows' });
            return;
        }
        const wait = unlockPausedUntil - Date.now();
        if (wait > 0) {
            result({ ok: false, outcome: 'error', error: `Too many wrong passwords. Try again in ${Math.ceil(wait / 1000)}s` });
            return;
        }
        unlocking = true;
        let unlockedNow = false;
        try {
            const r = win?.unlock
                ? { outcome: await win.unlock(password) }
                : typeIn
                  ? { outcome: await typeUnlock(password) }
                  : await computerUseManager.unlockScreen(password);
            if (r.outcome === 'unlocked') {
                unlockFailures = 0;
                unlockedByPhone = true;
                unlockedNow = true;
            } else if (r.outcome === 'not_locked') {
                unlockFailures = 0;
                unlockedNow = true;
            } else if (r.outcome === 'still_locked') {
                unlockFailures += 1;
                if (unlockFailures >= UNLOCK_MAX_FAILURES) {
                    unlockFailures = 0;
                    unlockPausedUntil = Date.now() + UNLOCK_COOLDOWN_MS;
                }
            }
            result({ ok: r.outcome !== 'still_locked', outcome: r.outcome });
            if (unlockedNow && locked && !closed) {
                locked = false;
                lockedAtComputer = null;
                lastSentData = '';
                console.log('[screen-live] session unlocked');
                if (!win && rtc && !rtcNative) stopRtc('closed');
                sendStatus();
                if (pumpTimer) {
                    clearTimeout(pumpTimer);
                    pumpTimer = null;
                }
                schedule(0);
            }
        } catch (e) {
            result({ ok: false, outcome: 'error', error: e instanceof Error ? e.message : String(e) });
        } finally {
            unlocking = false;
            if (!unlockedNow) void checkLock();
        }
    };

    /** What the viewer says about its own picture (its seq is a frame's, not an input's). */
    const handleViewer = (msg: Record<string, unknown>) => {
        switch (msg.type) {
            case 'frame_ack': {
                // `frame` (the phones); `seq` from the first builds that sent it.
                const freeze = flow.ack(num(msg.frame ?? msg.seq));
                if (freeze) {
                    console.warn(`[screen-live] picture froze ${freeze.gapMs}ms (${mode()})`);
                    noteDiag(`picture froze ${freeze.gapMs}ms (${mode()})`, diagId);
                }
                break;
            }
            case 'viewer_stats': {
                // The viewer's own numbers, as it gave them (plain values only).
                viewer = { at: Date.now() };
                for (const [k, v] of Object.entries(msg).slice(0, 24)) {
                    if (k !== 'type' && (typeof v === 'number' || typeof v === 'boolean' || (typeof v === 'string' && v.length <= 64))) viewer[k] = v;
                }
                const freezes = num(msg.freezes);
                if (freezes > viewerFreezes) {
                    console.warn(
                        `[screen-live] viewer: picture froze (${freezes} so far, +${freezes - viewerFreezes}), worst ${num(msg.worstFreezeMs)}ms, ${num(msg.fps)} fps (${String(msg.mode ?? mode())})`
                    );
                    noteDiag(`viewer froze (${freezes} so far, worst ${num(msg.worstFreezeMs)}ms)`, diagId);
                }
                viewerFreezes = freezes;
                break;
            }
            case 'viewer_log': {
                // What the phone did about its picture (said frozen, rebuilt
                // it), kept here where a freeze in the wild can be read later.
                // One line of plain text each, twenty a minute at most.
                if (typeof msg.line !== 'string' || !msg.line) break;
                const now = Date.now();
                if (now - viewerLogAt >= 60_000) {
                    viewerLogAt = now;
                    viewerLogs = 0;
                }
                if (viewerLogs >= 20) break;
                viewerLogs += 1;
                // eslint-disable-next-line no-control-regex
                const line = Array.from(msg.line).slice(0, 240).join('').replace(/[\u0000-\u001f\u007f]/g, ' ');
                console.log(`[screen-live] phone: ${line}`);
                break;
            }
        }
    };

    const handleInput = (msg: Record<string, unknown>) => {
        // Heard from (the socket or the video's data channel): a phone that
        // reports its stats is watched for silence from then on.
        if (!closed && (heardAt !== null || msg.type === 'viewer_stats')) heardAt = Date.now();
        if (msg.type === 'frame_ack' || msg.type === 'viewer_stats' || msg.type === 'viewer_log') {
            handleViewer(msg);
            return;
        }
        const seq = typeof msg.seq === 'number' && Number.isFinite(msg.seq) ? msg.seq : undefined;
        if (seq !== undefined) {
            const stale = seq <= lastSeq;
            if (stale && msg.type === 'pointer' && msg.action === 'move') return;
            if (!stale) lastSeq = seq;
        }
        if (msg.type === 'input_ping') {
            if (seq !== undefined) send({ type: 'input_ack', seq });
            return;
        }
        if (msg.type === 'pointer' || msg.type === 'scroll' || msg.type === 'scroll_to' || msg.type === 'text' || msg.type === 'key') {
            if (seq !== undefined && (msg.type !== 'pointer' || msg.action !== 'move')) {
                send({ type: 'input_ack', seq });
            }
            // Used again after another phone took its display: asked back.
            const use = msg.type === 'pointer' ? msg.action !== 'move' && msg.action !== 'up' : msg.type !== 'key' || msg.phase !== 'up';
            const r = phoneReclaim.onInput(use, Date.now());
            if (r === 'ask' && phoneWant && !closed) {
                console.log(`[screen-live] phone display: used again, asking back a ${phoneWant.w}×${phoneWant.h} display`);
                void setPhoneDisplay(phoneWant);
            }
            if (r !== 'pass') return;
        }
        const win = windowId !== undefined && !locked ? windowId : undefined;
        const display_id = win !== undefined ? windowInfo?.displayId : displayId;
        const window_id = win;
        switch (msg.type) {
            case 'windows':
                void listWindows(msg.light === true, msg.icons !== false, msg.fresh === true);
                break;
            case 'focus_previous':
                if (win !== undefined || INPUT_DRY_RUN) break;
                void focusPrevious();
                break;
            case 'workspace':
                if (typeof msg.id === 'string' && msg.id) switchWorkspace(msg.id);
                break;
            case 'focus_window': {
                // An app from the phone's dock, the whole desktop shown: its
                // window comes to the front (restored if minimised), as a
                // click on its Dock icon would bring it.
                const wid = typeof msg.id === 'number' && Number.isInteger(msg.id) ? msg.id : undefined;
                if (wid === undefined || win !== undefined || INPUT_DRY_RUN) break;
                void focusAndBring(wid)
                    .then(active => {
                        if (active && !closed) void listWindows(true, false);
                    })
                    .catch(e => sendError(isWindowClosed(e) ? 'The window was closed' : e instanceof Error ? e.message : String(e)));
                break;
            }
            case 'close_window': {
                // The x on a window in the phone's Control panel: closed as
                // its own close button would (a document may ask to save
                // first, on the computer's screen), shown alone or not. A
                // window shown alone that goes is noticed by its capture.
                const wid = typeof msg.id === 'number' && Number.isInteger(msg.id) ? msg.id : undefined;
                if (wid === undefined || INPUT_DRY_RUN) break;
                lastLightWindowsHash = null;
                void closeOne(wid)
                    ?.catch(e => {
                        if (!isWindowClosed(e)) sendError(e instanceof Error ? e.message : String(e), true);
                    })
                    .finally(() => {
                        lastLightWindowsHash = null;
                    });
                break;
            }
            case 'clipboard':
                acceptClipboard(msg);
                break;
            case 'pointer': {
                const action = String(msg.action || 'click');
                if (!['move', 'down', 'up', 'click', 'double', 'right', 'middle'].includes(action)) return;
                const button = msg.button === 'right' || msg.button === 'middle' ? msg.button : 'left';
                pointerAt = { x: frac(msg.x), y: frac(msg.y) };
                if (action === 'down') {
                    heldButton = { button, x: pointerAt.x, y: pointerAt.y, display_id, window_id };
                } else if (action !== 'move') {
                    heldButton = null;
                }
                const args: RemoteInputArgs = {
                    kind: 'pointer',
                    action: action as 'click',
                    x: frac(msg.x),
                    y: frac(msg.y),
                    button,
                    ...(msg.fresh === true && action === 'down' ? { fresh: true } : {}),
                    display_id,
                    window_id,
                };
                if (action === 'move') queueMove(args);
                else remote(args);
                scrollWatch.moved();
                if (action === 'click' || action === 'double' || action === 'up') followFocus('click');
                break;
            }
            case 'mouse_mode': {
                // The phone draws its own pointer: the Mac's stays out of the picture.
                phonePointer = msg.on === true;
                applyCursorPlan();
                // …and draws it in the Mac's current shape.
                watchCursorShape(cursorClaim, msg.on === true ? send : null);
                // …and its scrollbar mirrors the one under the pointer.
                if (msg.on === true && scrollMirrorAvailable()) scrollWatch.start();
                else scrollWatch.stop();
                break;
            }
            case 'scroll':
                pointerAt = { x: frac(msg.x), y: frac(msg.y) };
                queueScroll({ x: pointerAt.x, y: pointerAt.y, dx: num(msg.dx), dy: num(msg.dy), display_id, window_id });
                scrollWatch.scrolled();
                break;
            case 'scroll_to':
                if (!scrollMirrorAvailable()) break;
                pointerAt = { x: frac(msg.x), y: frac(msg.y) };
                queueScrollTo({ x: pointerAt.x, y: pointerAt.y, value: frac(msg.value), display_id, window_id });
                break;
            case 'text':
                if (typeof msg.text === 'string' && msg.text) lastTextAt = Date.now();
                if (typeof msg.text === 'string' && msg.text) remote({ kind: 'text', text: msg.text, display_id, window_id });
                break;
            case 'key':
                if (typeof msg.key === 'string' && msg.key && (msg.phase === 'down' || msg.phase === 'up')) {
                    // A key held for as long as a finger stays on it (the
                    // phone's game pad). Without the helper's halves the
                    // way down is one press.
                    const down = msg.phase === 'down';
                    if (down) heldKeys.add(msg.key);
                    else if (!heldKeys.delete(msg.key)) break;
                    if (ownScreen) {
                        if (down) remote({ kind: 'key', key: msg.key, display_id, window_id });
                    } else remote({ kind: 'key', key: msg.key, phase: msg.phase, display_id, window_id });
                    break;
                }
                if (typeof msg.key === 'string' && msg.key) {
                    remote({ kind: 'key', key: msg.key, display_id, window_id });
                    // Tab, ⌘L, Esc and the like move the focus too.
                    if (/^(tab|shift\+tab|escape|esc|return|enter)$/i.test(msg.key) || /^(cmd|ctrl|super)\+/i.test(msg.key)) followFocus('key');
                }
                break;
            case 'unlock':
                if (typeof msg.password === 'string' && msg.password) void unlock(msg.password);
                break;
            case 'leave':
                leaving = true;
                break;
            case 'lock':
                if (INPUT_DRY_RUN) break;
                if (winLock()?.lock) {
                    unlockedByPhone = relockOwed = false;
                    void winLock()!.lock!()
                        .then(() => checkLock())
                        .catch(e => sendError(e instanceof Error ? e.message : String(e)));
                } else if (!ownGrabs && helper) {
                    unlockedByPhone = relockOwed = false;
                    void computerUseManager
                        .lockScreen()
                        .then(() => checkLock())
                        .catch(e => sendError(e instanceof Error ? e.message : String(e)));
                }
                break;
            case 'phone_display':
                void setPhoneDisplay(parsePhoneSize(msg.size));
                break;
            case 'mac_chrome': {
                if (process.platform !== 'darwin' || ownGrabs || INPUT_DRY_RUN) break;
                const want: Partial<MacChrome> = {};
                if (typeof msg.menuBar === 'boolean') want.menuBar = msg.menuBar;
                if (typeof msg.dock === 'boolean') want.dock = msg.dock;
                void macChrome
                    .set(want)
                    .then(now => {
                        if (closed || !now) return;
                        macChromeState = now;
                        sendStatus();
                    })
                    .catch(e => sendError(e instanceof Error ? e.message : String(e), true));
                break;
            }
            case 'rtc_start':
                videoView = parseVideoView(msg.view);
                videoQuality = parseVideoQuality(msg.quality);
                videoBackground = false;
                // codecs ['hevc444']: a Mac viewer decodes H.265 4:4:4.
                rtcArgs = {
                    relayOnly: msg.relayOnly === true,
                    audio: msg.audio === true,
                    hevc444: Array.isArray(msg.codecs) && msg.codecs.includes('hevc444'),
                };
                void startRtc(rtcArgs.relayOnly, rtcArgs.audio, rtcArgs.hevc444);
                break;
            case 'rtc_quality': {
                const wasBackground = videoBackground;
                if ('view' in msg) videoView = parseVideoView(msg.view) ?? videoView;
                if ('quality' in msg) videoQuality = parseVideoQuality(msg.quality);
                if (typeof msg.background === 'boolean') videoBackground = msg.background;
                lastSentData = '';
                refitVideo(false);
                if (rtc && (msg.refresh === true || (wasBackground && !videoBackground))) {
                    rtc.update({ refresh: true });
                }
                if (!rtcConnected) schedule(0);
                break;
            }
            case 'rtc_answer':
                if (typeof msg.sdp === 'string') rtc?.answer(msg.sdp);
                break;
            case 'rtc_ice':
                if (msg.candidate && typeof msg.candidate === 'object') rtc?.addIce(msg.candidate);
                break;
            case 'rtc_stop':
                stopRtc('closed');
                break;
            case 'privacy_screen':
                if (PRIVACY_SCREEN && !INPUT_DRY_RUN && typeof msg.on === 'boolean') {
                    privacyScreen.set(ws, msg.on);
                    sendStatus();
                }
                break;
            default:
                break;
        }
    };

    // ---- WebRTC ----
    /** The pixel size of what the video shows: the window, or the display. */
    const videoSourceSize = () => {
        const win = windowMode() ? windowInfo : null;
        const shown = win ? { width: win.width, height: win.height, scale: displayInfo(win.displayId).scale } : display;
        return { w: Math.round(shown.width * (shown.scale || 1)), h: Math.round(shown.height * (shown.scale || 1)) };
    };
    /** New limits for the running capture; `resized`: the window (or the display) changed shape, and the capture is told its new size. */
    const refitVideo = (resized: boolean) => {
        if (!rtc) return;
        const src = videoSourceSize();
        const l = videoLimits(src.w, src.h, videoView, videoQuality, videoBackground);
        if (!rtcCaptures) {
            // Pictures handed to the bridge: the pump sizes them (tick); pass the
            // encoder's box too so 4K/HiDPI frames aren't downscaled to 2560x1600.
            rtc.update({ maxWidth: l.edge, maxHeight: l.edge, fps: l.fps, maxBitrate: l.maxBitrate });
            return;
        }
        rtc.update({
            maxWidth: l.edge,
            maxHeight: l.edge,
            fps: l.fps,
            maxBitrate: l.maxBitrate,
            ...(resized ? { sourceWidth: src.w, sourceHeight: src.h } : {}),
        });
    };
    // ---- "Fit to phone screen" (screen-phone-display.ts) ----
    /**
     * The video now shows `display` (the phone's display came or went). A
     * display capture moves on the same connection: the phone keeps its
     * last picture until the first of the new display, no black frame and
     * no new connection. Anything else (a window to go back to, a bridge
     * that can't) starts the video again.
     */
    const moveVideo = () => {
        if (!rtc) return;
        const src = videoSourceSize();
        // `videoView` carries the previous display's 1× fitted picture box on
        // the viewer (e.g. 1146×716 for a landscape Mac monitor on a portrait
        // phone). Retargeting onto the opposite orientation with that stale box
        // would crush a 1528×2712 portrait phone display to 402×716 until the
        // viewer lays out the new display and sends `rtc_quality`.
        if (videoView && src.w !== src.h && videoView.w !== videoView.h && src.w > src.h !== videoView.w > videoView.h) {
            videoView = undefined;
        }
        if (!rtcCaptures) {
            // The pump's screenshots follow displayId; the encoder takes the new size as it comes.
            refitVideo(false);
            return;
        }
        if (rtcNative && !windowMode() && windowId === undefined) {
            const l = videoLimits(src.w, src.h, videoView, videoQuality, videoBackground);
            rtc.update({ display: display.id, maxWidth: l.edge, maxHeight: l.edge, fps: l.fps, maxBitrate: l.maxBitrate });
            return;
        }
        restartVideo();
    };
    const restartVideo = () => {
        if (rtc && rtcArgs) void startRtc(rtcArgs.relayOnly, rtcArgs.audio, rtcArgs.hevc444);
    };
    const phoneKey = `screen-${diagId}`;
    /** Asks for the display back when this phone is used after another took it (screen-phone-display.ts). */
    const phoneReclaim = new PhoneDisplayReclaim();
    /** The shape the phone last asked for (null: off), asked again if the Mac's app took the display away and came back. */
    let phoneWant: { w: number; h: number } | null = null;
    const phoneHolder = {
        lost: (why?: string) => {
            phoneReclaim.lost(why);
            return leavePhoneDisplay(why ?? PHONE_DISPLAY_TAKEN);
        },
        regain: () => {
            if (closed || !phoneWant || phoneShown) return;
            console.log(`[screen-live] phone display: the Mac's app is back, asking again for a ${phoneWant.w}×${phoneWant.h} phone`);
            void setPhoneDisplay(phoneWant);
        },
    };
    let phoneOps: Promise<void> = Promise.resolve();
    /** Shows the phone's display for a picture of `size` points, or (null) the Mac's own again. */
    const setPhoneDisplay = (size: { w: number; h: number } | null) => {
        phoneWant = size;
        phoneOps = phoneOps
            .then(async () => {
                if (closed) return;
                if (!size) {
                    phoneReclaim.reset();
                    phoneError = undefined;
                    windowFits.release(phoneKey);
                    if (phoneShown) await leavePhoneDisplay();
                    else {
                        await phoneDisplays.hide(phoneKey);
                        if (!closed) sendStatus();
                    }
                    return;
                }
                if (ownGrabs || process.platform !== 'darwin') {
                    phoneError = "unsupported: only a Mac can make a display at the phone's shape";
                    sendStatus();
                    return;
                }
                if (windowId !== undefined && !phoneShown) {
                    // One window is shown: the picture is that window at its own
                    // shape, and a display made now would take its place (the
                    // phone asks on every connection, a window chosen included,
                    // so the choice fell back to the whole desktop at once).
                    // Kept in phoneWant for when the window goes. The window
                    // itself takes the phone's shape instead, so it fills the
                    // phone as an app of its own would.
                    phoneError = undefined;
                    sendStatus();
                    fitWindow(size);
                    return;
                }
                let info: VirtualDisplayInfo;
                try {
                    info = await phoneDisplays.show(phoneKey, phoneHolder, size.w, size.h);
                } catch (e) {
                    // The Mac's own display goes on showing; the phone says why.
                    phoneReclaim.reset();
                    phoneError = e instanceof Error ? e.message : String(e);
                    console.warn('[screen-live] phone display:', phoneError);
                    sendStatus();
                    return;
                }
                if (closed) {
                    if (leaving) void phoneDisplays.hide(phoneKey);
                    else void phoneDisplays.release(phoneKey);
                    return;
                }
                phoneReclaim.reset();
                phoneError = undefined;
                const prev = phoneShown;
                if (!prev) {
                    beforePhone = { displayId, windowId };
                    windowId = undefined;
                    windowInfo = null;
                }
                phoneShown = info;
                displayId = info.id;
                display = displayInfo(info.id);
                displays = macDisplays();
                sendStatus();
                if (!prev || prev.id !== info.id || prev.width !== info.width || prev.height !== info.height) {
                    console.log(`[screen-live] phone display ${info.id}: ${info.width}×${info.height} for a ${size.w}×${size.h} phone`);
                    moveVideo();
                }
                // The Dock stays on the main display otherwise, and Fit to
                // phone showed a desktop with no Dock (Discord: EC). A moment
                // first: macOS may make a new display main a second or two
                // after it comes. It goes back by itself with the display.
                if (!prev || prev.id !== info.id) {
                    const id = info.id;
                    setTimeout(() => {
                        if (closed || phoneShown?.id !== id || !helper || ownGrabs || process.platform !== 'darwin') return;
                        inputQueue = inputQueue
                            .then(() => computerUseManager.remoteDock(id))
                            .then(
                                () => undefined,
                                e => console.warn(`[screen-live] phone display ${id}: Dock not moved:`, e instanceof Error ? e.message : e)
                            );
                    }, PHONE_DOCK_AFTER_MS);
                }
                schedule(0);
            })
            .catch(e => console.warn('[screen-live] phone display:', e instanceof Error ? e.message : e));
        return phoneOps;
    };
    /** The window shown alone, at the phone's shape (the helper resizes it; WindowFits puts it back). */
    const fitWindow = (size: { w: number; h: number }) => {
        if (closed || windowId === undefined || ownGrabs || process.platform !== 'darwin' || !helper) return;
        void windowFits.fit(phoneKey, windowId, size.w, size.h).then(frame => {
            if (frame && !closed) schedule(0);
        });
    };
    /** Back to what showed before the phone's display, then the display goes. */
    const leavePhoneDisplay = async (why?: string) => {
        const gone = phoneShown;
        if (!gone) return;
        phoneShown = null;
        const back = beforePhone;
        beforePhone = null;
        if (why) phoneError = why;
        if (!closed) {
            const list = macDisplays();
            displayId = back?.displayId;
            if (displayId !== undefined && !list.some(d => d.id === displayId)) displayId = undefined;
            windowId = back?.windowId;
            windowInfo = null;
            display = displayInfo(displayId);
            // The capture leaves the display before it goes.
            moveVideo();
        }
        // Another phone took it: it is no longer this one's to take away.
        if (!why) await phoneDisplays.hide(phoneKey);
        if (closed) return;
        displays = macDisplays();
        sendStatus();
        schedule(0);
    };

    const stopRtc = (state: string, extra: Record<string, unknown> = {}) => {
        const wasConnected = rtcConnected;
        const session = rtc;
        rtc = null;
        rtcConnected = false;
        rtcNative = false;
        videoHidesCursor = false;
        rtcCursorSent = undefined;
        rtcGeneration += 1;
        // Force a fresh JPEG fallback frame whenever video stops.
        lastSentData = '';
        try {
            session?.close();
        } catch {
            // already gone
        }
        if (session) send({ type: 'rtc', state, ...extra });
        lastLive = null;
        lastLiveAt = 0;
        rtcCreatedAt = 0;
        rtcDisconnectedAt = 0;
        // The screenshots carry the picture again.
        applyCursorPlan();
        if (wasConnected) {
            sendStatus();
            // The gap until the first JPEG is drawn is not this flow's freeze.
            flow.pause();
            if (latestFrame) sendFrame(latestFrame);
            // The pump idled while Chromium streamed; bring it back now.
            if (pumpTimer) {
                clearTimeout(pumpTimer);
                pumpTimer = null;
            }
            schedule(0);
        }
    };

    /**
     * audio: the phone plays the computer's sound (it asks for it; an older
     * app would route an unexpected audio track to the earpiece and open its
     * microphone, so nobody gets sound unasked).
     */
    const startRtc = async (relayOnly: boolean, audio = false, hevc444 = false) => {
        stopRtc('closed');
        rtcCreatedAt = Date.now();
        const generation = rtcGeneration;
        // No video bridge (alma-server on its own): the phone keeps the
        // pictures it gets over this socket, told plainly there is no video.
        if (!iabRtcBridge.available && !(await iabRtcBridge.whenAvailable(RTC_BRIDGE_WAIT_MS))) {
            if (!closed && generation === rtcGeneration) send({ type: 'rtc', state: 'unavailable' });
            return;
        }
        if (closed || generation !== rtcGeneration) return;
        let iceServers: RtcIceServer[] = FALLBACK_ICE_SERVERS;
        try {
            const fetched = options.iceServers ? await options.iceServers() : [];
            if (fetched.length > 0) iceServers = fetched;
        } catch (e) {
            console.warn('[screen-live] ICE servers unavailable, STUN only:', e instanceof Error ? e.message : e);
        }
        // `?fit=`: the video starts on the phone's display, not the Mac's for a moment.
        if (fitFirst && fitReady) await fitReady;
        if (closed || generation !== rtcGeneration) return;
        if (relayOnly && !iceServers.some(s => (Array.isArray(s.urls) ? s.urls : [s.urls]).some(u => u.startsWith('turn')))) {
            send({ type: 'rtc', state: 'failed' });
            send({ type: 'error', message: 'No TURN server available for a relay-only connection' });
            return;
        }
        // Behind the lock screen only the helper's capture sees anything.
        // Never fall back to displaySource when a single window was requested,
        // even before the first shotWindow populates windowInfo.
        const src = videoSourceSize();
        const limits = videoLimits(src.w, src.h, videoView, videoQuality, videoBackground);
        const source = locked ? undefined : windowId !== undefined ? await windowSource(windowId, limits.edge) : await displaySource(display, limits.edge);
        if (closed || generation !== rtcGeneration) return;
        rtcCaptures = !!source;
        // The video leaves the Mac's cursor out while the phone draws its own.
        const createCursor = cursorPlan().videoCursor;
        try {
            const session = await iabRtcBridge.createSession({
                iceServers,
                relayOnly,
                width: latestFrame?.width,
                height: latestFrame?.height,
                maxWidth: limits.edge,
                maxHeight: limits.edge,
                source,
                audio,
                maxBitrate: limits.maxBitrate,
                startBitrate: limits.startBitrate,
                minBitrate: limits.minBitrate,
                fps: limits.fps,
                cursor: createCursor,
                // Only the native app's bridge encodes it (it says so in its codecs).
                hevc444: hevc444 && iabRtcBridge.videoCodecs.includes('video/H265'),
                handlers: {
                    onOffer: sdp => {
                        if (rtc !== session) return;
                        // motion: the phone may send the pointer's moves on the
                        // negotiated 'motion' channel (id 100), numbered with seq.
                        send({ type: 'rtc_offer', sdp, iceServers, ...(iabRtcBridge.motion ? { motion: true } : {}) });
                    },
                    onIce: candidate => {
                        if (rtc !== session) return;
                        send({ type: 'rtc_ice', candidate });
                    },
                    onSource: (kind, _w, _h, withSound, hidesCursor, moved) => {
                        if (rtc !== session) return;
                        if (moved && moved.lost === display.id && windowId === undefined) {
                            // The display the video showed went away (unplugged, a virtual
                            // display taken away): the bridge moved to another. Input and
                            // the status follow it, so the phone isn't left on a frozen picture.
                            console.warn(`[screen-live] display ${moved.lost} is gone: now display ${moved.display}`);
                            displays = macDisplays();
                            displayId = moved.display;
                            display = displayInfo(displayId);
                            sendStatus();
                        }
                        rtcNative = kind === 'display';
                        videoHidesCursor = rtcNative && hidesCursor === true;
                        applyCursorPlan();
                        // Which display and at what size: with several (virtual ones
                        // from remote-desktop tools, Discord: SongRenShuo) a frozen
                        // picture may just be the wrong one.
                        const isWindowSource = source?.id.startsWith('window:') === true;
                        const shown = kind === 'display' && !isWindowSource ? displays?.find(d => d.id === display.id) : undefined;
                        const dims = typeof _w === 'number' && typeof _h === 'number' ? ` ${_w}x${_h}` : '';
                        const which =
                            kind === 'display'
                                ? isWindowSource
                                    ? ` ${source!.id}${dims}`
                                    : ` ${display.id}${shown ? ` "${shown.name}"` : ''}${dims}${displays && displays.length > 1 ? ` (of ${displays.map(d => `${d.id} "${d.name}" ${d.width}x${d.height}${d.primary ? ' primary' : ''}`).join(', ')})` : ''}`
                                : '';
                        console.log(`[screen-live] video source: ${kind}${which}${audio ? (withSound ? ', with sound' : ', no sound') : ''}`);
                    },
                    onRetargetFailed: error => {
                        if (rtc !== session) return;
                        console.warn(`[screen-live] video could not move to display ${display.id}: ${error}`);
                        restartVideo();
                    },
                    onStats: stats => {
                        if (rtc !== session) return;
                        lastLive = { ...stats };
                        lastLiveAt = Date.now();
                        if (!rtcConnected) return;
                        send({ type: 'rtc_stats', ...stats });
                    },
                    onState: state => {
                        if (rtc !== session) return;
                        console.log(`[screen-live] rtc ${state}`);
                        if (state === 'connected') {
                            rtcConnected = true;
                            rtcConnectedAt = Date.now();
                            rtcDisconnectedAt = 0;
                            flow.pause();
                            applyCursorPlan();
                            send({ type: 'rtc', state });
                            sendStatus();
                            if (latestFrame && !rtcNative) {
                                announceViewport(latestFrame);
                                session.sendFrame(latestFrame);
                            }
                            return;
                        }
                        if (state === 'failed' || state === 'closed') {
                            stopRtc(state);
                            return;
                        }
                        const wasConnected = rtcConnected;
                        rtcConnected = false;
                        applyCursorPlan();
                        send({ type: 'rtc', state });
                        if (state === 'disconnected') {
                            if (!rtcDisconnectedAt) rtcDisconnectedAt = Date.now();
                            lastSentData = '';
                            if (wasConnected) {
                                sendStatus();
                                flow.pause();
                            }
                            if (latestFrame) sendFrame(latestFrame);
                            if (pumpTimer) {
                                clearTimeout(pumpTimer);
                                pumpTimer = null;
                            }
                            schedule(0);
                        }
                    },
                    onInput: text => {
                        let msg: Record<string, unknown>;
                        try {
                            msg = JSON.parse(text);
                        } catch {
                            return;
                        }
                        if (msg && typeof msg === 'object' && !String(msg.type).startsWith('rtc_')) handleInput(msg);
                    },
                },
            });
            if (closed || generation !== rtcGeneration) {
                session.close();
                return;
            }
            rtc = session;
            rtcCursorSent = createCursor;
            // Mouse mode may have changed while the session was being made.
            applyCursorPlan();
            if (latestFrame && !rtcNative) session.sendFrame(latestFrame);
        } catch (e) {
            // A newer attempt (or the phone's stop) has taken over: this one's failure is nobody's news.
            if (closed || generation !== rtcGeneration) return;
            send({ type: 'rtc', state: 'failed' });
            send({ type: 'error', message: e instanceof Error ? e.message : String(e) });
        }
    };

    // ---- lifecycle ----
    if (ownGrabs) {
        const opening = new AbortController();
        ws.once('close', () => opening.abort());
        const onAsking = () =>
            sendStatus({ bound: false, error: 'Approve screen sharing on the computer itself, with Allow Remote Interaction on: it asks only once' });
        const open = (process.platform === 'win32' ? openWindowsScreen() : openLinuxScreen({ onAsking, signal: opening.signal })).catch(
            (e: unknown): { problem: string } => ({ problem: `Can't open this computer's screen: ${e instanceof Error ? e.message : String(e)}` })
        );
        void open.then(async opened => {
            if ('problem' in opened) {
                if (closed) return;
                // The phone says why; so does the log, where it was missing.
                openProblem = opened.problem;
                console.warn("[screen-live] can't open the screen:", opened.problem);
                noteDiag(`screen not opened: ${opened.problem}`, diagId);
                sendStatus({ bound: false });
                return;
            }
            if (closed) {
                opened.close();
                return;
            }
            try {
                displays = opened.displays ? await opened.displays() : undefined;
            } catch (e) {
                console.warn('[screen-live] displays unavailable:', e instanceof Error ? e.message : e);
            }
            if (closed) {
                opened.close();
                return;
            }
            const chosen = displays ? pickDisplay(displays, options.displayId) : undefined;
            if (chosen) {
                displayId = chosen.id;
                // Keep chosen's logical size & scale (e.g. Hyprland's real fractional
                // scale from hyprctl) instead of clobbering with GTK3's integer scaleFactor.
                display = { id: chosen.id, width: chosen.width, height: chosen.height, scale: chosen.scale };
            }
            ownScreen = opened;
            helper = true;
            openProblem = null;
            captureFailures = 0;
            reportedFailure = null;
            // Windows with the Alma Screen service: its lock screen, as a Mac's.
            watchLock();
            if (windowId !== undefined && opened.focusWindow) {
                // As on the Mac: bring the window forward (restoring it if
                // minimised, since the phone chose it) and let its first
                // capture say where it is.
                const wid = windowId;
                void opened
                    .focusWindow(wid)
                    .catch(e => {
                        if (isWindowClosed(e)) windowGone();
                        else console.warn('[screen-live] window focus failed:', e instanceof Error ? e.message : e);
                    })
                    .finally(() => schedule(0));
                return;
            }
            // No windows here (Linux): the display.
            windowId = undefined;
            sendStatus();
            schedule(0);
            watchWorkspaces();
        });
    } else if (process.platform !== 'darwin') {
        sendStatus({ bound: false, error: 'Screen streaming is only available on macOS, Windows and Linux' });
    } else if (!helper) {
        sendStatus({ bound: false, error: 'The Alma Computer Use helper is not available' });
    } else {
        displays = macDisplays();
        // A display the phone remembers but that has since been unplugged: the main one instead.
        if (displayId !== undefined && !displays.some(d => d.id === displayId)) displayId = undefined;
        // Start lock detection before scheduling the first capture so a sleeping
        // locked Mac wakes and reports `locked: true` without waiting behind frames.
        watchLock();
        if (windowId !== undefined) {
            // The first capture says where the window is; bring it forward so
            // what the phone controls is what the Mac shows on top.
            const wid = windowId;
            void computerUseManager
                .focusWindow(wid)
                .catch(e => {
                    if (isWindowClosed(e)) windowGone();
                })
                .finally(() => schedule(0));
        } else if (options.fit && phoneDisplays.available) {
            // The display at the phone's shape first: the first status and
            // picture are of it, or of the Mac's display with why it could
            // not be made. The video waits for it too (startRtc).
            fitFirst = true;
            let fitWait: NodeJS.Timeout | undefined;
            fitReady = new Promise<void>(resolve => {
                const begin = () => {
                    if (!fitFirst) return;
                    fitFirst = false;
                    clearTimeout(fitWait);
                    resolve();
                    if (closed) return;
                    sendStatus();
                    schedule(0);
                };
                fitWait = setTimeout(begin, FIT_FIRST_WAIT_MS);
                fitWait.unref?.();
                void setPhoneDisplay(options.fit!).finally(begin);
            });
        } else {
            sendStatus();
            schedule(0);
        }
    }
    watchClipboard();
    watchLock();
    watchFocus();

    // ---- heartbeat, the video's watchdog, diagnostics ----
    const summary = () => {
        const f = flow.snapshot();
        const l = lastLive;
        return (
            `[screen-live] ${mode()}: jpeg ${f.sent} sent/${f.acked} drawn/${f.skipped} skipped, ${f.maxWidth}px, ` +
            `delivery ${f.deliveryMs}ms, worst gap ${f.worstGapMs}ms` +
            (l
                ? `; video ${l.fps} fps ${l.kbps} kbps rtt ${l.rttMs}ms qp ${l.qp}, capture ${l.captureAgeMs ?? 0}ms old, ${l.captureRestarts ?? 0} restarts`
                : '') +
            (captureFailures ? `; ${captureFailures} capture failures` : '') +
            (viewer ? `; viewer ${num(viewer.fps)} fps, ${viewerFreezes} freezes` : '')
        );
    };
    const pulse = () => {
        if (closed) return;
        noteDisplayMode();
        const now = Date.now();
        const live = rtcConnected ? lastLive : null;
        send({
            type: 'pulse',
            mode: mode(),
            seq,
            inputSeq: lastSeq,
            ...(live && typeof live.frames === 'number' ? { frames: live.frames } : {}),
            ...(live && typeof live.captureAgeMs === 'number' ? { captureAgeMs: live.captureAgeMs } : {}),
        });
        // Watch for wedged WebRTC sessions: stuck disconnected, stuck
        // connecting, or connected whose bridge stats stopped.
        if (rtc && !rtcConnected) {
            if (rtcDisconnectedAt && now - rtcDisconnectedAt >= RTC_DISCONNECT_STALE_MS) {
                const since = now - rtcDisconnectedAt;
                rtcRebuilds += 1;
                console.warn(`[screen-live] watchdog: video disconnected for ${since}ms: dropping it for a new one (#${rtcRebuilds})`);
                noteDiag(`watchdog: video disconnected ${since}ms, rebuilding (#${rtcRebuilds})`, diagId);
                stopRtc('failed', { retry: true });
            } else if (rtcCreatedAt && now - rtcCreatedAt >= RTC_CONNECT_STALE_MS) {
                const since = now - rtcCreatedAt;
                rtcRebuilds += 1;
                console.warn(`[screen-live] watchdog: video stuck connecting for ${since}ms: dropping it for a new one (#${rtcRebuilds})`);
                noteDiag(`watchdog: video connect stuck ${since}ms, rebuilding (#${rtcRebuilds})`, diagId);
                stopRtc('failed', { retry: true });
            }
        } else if (rtc && rtcConnected && (rtcNative || lastLiveAt > 0)) {
            const since = now - Math.max(lastLiveAt, rtcConnectedAt);
            if (since > RTC_STATS_STALE_MS) {
                rtcRebuilds += 1;
                console.warn(`[screen-live] watchdog: the video's stats stopped ${since}ms ago: dropping it for a new one (#${rtcRebuilds})`);
                noteDiag(`watchdog: video stats stopped ${since}ms ago, rebuilding (#${rtcRebuilds})`, diagId);
                stopRtc('failed', { retry: true });
            }
        }
        if (now - summaryAt >= SUMMARY_LOG_MS) {
            summaryAt = now;
            console.log(summary());
        }
        // The phone went silent: it is gone, whatever the socket says.
        if (heardAt !== null && now - heardAt > PHONE_SILENT_MS) {
            console.warn(`[screen-live] the phone has said nothing for ${now - heardAt}ms: ending its session`);
            noteDiag(`phone silent ${now - heardAt}ms, session ended`, diagId);
            end(true);
            try {
                if (typeof ws.terminate === 'function') ws.terminate();
                else ws.close(4000, 'phone silent');
            } catch {
                /* already closed */
            }
        }
    };
    pulseTimer = setInterval(pulse, PULSE_MS);
    loopLag.retain();
    diagSessions.set(diagId, () => {
        const f: FlowSnapshot = flow.snapshot();
        return {
            id: diagId,
            openedSecondsAgo: Math.round((Date.now() - openedAt) / 1000),
            mode: mode(),
            ack: options.ack === true,
            display: displayId,
            window: windowMode() ? windowInfo : undefined,
            locked,
            helper,
            captureFailures,
            bufferedAmount: ws.bufferedAmount,
            jpeg: { seq, ...f },
            video: rtc
                ? {
                      connected: rtcConnected,
                      native: rtcNative,
                      statsAgeMs: lastLiveAt ? Date.now() - lastLiveAt : -1,
                      stats: lastLive,
                      rebuilds: rtcRebuilds,
                  }
                : { rebuilds: rtcRebuilds },
            viewer,
            summary: summary(),
        };
    });

    ws.on('message', raw => {
        let msg: Record<string, unknown>;
        try {
            msg = JSON.parse(String(raw));
        } catch {
            return;
        }
        if (!msg || typeof msg !== 'object') return;
        handleInput(msg);
    });

    /**
     * The session ends: the socket closed, or (`gone`) the phone went
     * silent and is taken for gone. Runs once.
     */
    const end = (gone = false) => {
        if (closed) return;
        closed = true;
        heardAt = null;
        // Gone silent counts as having left: no socket is coming back for what it held.
        if (gone) leaving = true;
        session.abort();
        if (pulseTimer) {
            clearInterval(pulseTimer);
            pulseTimer = null;
        }
        console.log(summary());
        diagSessions.delete(diagId);
        loopLag.release();
        scrollWatch.stop();
        if (pumpTimer) {
            clearTimeout(pumpTimer);
            pumpTimer = null;
        }
        if (clipTimer) {
            clearInterval(clipTimer);
            clipTimer = null;
        }
        if (lockTimer) {
            clearInterval(lockTimer);
            lockTimer = null;
        }
        if (focusTimer) {
            clearInterval(focusTimer);
            focusTimer = null;
        }
        if (workspaceTimer) {
            clearInterval(workspaceTimer);
            workspaceTimer = null;
        }
        for (const t of focusFollowups.splice(0)) clearTimeout(t);
        setCursorHiddenBy(cursorClaim, false);
        watchCursorShape(cursorClaim, null);
        liveSockets = Math.max(0, liveSockets - 1);
        unsubscribePrivacy();
        if (leaving) privacyScreen.release(ws);
        else privacyScreen.releaseLater(ws);
        // A key still held (a finger on the game pad as the link dropped)
        // would repeat on the Mac for good.
        if (!ownGrabs && !INPUT_DRY_RUN) {
            for (const key of heldKeys) void computerUseManager.remoteInput({ kind: 'key', key, phase: 'up' }).catch(() => undefined);
            if (heldButton) {
                const hb = heldButton;
                void computerUseManager
                    .remoteInput({ kind: 'pointer', action: 'up', x: hb.x, y: hb.y, button: hb.button, display_id: hb.display_id, window_id: hb.window_id })
                    .catch(() => undefined);
            }
        }
        heldKeys.clear();
        heldButton = null;
        if (liveSockets === 0 && macChrome.changed) {
            if (macChromeRestore) clearTimeout(macChromeRestore);
            macChromeRestore = setTimeout(
                () => {
                    macChromeRestore = null;
                    if (liveSockets === 0) void macChrome.restore().catch(e => console.warn('[screen-live] menu bar/Dock not restored', e));
                },
                // The page closed for good, or the phone is gone: no socket is coming back.
                leaving ? MAC_CHROME_LEAVE_MS : MAC_CHROME_RESTORE_MS
            );
            macChromeRestore.unref?.();
        }
        // Unlocked from the phone and the phone has gone: lock it again.
        // Always evaluate "Lock the computer when the phone leaves" as well
        // when the last socket closes, without marking non-unlock timers as
        // owed re-locks.
        const relock = unlockedByPhone || relockOwed;
        relockOwed = relock && liveSockets > 0;
        if (liveSockets === 0 && (relock || options.lockWhenPhoneLeaves)) {
            scheduleRelock(
                leaving ? RELOCK_LEAVE_MS : RELOCK_GRACE_MS,
                relock,
                options.relockWhenPhoneLeaves,
                options.lockWhenPhoneLeaves
            );
        }
        ownScreen?.close();
        if (powerSaveBlocker.isStarted(sleepBlocker)) powerSaveBlocker.stop(sleepBlocker);
        stopRtc('closed');
        // Explicit "Disconnect", or a phone gone silent, removes the phone's
        // display at once; an unplanned socket drop (a network blip, the
        // socket rebuilt) keeps it a few seconds so reconnecting reuses it
        // with no rebuild flicker. Never longer: while it stands the Mac's
        // windows the phone used, and maybe its Dock, are on a display no
        // one can see.
        phoneWant = null;
        phoneShown = null;
        if (leaving) void (liveSockets === 0 ? phoneDisplays.hideAll() : phoneDisplays.hide(phoneKey));
        else void phoneDisplays.release(phoneKey);
        // A window it fitted goes back, unless the phone comes straight back for it.
        windowFits.release(phoneKey);
        void fs.unlink(tmpPath).catch(() => undefined);
    };
    ws.on('close', () => end());
}
