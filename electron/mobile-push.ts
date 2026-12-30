// Mobile push — the desktop side of "the phone buzzes when a reply lands".
//
// The phone registers its APNs device token with this desktop over the
// normal API (POST /api/mobile/push-devices). When a turn finishes, or an
// agent raises a question, and nobody is sitting at this Mac looking at
// that conversation, the desktop asks the relay to deliver a push:
//
//   desktop --{t:'push', notifications}--> relay --HTTP/2--> APNs --> phone
//
// The relay holds the APNs signing key (a per-team secret that must never
// ship inside the desktop app); this file only decides *whether* and *what*
// to send, and forgets tokens APNs reports as dead. Delivery through the
// relay is best effort: a desktop that is not paired through a relay simply
// has no way to reach a phone that is asleep, and says so in its status.
//
// Android phones register an FCM registration token instead (platform
// 'android'). Their notifications ride the same frame, marked
// `platform: 'android'`, with a payload already shaped for FCM HTTP v1: a
// flat string map under `data` (data-only, so the app draws the notification
// itself, with the same buttons as on iOS). The relay sends
// those to FCM with its service-account key instead of to APNs.

import { createHash } from 'crypto';
import type { Express, Request } from 'express';
import { isWholeNoOutputSentinel } from '../shared/lib/noOutputReply';
import { DEFAULT_PUSH_PREFS, digestTitle, parsePushPrefs, type MobilePushPrefs } from './mobile-push-prefs';

export type MobilePushEnvironment = 'production' | 'development';
export type MobilePushPlatform = 'ios' | 'android';

/** Alma's notification sound: its file in the iOS app bundle (Resources). */
export const MOBILE_PUSH_SOUND = 'alma-chime.wav';

export interface MobilePushDevice {
    /** APNs device token (lowercase hex) or FCM registration token. Primary key. */
    token: string;
    platform: MobilePushPlatform;
    /** Which APNs host the relay must use for this token. */
    environment: MobilePushEnvironment;
    /**
     * The phone's own stable id for this pairing (kept in its Keychain, so it
     * survives a reinstall that hands out a new APNs token). Null for rows
     * written by app builds that predate it.
     */
    deviceId: string | null;
    deviceName: string | null;
    appVersion: string | null;
    createdAt: string;
    updatedAt: string;
    /** What the phone asked to be told (mobile-push-prefs.ts); null/absent: everything, at once. */
    notify?: MobilePushPrefs | null;
}

export interface MobilePushStore {
    listMobilePushDevices(): MobilePushDevice[];
    upsertMobilePushDevice(device: MobilePushDevice): void;
    deleteMobilePushDevice(token: string): void;
    /** Revocation keys: `device:<deviceId>` or `token:<apns token>`. */
    listRevokedMobileDevices(): string[];
    addRevokedMobileDevice(key: string, deviceName: string | null): void;
    /**
     * Runs fn in one IMMEDIATE SQLite transaction. The Go server writes
     * mobile_push_devices too (go-bridge(mobile-push)), so a read-then-write
     * here must not interleave with its register.
     */
    mobilePushTransaction?<T>(fn: () => T): T;
}

/** Thrown by registerDevice for a phone this desktop removed. */
export class MobileDeviceRevokedError extends Error {
    constructor() {
        super('device_revoked');
        this.name = 'MobileDeviceRevokedError';
    }
}

/** One row of Settings → Remote Access → paired phones. */
export interface PairedPhoneRow {
    /** Opaque handle for DELETE; never the APNs token or the phone's id itself. */
    id: string;
    name: string | null;
    appVersion: string | null;
    platform: MobilePushPlatform;
    lastSeenAt: number | null;
    /**
     * True when removing the row also cuts the phone off: it sends its id
     * with every request, so the desktop can refuse them. Old app builds do
     * not, and removing them only stops notifications.
     */
    revocable: boolean;
}

