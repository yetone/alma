/**
 * The Linux side of `/ws/screen`: what the macOS helper does there, done
 * with what the desktop already has, the way a second mouse and keyboard
 * would.
 *
 *   X11:              desktopCapturer thumbnails (Chromium's own X11 grab)
 *                     and xdotool; headless, the native app's grab
 *                     (desktop-native sl_x11screen.go) and xdotool, or
 *                     with no app there our own X11 client (x11-grab.ts).
 *   wlroots Wayland:  grim (wlr-screencopy), wtype (virtual keyboard) and
 *   (Sway, Hyprland…) our own virtual pointer (wayland-pointer.ts).
 *
 *   GNOME, KDE:       the remote desktop portal (screen-portal.ts), which
 *                     asks at the computer once.
 */

import { desktopCapturer, nativeImage, powerMonitor, screen } from './headless/electron-shim';
import { execFile } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import type { RemoteInputArgs } from './tools/computerUseManager';
import type { IabFrame } from './tools/iabManager';
import { buttonCode, playPointer } from './screen-click';
import { openPortalScreen, type PortalOptions, type PortalScreen } from './screen-portal';
import { adoptLinuxSession, noSessionMessage, waylandBesideXwayland, type SessionProbe } from './screen-linux-session';
import { hasNativeHost, nativeHostSession, nativeScreenShot, waitForNativeHost } from './window-capture-native-host';
import { openX11Grabber, type X11Grabber, type XMonitor } from './x11-grab';
import { connectVirtualPointer, waylandGlobals, type VirtualPointer } from './wayland-pointer';

/** Wheel pixels per xdotool wheel click. */
const WHEEL_STEP_PX = 40;

/**
 * How long a headless server waits for the native app's capture host before
 * grabbing the X display itself: the app hands it over right after it starts
 * the server, which can be the phone's own /ws/screen.
 */
const NATIVE_HOST_GRACE_MS = 2_000;

/** How long one grim frame may take before it counts as hung. */
const GRIM_TIMEOUT_MS = 3_000;

export interface LinuxScreen {
    /** `cursor` false asks for the picture without the pointer (where `honorsCursor`). */
    shot(args: { maxWidth: number; quality: number; displayId?: number; cursor?: boolean }): Promise<IabFrame>;
    input(args: RemoteInputArgs): Promise<void>;
    /**
     * The monitors the phone can choose between, the one to show first marked
     * primary. Absent where the desktop picks the monitor itself (the portal
     * asks at the computer which screen to share).
     */
    displays?(): Promise<ScreenDisplay[]>;
    close(): void;
    /** The shots leave the pointer out when asked (the phone then draws its own). */
    honorsCursor?: boolean;
    /**
     * One window instead of the whole display (Windows): the windows to pick
     * from, front to back; one alone and where it is now (a window that is
     * gone throws code 'window_closed'); and bringing it to the front.
     */
    windows?(args: { icons: boolean; thumbWidth: number }): Promise<ScreenWindowListing[]>;
    shotWindow?(args: { windowId: number; maxWidth: number; quality: number; cursor?: boolean }): Promise<IabFrame & { window: ScreenWindowPlace }>;
    focusWindow?(windowId: number): Promise<void>;
    /** Closes it as its own close button would (the app may ask to save first). */
    closeWindow?(windowId: number): Promise<void>;
    /**
     * The workspaces of the monitor being shown (Hyprland, Sway): the phone's
     * buttons for switching, as the bar on the computer has them. Null where
     * the compositor has none to tell.
     */
    workspaces?(displayId?: number): Promise<ScreenWorkspace[] | null>;
    switchWorkspace?(id: string): Promise<void>;
    /**
     * The lock screen (Windows, through the Alma Screen service): whether the
     * session is locked, and whether it can be seen and unlocked from here
     * (`service`); typing the password into the sign-in screen; and locking
     * it again.
     */
    sessionState?(): Promise<{ locked: boolean; service: boolean }>;
    unlock?(password: string): Promise<'unlocked' | 'not_locked' | 'still_locked'>;
    lock?(): Promise<void>;
}

/** A workspace on the shown monitor, as the phone's switcher draws it. */
export interface ScreenWorkspace {
    /** What switching to it takes (switchWorkspace's argument). */
    id: string;
    name: string;
    /** The one on screen now. */
    active: boolean;
    /** Its windows' apps, most recently used first, each once. */
    apps: string[];
}

/** A window in the phone's picker (the macOS helper's screen_windows row). */
export interface ScreenWindowListing {
    id: number;
    pid: number;
    app: string;
    bundleId?: string;
    title: string;
    width: number;
    height: number;
    displayId: number;
    focused?: boolean;
    icon?: string;
    thumb?: string;
    thumbWidth?: number;
    thumbHeight?: number;
}

/** Where a shown window is now (its size in logical pixels). */
export interface ScreenWindowPlace {
    app: string;
    title: string;
    bundleId?: string;
    width: number;
    height: number;
    displayId: number;
}

/** A monitor as the phone's display picker sees it. */
export interface ScreenDisplay {
    id: number;
    name: string;
    /** Logical size (what input fractions are of). */
    width: number;
    height: number;
    scale: number;
    /** The one to show when the phone hasn't picked: the focused monitor on Hyprland/Sway, else the platform's primary. */
    primary: boolean;
}

/** A monitor as the compositor reports it, in its logical layout. */
export interface CompositorOutput {
    name: string;
    description?: string;
    x: number;
    y: number;
    width: number;
    height: number;
    focused: boolean;
    /** Real compositor scale (may be fractional on Hyprland/Sway, e.g. 1.5, 1.6, 2). */
    scale?: number;
    /** Whether the monitor is powered (false while DPMS has it asleep); undefined when the compositor doesn't say. */
    dpms?: boolean;
}

type Rect = { x: number; y: number; width: number; height: number };

/** `hyprctl -j monitors`: x/y are logical, width/height the mode's pixels before scale and rotation. */
export function parseHyprMonitors(json: string): CompositorOutput[] {
    const list: unknown = JSON.parse(json);
    if (!Array.isArray(list)) return [];
    return list
        .filter(m => m && typeof m === 'object' && !m.disabled && typeof m.name === 'string')
        .map(m => {
            const scale = Number(m.scale) > 0 ? Number(m.scale) : 1;
            const turned = Number(m.transform) % 2 === 1;
            const w = Number(turned ? m.height : m.width) || 0;
            const h = Number(turned ? m.width : m.height) || 0;
            const description = typeof m.description === 'string' && m.description ? m.description : undefined;
            return {
                name: m.name,
                description,
                x: Number(m.x) || 0,
                y: Number(m.y) || 0,
                width: Math.round(w / scale),
                height: Math.round(h / scale),
                scale,
                focused: m.focused === true,
                dpms: typeof m.dpmsStatus === 'boolean' ? m.dpmsStatus : undefined,
            };
        });
}

/** `swaymsg -r -t get_outputs`: rect is already logical. */
export function parseSwayOutputs(json: string): CompositorOutput[] {
    const list: unknown = JSON.parse(json);
    if (!Array.isArray(list)) return [];
    return list
        .filter(o => o && typeof o === 'object' && o.active !== false && typeof o.name === 'string' && o.rect)
        .map(o => {
            const description = [o.make, o.model].filter((v: unknown) => typeof v === 'string' && v && v !== 'Unknown').join(' ') || undefined;
            const scale = Number(o.scale) > 0 ? Number(o.scale) : undefined;
            return {
                name: o.name,
                description,
                x: Number(o.rect.x) || 0,
                y: Number(o.rect.y) || 0,
                width: Number(o.rect.width) || 0,
                height: Number(o.rect.height) || 0,
                ...(scale !== undefined ? { scale } : {}),
                focused: o.focused === true,
                // Sway 1.8+ says `power`; older ones `dpms`.
                dpms: typeof o.power === 'boolean' ? o.power : typeof o.dpms === 'boolean' ? o.dpms : undefined,
            };
        });
}

