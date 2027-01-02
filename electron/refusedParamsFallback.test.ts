import { beforeEach, describe, expect, it } from 'vitest';
import { resetRefusedParams, unsupportedParams, wrapFetchWithRefusedParams } from './refusedParamsFallback';

const URL_ = 'http://gw.example/v1/responses';

/** An upstream that answers as `refuse` says (null: 200); records what it was sent. */
function upstream(refuse: (body: string) => [number, string] | null) {
    const sent: string[] = [];
    const f = (async (_input: unknown, init?: RequestInit) => {
        const b = String(init?.body);
        sent.push(b);
        const no = refuse(b);
        return no ? new Response(no[1], { status: no[0] }) : new Response('{}', { status: 200 });
    }) as typeof fetch;
    return { f, sent };
}

describe('unsupportedParams (the cases of refusedparams_test.go)', () => {
    it.each<[string, string[]]>([
        [
            `{"error":{"message":"litellm.UnsupportedParamsError: anthropic does not support parameters: ['prompt_cache_key'], for model=claude-sonnet-5-6. To drop these, set \`litellm.drop_params=True\` or for proxy:\\n\\n\`litellm_settings:\\\\n drop_params: true\`","code":"400"}}`,
            ['prompt_cache_key'],
        ],
        [`openai does not support parameters: ['tool_choice', 'parallel_tool_calls'], for model=gpt-6.3`, ['tool_choice', 'parallel_tool_calls']],
        [`ollama does not support parameters: {'tool_choice': 'auto'}, for model=q`, ['tool_choice']],
        [`Unsupported parameter: 'reasoning_effort' is not supported with this model.`, ['reasoning_effort']],
        [`Unsupported parameter: 'reasoning.summary' is not supported with this model.`, ['reasoning.summary']],
        [`Unrecognized request argument supplied: prompt_cache_key`, ['prompt_cache_key']],
        ['Unsupported parameter(s): `store`', ['store']],
        [`Invalid JSON payload received. Unknown name \\"prompt_cache_key\\": Cannot find field.`, ['prompt_cache_key']],
        [`json: unknown field \\"store\\"`, ['store']],
        [`property 'store' is unsupported`, ['store']],
        [`{"detail":[{"type":"extra_forbidden","loc":["body","store"],"msg":"Extra inputs are not permitted","input":false}]}`, ['store']],
        [`prompt_cache_key: Extra inputs are not permitted`, ['prompt_cache_key']],
        // A refused value, a field a reply needs, a field that is not Alma's to drop.
        [`Unsupported value: 'reasoning_effort' does not support 'xhigh' with this model.`, []],
        [`anthropic does not support parameters: ['tools', 'temperature'], for model=x`, []],
        [`messages[0].content: Extra inputs are not permitted; store was fine`, []],
        [`This model's maximum context length is 8192 tokens.`, []],
    ])('%.70s', (text, want) => {
        expect(unsupportedParams(text)).toEqual(want);
    });
});