/** One notification as the relay forwards it to APNs. */
export interface MobilePushNotification {
    token: string;
    environment: MobilePushEnvironment;
    /** Absent for APNs; 'android' sends `payload` ({data}) through FCM. */
    platform?: 'android';
    /** Same id for updates of the same thing: APNs keeps only the newest. */
    collapseId?: string;
    /** APNs push type; `alert` when absent. A Live Activity takes `liveactivity`. */
    pushType?: 'alert' | 'liveactivity';
    /** APNs priority; 10 when absent. */
    priority?: 5 | 10;
    payload: Record<string, unknown>;
}

export interface MobilePushFrame {
    t: 'push';
    id: string;
    notifications: MobilePushNotification[];
}

export interface MobilePushResult {
    token: string;
    /** HTTP status APNs/FCM answered with (0 when the relay could not reach it). */
    status: number;
    reason?: string;
}

export interface MobilePushResultFrame {
    t: 'pushed';
    id: string;
    /** True when the relay has no APNs key configured; nothing was sent. */
    unsupported?: boolean;
    results?: MobilePushResult[];
}

export interface MobilePushTransport {
    /** Hand the frame to the relay. False when there is no live relay socket. */
    send(frame: MobilePushFrame): boolean;
    /**
     * Names this Mac to a phone paired with several: a short hash of the
     * relay connect code, which the phone hashes the same way. Tapping a
     * notification from a Mac the phone is not showing switches to it.
     */
    pairingKey?(): string | null;
    /**
     * Drops a push before any phone is told (absent: none muted): a Lead
     * child's, when Settings → Notifications mutes them (lead/notifyMute.ts).
     */
    mute?(content: MobilePushContent): boolean;
}

export interface MobilePushContent {
    threadId: string;
    title: string;
    body: string;
    kind: 'reply' | 'question' | 'agent' | 'legion';
    /** Extra keys the phone reads when the notification is tapped. */
    data?: Record<string, string>;
    /** A notification category the phone registered: its action buttons. */
    category?: string;
    /** Waits on the user (a question, a blocked agent); derived from the rest when absent (isUrgentPush). */
    urgent?: boolean;
    /**
     * A herdr-core terminal as one key across computers (core-ids.ts):
     * every Mac of an hc mesh sees it, so its pushes share one collapse id
     * and a phone paired with its own computer is told by that one only.
     */
    mesh?: { core: string; key: string; own: boolean };
}

/**
 * Whether a push waits on the user: a question card, an agent stopped on
 * them (not one that finished), a Legion ask or brief. These go out at
 * once whatever the phone's frequency, and are all "Only when needed" keeps.
 */
export function isUrgentPush(content: MobilePushContent): boolean {
    if (content.urgent !== undefined) return content.urgent;
    switch (content.kind) {
        case 'question':
            return true;
        case 'agent':
            return content.category !== 'herdr.done';
        case 'legion':
            return !!(content.data?.legionAsk || content.data?.legionBrief);
        default:
            return false;
    }
}

/** What one phone gets for a push: nothing, or it, loud or quiet. */
export function pushRoute(prefs: MobilePushPrefs, content: MobilePushContent): 'drop' | 'send' | 'quiet' {
    if (prefs.level === 'off') return 'drop';
    if (prefs.level === 'needs' && !isUrgentPush(content)) return 'drop';
    // Its own computer pushes it to this phone too.
    if (content.mesh && !content.mesh.own && prefs.mirrors.includes(content.mesh.core)) return 'drop';
    return prefs.sound ? 'send' : 'quiet';
}

/** A mesh terminal's collapse id: the same on every computer of the mesh. */
export function meshCollapseId(key: string): string {
    return 'agent:m:' + createHash('sha256').update(key).digest('hex').slice(0, 16);
}

/**
 * A reply's collapse id: scoped to the message so distinct replies in one
 * thread (e.g. concurrent main-thread reminders) do not overwrite each other
 * in APNs, while retries of the same message still coalesce. Stays within
 * APNs's 64-byte limit.
 */
export function replyCollapseId(threadId: string, messageId: string): string {
    const raw = `reply:${threadId}:${messageId}`;
    if (Buffer.byteLength(raw, 'utf8') <= 64) return raw;
    return 'reply:h:' + createHash('sha256').update(`${threadId}\x00${messageId}`).digest('hex').slice(0, 16);
}