/**
 * `niri msg --json outputs` (an object by connector name) with the focused
 * output's name from `niri msg --json focused-output`. x/y/width/height are
 * the logical layout's; an output that is off has no `logical`.
 */
export function parseNiriOutputs(json: string, focusedName?: string | null): CompositorOutput[] {
    const all: unknown = JSON.parse(json);
    if (!all || typeof all !== 'object') return [];
    const list = (Array.isArray(all) ? all : Object.values(all)) as Array<Record<string, any>>;
    return list
        .filter(o => o && typeof o === 'object' && typeof o.name === 'string' && o.logical && typeof o.logical === 'object')
        .map(o => {
            const l = o.logical;
            const description = [o.make, o.model].filter((v: unknown) => typeof v === 'string' && v && v !== 'Unknown').join(' ') || undefined;
            const scale = Number(l.scale) > 0 ? Number(l.scale) : undefined;
            return {
                name: o.name,
                description,
                x: Number(l.x) || 0,
                y: Number(l.y) || 0,
                width: Number(l.width) || 0,
                height: Number(l.height) || 0,
                ...(scale !== undefined ? { scale } : {}),
                focused: !!focusedName && o.name === focusedName,
            };
        });
}

/** The outputs a capture region (logical layout) overlaps that are asleep. */
export function asleepOutputs(outputs: CompositorOutput[], region: Rect): CompositorOutput[] {
    return outputs.filter(
        o => o.dpms === false && o.x < region.x + region.width && region.x < o.x + o.width && o.y < region.y + region.height && region.y < o.y + o.height
    );
}

/** The monitors are off (DPMS) and couldn't be woken: grim would only hang on them. */
export class DisplayAsleepError extends Error {
    constructor(names: string[]) {
        super(
            `The display is asleep (${names.join(', ')} is powered off) and didn't wake up. ` +
                'Wake it at the computer (move the mouse or press a key), then try again.'
        );
        this.name = 'DisplayAsleepError';
    }
}

export interface DisplayWakerDeps {
    outputs(): Promise<CompositorOutput[] | null>;
    wake(names: string[]): Promise<void>;
    /**
     * Input the idle daemon counts as activity. Powering a monitor on is not
     * activity: hypridle's lock and screen-off timeouts had already fired, so
     * they never ran again and the screens stayed on, unlocked, all night
     * (Discord: kano458). A nudge restarts them.
     */
    nudge?(): Promise<void>;
    wait(ms: number): Promise<void>;
    now(): number;
}

/**
 * Keeps the monitors a capture needs awake. With DPMS off, wlr-screencopy
 * never delivers a frame and grim hangs (Discord report: Hyprland with both
 * monitors asleep showed only a grim timeout). So before capturing — at most
 * every `checkEveryMs`, or at once with `force` after a failure — ask the
 * compositor, power on what the region needs, and wait for it to come up.
 * Resolves true when it woke something; throws DisplayAsleepError when the
 * monitors stay off.
 */
export function createDisplayWaker(deps: DisplayWakerDeps, opts: { checkEveryMs?: number; settleMs?: number; tries?: number } = {}) {
    const checkEveryMs = opts.checkEveryMs ?? 2_000;
    const settleMs = opts.settleMs ?? 250;
    const tries = opts.tries ?? 8;
    let checkedAt = -Infinity;
    return async (region: Rect, force = false): Promise<boolean> => {
        if (!force && deps.now() - checkedAt < checkEveryMs) return false;
        checkedAt = deps.now();
        const outputs = await deps.outputs();
        if (!outputs) return false;
        let asleep = asleepOutputs(outputs, region);
        if (!asleep.length) return false;
        const names = asleep.map(o => o.name);
        console.log('[screen-linux] waking asleep displays', names.join(', '));
        await deps.wake(names).catch(e => console.warn('[screen-linux] wake failed', e));
        for (let i = 0; i < tries; i++) {
            await deps.wait(settleMs);
            const now = await deps.outputs();
            asleep = now ? asleepOutputs(now, region) : [];
            if (!asleep.length) {
                await deps.nudge?.().catch(e => console.warn('[screen-linux] idle nudge failed', e));
                // Powered on is not yet painted: give the compositor a frame or two.
                await deps.wait(settleMs);
                return true;
            }
        }
        // Check again next time rather than letting grim hang on it.
        checkedAt = -Infinity;
        throw new DisplayAsleepError(asleep.map(o => o.name));
    };
}

/**
 * `hyprctl dispatch` argv that powers one monitor on: the classic dispatcher,
 * then the Lua one. A Hyprland running a Lua config (0.55+, Omarchy 4) parses
 * every `dispatch` as Lua, so `dispatch dpms on DP-1` is a syntax error there
 * (Discord report: Omarchy's monitor never woke). The Lua form must be a
 * table: a bare `hl.dsp.dpms("on")` toggles.
 */
export function hyprDpmsOnArgs(name: string): string[][] {
    return [
        ['dispatch', 'dpms', 'on', name],
        ['dispatch', `hl.dsp.dpms({ action = "on", monitor = ${JSON.stringify(name)} })`],
    ];
}

/** Which of hyprDpmsOnArgs' forms worked last, tried first next time. */
let hyprDpmsForm = 0;

/** Power Hyprland monitors on; `hyprctl` runs one command and gives its output (it answers "ok" when the dispatch worked). */
export async function wakeHyprOutputs(names: string[], hyprctl: (args: string[]) => Promise<string>): Promise<void> {
    for (const name of names) {
        const forms = hyprDpmsOnArgs(name);
        const order = [hyprDpmsForm, ...forms.keys()].filter((f, i, a) => a.indexOf(f) === i);
        let last = '';
        let woke = false;
        for (const f of order) {
            const out = await hyprctl(forms[f]).catch((e: Error & { stdout?: unknown }) => `${e.stdout ?? ''} ${e.message}`);
            if (out.trim() === 'ok') {
                hyprDpmsForm = f;
                woke = true;
                break;
            }
            last = out.trim();
        }
        if (!woke) throw new Error(`hyprctl couldn't power ${name} on: ${last}`);
    }
}

/** Hyprland's special (scratchpad) workspaces stay off the switcher, as on its bar. */
const hyprSpecial = (name: unknown) => typeof name === 'string' && name.startsWith('special:');

/**
 * `hyprctl -j workspaces`, `-j monitors` and `-j clients` → the workspaces on
 * one monitor, by number, each with its apps. Named workspaces (negative ids)
 * switch by `name:…`.
 */
export function parseHyprWorkspaces(workspacesJson: string, monitorsJson: string, clientsJson: string, output: string): ScreenWorkspace[] {
    const list: unknown = JSON.parse(workspacesJson);
    const monitors: unknown = JSON.parse(monitorsJson);
    const clients: unknown = JSON.parse(clientsJson);
    if (!Array.isArray(list)) return [];
    const monitor = Array.isArray(monitors) ? monitors.find(m => m && m.name === output) : undefined;
    const activeId = monitor?.activeWorkspace?.id;
    const windows = (Array.isArray(clients) ? clients : [])
        .filter(c => c && typeof c === 'object' && c.mapped !== false && c.workspace && typeof c.workspace.id === 'number')
        .sort((a, b) => (Number(a.focusHistoryID) || 0) - (Number(b.focusHistoryID) || 0));
    return list
        .filter(w => w && typeof w.id === 'number' && typeof w.name === 'string' && !hyprSpecial(w.name) && w.monitor === output)
        .sort((a, b) => (a.id > 0 && b.id > 0 ? a.id - b.id : a.id > 0 ? -1 : b.id > 0 ? 1 : a.name.localeCompare(b.name)))
        .map(w => ({
            id: w.id > 0 ? String(w.id) : `name:${w.name}`,
            name: w.name,
            active: w.id === activeId,
            apps: [
                ...new Set(
                    windows
                        .filter(c => c.workspace.id === w.id)
                        .map(c => String(c.class || c.initialClass || c.title || ''))
                        .filter(Boolean)
                ),
            ],
        }));
}

