/**
 * End-resource extractor.
 *
 * Uses the tool model (fast LLM) to read an assistant turn (text + tool calls)
 * and identify which file paths the user is meant to receive as the final
 * deliverable (vs intermediate scripts/temp files used to produce them).
 *
 * Why a model and not a fs-watcher / tool-input scan:
 * - tool-Write / tool-Edit only catches direct writes; misses Bash-driven artifacts
 *   (e.g. `node make_docx.js` writing /tmp/report.docx).
 * - Workspace snapshot diffs only catch in-workspace files.
 * - The assistant's final text knows what it intends to hand to the user. The
 *   model's job is to pick that out, ground it in real paths from tool calls,
 *   and discard intermediates.
 */

import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { UIMessage, generateText } from 'ai';
import { getEffectiveToolModel } from './tool-model';
import { parseModelString } from './model-utils';
import { getAIModelByProviderId } from './ai-model';
import type { AssistantEndResource } from './database-schema';

const MAX_RESOURCES = 8;
const MAX_TEXT_CHARS = 2000;
const MAX_TOOL_HINTS = 30;
const MAX_BASH_COMMAND_CHARS = 200;

interface ToolHint {
    kind: 'write' | 'edit' | 'bash';
    /** path (write/edit) or command summary (bash) */
    detail: string;
}

function collectToolHints(message: UIMessage): ToolHint[] {
    const hints: ToolHint[] = [];
    const parts = message.parts ?? [];
    for (const part of parts) {
        if (hints.length >= MAX_TOOL_HINTS) break;
        const tp = part as { type?: string; state?: string; input?: { file_path?: unknown; command?: unknown } };
        const isDone = tp.state === 'output-available' || tp.state === 'done';
        if (!isDone) continue;
        if (tp.type === 'tool-Write' && typeof tp.input?.file_path === 'string') {
            hints.push({ kind: 'write', detail: tp.input.file_path });
        } else if (tp.type === 'tool-Edit' && typeof tp.input?.file_path === 'string') {
            hints.push({ kind: 'edit', detail: tp.input.file_path });
        } else if (tp.type === 'tool-Bash' && typeof tp.input?.command === 'string') {
            const cmd = tp.input.command;
            const truncated = cmd.length > MAX_BASH_COMMAND_CHARS ? cmd.slice(0, MAX_BASH_COMMAND_CHARS) + '…' : cmd;
            hints.push({ kind: 'bash', detail: truncated });
        }
    }
    return hints;
}

function getAssistantText(message: UIMessage): string {
    const parts = message.parts ?? [];
    return parts
        .filter((part): part is { type: 'text'; text: string } => part.type === 'text')
        .map(part => part.text)
        .join('\n');
}

function expandHome(p: string): string {
    if (p === '~' || p.startsWith('~/')) return path.join(os.homedir(), p.slice(1));
    return p;
}

function isProbablyAbsolute(p: string): boolean {
    if (!p) return false;
    if (p.startsWith('/') || p.startsWith('~/') || p === '~') return true;
    // Windows drive letter
    if (/^[A-Za-z]:[/\\]/.test(p)) return true;
    return false;
}

async function fileExists(p: string): Promise<boolean> {
    try {
        await fs.access(p);
        return true;
    } catch {
        return false;
    }
}

