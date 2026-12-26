import { describe, expect, it } from 'vitest';
import { phoneBrowserHub } from './phone-browser-hub';

class FakeSocket {
    readyState = 1;
    sent: string[] = [];
    private handlers = new Map<string, Array<(arg?: any) => void>>();
    on(event: string, fn: (arg?: any) => void) {
        this.handlers.set(event, [...(this.handlers.get(event) ?? []), fn]);
    }
    once(event: string, fn: (arg?: any) => void) {
        this.on(event, fn);
    }
    send(text: string) {
        this.sent.push(text);
    }
    close() {
        this.readyState = 3;
        this.emit('close');
    }
    emit(event: string, arg?: any) {
        for (const fn of this.handlers.get(event) ?? []) fn(arg);
    }
    reply(obj: unknown) {
        this.emit('message', Buffer.from(JSON.stringify(obj)));
    }
}

describe('phoneBrowserHub', () => {
    it('fails fast with a clear error when no phone is connected', async () => {
        const r = await phoneBrowserHub.command('open', { url: 'https://example.com' }, 100);
        expect(r.ok).toBe(false);
        expect(r.error).toContain('not connected');
    });

    it('round-trips a command and its result', async () => {
        const ws = new FakeSocket();
        phoneBrowserHub.attach(ws as any);
        expect(phoneBrowserHub.isConnected).toBe(true);
        const pending = phoneBrowserHub.command('open', { url: 'https://example.com' }, 1000);
        const cmd = JSON.parse(ws.sent[0]);
        expect(cmd).toMatchObject({ type: 'cmd', action: 'open', args: { url: 'https://example.com' } });
        ws.reply({ type: 'result', id: cmd.id, ok: true, data: { url: 'https://example.com/', title: 'Example' } });
        await expect(pending).resolves.toEqual({ ok: true, data: { url: 'https://example.com/', title: 'Example' }, error: undefined });
        ws.close();
        expect(phoneBrowserHub.isConnected).toBe(false);
    });

    it('fails in-flight commands when the phone drops', async () => {
        const ws = new FakeSocket();
        phoneBrowserHub.attach(ws as any);
        const pending = phoneBrowserHub.command('read', {}, 60_000);
        ws.close();
        const r = await pending;
        expect(r.ok).toBe(false);
        expect(r.error).toContain('disconnected');
    });
});