/**
 * `hyprctl dispatch` argv that shows a workspace (an id from
 * parseHyprWorkspaces): the classic dispatcher, then the Lua one for a
 * Hyprland on a Lua config (Omarchy 4), as hyprDpmsOnArgs.
 */
export function hyprWorkspaceArgs(id: string): string[][] {
    const lua = /^\d+$/.test(id) ? id : JSON.stringify(id);
    return [
        ['dispatch', 'workspace', id],
        ['dispatch', `hl.dsp.focus({ workspace = ${lua} })`],
    ];
}

/** Which of hyprWorkspaceArgs' forms worked last. */
let hyprWorkspaceForm = 0;

export async function switchHyprWorkspace(id: string, hyprctl: (args: string[]) => Promise<string>): Promise<void> {
    const forms = hyprWorkspaceArgs(id);
    const order = [hyprWorkspaceForm, ...forms.keys()].filter((f, i, a) => a.indexOf(f) === i);
    let last = '';
    for (const f of order) {
        const out = await hyprctl(forms[f]).catch((e: Error & { stdout?: unknown }) => `${e.stdout ?? ''} ${e.message}`);
        if (out.trim() === 'ok') {
            hyprWorkspaceForm = f;
            return;
        }
        last = out.trim();
    }
    throw new Error(`hyprctl couldn't switch to workspace ${id}: ${last}`);
}

/** `swaymsg -r -t get_workspaces` and `-t get_tree` → the workspaces on one output, each with its apps. */
export function parseSwayWorkspaces(workspacesJson: string, treeJson: string, output: string): ScreenWorkspace[] {
    const list: unknown = JSON.parse(workspacesJson);
    if (!Array.isArray(list)) return [];
    const apps = new Map<string, string[]>();
    const collect = (node: SwayNode, into: string[]) => {
        const kids = [...(node.nodes ?? []), ...(node.floating_nodes ?? [])];
        if (kids.length === 0 && node.type !== 'workspace') {
            const app = node.app_id || node.window_properties?.class;
            if (app && !into.includes(app)) into.push(app);
        }
        for (const k of kids) collect(k, into);
    };
    const walk = (node: SwayNode) => {
        if (node.type === 'workspace' && typeof node.name === 'string') {
            const into: string[] = [];
            collect(node, into);
            apps.set(node.name, into);
            return;
        }
        for (const k of node.nodes ?? []) walk(k);
    };
    try {
        walk(JSON.parse(treeJson) as SwayNode);
    } catch {
        // No tree: the workspaces without their apps.
    }
    return list
        .filter(w => w && typeof w.name === 'string' && !w.name.startsWith('__i3') && w.output === output)
        .sort((a, b) => (Number(a.num) >= 0 && Number(b.num) >= 0 ? a.num - b.num : Number(b.num) - Number(a.num)))
        .map(w => ({ id: w.name, name: w.name, active: w.visible === true, apps: apps.get(w.name) ?? [] }));
}

interface SwayNode {
    type?: string;
    name?: string;
    app_id?: string | null;
    window_properties?: { class?: string };
    nodes?: SwayNode[];
    floating_nodes?: SwayNode[];
}

/** `swaymsg` argv that shows a workspace by name. */
export function swayWorkspaceArgs(name: string): string[] {
    return ['workspace', `"${name.replace(/(["\\])/g, '\\$1')}"`];
}

/** `hyprctl cursorpos` → the cursor in the layout's logical pixels. */
export function parseCursorPos(text: string): { x: number; y: number } | null {
    const m = /^\s*(-?\d+(?:\.\d+)?)\s*,\s*(-?\d+(?:\.\d+)?)\s*$/.exec(text);
    return m ? { x: Number(m[1]), y: Number(m[2]) } : null;
}

/** Where the cursor is, when the compositor says (Hyprland). */
async function cursorPosition(): Promise<{ x: number; y: number } | null> {
    if (!process.env.HYPRLAND_INSTANCE_SIGNATURE) return null;
    return parseCursorPos(String(await run('hyprctl', ['cursorpos'], { buffer: true })));
}

/** Power the named outputs on, the compositor's way. */
async function wakeOutputs(names: string[]): Promise<void> {
    if (process.env.HYPRLAND_INSTANCE_SIGNATURE) {
        return wakeHyprOutputs(names, args => run('hyprctl', args, { buffer: true }).then(String));
    }
    if (process.env.SWAYSOCK) {
        for (const name of names) {
            // `power` since Sway 1.8, `dpms` before it.
            await run('swaymsg', ['output', name, 'power', 'on']).catch(() => run('swaymsg', ['output', name, 'dpms', 'on']));
        }
    }
}

/**
 * Which compositor output each display is. By position first (both sides use
 * the compositor's logical layout); when that leaves some unmatched and the
 * counts agree, by layout order — left to right — for the rest.
 */
export function matchOutputs<D extends { id: number; bounds: Rect }>(displays: D[], outputs: CompositorOutput[]): Map<number, CompositorOutput> {
    const near = (a: number, b: number) => Math.abs(a - b) <= 2;
    const out = new Map<number, CompositorOutput>();
    const used = new Set<CompositorOutput>();
    for (const d of displays) {
        const o = outputs.find(o => !used.has(o) && near(o.x, d.bounds.x) && near(o.y, d.bounds.y));
        if (o) {
            out.set(d.id, o);
            used.add(o);
        }
    }
    if (out.size < displays.length && displays.length === outputs.length) {
        const byX = (a: Rect, b: Rect) => a.x - b.x || a.y - b.y;
        const restD = displays.filter(d => !out.has(d.id)).sort((a, b) => byX(a.bounds, b.bounds));
        const restO = outputs.filter(o => !used.has(o)).sort(byX);
        restD.forEach((d, i) => out.set(d.id, restO[i]));
    }
    return out;
}

/** A compositor query's output, or null when it failed or timed out. */
function readTool(tool: string, args: string[]): Promise<string | null> {
    return new Promise(resolve => {
        execFile(tool, args, { timeout: 2_000, maxBuffer: 4 * 1024 * 1024 }, (err, stdout) => resolve(err ? null : String(stdout)));
    });
}

function compositorOutputs(): Promise<CompositorOutput[] | null> {
    const read = async (tool: string, args: string[], parse: (json: string) => CompositorOutput[]) => {
        const out = await readTool(tool, args);
        if (out === null) return null;
        try {
            return parse(out);
        } catch {
            return null;
        }
    };
    if (process.env.HYPRLAND_INSTANCE_SIGNATURE) return read('hyprctl', ['-j', 'monitors'], parseHyprMonitors);
    if (process.env.SWAYSOCK) return read('swaymsg', ['-r', '-t', 'get_outputs'], parseSwayOutputs);
    if (process.env.NIRI_SOCKET) {
        return readTool('niri', ['msg', '--json', 'focused-output']).then(f => {
            let focused: string | null = null;
            try {
                focused = f ? (JSON.parse(f)?.name ?? null) : null;
            } catch {}
            return read('niri', ['msg', '--json', 'outputs'], json => parseNiriOutputs(json, focused));
        });
    }
    return Promise.resolve(null);
}

/**
 * Hyprland or Sway in a Wayland session: grim (wlr-screencopy) grabs the
 * screen and the compositor's IPC names the focused window, neither asking
 * at the computer. The activity recorder used X11 for both there, which
 * sees no Wayland window (Discord: Alex).
 */