export async function extractEndResources(message: UIMessage, workspacePath: string | null): Promise<AssistantEndResource[]> {
    if (message.role !== 'assistant') return [];

    const text = getAssistantText(message);
    if (text.trim().length < 20) return [];

    const toolHints = collectToolHints(message);

    const toolModelResult = await getEffectiveToolModel();
    const toolModelString = toolModelResult.model;
    if (!toolModelString) {
        console.log('[EndResources] No tool model configured, skipping');
        return [];
    }

    const parsed = parseModelString(toolModelString);
    if (!parsed) {
        console.log('[EndResources] Invalid tool model string, skipping');
        return [];
    }

    const aiModel = await getAIModelByProviderId(parsed.providerId, parsed.modelId, { minimalReasoning: true });
    if (!aiModel) {
        console.log('[EndResources] Tool model provider unavailable, skipping');
        return [];
    }

    const lastText = text.slice(-MAX_TEXT_CHARS);
    const hintsBlock = toolHints.length ? toolHints.map(h => `- [${h.kind}] ${h.detail}`).join('\n') : '(no file-touching tool calls in this turn)';
    const workspaceLine = workspacePath ? `\nWorkspace root (use to resolve relative paths): ${workspacePath}` : '';

    const systemPrompt = `You are an artifact extractor. Read an assistant's reply (and optional tool-call summary) and return ONLY the file paths that were produced for the user as **final deliverables** in this turn.

CRITICAL RULES:
1. Output absolute paths only. Resolve "~/..." against the home directory if obvious. If the workspace root is given and the assistant mentions a workspace-relative path (e.g. "src/foo.md"), you may join them.
2. Distinguish FINAL deliverables from INTERMEDIATES:
   - If the assistant wrote a script (e.g. helper.py, make_docx.js) AND used it to produce another file, only the produced file is the deliverable. Drop the script.
   - If the assistant wrote multiple final files (e.g. "I created A.md, B.md, C.md"), include all of them.
   - If the assistant only modified existing files as part of a code change request, those modified files ARE deliverables — include them.
   - Backups, exports, snapshots, dumps, and saved listings the assistant created for the user to keep or restore from (e.g. "备份清单在 X", "已导出到 Y", "saved a backup to Z") ARE final deliverables — include them even when the turn's main goal was an action (disabling something, cleanup, a migration) rather than producing a file. They are exactly what the user reaches for later.
3. Skip files the assistant only **read** or **referenced** (not produced/modified this turn).
4. Skip directories.
5. If the assistant produced nothing this turn (just answered a question, refused, asked a clarifying question), return an empty list.
6. Languages: the assistant message may be in any language (English / Chinese / Japanese / etc). Read it natively.
7. Do not invent paths. Every path you output should be either explicitly stated in the assistant's text or evident from the tool calls.
8. Maximum ${MAX_RESOURCES} paths. If more, pick the ones the assistant emphasizes as the deliverable.
9. For each resource, also write a "description": ONE short sentence (max ~12 words) telling the user what this file is / why they'd open it. Base it on the assistant's text, not guesses. Write it in the SAME language as the assistant's message. No trailing period needed. If you can't say anything beyond the filename, omit the field.

OUTPUT FORMAT (strict JSON):
{ "resources": [ { "path": "/absolute/path/to/file", "description": "..." }, ... ] }

If nothing qualifies, return: { "resources": [] }

EXAMPLES:

Assistant text: "I wrote a small Python script (\`/tmp/gen.py\`) and ran it to produce \`/tmp/report.docx\`. The report is ready."
Tool calls:
- [write] /tmp/gen.py
- [bash] python /tmp/gen.py
→ { "resources": [ { "path": "/tmp/report.docx", "description": "The generated report, ready to review" } ] }

Assistant text: "改好了，已经把 src/foo.md、src/bar.md 都加上了 frontmatter。"
Tool calls:
- [edit] src/foo.md
- [edit] src/bar.md
Workspace root: /Users/me/proj
→ { "resources": [ { "path": "/Users/me/proj/src/foo.md", "description": "已添加 frontmatter" }, { "path": "/Users/me/proj/src/bar.md", "description": "已添加 frontmatter" } ] }

Assistant text: "搞定啦，你点名的这些都已禁用，19/19 全部成功。备份清单在 \`/Users/me/.config/app/disable-backup-20260613.txt\`，建议重启一次。"
Tool calls:
- [bash] set -euo pipefail; backup="$HOME/.config/app/disable-backup-..."; cp ... "$backup"; launchctl disable ...
→ { "resources": [ { "path": "/Users/me/.config/app/disable-backup-20260613.txt", "description": "禁用项的备份清单，可据此恢复" } ] }

Assistant text: "Here's how the algorithm works..." (no tool calls, just explanation)
→ { "resources": [] }

Assistant text: "I'll need more info before I can do that."
→ { "resources": [] }`;

    const userPrompt = `Assistant message (last ${MAX_TEXT_CHARS} chars):
"""
${lastText}
"""

Tool calls in this turn (max ${MAX_TOOL_HINTS}):
${hintsBlock}${workspaceLine}

Return strict JSON.`;

    let rawText: string;
    try {
        const result = await generateText({
            model: aiModel,
            instructions: systemPrompt,
            prompt: userPrompt,
        });
        rawText = result.text.trim();
    } catch (err) {
        console.error('[EndResources] Tool-model call failed:', err);
        return [];
    }

    let parsedJson: { resources?: Array<{ path?: unknown; title?: unknown; description?: unknown }> };
    try {
        const jsonMatch = rawText.match(/\{[\s\S]*\}/);
        parsedJson = jsonMatch ? JSON.parse(jsonMatch[0]) : JSON.parse(rawText);
    } catch {
        console.warn('[EndResources] Failed to parse tool model response:', rawText.slice(0, 200));
        return [];
    }

    const candidates = Array.isArray(parsedJson?.resources) ? parsedJson.resources : [];
    const seen = new Set<string>();
    const validated: AssistantEndResource[] = [];

    for (const candidate of candidates) {
        if (validated.length >= MAX_RESOURCES) break;
        if (!candidate || typeof candidate.path !== 'string') continue;

        let p = candidate.path.trim();
        if (!p) continue;
        p = expandHome(p);

        // If still relative and we have a workspace, join it (defensive — the prompt
        // already asks for absolute, but model may slip).
        if (!isProbablyAbsolute(p) && workspacePath) {
            p = path.resolve(workspacePath, p);
        }
        if (!isProbablyAbsolute(p)) continue;

        // Verify the file actually exists. Tool models hallucinate paths; this
        // is the cheapest filter and catches the bulk of mistakes.
        if (!(await fileExists(p))) {
            console.log(`[EndResources] Skipping non-existent path: ${p}`);
            continue;
        }

        if (seen.has(p)) continue;
        seen.add(p);

        const title = typeof candidate.title === 'string' && candidate.title.trim() ? candidate.title.trim() : undefined;
        const description = typeof candidate.description === 'string' && candidate.description.trim() ? candidate.description.trim() : undefined;
        validated.push({ type: 'file', path: p, ...(title ? { title } : {}), ...(description ? { description } : {}) });
    }

    if (validated.length > 0) {
        console.log(`[EndResources] Extracted ${validated.length} resource(s)`);
    }
    return validated;
}