/** The summary of what a phone's window held, newest last. */
export function digestContent(held: MobilePushContent[], lang: MobilePushPrefs['lang']): MobilePushContent {
    const latest = held[held.length - 1];
    const titles = [...new Set(held.map(h => clamp(h.title, TITLE_MAX) || 'Alma').reverse())];
    return {
        threadId: latest.threadId,
        title: digestTitle(held.length, lang),
        body: titles.join(' · '),
        kind: latest.kind,
        data: { ...(latest.data ?? {}), digest: String(held.length) },
    };
}

interface DigestState {
    /** When this phone was last sent something that wasn't urgent. */
    last: number;
    held: MobilePushContent[];
    timer: ReturnType<typeof setTimeout> | null;
}

/** APNs reasons that mean "this token will never work again". */
const DEAD_TOKEN_REASONS = new Set(['BadDeviceToken', 'Unregistered', 'DeviceTokenNotForTopic']);
/** FCM v1 error statuses that mean the same (404 UNREGISTERED is the usual one). */
const DEAD_FCM_REASONS = new Set(['UNREGISTERED', 'SENDER_ID_MISMATCH']);

const TITLE_MAX = 80;
const BODY_MAX = 180;
/** APNs rejects payloads over 4 KiB; ours are tiny, this is a safety net. */
const PAYLOAD_MAX_BYTES = 3_500;

export function isValidDeviceToken(token: unknown): token is string {
    return typeof token === 'string' && /^[0-9a-f]{64,200}$/.test(token);
}

/** An FCM registration token: opaque, case-sensitive, ~150-200 chars of [A-Za-z0-9_:-]. */
export function isValidFcmToken(token: unknown): token is string {
    return typeof token === 'string' && /^[A-Za-z0-9_:-]{100,4096}$/.test(token);
}

/** Either kind of token, normalised the way it is stored (APNs hex lowercased). */
function normaliseToken(token: unknown): string | null {
    if (typeof token !== 'string') return null;
    if (isValidDeviceToken(token.toLowerCase())) return token.toLowerCase();
    if (isValidFcmToken(token)) return token;
    return null;
}

/** The phone's pairing id (a UUID in practice). */
export function isValidDeviceId(id: unknown): id is string {
    return typeof id === 'string' && /^[A-Za-z0-9-]{8,64}$/.test(id);
}

/** The header every request from a current iOS build carries. */
export const MOBILE_DEVICE_HEADER = 'x-alma-device';

function rowId(device: MobilePushDevice): string {
    const key = device.deviceId ? `d:${device.deviceId}` : `t:${device.token}`;
    return createHash('sha256').update(key).digest('hex').slice(0, 16);
}

function timeOf(device: MobilePushDevice): number {
    return Date.parse(device.updatedAt) || 0;
}

/**
 * The same phone can hold several rows: every reinstall, restore or switch
 * between a debug and a TestFlight build hands it a new APNs token, and
 * rows are keyed by token. Rows that carry a device id merge by it; legacy
 * rows (no id) merge by name with each other. The newest row of each group
 * survives; the rest are returned for deletion.
 */
export function findDuplicateDevices(devices: MobilePushDevice[]): MobilePushDevice[] {
    const groups = new Map<string, MobilePushDevice[]>();
    for (const d of devices) {
        const key = d.deviceId ? `id:${d.deviceId}` : d.deviceName ? `name:${d.platform}:${d.deviceName}` : `token:${d.token}`;
        const list = groups.get(key);
        if (list) list.push(d);
        else groups.set(key, [d]);
    }
    const stale: MobilePushDevice[] = [];
    for (const list of groups.values()) {
        if (list.length < 2) continue;
        const sorted = [...list].sort((a, b) => timeOf(b) - timeOf(a));
        stale.push(...sorted.slice(1));
    }
    return stale;
}

