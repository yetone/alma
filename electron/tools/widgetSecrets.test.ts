import { JSDOM } from 'jsdom';
import { describe, expect, it } from 'vitest';
import { assembleDocument, assembleShellDocument } from '../../shared/components/generative-ui/assemble-document';

// What sendPrompt posts is a chat message: a password typed in a widget's
// form must not be in it (Discord: fan).
function page(doc: string) {
    const sent: unknown[] = [];
    const dom = new JSDOM(doc.replace(/<script[^>]*src=[^>]*><\/script>/g, ''), {
        runScripts: 'dangerously',
        beforeParse(w) {
            (w as unknown as Record<string, unknown>).ResizeObserver = class {
                observe() {}
            };
            w.postMessage = ((m: { type: string; text?: unknown }) => m.type === 'send-prompt' && sent.push(m.text)) as never;
        },
    });
    const w = dom.window;
    const type = (id: string, value: string) => {
        const f = w.document.getElementById(id) as HTMLInputElement;
        f.value = value;
        f.dispatchEvent(new w.Event('input', { bubbles: true }));
        return f;
    };
    return { w, sent, type, send: (t: unknown) => (w as unknown as { sendPrompt(t: unknown): void }).sendPrompt(t) };
}
const form = '<input id="user"><input id="pw" type="password">';
const docs = {
    document: () => page(assembleDocument(form, false)),
    shell: () => {
        const p = page(assembleShellDocument(false));
        p.w.document.getElementById('content')!.innerHTML = form;
        return p;
    },
};

describe.each(Object.entries(docs))('sendPrompt in the %s', (_, open) => {
    it('blanks out what was typed in a password field', () => {
        const { sent, type, send } = open();
        type('user', 'fan@example.com');
        type('pw', 'hunter2!');
        send('Sign in as fan@example.com with hunter2!');
        expect(sent).toEqual(['Sign in as fan@example.com with ••••••']);
    });
    it('also after the field was emptied or shown as text', () => {
        const { sent, type, send } = open();
        type('pw', 'hunter2!').value = '';
        send('hunter2!');
        type('pw', 'hunter3!').type = 'text';
        type('pw', 'hunter3!x');
        send('pw=hunter3!x');
        expect(sent).toEqual(['••••••', 'pw=••••••']);
    });
    it('leaves every other message as it is', () => {
        const { sent, send } = open();
        send('Tell me more about step 2');
        send(undefined);
        expect(sent).toEqual(['Tell me more about step 2', undefined]);
    });
});

// A secret card saves through the host, not through the chat: the value
// reaches no message, and the chat gets the placeholder alone (GitHub:
// alma-releases#637).
type Sent = { type: string; text?: string; id?: string; secrets?: { name: string; value: string }[] };

function secretPage(doc: string) {
    const msgs: Sent[] = [];
    const dom = new JSDOM(doc.replace(/<script[^>]*src=[^>]*><\/script>/g, ''), {
        runScripts: 'dangerously',
        beforeParse(w) {
            (w as unknown as Record<string, unknown>).ResizeObserver = class {
                observe() {}
            };
            w.postMessage = ((m: Sent) => msgs.push(m)) as never;
        },
    });
    const w = dom.window;
    const calls = w as unknown as {
        almaSaveSecret(b: Element | null): boolean;
        almaCancelSecret(b: Element | null): boolean;
        _almaSecretResult(res: unknown): void;
    };
    const field = (id: string) => w.document.getElementById(id) as HTMLInputElement;
    return {
        w,
        sent: () => msgs.filter(m => m.type === 'send-prompt').map(m => m.text),
        saves: () => msgs.filter(m => m.type === 'save-secret'),
        type: (id: string, value: string) => {
            const f = field(id);
            f.value = value;
            f.dispatchEvent(new w.Event('input', { bubbles: true }));
            return f;
        },
        save: (id = 'save') => calls.almaSaveSecret(w.document.getElementById(id)),
        cancel: (id = 'cancel') => calls.almaCancelSecret(w.document.getElementById(id)),
        answer: (res: unknown) => calls._almaSecretResult(res),
        status: () => w.document.querySelector('[data-secret-status]')!.textContent || '',
    };
}