export function wlrootsCompositor(
    env: Record<string, string | undefined> = process.env,
    screencopy: boolean | null = waylandScreencopy()
): 'hyprland' | 'sway' | 'niri' | 'wlroots' | null {
    if (!env.WAYLAND_DISPLAY) return null;
    if (env.HYPRLAND_INSTANCE_SIGNATURE) return 'hyprland';
    if (env.SWAYSOCK) return 'sway';
    // Any other compositor that offers wlr-screencopy (niri, river, labwc,
    // Wayfire…): grim grabs there too, found by asking the compositor
    // rather than by its name (Discord: lantian_x).
    if (screencopy) return env.NIRI_SOCKET ? 'niri' : 'wlroots';
    return null;
}

/**
 * Identify the Linux desktop / compositor environment for mobile shortcut
 * presets ('omarchy', 'hyprland', 'sway', 'niri', 'gnome', 'kde', or null).
 */
export function detectLinuxDesktop(
    env: Record<string, string | undefined> = process.env,
    dirExists: (p: string) => boolean = p => {
        try {
            return fs.statSync(p).isDirectory();
        } catch {
            return false;
        }
    }
): string | null {
    const xdg = (env.XDG_CURRENT_DESKTOP ?? '').toLowerCase();
    if (env.OMARCHY_PATH || xdg.includes('omarchy')) return 'omarchy';
    const home = env.HOME || os.homedir();
    if ((home && dirExists(path.join(home, '.local', 'share', 'omarchy'))) || dirExists('/usr/share/omarchy')) {
        return 'omarchy';
    }
    if (env.HYPRLAND_INSTANCE_SIGNATURE) return 'hyprland';
    if (env.SWAYSOCK) return 'sway';
    if (env.NIRI_SOCKET) return 'niri';
    if (xdg.includes('hyprland')) return 'hyprland';
    if (xdg.includes('sway')) return 'sway';
    if (xdg.includes('niri')) return 'niri';
    if (xdg.includes('gnome')) return 'gnome';
    if (xdg.includes('kde') || xdg.includes('plasma')) return 'kde';
    return null;
}

let screencopyProbe: boolean | null = null;

/** Whether the compositor offers wlr-screencopy, once probeWaylandScreencopy has asked; null before. */
export function waylandScreencopy(): boolean | null {
    return screencopyProbe;
}

/** Asks the compositor (once) whether it offers wlr-screencopy. */
export async function probeWaylandScreencopy(): Promise<boolean> {
    if (screencopyProbe !== null) return screencopyProbe;
    const globals = await waylandGlobals().catch(() => null);
    screencopyProbe = !!globals?.has('zwlr_screencopy_manager_v1');
    return screencopyProbe;
}

/** The focused window as the compositor names it: its app (class / app_id) and title. */
export interface ActiveWindow {
    appName: string;
    title: string;
}

/** `hyprctl -j activewindow`; `{}` when nothing has focus. */
export function parseHyprActiveWindow(json: string): ActiveWindow | null {
    const w: unknown = JSON.parse(json);
    if (!w || typeof w !== 'object') return null;
    const { class: cls, initialClass, title } = w as Record<string, unknown>;
    const app = typeof cls === 'string' && cls ? cls : typeof initialClass === 'string' ? initialClass : '';
    const t = typeof title === 'string' ? title : '';
    if (!app && !t) return null;
    return { appName: app || t, title: t };
}

/** `swaymsg -r -t get_tree`: the focused node, when it is a window (not a workspace or output). */
export function parseSwayFocused(json: string): ActiveWindow | null {
    type Node = { focused?: boolean; nodes?: Node[]; floating_nodes?: Node[]; app_id?: unknown; name?: unknown; window_properties?: { class?: unknown } };
    const find = (n: Node | null | undefined): Node | null => {
        if (!n || typeof n !== 'object') return null;
        if (n.focused === true) return n;
        for (const c of [...(Array.isArray(n.nodes) ? n.nodes : []), ...(Array.isArray(n.floating_nodes) ? n.floating_nodes : [])]) {
            const f = find(c);
            if (f) return f;
        }
        return null;
    };
    const n = find(JSON.parse(json));
    if (!n) return null;
    const app = typeof n.app_id === 'string' && n.app_id ? n.app_id : typeof n.window_properties?.class === 'string' ? n.window_properties.class : '';
    if (!app) return null;
    return { appName: app, title: typeof n.name === 'string' ? n.name : '' };
}

/** `niri msg --json focused-window`: `null` when nothing has focus. */
export function parseNiriFocusedWindow(json: string): ActiveWindow | null {
    const w: unknown = JSON.parse(json);
    if (!w || typeof w !== 'object') return null;
    const { app_id: appId, title } = w as Record<string, unknown>;
    const app = typeof appId === 'string' ? appId : '';
    const t = typeof title === 'string' ? title : '';
    if (!app && !t) return null;
    return { appName: app || t, title: t };
}

/** The focused window on Hyprland, Sway or niri; null when unknown or nothing has focus. */
export async function wlrootsActiveWindow(env: Record<string, string | undefined> = process.env): Promise<ActiveWindow | null> {
    const which = wlrootsCompositor(env);
    const [tool, args, parse] =
        which === 'hyprland'
            ? (['hyprctl', ['-j', 'activewindow'], parseHyprActiveWindow] as const)
            : which === 'sway'
              ? (['swaymsg', ['-r', '-t', 'get_tree'], parseSwayFocused] as const)
              : which === 'niri'
                ? (['niri', ['msg', '--json', 'focused-window'], parseNiriFocusedWindow] as const)
                : [null, null, null];
    if (!tool) return null;
    const out = await readTool(tool, [...args]);
    if (out === null) return null;
    try {
        return parse(out);
    } catch {
        return null;
    }
}

/**
 * A JPEG of the focused monitor through grim, its long edge at most
 * `maxLongEdge`. Null while that monitor is asleep (DPMS): grim would only
 * hang on it, and nobody is looking at it.
 */
export async function wlrootsScreenShot(opts: { maxLongEdge: number; quality: number }): Promise<Buffer | null> {
    const outputs = await compositorOutputs();
    const o = outputs?.find(x => x.focused) ?? outputs?.[0];
    if (o?.dpms === false) return null;
    const args = ['-t', 'jpeg', '-q', String(Math.round(Math.max(0.1, Math.min(1, opts.quality)) * 100))];
    if (o && o.width > 0 && o.height > 0) {
        const s = Math.min(2, opts.maxLongEdge / Math.max(o.width, o.height));
        args.push('-s', s.toFixed(3), '-o', o.name);
    }
    args.push('-');
    return run('grim', args, { buffer: true, timeoutMs: GRIM_TIMEOUT_MS });
}

/** The workspaces on the monitor showing `displayId` (the focused one when unknown), on Hyprland or Sway. */
export async function linuxWorkspaces(displayId?: number): Promise<ScreenWorkspace[] | null> {
    const hypr = !!process.env.HYPRLAND_INSTANCE_SIGNATURE;
    if (!hypr && !process.env.SWAYSOCK) return null;
    const outputs = await compositorOutputs();
    if (!outputs || outputs.length === 0) return null;
    const matched = matchOutputs(screen.getAllDisplays(), outputs);
    const output = (displayId !== undefined ? matched.get(displayId) : undefined) ?? outputs.find(o => o.focused) ?? outputs[0];
    try {
        if (hypr) {
            const [ws, mons, clients] = await Promise.all([
                readTool('hyprctl', ['-j', 'workspaces']),
                readTool('hyprctl', ['-j', 'monitors']),
                readTool('hyprctl', ['-j', 'clients']),
            ]);
            if (ws === null || mons === null) return null;
            return parseHyprWorkspaces(ws, mons, clients ?? '[]', output.name);
        }
        const [ws, tree] = await Promise.all([readTool('swaymsg', ['-r', '-t', 'get_workspaces']), readTool('swaymsg', ['-r', '-t', 'get_tree'])]);
        if (ws === null) return null;
        return parseSwayWorkspaces(ws, tree ?? '{}', output.name);
    } catch {
        return null;
    }
}