function clamp(text: string, max: number): string {
    const s = text.replace(/\s+/g, ' ').trim();
    return s.length > max ? s.slice(0, max - 1).trimEnd() + '…' : s;
}

export class MobilePushService {
    private counter = 0;
    private lastUnsupportedAt = 0;

    constructor(
        private readonly store: MobilePushStore,
        private readonly transport: MobilePushTransport,
        private readonly now: () => Date = () => new Date()
    ) {}

    listDevices(): MobilePushDevice[] {
        return this.store.listMobilePushDevices();
    }

    /**
     * The phone calls this on every launch and every token rotation; the
     * row is keyed by token so repeats are idempotent. A phone that sends
     * its device id replaces every older row it left behind (a reinstall
     * or build switch rotates the token), so it shows up once.
     */
    registerDevice(input: {
        token: unknown;
        platform?: unknown;
        environment?: unknown;
        deviceName?: unknown;
        appVersion?: unknown;
        deviceId?: unknown;
        notify?: unknown;
    }): MobilePushDevice {
        return this.atomic(() => this.registerDeviceNow(input));
    }

    private atomic<T>(fn: () => T): T {
        return this.store.mobilePushTransaction ? this.store.mobilePushTransaction(fn) : fn();
    }

    private registerDeviceNow(input: {
        token: unknown;
        platform?: unknown;
        environment?: unknown;
        deviceName?: unknown;
        appVersion?: unknown;
        deviceId?: unknown;
        notify?: unknown;
    }): MobilePushDevice {
        if (input.platform !== undefined && input.platform !== 'ios' && input.platform !== 'android') throw new Error('Unsupported platform');
        const platform: MobilePushPlatform = input.platform === 'android' ? 'android' : 'ios';
        if (platform === 'ios' ? !isValidDeviceToken(input.token) : !isValidFcmToken(input.token)) throw new Error('Invalid device token');
        const token = platform === 'ios' ? (input.token as string).toLowerCase() : (input.token as string);
        const deviceId = isValidDeviceId(input.deviceId) ? input.deviceId : null;
        if (this.isRevoked(deviceId) || this.revokedKeys().has(`token:${token}`)) throw new MobileDeviceRevokedError();
        const environment: MobilePushEnvironment = input.environment === 'development' ? 'development' : 'production';
        const all = this.store.listMobilePushDevices();
        const existing = all.find(d => d.token === token);
        const nowIso = this.now().toISOString();
        const deviceName = typeof input.deviceName === 'string' ? clamp(input.deviceName, 80) || null : (existing?.deviceName ?? null);
        // Rows this phone left behind: the same id under an older token, and
        // (once, on the first registration from a build that sends an id)
        // legacy rows under its name, written before ids existed.
        const superseded = deviceId
            ? all.filter(
                  d =>
                      d.token !== token &&
                      (d.deviceId === deviceId || (!d.deviceId && !existing?.deviceId && deviceName !== null && d.deviceName === deviceName))
              )
            : [];
        const createdAt = [existing, ...superseded]
            .map(d => d?.createdAt)
            .filter((c): c is string => typeof c === 'string')
            .sort()[0];
        const device: MobilePushDevice = {
            token,
            platform,
            environment,
            deviceId: deviceId ?? existing?.deviceId ?? null,
            deviceName,
            appVersion: typeof input.appVersion === 'string' ? clamp(input.appVersion, 40) || null : (existing?.appVersion ?? null),
            createdAt: createdAt ?? nowIso,
            updatedAt: nowIso,
            // A build that sends no prefs keeps what an earlier one chose.
            notify: parsePushPrefs(input.notify) ?? existing?.notify ?? superseded.find(d => d.notify)?.notify ?? null,
        };
        for (const d of superseded) this.store.deleteMobilePushDevice(d.token);
        this.store.upsertMobilePushDevice(device);
        return device;
    }

