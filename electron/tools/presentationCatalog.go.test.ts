import { readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { icons as lucideIcons } from '@iconify-json/lucide';
import { asSchema, safeValidateTypes } from '@ai-sdk/provider-utils';
import { describe, expect, it } from 'vitest';

import { PRESENTATION_DESIGNS } from '../presentations/designCatalog';
import { PRESENTATION_LAYOUTS } from '../presentations/layoutCatalog';
import { presentationIconOrderIsCodeUnitOrder } from '../presentations/iconCatalog';
import { presentationListDesignsTool, presentationListIconsTool, presentationListLayoutsTool } from './presentation';

// The Go turn answers PresentationListDesigns/Layouts/Icons itself
// (server-go/internal/turns/native_presentation.go) from a copy of the
// catalogs; Go's TestPresentationCatalog replays the cases.
// UPDATE_PRESENTATION_CATALOG=1 rewrites it.
const file = path.join(__dirname, '../../server-go/internal/turns/presentation_catalog.json');
const tools = {
    PresentationListDesigns: presentationListDesignsTool,
    PresentationListLayouts: presentationListLayoutsTool,
    PresentationListIcons: presentationListIconsTool,
} as Record<string, { inputSchema: unknown; execute?: (input: unknown, options: unknown) => unknown }>;

const cases: Array<[string, Record<string, unknown>]> = [
    ['PresentationListDesigns', {}],
    ['PresentationListDesigns', { query: '   ', limit: 8 }],
    ['PresentationListDesigns', { query: 'tech launch for an AI product' }],
    ['PresentationListDesigns', { query: '科技发布会 产品路演', limit: 8 }],
    ['PresentationListDesigns', { query: 'Editorial-Documentary brand story' }],
    ['PresentationListDesigns', { query: 'KIDS classroom 课堂 lesson', limit: 2 }],
    ['PresentationListDesigns', { query: '活力课堂', limit: 1 }],
    ['PresentationListDesigns', { query: 'luxury portfolio fashion' }],
    ['PresentationListDesigns', { query: 'zzz qqq', limit: 8 }],
    ['PresentationListDesigns', { query: 'Ä report ai 😀 数据' }],
    ['PresentationListLayouts', {}],
    ['PresentationListLayouts', { layout: 'standard', limit: 10 }],
    ['PresentationListLayouts', { query: 'timeline roadmap', role: 'supporting' }],
    ['PresentationListLayouts', { query: 'Cover 封面 for the launch', layout: 'standard', limit: 3 }],
    ['PresentationListLayouts', { query: 'hero-cinematic-left', limit: 1 }],
    ['PresentationListLayouts', { query: 'call to action closing', role: 'summary', limit: 10 }],
    ['PresentationListLayouts', { role: 'data', layout: 'standard', limit: 10 }],
    ['PresentationListLayouts', { query: '收束留响', role: 'transition' }],
    ['PresentationListIcons', {}],
    ['PresentationListIcons', { query: 'arrow' }],
    ['PresentationListIcons', { query: 'ARROW up', limit: 50 }],
    ['PresentationListIcons', { query: 'chart-bar' }],
    ['PresentationListIcons', { query: 'user', limit: 50 }],
    ['PresentationListIcons', { query: 'a', limit: 50 }],
    ['PresentationListIcons', { query: '1' }],
    ['PresentationListIcons', { query: 'rocket launch' }],
    ['PresentationListIcons', { query: 'security shield lock' }],
    ['PresentationListIcons', { query: '中文' }],
    ['PresentationListIcons', { query: 'arrow-up-right', limit: 5 }],
    ['PresentationListIcons', { query: 'x', limit: 50 }],
];

const asciiLower = (s: string) => s.replace(/[A-Z]/g, c => c.toLowerCase());

async function build() {
    const out = [];
    for (const [tool, input] of cases) {
        const parsed = await safeValidateTypes({ value: input, schema: asSchema(tools[tool].inputSchema as never) });
        if (!parsed.success) throw new Error(`${tool} ${JSON.stringify(input)}: ${parsed.error}`);
        out.push({ tool, input, output: await tools[tool].execute!(parsed.value, { toolCallId: 'p', messages: [] }) });
    }
    return (
        JSON.stringify(
            {
                designs: PRESENTATION_DESIGNS,
                layouts: PRESENTATION_LAYOUTS,
                icons: Object.keys(lucideIcons.icons).sort(),
                cases: out,
            },
            null,
            1
        ) + '\n'
    );
}

describe('presentation catalogs (Go copy)', () => {
    it('only uses words Go lowercases alike', () => {
        for (const d of PRESENTATION_DESIGNS) for (const w of [d.id, d.name, ...d.keywords]) expect(w.toLowerCase()).toBe(asciiLower(w));
        for (const l of PRESENTATION_LAYOUTS) for (const w of [l.id, l.name, ...l.keywords]) expect(w.toLowerCase()).toBe(asciiLower(w));
        expect(Object.keys(lucideIcons.icons).every(name => /^[a-z0-9-]+$/.test(name))).toBe(true);
    });
    it('sorts icon ties by code units in this locale', () => {
        expect(presentationIconOrderIsCodeUnitOrder()).toBe(true);
    });
    it('matches the Go copy', async () => {
        const want = await build();
        if (process.env.UPDATE_PRESENTATION_CATALOG === '1') writeFileSync(file, want);
        expect(readFileSync(file, 'utf8')).toBe(want);
    });
});
