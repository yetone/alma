import { taskTool } from './task';
import { taskOutputTool } from './taskOutput';
import { bashTool } from './bash';
import { globTool } from './glob';
import { grepTool } from './grep';
import { readTool } from './read';
import { editTool as strReplaceTool, hashlineEditTool } from './edit';
import { isHashlineEnabled } from './utils';
import { writeTool } from './write';
import { bashOutputTool } from './bashOutput';
import { killShellTool } from './killShell';
import { skillTool } from './skill';
import { slashCommandTool } from './slashCommand';
import { toolSearchTool } from './toolSearch';
import { attemptCompletionTool } from './attemptCompletion';
import { webSearchTool } from './webSearch';
import { webFetchTool } from './webFetch';
import {
    browserOpenTool,
    browserClickTool,
    browserTypeTool,
    browserScreenshotTool,
    browserReadTool,
    browserReadDomTool,
    browserBackTool,
    browserForwardTool,
    browserReloadTool,
    browserEvalTool,
    browserCloseTool,
} from './browser';
import {
    phoneBrowserOpenTool,
    phoneBrowserReadTool,
    phoneBrowserReadDomTool,
    phoneBrowserClickTool,
    phoneBrowserTypeTool,
    phoneBrowserScrollTool,
    phoneBrowserScreenshotTool,
    phoneBrowserBackTool,
    phoneBrowserCloseTool,
} from './phoneBrowser';
import {
    chromeRelayListTabsTool,
    chromeRelayNavigateTool,
    chromeRelayClickTool,
    chromeRelayTypeTool,
    chromeRelayScreenshotTool,
    chromeRelayReadTool,
    chromeRelayReadDomTool,
    chromeRelayEvalTool,
    chromeRelayScrollTool,
    chromeRelayBackTool,
    chromeRelayForwardTool,
    chromeRelayUploadTool,
    chromeRelayCloseTabTool,
} from './chromeRelay';
// Screenshot is now a skill (uses Bash + screencapture), not a built-in tool
import { widgetReadmeTool, widgetRendererTool, pieChartTool, barChartTool } from './generativeUI';
import { askUserQuestionTool } from './askUserQuestion';
import {
    presentationCreateTool,
    presentationExtractMaterialTool,
    presentationInspectTemplateTool,
    presentationListDesignsTool,
    presentationListIconsTool,
    presentationListLayoutsTool,
    presentationRenderTool,
    presentationReviewTool,
    presentationUpsertSlideTool,
    presentationValidateTool,
} from './presentation';
import { WORKSPACE_ROOT } from './utils';
import { wrapToolsWithHooks } from './toolHooks';

// Core built-in tools only — everything else is a skill
const rawBuiltInTools = {
    // Shell execution
    Bash: bashTool,
    BashOutput: bashOutputTool,
    KillShell: killShellTool,
    // File operations
    Read: readTool,
    Write: writeTool,
    // Swapped for the hashline tool by the getter below while the setting is on.
    Edit: strReplaceTool as typeof strReplaceTool | typeof hashlineEditTool,
    // File search
    Glob: globTool,
    Grep: grepTool,
    // Sub-tasks
    Task: taskTool,
    TaskOutput: taskOutputTool,
    // Skills & tools
    Skill: skillTool,
    ToolSearch: toolSearchTool,
    // Web (browser-based, high success rate)
    WebSearch: webSearchTool,
    WebFetch: webFetchTool,
    // Browser (visible, persistent browser for web interaction)
    BrowserOpen: browserOpenTool,
    BrowserClick: browserClickTool,
    BrowserType: browserTypeTool,
    BrowserScreenshot: browserScreenshotTool,
    BrowserRead: browserReadTool,
    BrowserReadDom: browserReadDomTool,
    BrowserBack: browserBackTool,
    BrowserForward: browserForwardTool,
    BrowserReload: browserReloadTool,
    BrowserEval: browserEvalTool,
    BrowserClose: browserCloseTool,
    // Phone browser (the paired phone's own WebView, phone network + sign-ins;
    // see the phone-browser skill for when each browser is the natural one)
    PhoneBrowserOpen: phoneBrowserOpenTool,
    PhoneBrowserRead: phoneBrowserReadTool,
    PhoneBrowserReadDom: phoneBrowserReadDomTool,
    PhoneBrowserClick: phoneBrowserClickTool,
    PhoneBrowserType: phoneBrowserTypeTool,
    PhoneBrowserScroll: phoneBrowserScrollTool,
    PhoneBrowserScreenshot: phoneBrowserScreenshotTool,
    PhoneBrowserBack: phoneBrowserBackTool,
    PhoneBrowserClose: phoneBrowserCloseTool,
    // Chrome Relay (control user's real Chrome browser via extension)
    ChromeRelayListTabs: chromeRelayListTabsTool,
    ChromeRelayNavigate: chromeRelayNavigateTool,
    ChromeRelayClick: chromeRelayClickTool,
    ChromeRelayType: chromeRelayTypeTool,
    ChromeRelayScreenshot: chromeRelayScreenshotTool,
    ChromeRelayRead: chromeRelayReadTool,
    ChromeRelayReadDom: chromeRelayReadDomTool,
    ChromeRelayEval: chromeRelayEvalTool,
    ChromeRelayScroll: chromeRelayScrollTool,
    ChromeRelayBack: chromeRelayBackTool,
    ChromeRelayForward: chromeRelayForwardTool,
    ChromeRelayUpload: chromeRelayUploadTool,
    ChromeRelayCloseTab: chromeRelayCloseTabTool,
    // Generative UI (interactive visualizations in chat)
    widgetReadme: widgetReadmeTool,
    widgetRenderer: widgetRendererTool,
    pieChart: pieChartTool,
    barChart: barChartTool,
    // System
    AttemptCompletion: attemptCompletionTool,
    SlashCommand: slashCommandTool,
    AskUserQuestion: askUserQuestionTool,
    // Durable, editable PowerPoint generation
    PresentationCreate: presentationCreateTool,
    PresentationUpsertSlide: presentationUpsertSlideTool,
    PresentationValidate: presentationValidateTool,
    PresentationRender: presentationRenderTool,
    PresentationReview: presentationReviewTool,
    PresentationInspectTemplate: presentationInspectTemplateTool,
    PresentationExtractMaterial: presentationExtractMaterialTool,
    PresentationListDesigns: presentationListDesignsTool,
    PresentationListIcons: presentationListIconsTool,
    PresentationListLayouts: presentationListLayoutsTool,
};

// Wrap all built-in tools with plugin hook triggers
export const builtInTools = wrapToolsWithHooks(rawBuiltInTools);

// Edit follows Settings → Tools → hashline edit on every read. (A getter in
// rawBuiltInTools does not survive wrapToolsWithHooks: it was read once at
// import, before settings load, so hashline mode kept the str_replace Edit
// while Read tagged lines.)
const wrappedStrReplaceEdit = builtInTools.Edit;
const wrappedHashlineEdit = wrapToolsWithHooks({ Edit: hashlineEditTool }).Edit;
Object.defineProperty(builtInTools, 'Edit', {
    get: () => (isHashlineEnabled() ? wrappedHashlineEdit : wrappedStrReplaceEdit),
    enumerable: true,
    configurable: true,
});

/** Both Edit tools builtInTools.Edit can return (go-bridge(turntools) catalog keys Edit / EditHashline). */
export const builtInEditTools = { strReplace: wrappedStrReplaceEdit, hashline: wrappedHashlineEdit };

export type BuiltInToolSet = typeof builtInTools;
export { WORKSPACE_ROOT };