    /** One row per phone, newest first, for the Remote Access card. */
    listPairedPhones(): PairedPhoneRow[] {
        const all = this.store.listMobilePushDevices();
        const stale = new Set(findDuplicateDevices(all).map(d => d.token));
        return all
            .filter(d => !stale.has(d.token))
            .sort((a, b) => timeOf(b) - timeOf(a))
            .map(d => ({
                id: rowId(d),
                name: d.deviceName,
                appVersion: d.appVersion,
                platform: d.platform,
                lastSeenAt: timeOf(d) || null,
                revocable: !!d.deviceId,
            }));
    }

    /**
     * Remove a phone from Settings. Deletes its rows (so nothing is pushed
     * to it) and remembers it as revoked: a phone that sends its device id
     * is refused on every later request (see isRevoked), and its token can
     * no longer register. Returns false for an unknown id.
     */
    revokePairedPhone(id: string): { removed: boolean; revocable: boolean } {
        const result = this.atomic(() => this.revokeNow(id));
        if (result.removed) this.revoked = null;
        return result;
    }

    private revokeNow(id: string): { removed: boolean; revocable: boolean } {
        const all = this.store.listMobilePushDevices();
        const target = all.find(d => rowId(d) === id);
        if (!target) return { removed: false, revocable: false };
        // The row on screen stands for its whole duplicate group.
        const group = all.filter(d =>
            target.deviceId
                ? d.deviceId === target.deviceId
                : !d.deviceId && (d.token === target.token || (target.deviceName !== null && d.deviceName === target.deviceName))
        );
        for (const d of group) {
            this.store.addRevokedMobileDevice(d.deviceId ? `device:${d.deviceId}` : `token:${d.token}`, d.deviceName);
            this.store.deleteMobilePushDevice(d.token);
        }
        return { removed: true, revocable: !!target.deviceId };
    }

    /** Forget the cached revoked list: the Go server revoked a phone in SQLite. */
    dropRevokedCache(): void {
        this.revoked = null;
    }

    /** True for a device id this desktop removed. */
    isRevoked(deviceId: unknown): boolean {
        return isValidDeviceId(deviceId) && this.revokedKeys().has(`device:${deviceId}`);
    }

    private revoked: Set<string> | null = null;

    private revokedKeys(): Set<string> {
        if (!this.revoked) this.revoked = new Set(this.store.listRevokedMobileDevices());
        return this.revoked;
    }

    unregisterDevice(token: unknown): boolean {
        const t = normaliseToken(token);
        if (!t) return false;
        const had = this.store.listMobilePushDevices().some(d => d.token === t);
        if (had) this.store.deleteMobilePushDevice(t);
        return had;
    }

    /** True when at least one phone could receive a push right now. */
    get hasDevices(): boolean {
        return this.store.listMobilePushDevices().length > 0;
    }

    /**
     * Build and send one notification per registered phone, as each phone
     * asked (mobile-push-prefs.ts): skipped, silent, or held for its next
     * summary. Returns the frame that went out, or null when nothing was
     * sent now (no phones, none that wants it now, or no relay socket).
     */
    notify(content: MobilePushContent): MobilePushFrame | null {
        const devices = this.store.listMobilePushDevices();
        if (devices.length === 0) return null;
        if (!clamp(content.body, BODY_MAX)) return null;
        // "(no output)" says nothing: the clients hide such a reply, so no
        // phone buzzes for it (a reply, a run's notice, an agent's alert).
        if (isWholeNoOutputSentinel(content.body)) return null;
        if (this.transport.mute?.(content)) return null;
        const urgent = isUrgentPush(content);
        const now = this.now().getTime();
        const out: MobilePushNotification[] = [];
        for (const d of devices) {
            const prefs = d.notify ?? DEFAULT_PUSH_PREFS;
            const route = pushRoute(prefs, content);
            if (route === 'drop') continue;
            if (!urgent && prefs.batch > 0 && this.hold(d.token, prefs.batch, content, now)) continue;
            out.push(this.build(d, content, route === 'quiet'));
        }
        return this.sendFrame(out);
    }

    private sendFrame(notifications: MobilePushNotification[]): MobilePushFrame | null {
        if (notifications.length === 0) return null;
        const frame: MobilePushFrame = { t: 'push', id: `p${++this.counter}-${Date.now().toString(36)}`, notifications };
        if (!this.transport.send(frame)) return null;
        return frame;
    }