/** Show a workspace (an id from linuxWorkspaces). */
export async function switchLinuxWorkspace(id: string): Promise<void> {
    if (process.env.HYPRLAND_INSTANCE_SIGNATURE) {
        return switchHyprWorkspace(id, args => run('hyprctl', args, { buffer: true }).then(String));
    }
    if (process.env.SWAYSOCK) {
        await run('swaymsg', swayWorkspaceArgs(id));
        return;
    }
    throw new Error('This desktop has no workspaces to switch');
}

/**
 * The displays to offer, as Electron numbers them (the ids capture and input
 * use). Wayland has no "primary" display — Chromium just takes the first
 * output — so where the compositor says which monitor has focus, that one
 * leads (Discord report: a two-monitor Hyprland streamed the wrong one).
 */
export async function linuxDisplays(): Promise<ScreenDisplay[]> {
    const all = screen.getAllDisplays();
    const outputs = process.env.WAYLAND_DISPLAY ? await compositorOutputs() : null;
    const matched = outputs ? matchOutputs(all, outputs) : new Map<number, CompositorOutput>();
    const focused = all.find(d => matched.get(d.id)?.focused);
    const primaryId = (focused ?? screen.getPrimaryDisplay()).id;
    return all.map((d, i) => {
        const o = matched.get(d.id);
        const name = o ? (o.description ? `${o.name} · ${o.description}` : o.name) : d.label || `Display ${i + 1}`;
        // GTK3/mygo reports an integer scale factor (truncating fractional scales like
        // 1.5/1.6 on Hyprland/Omarchy to 1). Prefer the compositor's real scale.
        const scale = o?.scale && o.scale > 0 ? o.scale : d.scaleFactor || 1;
        const width = o && o.width > 0 ? o.width : d.bounds.width;
        const height = o && o.height > 0 ? o.height : d.bounds.height;
        return { id: d.id, name, width, height, scale, primary: d.id === primaryId };
    });
}

/**
 * This session's screen and input, or why there are none. A server started
 * outside the desktop (a service, ssh, tmux) first takes the user's
 * graphical session as its own (screen-linux-session.ts).
 */
export async function openLinuxScreen(opts: PortalOptions & { sessionProbe?: SessionProbe } = {}): Promise<LinuxScreen | { problem: string }> {
    await adoptLinuxSession(nativeHostSession(), opts.sessionProbe);
    if (process.env.WAYLAND_DISPLAY) {
        let pointer: VirtualPointer | null = null;
        try {
            pointer = await connectVirtualPointer();
        } catch {
            // Not wlroots: GNOME, KDE and the like hand out the screen through the portal.
        }
        if (pointer) return waylandScreen(pointer, cachedCheck(linuxSessionLocked));
        try {
            return withLockCheck(await openPortalScreen(opts), cachedCheck(linuxSessionLocked));
        } catch (e) {
            return { problem: e instanceof Error ? e.message : String(e) };
        }
    }
    if (!process.env.DISPLAY) return { problem: noSessionMessage() };
    const input = createLinuxInput();
    if (process.env.ALMA_HEADLESS === '1') {
        // The native app's sidecar: the shim's desktopCapturer makes no
        // pictures, so the app (in this X session) grabs the display
        // (desktop-native sl_x11screen.go), drawing the pointer only when asked.
        // Without the app (alma-server on its own, X: @shenggxhz) the server
        // grabs the display itself.
        if (!hasNativeHost() && !(await waitForNativeHost(NATIVE_HOST_GRACE_MS))) {
            const x = await openX11Screen();
            if (!('xwayland' in x)) return x;
            // DISPLAY is Xwayland (a Wayland desktop, the server started with
            // DISPLAY set): its root is black but for X apps, so the screen
            // comes from the compositor, through the portal, when this user's
            // Wayland session can be found.
            const wl = waylandBesideXwayland(process.env, opts.sessionProbe);
            if (!wl) return { problem: x.problem };
            for (const [k, v] of Object.entries(wl)) if (k === 'WAYLAND_DISPLAY' || !process.env[k]) process.env[k] = v;
            console.log(`[screen] DISPLAY=${process.env.DISPLAY} is Xwayland; using the Wayland session instead: WAYLAND_DISPLAY=${wl.WAYLAND_DISPLAY}`);
            return openLinuxScreen(opts);
        }
        return {
            shot: ({ maxWidth, quality, displayId, cursor }) => nativeScreenShot({ maxWidth, quality, displayId, cursor: cursor !== false }),
            input,
            displays: linuxDisplays,
            close: () => undefined,
            honorsCursor: true,
        };
    }
    return { shot: shotLinuxDisplay, input, displays: linuxDisplays, close: () => undefined };
}

/** A place on the X screen, in the shape the input side takes from Electron's screen. */
type Place = { d: { bounds: { x: number; y: number; width: number; height: number }; scaleFactor: number } };

/** The monitors as the phone's picker lists them; the whole root when RandR can't say. */
export function x11Displays(monitors: XMonitor[], root: { width: number; height: number }): Array<ScreenDisplay & { x: number; y: number }> {
    const list = monitors.filter(m => m.width > 0 && m.height > 0);
    if (list.length === 0) return [{ id: 0, name: 'Display 1', x: 0, y: 0, width: root.width, height: root.height, scale: 1, primary: true }];
    const primary = Math.max(
        0,
        list.findIndex(m => m.primary)
    );
    return list.map((m, i) => ({
        id: i,
        name: m.name || `Display ${i + 1}`,
        x: m.x,
        y: m.y,
        width: m.width,
        height: m.height,
        scale: 1,
        primary: i === primary,
    }));
}

/**
 * The headless server's own grab of the X display, for when no native app
 * runs there: a small X11 client (x11-grab.ts) for the pictures, which never
 * carry the pointer, and xdotool for input, placed by the X server's own
 * monitors (the shim's displays come from the app).
 */
export async function openX11Screen(
    open: () => Promise<X11Grabber> = openX11Grabber,
    isLocked: () => Promise<boolean> = cachedCheck(linuxSessionLocked),
    now = Date.now
): Promise<LinuxScreen | { problem: string; xwayland?: true }> {
    let x: X11Grabber;
    const shown = process.env.DISPLAY ?? '';
    try {
        x = await open();
    } catch (e) {
        const problem = `Can't capture the X display ${shown}: ${e instanceof Error ? e.message : String(e)}`;
        console.warn(`[screen] ${problem}`);
        return { problem };
    }
    console.log(`[screen] grabbing X display ${shown} directly: ${x.describe()}`);
    if (x.xwayland) {
        x.close();
        const problem = xwaylandMessage(shown);
        console.warn(`[screen] ${problem}`);
        return { problem, xwayland: true };
    }
    let current = x;
    let opening: Promise<X11Grabber> | null = null;
    let shut = false;
    // A dropped connection (the X server restarted, a new login) is opened again on the next shot.
    const grabber = async (): Promise<X11Grabber> => {
        if (!current.closed || shut) return current;
        opening ??= open()
            .then(g => (shut ? (g.close(), g) : (current = g)))
            .finally(() => (opening = null));
        return opening;
    };
    let list = x11Displays(await x.monitors().catch(() => []), x);
    // The root's size the list was made for: when a grab finds it changed
    // (a monitor or resolution changed), the monitors are read again.
    let listedFor = { width: x.width, height: x.height };
    const refresh = async () => {
        const g = await grabber();
        const size = { width: g.width, height: g.height };
        list = x11Displays(await g.monitors().catch(() => []), g);
        listedFor = size;
        return list;
    };
    const pick = (displayId?: number) => (displayId !== undefined ? list.find(d => d.id === displayId) : undefined) ?? list.find(d => d.primary) ?? list[0];
    const place = (displayId?: number): Place => {
        const d = pick(displayId);
        return { d: { bounds: { x: d.x, y: d.y, width: d.width, height: d.height }, scaleFactor: 1 } };
    };
    let wokeAt = -Infinity;
    const wake = () => {
        void xdotool(['key', 'shift']).catch(() => undefined);
    };
    const base: PortalScreen = {
        shot: async ({ maxWidth, quality, displayId }) => {
            const g = await grabber();
            const d = pick(displayId);
            const { black, ...frame } = await g.shot({ maxWidth, quality, rect: { x: d.x, y: d.y, width: d.width, height: d.height } });
            if (g.width !== listedFor.width || g.height !== listedFor.height) await refresh().catch(() => undefined);
            // Never a black picture the phone would show as if it were the
            // screen: the display is woken (it may be blanked) and the phone
            // told why, until a lit picture comes.
            if (black) {
                if (now() - wokeAt >= LOCK_WAKE_MS) {
                    wokeAt = now();
                    wake();
                }
                throw Object.assign(new Error(x11BlackMessage(shown)), { code: 'black' });
            }
            return frame;
        },
        input: createLinuxInput(place),
        displays: async () => (await refresh()).map(({ x: _x, y: _y, ...d }) => d),
        close: () => {
            shut = true;
            current.close();
        },
        // A Shift tap wakes the display and brings up the password field, typing nothing.
        wake,
    };
    return { ...withLockCheck(base, isLocked), honorsCursor: true };
}