const card = `<div data-secret-card>
  <input id="gh" type="password" data-alma-secret="GH_TOKEN">
  <button id="save" data-secret-save>Save</button>
  <button id="cancel" data-secret-cancel>Cancel</button>
  <div data-secret-status></div>
</div>`;

const cards = {
    document: () => secretPage(assembleDocument(card, false)),
    shell: () => {
        const p = secretPage(assembleShellDocument(false));
        p.w.document.getElementById('content')!.innerHTML = card;
        return p;
    },
};

describe.each(Object.entries(cards))('a secret card in the %s', (_, open) => {
    it('hands the value to the host and puts nothing in the chat', () => {
        const p = open();
        p.type('gh', 'hunter2!');
        expect(p.save()).toBe(true);
        expect(p.saves()).toEqual([
            { type: 'save-secret', id: 's1', secrets: [{ name: 'GH_TOKEN', value: 'hunter2!' }] },
        ]);
        expect(p.sent()).toEqual([]);
        expect(p.status()).toBe('Saving…');
    });

    it('sends the placeholder alone once the host saved it', () => {
        const p = open();
        p.type('gh', 'hunter2!');
        p.save();
        p.answer({ id: 's1', ok: true });
        expect(p.sent()).toEqual(['[saved: GH_TOKEN]']);
        expect((p.w.document.getElementById('gh') as HTMLInputElement).value).toBe('');
        expect(p.status()).toBe('Saved as $GH_TOKEN');
    });

    it('shows the host refusal, clears the field and sends nothing', () => {
        const p = open();
        p.type('gh', 'hunter2!');
        p.save();
        p.answer({ id: 's1', ok: false, error: 'the secret store is locked' });
        expect(p.sent()).toEqual([]);
        expect(p.status()).toBe('the secret store is locked');
        expect((p.w.document.getElementById('gh') as HTMLInputElement).value).toBe('');
    });

    it('refuses a name the store would', () => {
        const p = open();
        p.w.document.getElementById('gh')!.setAttribute('data-alma-secret', 'gh-token');
        p.type('gh', 'hunter2!');
        expect(p.save()).toBe(false);
        expect(p.saves()).toEqual([]);
        expect(p.sent()).toEqual([]);
        expect(p.status()).toContain('env-var style');
        expect(p.status()).toContain('gh-token');
    });

    it('asks for a value first', () => {
        const p = open();
        expect(p.save()).toBe(false);
        expect(p.saves()).toEqual([]);
        expect(p.status()).toBe('Type the value first.');
    });

    it('cancels without saving or sending', () => {
        const p = open();
        p.type('gh', 'hunter2!');
        expect(p.cancel()).toBe(false);
        expect(p.saves()).toEqual([]);
        expect(p.sent()).toEqual([]);
        expect((p.w.document.getElementById('gh') as HTMLInputElement).value).toBe('');
        expect(p.status()).toBe('Cancelled. Nothing was saved.');
    });

    it('saves two fields as two secrets in one go', () => {
        const p = open();
        p.w.document.getElementById('gh')!.insertAdjacentHTML('afterend', '<input id="oa" type="password" data-alma-secret="OPENAI_API_KEY">');
        p.type('gh', 'hunter2!');
        p.type('oa', 'hunter3!');
        p.save();
        expect(p.saves()[0]!.secrets).toEqual([
            { name: 'GH_TOKEN', value: 'hunter2!' },
            { name: 'OPENAI_API_KEY', value: 'hunter3!' },
        ]);
        p.answer({ id: 's1', ok: true });
        expect(p.sent()).toEqual(['[saved: GH_TOKEN] [saved: OPENAI_API_KEY]']);
    });

    it('says where to save when no host answers, and never sends the value', async () => {
        const p = open();
        p.type('gh', 'hunter2!');
        p.save();
        await new Promise(r => setTimeout(r, 6300));
        expect(p.sent()).toEqual([]);
        expect((p.w.document.getElementById('gh') as HTMLInputElement).value).toBe('');
        expect(p.status()).toContain('Settings');
    }, 20000);
});
