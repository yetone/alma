import { readFileSync } from 'node:fs';
import path from 'node:path';
import { getErrorMessage } from '@ai-sdk/provider';
import { asSchema, safeValidateTypes } from '@ai-sdk/provider-utils';
import { zodSchema } from 'ai';
import { describe, expect, it } from 'vitest';

import { askUserQuestionTool } from './askUserQuestion';
import { attemptCompletionTool } from './attemptCompletion';
import { bashTool } from './bash';
import {
    browserBackTool,
    browserClickTool,
    browserCloseTool,
    browserEvalTool,
    browserForwardTool,
    browserOpenTool,
    browserReadDomTool,
    browserReadTool,
    browserReloadTool,
    browserScreenshotTool,
    browserTypeTool,
} from './browser';
import { bashOutputTool } from './bashOutput';
import {
    chromeRelayBackTool,
    chromeRelayClickTool,
    chromeRelayCloseTabTool,
    chromeRelayEvalTool,
    chromeRelayForwardTool,
    chromeRelayListTabsTool,
    chromeRelayNavigateTool,
    chromeRelayReadDomTool,
    chromeRelayReadTool,
    chromeRelayScreenshotTool,
    chromeRelayScrollTool,
    chromeRelayTypeTool,
    chromeRelayUploadTool,
} from './chromeRelay';
import { editTool, hashlineEditTool } from './edit';
import { barChartTool, pieChartTool, widgetReadmeTool, widgetRendererTool } from './generativeUI';
import { globTool } from './glob';
import { grepTool } from './grep';
import { killShellTool } from './killShell';
import { presentationListDesignsTool, presentationListIconsTool, presentationListLayoutsTool, presentationValidateTool } from './presentation';
import { runScriptInputSchema } from './ptcExecutorTool';
import { readTool } from './read';
import { skillTool } from './skill';
import { slashCommandTool } from './slashCommand';
import { taskOutputTool } from './taskOutput';
import { taskInputJsonSchema } from './taskSchema';
import { toolSearchTool } from './toolSearch';
import { webFetchTool } from './webFetch';
import { webSearchTool } from './webSearch';
import { writeTool } from './write';

// server-go/internal/turns/native_validate.go validates the native tools'
// input in Go, without a round trip to Node. This file pins its fixture to
// the real schemas: if a schema changes, update native_validate.go and
// regenerate the fixture together.
const fixture = JSON.parse(readFileSync(path.join(__dirname, '../../server-go/internal/turns/testdata/native_validate.json'), 'utf8')) as {
    keys: Record<string, string[]>;
    cases: Array<{ tool: string; input: unknown; output: unknown; go?: 'node' }>;
};
const tools = {
    Read: readTool,
    Write: writeTool,
    Edit: editTool,
    EditHashline: hashlineEditTool,
    PresentationListDesigns: presentationListDesignsTool,
    PresentationListLayouts: presentationListLayoutsTool,
    PresentationListIcons: presentationListIconsTool,
    PresentationValidate: presentationValidateTool,
    Grep: grepTool,
    Glob: globTool,
    Bash: bashTool,
    BashOutput: bashOutputTool,
    KillShell: killShellTool,
    WebFetch: webFetchTool,
    WebSearch: webSearchTool,
    AttemptCompletion: attemptCompletionTool,
    widgetReadme: widgetReadmeTool,
    widgetRenderer: widgetRendererTool,
    pieChart: pieChartTool,
    barChart: barChartTool,
    Skill: skillTool,
    ToolSearch: toolSearchTool,
    SlashCommand: slashCommandTool,
    AskUserQuestion: askUserQuestionTool,
    TaskOutput: taskOutputTool,
    BrowserOpen: browserOpenTool,
    BrowserClick: browserClickTool,
    BrowserType: browserTypeTool,
    BrowserEval: browserEvalTool,
    run_script: { inputSchema: zodSchema(runScriptInputSchema) },
    Task: { inputSchema: taskInputJsonSchema },
    BrowserScreenshot: browserScreenshotTool,
    BrowserRead: browserReadTool,
    BrowserBack: browserBackTool,
    BrowserForward: browserForwardTool,
    BrowserReload: browserReloadTool,
    BrowserReadDom: browserReadDomTool,
    BrowserClose: browserCloseTool,
    ChromeRelayListTabs: chromeRelayListTabsTool,
    ChromeRelayNavigate: chromeRelayNavigateTool,
    ChromeRelayClick: chromeRelayClickTool,
    ChromeRelayType: chromeRelayTypeTool,
    ChromeRelayScreenshot: chromeRelayScreenshotTool,
    ChromeRelayRead: chromeRelayReadTool,
    ChromeRelayReadDom: chromeRelayReadDomTool,
    ChromeRelayEval: chromeRelayEvalTool,
    ChromeRelayScroll: chromeRelayScrollTool,
    ChromeRelayUpload: chromeRelayUploadTool,
    ChromeRelayBack: chromeRelayBackTool,
    ChromeRelayForward: chromeRelayForwardTool,
    ChromeRelayCloseTab: chromeRelayCloseTabTool,
} as Record<string, { inputSchema: unknown }>;

describe('native tool input validation fixture (Go native_validate.go)', () => {
    it('lists each schema key in order', async () => {
        expect(Object.keys(fixture.keys).sort()).toEqual(Object.keys(tools).sort());
        for (const [name, keys] of Object.entries(fixture.keys)) {
            const js = (await asSchema(tools[name].inputSchema as never).jsonSchema) as { properties: Record<string, unknown> };
            expect(Object.keys(js.properties), name).toEqual(keys);
        }
    });

    it.each(fixture.cases.map((c, i) => [i, c] as const))('case %i', async (_i, c) => {
        const r = await safeValidateTypes({ value: c.input, schema: tools[c.tool].inputSchema as never });
        if (c.output === null) {
            expect(r.success).toBe(false);
        } else {
            expect(r.success).toBe(true);
            if (r.success) expect(JSON.stringify(r.value)).toBe(JSON.stringify(c.output));
        }
    });
});

// G165: for inputs zod refuses, Go writes the error text the model sees
// (native_issues.go): getErrorMessage(cause), which is the issues as
// JSON.stringify(issues, null, 2).
const issuesFixture = JSON.parse(
    readFileSync(path.join(__dirname, '../../server-go/internal/turns/testdata/native_issues.json'), 'utf8'),
) as { cases: Array<{ tool: string; input: unknown; issues: unknown[] }> };

describe('native tool input issues fixture (Go native_issues.go)', () => {
    it('matches what zod answers for every case', async () => {
        expect(issuesFixture.cases.length).toBeGreaterThan(1000);
        const wrong: string[] = [];
        for (const [i, c] of issuesFixture.cases.entries()) {
            const r = await safeValidateTypes({ value: c.input, schema: tools[c.tool].inputSchema as never });
            const cause = r.success ? 'accepted' : getErrorMessage(r.error.cause);
            if (cause !== JSON.stringify(c.issues, null, 2)) wrong.push(`case ${i} ${c.tool}: ${cause}`);
        }
        expect(wrong.slice(0, 5)).toEqual([]);
    });
});
