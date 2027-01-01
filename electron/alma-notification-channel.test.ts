import { describe, expect, it } from 'vitest';
import { stripAlmaNotification, stripAlmaNotificationFromParts } from './alma-notification-channel';

describe('stripAlmaNotificationFromParts', () => {
    it('cleans the tag out of an AttemptCompletion result in place', () => {
        const part = {
            type: 'tool-AttemptCompletion',
            input: { result: 'Done.\n<alma_notification>Fixed the build</alma_notification>' },
            output: { result: 'Done.\n<alma_notification>Fixed the build</alma_notification>' },
        };
        const res = stripAlmaNotificationFromParts([part]);
        expect(res.notification).toBe('Fixed the build');
        expect(part.input.result).toBe('Done.');
        expect(part.output.result).toBe('Done.');
    });

    it('still cleans text parts', () => {
        const part = { type: 'text', text: 'Hi<alma_notification>Said hi</alma_notification>' };
        const res = stripAlmaNotificationFromParts([part]);
        expect(res.notification).toBe('Said hi');
        expect(res.parts?.[0].text).toBe('Hi');
    });

    it('leaves JSON text parts untouched by reference', () => {
        for (const text of [
            '{"text":"<alma_notification>keep-me</alma_notification>","ok":true}',
            '{"text":"<alma_notification>","ok":true}',
            '{"text":"<alma_notification></alma_notification>","ok":true}',
        ]) {
            const part = { type: 'text', text };
            const parts = [part];
            const res = stripAlmaNotificationFromParts(parts);
            expect(res.parts).toBe(parts);
            expect(res.parts?.[0]).toBe(part);
            expect(res.notification).toBeUndefined();
        }
    });

    it('leaves JSON AttemptCompletion results untouched', () => {
        for (const result of [
            '{"text":"<alma_notification>keep-me</alma_notification>","ok":true}',
            '{"text":"<alma_notification>","ok":true}',
            '{"text":"<alma_notification></alma_notification>","ok":true}',
        ]) {
            const part = {
                type: 'tool-AttemptCompletion',
                input: { result },
                output: { result },
            };
            const parts = [part];
            const res = stripAlmaNotificationFromParts(parts);
            expect(res.parts).toBe(parts);
            expect(res.notification).toBeUndefined();
            expect(part.input.result).toBe(result);
            expect(part.output.result).toBe(result);
        }
    });

    it('still strips a real notification after a JSON text part', () => {
        const json = '{"text":"<alma_notification>keep-me</alma_notification>","ok":true}';
        const part = { type: 'text', text: `${json}\n<alma_notification>done</alma_notification>` };
        const res = stripAlmaNotificationFromParts([part]);
        expect(res.notification).toBe('done');
        expect(res.parts?.[0].text).toBe(`${json}\n`);
    });

    it('still cleans a real notification after a JSON AttemptCompletion result', () => {
        const json = '{"text":"<alma_notification>keep-me</alma_notification>","ok":true}';
        const part = {
            type: 'tool-AttemptCompletion',
            input: { result: `${json}\n<alma_notification>done</alma_notification>` },
            output: { result: `${json}\n<alma_notification>done</alma_notification>` },
        };
        const res = stripAlmaNotificationFromParts([part]);
        expect(res.notification).toBe('done');
        expect(part.input.result).toBe(json);
        expect(part.output.result).toBe(json);
    });
});

describe('stripAlmaNotification: literal tags inside JSON strings', () => {
    const cases = [
        '{"text":"<alma_notification>keep-me</alma_notification>","ok":true}',
        '{"text":"<alma_notification>","ok":true}',
        '{"text":"<alma_notification></alma_notification>","ok":true}',
        '{"text":"prefix <alma_notification>keep-me</alma_notification> suffix","ok":true}',
        '{"text":"escaped \\"quote\\" <alma_notification>keep-me</alma_notification>","ok":true}',
        '["<alma_notification>keep-me</alma_notification>"]',
        '"<alma_notification>keep-me</alma_notification>"',
        '{\n  "text" : "<alma_notification>keep-me</alma_notification>"\n}',
    ];

    it.each(cases)('preserves %s', input => {
        expect(JSON.parse(input)).toBeDefined();
        expect(stripAlmaNotification(input)).toEqual({ text: input });
    });

    it('still strips a real notification after JSON', () => {
        const json = cases[0];
        expect(stripAlmaNotification(`${json}\n<alma_notification>done</alma_notification>`)).toEqual({
            text: `${json}\n`,
            notification: 'done',
        });
    });

    it('does not let a prose inch mark swallow a real notification', () => {
        expect(stripAlmaNotification('The board is 5". <alma_notification>done</alma_notification>')).toEqual({
            text: 'The board is 5". ',
            notification: 'done',
        });
    });

    it('keeps JSON intact at every streaming prefix', () => {
        for (const full of cases) {
            let prev = '';
            for (let n = 1; n <= full.length; n++) {
                const out = stripAlmaNotification(full.slice(0, n)).text;
                expect(out.startsWith(prev)).toBe(true);
                prev = out;
            }
            expect(prev).toBe(full);
        }
    });
});

// A reply that names the tag must not lose everything after the name
// (Discord: Ian).
describe('stripAlmaNotification: the tag named in a reply', () => {
    const tail = '后面这段说明一定要留着。'.repeat(100);

    it('keeps a quoted tag and the text after it', () => {
        const text = `结尾会加一个 \`<alma_notification>\` 块，${tail}`;
        expect(stripAlmaNotification(text).text).toBe(text);
    });

    it('keeps a quoted pair as written', () => {
        const text = '例如 `<alma_notification>完成</alma_notification>` 这样写。';
        expect(stripAlmaNotification(text)).toEqual({ text });
    });

    it('shows an unclosed tag once no close can follow it', () => {
        const text = `先说 <alma_notification> 这个标签，${tail}`;
        expect(stripAlmaNotification(text).text).toBe(text);
    });

    it('still strips the real block after a named one', () => {
        const text = `提到 \`<alma_notification>\`，${tail}\n\n<alma_notification>改好了</alma_notification>`;
        expect(stripAlmaNotification(text)).toEqual({ text: `提到 \`<alma_notification>\`，${tail}\n\n`, notification: '改好了' });
    });

    it('never shrinks while streaming', () => {
        for (const full of [
            `提到 \`<alma_notification>\`，${tail}\n\n<alma_notification>改好了</alma_notification>`,
            `先说 <alma_notification> 这个标签，${tail}`,
            `正文。\n<alma_notification>改好了</alma_notification>`,
        ]) {
            let prev = '';
            for (let n = 1; n <= full.length; n++) {
                const out = stripAlmaNotification(full.slice(0, n)).text;
                expect(out.startsWith(prev)).toBe(true);
                prev = out;
            }
        }
    });
});