/** Why an Xwayland DISPLAY can't be shown (and no Wayland session was found to use instead). */
export function xwaylandMessage(display: string): string {
    return (
        `The X display ${display} is Xwayland, which holds only X apps on a black background, not the Wayland desktop. ` +
        'Start alma-server from inside the desktop session (with WAYLAND_DISPLAY set) so it can share the screen through the desktop, or sign in with an Xorg session'
    );
}

/** What the phone is told while the X display gives only black. */
export function x11BlackMessage(display: string): string {
    return (
        `The X display ${display} gives only a black picture. Alma pressed Shift in case the screen is blanked; ` +
        'if it stays black, the desktop is drawn where X screen capture can\'t read it: sign in with a Wayland session and start alma-server from inside it to share the screen through the desktop'
    );
}

/** What the phone is told while the session sits behind its lock screen. */
export const LINUX_LOCKED_MESSAGE = "This computer is showing its lock screen, which can't be shown here. Type the password and press Return to unlock it";

function hasLockToken(v: unknown): boolean {
    if (typeof v === 'string') {
        return v
            .split(/[^A-Za-z0-9_]+/)
            .some(tok => tok.toUpperCase() === 'LOCK');
    }
    if (Array.isArray(v)) {
        return v.some(hasLockToken);
    }
    return false;
}

/**
 * Whether any enabled monitor in `hyprctl -j monitors` has `solitaryBlockedBy`
 * containing `LOCK` (set by Hyprland for ext-session-lock lockers such as
 * Omarchy's quickshell omarchy.lock; Discord: Alex).
 */
export function hyprMonitorsLocked(json: string): boolean {
    let parsed: unknown;
    try {
        parsed = JSON.parse(json);
    } catch {
        return false;
    }
    if (!Array.isArray(parsed)) return false;
    return parsed.some(m => {
        if (!m || typeof m !== 'object') return false;
        const rec = m as Record<string, unknown>;
        if (rec.disabled) return false;
        return hasLockToken(rec.solitaryBlockedBy);
    });
}

/**
 * Probes Hyprland / Omarchy ext-session-lock lockers that do not update
 * logind's LockedHint (mirrors linuxscreen.Tools.compositorLocked).
 */
export async function compositorSessionLocked(
    env: Record<string, string | undefined> = process.env,
    read: (tool: string, args: string[]) => Promise<string | null> = readTool,
    dirExists?: (p: string) => boolean
): Promise<boolean> {
    if (env.HYPRLAND_INSTANCE_SIGNATURE) {
        const out = await read('hyprctl', ['-j', 'monitors']);
        if (out !== null && hyprMonitorsLocked(out)) return true;
    }
    if (detectLinuxDesktop(env, dirExists) === 'omarchy') {
        const out = await read('omarchy-shell', ['lock', 'isLocked']);
        if (out !== null) {
            const v = out.trim().toLowerCase();
            if (v === 'true') return true;
            if (v === 'false') return false;
        }
        const ok = await read('omarchy-hyprland-session-locked', []);
        if (ok !== null) return true;
    }
    return false;
}

/**
 * Whether this session is behind its lock screen. A screencast shows black
 * or nothing new behind it while the display sleeps (Discord: tangcuyu).
 * Checks logind's LockedHint, then Hyprland / Omarchy ext-session-lock probes
 * (Discord: Alex); where logind can't say, falls back to native lock events.
 */
export async function linuxSessionLocked(
    hint: () => Promise<string> = () => run('loginctl', ['show-session', 'auto', '-p', 'LockedHint', '--value'], { buffer: true, timeoutMs: 2_000 }).then(b => b.toString()),
    events: () => boolean = () => powerMonitor.getSystemIdleState(0) === 'locked',
    compositor: () => Promise<boolean> = compositorSessionLocked
): Promise<boolean> {
    const said = await hint().then(
        s => s.trim(),
        () => ''
    );
    if (said === 'yes') return true;
    if (said === 'no') return compositor();
    if (events()) return true;
    return compositor();
}

/** `check` at most once per `ms`: a shot is taken several times a second. */
/** Locks this session again (GNOME, KDE, and hypridle/swayidle with a lock_cmd all answer logind's Lock). */
export async function lockLinuxSession(lock: () => Promise<unknown> = () => run('loginctl', ['lock-session'], { timeoutMs: 3_000 })): Promise<void> {
    await lock();
}

export function cachedCheck(check: () => Promise<boolean>, ms = 1_000, now = Date.now): () => Promise<boolean> {
    let at = -Infinity;
    let last: Promise<boolean> = Promise.resolve(false);
    return () => {
        if (now() - at >= ms) {
            at = now();
            last = check().catch(() => false);
        }
        return last;
    };
}

/** How often a locked session is nudged awake while the phone watches it. */
export const LOCK_WAKE_MS = 15_000;

/**
 * Whether a picture is (nearly) all black: what a screencast sends while the
 * display sleeps or the compositor hides what is behind its lock screen.
 */
export function isBlackFrame(f: IabFrame, decode: (jpeg: Buffer) => { width: number; height: number; bitmap: Buffer } = decodeJpeg): boolean {
    let img: { width: number; height: number; bitmap: Buffer };
    try {
        img = decode(Buffer.from(f.data, 'base64'));
    } catch {
        return false;
    }
    const px = img.width * img.height;
    if (px <= 0 || img.bitmap.length < px * 4) return false;
    const step = Math.max(1, Math.floor(px / 4096));
    let seen = 0;
    let lit = 0;
    for (let i = 0; i < px; i += step) {
        const o = i * 4;
        seen++;
        if (Math.max(img.bitmap[o], img.bitmap[o + 1], img.bitmap[o + 2]) > 24) lit++;
    }
    return lit <= seen * 0.005;
}

function decodeJpeg(jpeg: Buffer) {
    const img = nativeImage.createFromBuffer(jpeg);
    const { width, height } = img.getSize();
    return { width, height, bitmap: img.toBitmap() };
}

/**
 * While the session is locked: wakes the display (a Shift tap, which types
 * nothing and brings up the password field), and shows the lock screen where
 * the screencast carries it, as KDE's does while the display is on. Only when
 * no new picture comes, or it is black, do shots fail with code 'locked', so
 * the phone says to type the password blind instead of showing black or the
 * desktop from before the lock (Discord: tangcuyu). The picture comes back by
 * itself once it is unlocked.
 */