describe('wrapFetchWithRefusedParams (X: @rawfruitsugar, LiteLLM)', () => {
    beforeEach(() => resetRefusedParams());

    it('sends again without each refused field, and leaves them out from then on', async () => {
        let names = ['prompt_cache_key', 'store'];
        const { f, sent } = upstream(b => {
            const n = names.find(x => b.includes(`"${x}"`));
            return n ? [400, `x does not support parameters: ['${n}'], for model=m`] : null;
        });
        const body = JSON.stringify({ model: 'm', input: 'hi', store: false, prompt_cache_key: 't1', tool_choice: 'auto' });
        const wrapped = wrapFetchWithRefusedParams('m', f);
        expect((await wrapped(URL_, { method: 'POST', body })).status).toBe(200);
        expect(sent).toHaveLength(3);
        expect(JSON.parse(sent[2])).toEqual({ model: 'm', input: 'hi', tool_choice: 'auto' });
        await wrapped(URL_, { method: 'POST', body });
        expect(sent).toHaveLength(4);
        names = [];
        await wrapFetchWithRefusedParams('n', f)(URL_, { method: 'POST', body });
        expect(sent[4]).toBe(body);
    });

    it.each([
        ['a tool that was asked for', 400, { model: 'm', tool_choice: { type: 'function' } }, `does not support parameters: ['tool_choice']`],
        ['a field Alma did not send', 400, { model: 'm' }, `does not support parameters: ['store']`],
        ['another status', 429, { model: 'm', store: true }, `does not support parameters: ['store']`],
        ['another error', 400, { model: 'm', store: true }, 'context length exceeded'],
    ])('leaves alone %s', async (_name, status, body, text) => {
        const { f, sent } = upstream(() => [status, text]);
        const res = await wrapFetchWithRefusedParams('m', f)(URL_, { method: 'POST', body: JSON.stringify(body) });
        expect(res.status).toBe(status);
        expect(await res.text()).toBe(text);
        expect(sent).toHaveLength(1);
    });

    it('takes the off switch out for a model that cannot stop thinking, and only that', async () => {
        for (const [url, off, on, text] of [
            [URL_, { thinking: { type: 'disabled' } }, { reasoning_effort: 'high' }, 'This model only supports thinking mode.'],
            [URL_, { enable_thinking: false }, { enable_thinking: true }, 'parameter.enable_thinking must be set to true'],
            [`${URL_}/r`, { reasoning: { effort: 'none' } }, { reasoning: { effort: 'high' } }, `Unsupported value: 'none' is not supported`],
        ] as const) {
            resetRefusedParams();
            const { f, sent } = upstream(b => (b.includes(JSON.stringify(off).slice(1, -1)) ? [400, text] : null));
            const wrapped = wrapFetchWithRefusedParams('deepseek-v9', f);
            const send = (body: object) => wrapped(url, { method: 'POST', body: JSON.stringify({ model: 'm', ...body }) });
            expect((await send(off)).status).toBe(200);
            expect(JSON.parse(sent[1])).toEqual({ model: 'm' });
            await send(off);
            expect(sent).toHaveLength(3);
            // An effort picked later still goes out.
            await send(on);
            expect(JSON.parse(sent[3])).toEqual({ model: 'm', ...on });
        }
    });

    it.each([
        ['none', '{"error":{"message":"\\"gemma3:4b\\" does not support thinking"}}'],
        ['high', '{"error":{"message":"think value \\"high\\" is not supported for this model"}}'],
        ['none', '{"error":{"message":"think value must be one of low, medium, high"}}'],
    ])('leaves the effort %s out for an Ollama model that does not take it (GitHub: #1477)', async (effort, text) => {
        resetRefusedParams();
        const bodies: string[] = [];
        const send = wrapFetchWithRefusedParams('gemma3:4b', async (_url, init) => {
            bodies.push(String(init?.body));
            return String(init?.body).includes('reasoning_effort') ? new Response(text, { status: 400 }) : new Response('ok');
        });
        const body = JSON.stringify({ model: 'gemma3:4b', reasoning_effort: effort });
        expect((await send('http://localhost:11434/v1/chat/completions', { method: 'POST', body })).status).toBe(200);
        expect((await send('http://localhost:11434/v1/chat/completions', { method: 'POST', body })).status).toBe(200);
        expect(bodies.map(b => 'reasoning_effort' in JSON.parse(b))).toEqual([true, false, false]);
    });

    it('keeps the off switch when the error is about something else', async () => {
        const { f, sent } = upstream(() => [400, 'context length exceeded']);
        const res = await wrapFetchWithRefusedParams('deepseek-v4', f)(URL_, { method: 'POST', body: '{"thinking":{"type":"disabled"}}' });
        expect(res.status).toBe(400);
        expect(sent).toHaveLength(1);
    });
});
