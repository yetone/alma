import { describe, expect, it } from 'vitest';
import {
    parseThreadWidget,
    THREAD_WIDGET_MAX_DESCRIPTION_LENGTH,
    THREAD_WIDGET_MAX_HTML_BYTES,
    THREAD_WIDGET_MAX_TITLE_LENGTH,
    ThreadWidgetError,
    threadWidgetMessage,
    threadWidgetPart,
} from './threadWidget';

describe('parseThreadWidget', () => {
    it('returns trimmed title, optional description, html, and optional live target ids', () => {
        expect(parseThreadWidget({ title: '  Demo  ', html: '  <div>ok</div>\n' })).toEqual({
            title: 'Demo',
            html: '<div>ok</div>',
        });
        expect(
            parseThreadWidget({
                title: 'Demo',
                description: '  Short summary  ',
                html: '<b>hi</b>',
                messageId: '  t1--m1  ',
                toolCallId: '  call_bash_1  ',
            })
        ).toEqual({
            title: 'Demo',
            description: 'Short summary',
            html: '<b>hi</b>',
            messageId: 't1--m1',
            toolCallId: 'call_bash_1',
        });
        expect(parseThreadWidget({ title: 'Demo', description: '   ', html: '<b>hi</b>', toolCallId: '   ' })).toEqual({
            title: 'Demo',
            html: '<b>hi</b>',
        });
    });

    it('rejects invalid title, description, html, messageId, or toolCallId with 400', () => {
        const cases: unknown[] = [
            undefined,
            null,
            'widget',
            {},
            { title: '   ', html: '<b>hi</b>' },
            { title: 123, html: '<b>hi</b>' },
            { title: 'x'.repeat(THREAD_WIDGET_MAX_TITLE_LENGTH + 1), html: '<b>hi</b>' },
            { title: 'ok', description: 42, html: '<b>hi</b>' },
            { title: 'ok', description: 'x'.repeat(THREAD_WIDGET_MAX_DESCRIPTION_LENGTH + 1), html: '<b>hi</b>' },
            { title: 'ok', html: '   ' },
            { title: 'ok', html: 42 },
            { title: 'ok', html: 'a'.repeat(THREAD_WIDGET_MAX_HTML_BYTES + 1) },
            { title: 'ok', html: '<b>hi</b>', messageId: '   ' },
            { title: 'ok', html: '<b>hi</b>', messageId: 123 },
            { title: 'ok', html: '<b>hi</b>', toolCallId: 123 },
        ];
        for (const body of cases) {
            let error: unknown;
            try {
                parseThreadWidget(body);
            } catch (e) {
                error = e;
            }
            expect(error).toBeInstanceOf(ThreadWidgetError);
            expect((error as ThreadWidgetError).status).toBe(400);
        }
    });
});

describe('threadWidgetPart / threadWidgetMessage', () => {
    it('builds a finished tool-widgetRenderer part without leaking routing ids into input', () => {
        const part = threadWidgetPart({ title: 'Card', description: 'Desc', html: '<div>hi</div>' }, 'call-1');
        expect(part).toEqual({
            type: 'tool-widgetRenderer',
            toolCallId: 'call-1',
            state: 'output-available',
            input: { title: 'Card', description: 'Desc', html: '<div>hi</div>' },
            output: { rendered: true },
        });

        expect(threadWidgetMessage('m2', { title: 'Card', html: '<div>hi</div>' })).toEqual({
            id: 'm2',
            role: 'assistant',
            parts: [
                {
                    type: 'tool-widgetRenderer',
                    toolCallId: 'widget_m2',
                    state: 'output-available',
                    input: { title: 'Card', html: '<div>hi</div>' },
                    output: { rendered: true },
                },
            ],
        });
    });
});