export function withLockCheck(s: PortalScreen, isLocked: () => Promise<boolean>, now = Date.now): PortalScreen {
    let before: IabFrame | null = null;
    let wokeAt = -Infinity;
    const black = new WeakMap<IabFrame, boolean>();
    const locked = () => Object.assign(new Error(LINUX_LOCKED_MESSAGE), { code: 'locked' });
    return {
        ...s,
        async shot(args) {
            if (!(await isLocked())) {
                wokeAt = -Infinity;
                before = await s.shot(args);
                return before;
            }
            if (s.wake && now() - wokeAt >= LOCK_WAKE_MS) {
                wokeAt = now();
                s.wake();
            }
            let f: IabFrame;
            try {
                f = await s.shot(args);
            } catch {
                throw locked();
            }
            // The same picture as before the lock: nothing new came since.
            if (f === before) throw locked();
            let dark = black.get(f);
            if (dark === undefined) {
                dark = isBlackFrame(f);
                black.set(f, dark);
            }
            if (dark) throw locked();
            return f;
        },
    };
}

function display(displayId?: number) {
    const all = screen.getAllDisplays();
    const d = (displayId !== undefined ? all.find(x => x.id === displayId) : undefined) ?? screen.getPrimaryDisplay();
    return { d, index: Math.max(0, all.indexOf(d)) };
}

export async function shotLinuxDisplay(args: { maxWidth: number; quality: number; displayId?: number }): Promise<IabFrame> {
    const { d, index } = display(args.displayId);
    const scale = d.scaleFactor || 1;
    const width = Math.min(args.maxWidth, Math.round(d.bounds.width * scale));
    const height = Math.round((width * d.bounds.height) / d.bounds.width);
    const sources = await desktopCapturer.getSources({ types: ['screen'], thumbnailSize: { width, height } });
    const source = sources.find(s => s.display_id === String(d.id)) ?? sources[index] ?? sources[0];
    if (!source || source.thumbnail.isEmpty()) throw new Error('No screen to capture');
    const size = source.thumbnail.getSize();
    const data = source.thumbnail.toJPEG(Math.round(args.quality * 100)).toString('base64');
    return { data, width: size.width, height: size.height };
}

const KEYSYMS: Record<string, string> = {
    return: 'Return',
    enter: 'Return',
    tab: 'Tab',
    delete: 'BackSpace',
    backspace: 'BackSpace',
    forwarddelete: 'Delete',
    escape: 'Escape',
    esc: 'Escape',
    left: 'Left',
    right: 'Right',
    up: 'Up',
    down: 'Down',
    home: 'Home',
    end: 'End',
    pageup: 'Page_Up',
    pagedown: 'Page_Down',
    space: 'space',
    '-': 'minus',
    '=': 'equal',
    '[': 'bracketleft',
    ']': 'bracketright',
    '\\': 'backslash',
    ';': 'semicolon',
    "'": 'apostrophe',
    ',': 'comma',
    '.': 'period',
    '/': 'slash',
    '`': 'grave',
};

/**
 * The helper's combo ("cmd+shift+left") as an xdotool key ("ctrl+shift+Left").
 * The phone and a Mac speak in ⌘ shortcuts, so ⌘ means what it does there:
 * ctrl for ⌘C/⌘V/⌘Z, alt for ⌘Tab, super for ⌘Space.
 */
export function xdotoolKey(combo: string): string | null {
    const parts = combo.split('+').map(p => p.trim().toLowerCase());
    const last = parts.pop();
    if (!last) return null;
    const key = KEYSYMS[last] ?? (/^f([1-9]|1[0-9]|2[0-4])$/.test(last) ? last.toUpperCase() : /^[a-z0-9]$/.test(last) ? last : null);
    if (!key) return null;
    const mods = new Set<string>();
    for (const m of parts) {
        if (m === 'cmd' || m === 'command' || m === 'meta') mods.add(key === 'Tab' ? 'alt' : key === 'space' ? 'super' : 'ctrl');
        else if (m === 'ctrl' || m === 'control') mods.add('ctrl');
        else if (m === 'super' || m === 'win' || m === 'logo') mods.add('super');
        else if (m === 'opt' || m === 'option' || m === 'alt') mods.add('alt');
        else if (m === 'shift') mods.add('shift');
        else return null;
    }
    return [...mods, key].join('+');
}

function run(tool: string, args: string[], opts: { buffer?: boolean; timeoutMs?: number } = {}): Promise<Buffer> {
    const timeout = opts.timeoutMs ?? 5_000;
    return new Promise((resolve, reject) => {
        execFile(tool, args, { timeout, encoding: 'buffer', maxBuffer: 64 * 1024 * 1024 }, (err, stdout) => {
            if (!err) return resolve(opts.buffer ? stdout : Buffer.alloc(0));
            if ((err as NodeJS.ErrnoException).code === 'ENOENT') {
                return reject(new Error(`Install ${tool} on this computer to stream and control it (e.g. sudo apt install ${tool})`));
            }
            if (err.killed) return reject(new Error(`${tool} gave no picture within ${timeout / 1000}s`));
            reject(err);
        });
    });
}

const xdotool = (args: string[]) => run('xdotool', args).then(() => undefined);

export function createLinuxInput(place: (displayId?: number) => Place = display) {
    let wheelX = 0;
    let wheelY = 0;
    const at = (fx: number, fy: number, displayId?: number) => {
        const { d } = place(displayId);
        const scale = d.scaleFactor || 1;
        return [String(Math.round((d.bounds.x + fx * d.bounds.width) * scale)), String(Math.round((d.bounds.y + fy * d.bounds.height) * scale))];
    };
    const button = (b?: string) => (b === 'right' ? '3' : b === 'middle' ? '2' : '1');

    return async (args: RemoteInputArgs): Promise<void> => {
        switch (args.kind) {
            case 'pointer': {
                // One command keeps the move before the button. Older xdotool --sync stalls on a tap in place.
                const move = ['mousemove', ...at(args.x, args.y, args.display_id)];
                switch (args.action) {
                    case 'move':
                        return xdotool(move);
                    case 'down':
                        return xdotool([...move, 'mousedown', button(args.button)]);
                    case 'up':
                        return xdotool([...move, 'mouseup', button(args.button)]);
                    case 'click':
                        return xdotool([...move, 'click', button(args.button)]);
                    case 'double':
                        return xdotool([...move, 'click', '--repeat', '2', '--delay', '30', '1']);
                    case 'right':
                        return xdotool([...move, 'click', '3']);
                    case 'middle':
                        return xdotool([...move, 'click', '2']);
                }
                return;
            }
            case 'scroll': {
                // Natural direction, like the helper: positive dy shows what is above.
                wheelY += args.dy;
                wheelX += args.dx;
                const ny = Math.trunc(wheelY / WHEEL_STEP_PX);
                const nx = Math.trunc(wheelX / WHEEL_STEP_PX);
                wheelY -= ny * WHEEL_STEP_PX;
                wheelX -= nx * WHEEL_STEP_PX;
                if (!ny && !nx) return;
                const cmd = ['mousemove', ...at(args.x, args.y, args.display_id)];
                if (ny) cmd.push('click', '--repeat', String(Math.abs(ny)), '--delay', '0', ny > 0 ? '4' : '5');
                if (nx) cmd.push('click', '--repeat', String(Math.abs(nx)), '--delay', '0', nx > 0 ? '6' : '7');
                return xdotool(cmd);
            }
            case 'key': {
                const key = xdotoolKey(args.key);
                if (!key) throw new Error(`Unknown key: ${args.key}`);
                return xdotool(['key', '--clearmodifiers', key]);
            }
            case 'text':
                return xdotool(['type', '--clearmodifiers', '--delay', '0', '--', args.text]);
        }
    };
}