    private digests = new Map<string, DigestState>();

    /**
     * A phone that takes a summary every `minutes`: the first push of a
     * window goes out (false); later ones wait (true) and leave together
     * when the window ends, as one notification.
     */
    private hold(token: string, minutes: number, content: MobilePushContent, now: number): boolean {
        const windowMs = minutes * 60_000;
        let state = this.digests.get(token);
        if (!state || (state.held.length === 0 && now - state.last >= windowMs)) {
            if (state?.timer) clearTimeout(state.timer);
            this.digests.set(token, { last: now, held: [], timer: null });
            return false;
        }
        state.held.push(content);
        if (state.held.length > 50) state.held.shift();
        if (!state.timer) {
            const s = state;
            s.timer = setTimeout(() => this.flush(token, s), Math.max(0, s.last + windowMs - now));
            s.timer.unref?.();
        }
        return true;
    }

    private flush(token: string, state: DigestState): void {
        state.timer = null;
        const held = state.held;
        state.held = [];
        state.last = this.now().getTime();
        if (held.length === 0) return;
        const d = this.store.listMobilePushDevices().find(x => x.token === token);
        if (!d) {
            this.digests.delete(token);
            return;
        }
        const prefs = d.notify ?? DEFAULT_PUSH_PREFS;
        // The phone may have changed its mind while they waited.
        const kept = held.filter(c => pushRoute(prefs, c) !== 'drop');
        if (kept.length === 0) return;
        const quiet = !prefs.sound;
        const n = kept.length === 1 ? this.build(d, kept[0], quiet) : this.build(d, digestContent(kept, prefs.lang), quiet, true);
        this.sendFrame([n]);
    }

    /** One phone's notification: as before for a phone with no prefs; quiet without the sound; a summary under its own collapse id. */
    private build(d: MobilePushDevice, content: MobilePushContent, quiet: boolean, digest = false): MobilePushNotification {
        const title = clamp(content.title, TITLE_MAX) || 'Alma';
        const body = clamp(content.body, BODY_MAX);
        const replyMessageId = content.kind === 'reply' ? content.data?.messageId?.trim() : undefined;
        const collapseId = digest
            ? 'digest'
            : content.mesh
              ? meshCollapseId(content.mesh.key)
              : replyMessageId
                ? replyCollapseId(content.threadId, replyMessageId)
                : `${content.kind}:${content.threadId}`.slice(0, 64);
        const mac = this.transport.pairingKey?.() ?? null;
        const category = digest ? undefined : content.category;
        const payload: Record<string, unknown> = {
            aps: {
                alert: { title, body },
                // Alma's chime, bundled in the iOS app
                // (design-assets/notification-chime); an app without it plays
                // the default sound. A quiet one lands in the list only.
                ...(quiet ? { 'interruption-level': 'passive' } : { sound: MOBILE_PUSH_SOUND }),
                'thread-id': digest ? 'alma.digest' : content.threadId,
                ...(category ? { category } : {}),
            },
            alma: {
                kind: content.kind,
                threadId: content.threadId,
                ...(mac ? { mac } : {}),
                ...(content.data ?? {}),
                ...(content.mesh && !digest ? { mesh: content.mesh.key } : {}),
                ...(quiet ? { quiet: '1' } : {}),
            },
        };
        if (Buffer.byteLength(JSON.stringify(payload), 'utf8') > PAYLOAD_MAX_BYTES) {
            (payload.aps as { alert: { body: string } }).alert.body = clamp(body, 100);
        }
        if (d.platform !== 'android') return { token: d.token, environment: d.environment, collapseId, payload };
        // FCM data messages are flat string maps. Same keys the iOS app reads
        // under `alma`, plus the alert text and the category (its buttons).
        const aps = payload.aps as { alert: { title: string; body: string }; category?: string };
        const androidData: Record<string, string> = {
            title: aps.alert.title,
            body: aps.alert.body,
            ...(aps.category ? { category: aps.category } : {}),
            ...Object.fromEntries(Object.entries(payload.alma as Record<string, unknown>).map(([k, v]) => [k, String(v)])),
        };
        // FCM keeps only four distinct collapse keys per token. Leave
        // individual replies non-collapsible and deduplicate on the phone.
        const key = replyMessageId && !digest && !content.mesh ? {} : { collapseId };
        return { token: d.token, environment: d.environment, platform: 'android', ...key, payload: { data: androidData } };
    }

