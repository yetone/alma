/**
 * Phone browser hub: the paired phone's own in-app browser, driven by the
 * PhoneBrowser* tools (tools/phoneBrowser.ts).
 *
 * The phone connects on /ws/phone-browser (through the same relay/LAN
 * tunnel as every other phone socket; the Go front proxies the unknown
 * path to Node). The server sends one command at a time —
 * {type:'cmd', id, action, args} — and the phone answers
 * {type:'result', id, ok, data|error}. The phone may also push
 * {type:'state', ...} frames (page title/url, takeover, stopped) which
 * the hub only records; the chat card on the phone renders its own state
 * locally, so nothing here needs to fan out.
 *
 * One phone at a time: the most recent connection wins, an older socket
 * is closed. No phone connected → commands fail fast with a clear error
 * so the model can say so instead of pretending.
 */
import type { WebSocket } from 'ws';

export interface PhoneBrowserResult {
    ok: boolean;
    data?: Record<string, unknown>;
    error?: string;
}

interface Pending {
    resolve: (r: PhoneBrowserResult) => void;
    timer: NodeJS.Timeout;
    action: string;
}

const DEFAULT_TIMEOUT_MS = 45_000;

class PhoneBrowserHub {
    private phone: WebSocket | null = null;
    private pending = new Map<string, Pending>();
    private seq = 0;
    /** Last state frame the phone pushed (title/url/status), for diagnostics. */
    lastState: Record<string, unknown> | null = null;
    connectedAt: number | null = null;

    get isConnected(): boolean {
        return this.phone !== null && this.phone.readyState === 1; // OPEN
    }

    attach(ws: WebSocket): void {
        if (this.phone && this.phone !== ws) {
            try {
                this.phone.close(4409, 'replaced_by_new_phone_browser');
            } catch {
                /* already gone */
            }
        }
        this.phone = ws;
        this.connectedAt = Date.now();
        ws.on('message', raw => {
            let msg: any;
            try {
                msg = JSON.parse(raw.toString());
            } catch {
                return;
            }
            if (msg?.type === 'result' && typeof msg.id === 'string') {
                const p = this.pending.get(msg.id);
                if (!p) return;
                this.pending.delete(msg.id);
                clearTimeout(p.timer);
                p.resolve({
                    ok: msg.ok === true,
                    data: msg.data && typeof msg.data === 'object' ? msg.data : undefined,
                    error: typeof msg.error === 'string' ? msg.error : undefined,
                });
            } else if (msg?.type === 'state') {
                this.lastState = msg;
            } else if (msg?.type === 'hello') {
                this.lastState = { ...msg, type: 'state' };
                try {
                    ws.send(JSON.stringify({ type: 'welcome', server: 'alma', phoneBrowser: 1 }));
                } catch {
                    /* closing */
                }
            }
        });
        const drop = () => {
            if (this.phone !== ws) return;
            this.phone = null;
            this.connectedAt = null;
            // Fail everything in flight at once: the phone is gone, waiting
            // out each timeout would stall the turn for nothing.
            for (const [id, p] of this.pending) {
                clearTimeout(p.timer);
                p.resolve({ ok: false, error: 'Phone browser disconnected mid-command. The phone may have locked, lost network, or the app was closed.' });
                this.pending.delete(id);
            }
        };
        ws.once('close', drop);
        ws.once('error', drop);
    }

    async command(action: string, args: Record<string, unknown> = {}, timeoutMs = DEFAULT_TIMEOUT_MS): Promise<PhoneBrowserResult> {
        const ws = this.phone;
        if (!ws || ws.readyState !== 1) {
            return {
                ok: false,
                error:
                    'Phone browser is not connected. The phone app (the build with the phone browser) must be open and paired with this Alma; ' +
                    'until then use the regular Browser tools and tell the user the page would load over the computer/server network, not the phone\'s.',
            };
        }
        const id = `pb${++this.seq}-${Date.now().toString(36)}`;
        return new Promise<PhoneBrowserResult>(resolve => {
            const timer = setTimeout(() => {
                this.pending.delete(id);
                resolve({ ok: false, error: `Phone browser did not answer "${action}" within ${Math.round(timeoutMs / 1000)}s. The page may still be loading, or the user took over the browser on the phone.` });
            }, timeoutMs);
            this.pending.set(id, { resolve, timer, action });
            try {
                ws.send(JSON.stringify({ type: 'cmd', id, action, args }));
            } catch (err) {
                clearTimeout(timer);
                this.pending.delete(id);
                resolve({ ok: false, error: `Could not send "${action}" to the phone browser: ${err instanceof Error ? err.message : String(err)}` });
            }
        });
    }
}

export const phoneBrowserHub = new PhoneBrowserHub();
export const PHONE_BROWSER_WS_PATH = '/ws/phone-browser';