/** Width and height from a JPEG's start-of-frame. */
export function jpegSize(buf: Buffer): { width: number; height: number } | null {
    let i = 2;
    while (i + 9 < buf.length && buf[i] === 0xff) {
        const marker = buf[i + 1];
        if (marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc) {
            return { height: buf.readUInt16BE(i + 5), width: buf.readUInt16BE(i + 7) };
        }
        i += 2 + buf.readUInt16BE(i + 2);
    }
    return null;
}

/** The helper's combo as wtype arguments: ["-M", "ctrl", "-k", "Left", "-m", "ctrl"]. */
export function wtypeKey(combo: string): string[] | null {
    const key = xdotoolKey(combo);
    if (!key) return null;
    const parts = key.split('+');
    const name = parts.pop() as string;
    const mods = parts.map(m => (m === 'super' ? 'logo' : m));
    return [...mods.flatMap(m => ['-M', m]), '-k', name, ...mods.flatMap(m => ['-m', m])];
}

/**
 * Build `grim` argv for a Wayland monitor shot.
 *
 * Uses the compositor's real (possibly fractional) scale rather than GTK3's
 * integer `scaleFactor`, and targets `-o <output>` directly when matched:
 * omitting `-s` at native integer scale avoids unnecessary pixman resampling,
 * and passing `-s <nativeScale>` at native fractional scale captures physical
 * pixels without older grim versions upscaling to ceil(scale).
 */
export function waylandGrimArgs(opts: {
    bounds: Rect;
    nativeScale: number;
    maxWidth: number;
    quality: number;
    outputName?: string;
}): { args: string[]; scale: number } {
    const native = Number.isFinite(opts.nativeScale) && opts.nativeScale > 0 ? opts.nativeScale : 1;
    const width = Math.max(1, opts.bounds.width);
    const scale = Math.max(0.05, Math.min(native, opts.maxWidth / width));
    const q = String(Math.round(Math.max(0.1, Math.min(1, opts.quality)) * 100));
    const atNative = scale >= native - 0.005;
    if (opts.outputName) {
        const args = ['-t', 'jpeg', '-q', q];
        if (!atNative) {
            args.push('-s', scale.toFixed(3));
        } else if (Math.abs(native - Math.round(native)) > 0.001) {
            args.push('-s', native.toFixed(4));
        }
        args.push('-o', opts.outputName, '-');
        return { args, scale: atNative ? native : scale };
    }
    const args = [
        '-t',
        'jpeg',
        '-q',
        q,
        '-s',
        scale.toFixed(3),
        '-g',
        `${opts.bounds.x},${opts.bounds.y} ${opts.bounds.width}x${opts.bounds.height}`,
        '-',
    ];
    return { args, scale };
}

function waylandScreen(first: VirtualPointer, isLocked?: () => Promise<boolean>): LinuxScreen {
    let pointer: VirtualPointer | null = first;
    let cachedOutputs: CompositorOutput[] | null = null;
    let cachedOutputsAt = -Infinity;
    const readOutputs = async (force = false): Promise<CompositorOutput[] | null> => {
        const now = Date.now();
        if (!force && now - cachedOutputsAt < 2_000 && cachedOutputs !== null) {
            return cachedOutputs;
        }
        const next = await compositorOutputs();
        if (next) {
            cachedOutputs = next;
            cachedOutputsAt = now;
        }
        return next;
    };
    const ensure = async () => {
        if (!pointer || pointer.closed) pointer = await connectVirtualPointer();
        return pointer;
    };
    // The virtual pointer's absolute motion spans the whole output layout.
    const layout = () => {
        const all = screen.getAllDisplays().map(d => d.bounds);
        const x = Math.min(...all.map(b => b.x));
        const y = Math.min(...all.map(b => b.y));
        return { x, y, width: Math.max(...all.map(b => b.x + b.width)) - x, height: Math.max(...all.map(b => b.y + b.height)) - y };
    };
    const moveTo = async (fx: number, fy: number, displayId?: number) => {
        const p = await ensure();
        const { d } = display(displayId);
        const l = layout();
        p.move(d.bounds.x - l.x + fx * d.bounds.width, d.bounds.y - l.y + fy * d.bounds.height, l.width, l.height);
        return p;
    };
    const ensureAwake = createDisplayWaker({
        outputs: () => readOutputs(true),
        wake: wakeOutputs,
        nudge: async () => {
            // A one-pixel jiggle that ends where the cursor was: activity to the
            // idle daemon, nothing on screen.
            const at = await cursorPosition();
            if (!at) return;
            const p = await ensure();
            const l = layout();
            const x = at.x - l.x;
            const y = at.y - l.y;
            p.move(x > 0 ? x - 1 : x + 1, y, l.width, l.height);
            p.move(x, y, l.width, l.height);
        },
        wait: ms => new Promise(r => setTimeout(r, ms)),
        now: Date.now,
    });
    const grim = (args: string[]) =>
        // A frame normally takes well under a second; a hung screencopy shouldn't hold the stream for long.
        run('grim', args, {
            buffer: true,
            timeoutMs: GRIM_TIMEOUT_MS,
        });

    return {
        async shot({ maxWidth, quality, displayId }) {
            if (isLocked && (await isLocked())) {
                throw Object.assign(new Error(LINUX_LOCKED_MESSAGE), { code: 'locked' });
            }
            const { d } = display(displayId);
            const outputs = await readOutputs();
            const matched = outputs ? matchOutputs(screen.getAllDisplays(), outputs).get(d.id) : undefined;
            const b: Rect =
                matched && matched.width > 0 && matched.height > 0
                    ? { x: matched.x, y: matched.y, width: matched.width, height: matched.height }
                    : d.bounds;
            const nativeScale = matched?.scale && matched.scale > 0 ? matched.scale : d.scaleFactor || 1;
            const { args, scale } = waylandGrimArgs({
                bounds: b,
                nativeScale,
                maxWidth,
                quality,
                outputName: process.env.ALMA_NO_LINUX_SHARP_CAPTURE === '1' ? undefined : matched?.name,
            });
            await ensureAwake(b);
            let jpeg: Buffer;
            try {
                jpeg = await grim(args);
            } catch (e) {
                // The monitors may have gone to sleep since the last check: wake them and try once more.
                if (!(await ensureAwake(b, true))) throw e;
                jpeg = await grim(args);
            }
            const size = jpegSize(jpeg) ?? { width: Math.round(b.width * scale), height: Math.round(b.height * scale) };
            return { data: jpeg.toString('base64'), ...size };
        },
        displays: linuxDisplays,
        workspaces: linuxWorkspaces,
        switchWorkspace: switchLinuxWorkspace,
        // grim leaves the pointer out of every shot (it draws it only with
        // -c): in mouse mode the phone draws its own, or there was none.
        honorsCursor: true,
        async input(args) {
            switch (args.kind) {
                case 'pointer': {
                    const p = await moveTo(args.x, args.y, args.display_id);
                    // Paced like a hand (screen-click.ts), as the portal's input is.
                    return playPointer(args.action, buttonCode(args.button), {
                        move: () => undefined,
                        button: (c, pressed) => p.button(c, pressed),
                        wait: ms => new Promise(r => setTimeout(r, ms)),
                    });
                }
                case 'scroll': {
                    const p = await moveTo(args.x, args.y, args.display_id);
                    // Natural direction in, wheel direction out: positive dy shows what is above.
                    return p.scroll(-args.dx, -args.dy);
                }
                case 'key': {
                    const keys = wtypeKey(args.key);
                    if (!keys) throw new Error(`Unknown key: ${args.key}`);
                    await run('wtype', keys);
                    return;
                }
                case 'text': {
                    // wtype types characters; line breaks go as Return presses.
                    const lines = args.text.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n');
                    for (const [i, line] of lines.entries()) {
                        if (i) await run('wtype', ['-k', 'Return']);
                        if (line) await run('wtype', ['--', line]);
                    }
                    return;
                }
            }
        },
        close() {
            pointer?.close();
            pointer = null;
        },
    };
}