    /**
     * A Live Activity update, to the activity's own push token (not a
     * device token). False when there is no relay socket to carry it.
     */
    updateActivity(update: { token: string; environment: MobilePushEnvironment; payload: Record<string, unknown>; priority: 5 | 10 }): boolean {
        const frame: MobilePushFrame = {
            t: 'push',
            id: `p${++this.counter}-${Date.now().toString(36)}`,
            notifications: [{ ...update, pushType: 'liveactivity' }],
        };
        return this.transport.send(frame);
    }

    /** The relay's answer: prune tokens APNs will never deliver to again. */
    handleResult(frame: MobilePushResultFrame): void {
        if (frame.unsupported) {
            const now = Date.now();
            if (now - this.lastUnsupportedAt > 60 * 60 * 1000) {
                this.lastUnsupportedAt = now;
                console.warn('[MobilePush] The relay has no APNs key configured; phone notifications are not delivered');
            }
            return;
        }
        for (const r of frame.results ?? []) {
            const token = normaliseToken(r.token);
            if (!token) continue;
            const dead =
                r.status === 410 ||
                (r.status === 400 && !!r.reason && DEAD_TOKEN_REASONS.has(r.reason)) ||
                (!isValidDeviceToken(token) && (r.status === 404 || (!!r.reason && DEAD_FCM_REASONS.has(r.reason))));
            if (dead) {
                this.store.deleteMobilePushDevice(token);
                console.info('[MobilePush] Dropped dead device token', { reason: r.reason ?? r.status });
            } else if (r.status !== 200) {
                console.warn('[MobilePush] Push service rejected a notification', { status: r.status, reason: r.reason });
            }
        }
    }
}

/** What the Go server needs from Node to serve /api/mobile/push-devices. */
export interface MobilePushGoStatus {
    /** False until the server's init created the MobilePushService (Node answers 503 / an empty list). */
    ready: boolean;
    /** `mobileRelay?.getStatus().state === 'connected'`. */
    pushCapable: boolean;
}

/**
 * go-bridge(mobile-push): POST /__alma_go/mobile-push answers the push
 * service's readiness and whether a push can travel, read at call time.
 * The Go server writes the device rows itself; the revoked list stays
 * Node's (revokePairedPhone), which the Go server reads from SQLite.
 */
export function registerMobilePushGoBridge(
    app: Express,
    authorized: (req: Request) => boolean,
    status: () => MobilePushGoStatus,
    phoneRemoved: () => void = () => {},
    question: (threadId: string, requestId: string, header: string, question: string) => void = () => {}
): void {
    app.post('/__alma_go/mobile-push', (req, res) => {
        if (!authorized(req)) return res.status(403).end();
        try {
            // B82: {op:'phone-removed'} after the Go server revoked a paired
            // phone (DELETE /api/mobile-relay/phones/:id).
            const body = req.body as { op?: unknown; threadId?: unknown; requestId?: unknown; header?: unknown; question?: unknown } | undefined;
            if (body?.op === 'phone-removed') {
                phoneRemoved();
                return res.json({ ok: true });
            }
            // A question card the Go dispatcher (user-question) just showed.
            if (body?.op === 'question') {
                const str = (v: unknown) => (typeof v === 'string' ? v : '');
                question(str(body.threadId), str(body.requestId), str(body.header), str(body.question));
                return res.json({ ok: true });
            }
            res.json(status());
        } catch (error) {
            res.status(500).json({ error: error instanceof Error ? error.message : String(error) });
        }
    });
}
