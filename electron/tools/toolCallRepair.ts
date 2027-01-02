import { NoSuchToolError, type ToolCallRepairFunction, type ToolSet } from 'ai';
import { jsonrepair } from 'jsonrepair';
import { bashInput, hasBashTimeoutAlias } from './bashInput';

/**
 * Self-healing for malformed tool calls.
 *
 * Weaker models (e.g. composer-2.5-fast via plugin providers) frequently emit
 * tool calls with recoverable mistakes: numeric params as strings ("50" for
 * head_limit/offset/limit), wrong-but-obvious param names (path instead of
 * file_path, glob_pattern instead of pattern), or a missing required field
 * that has a safe generic default (WebFetch prompt). Bouncing the validation
 * error back to the model burns a round-trip and these models often fail the
 * retry the same way — so instead repair the call deterministically against
 * the tool's JSON Schema.
 *
 * Wired into streamText via repairToolCall (chat + subagent
 * paths) and into POST /api/tools/invoke (PTC sandbox / CLI / MCP bridge).
 */

type JsonSchemaLike = {
    type?: string | string[];
    properties?: Record<string, JsonSchemaLike>;
    required?: string[];
    items?: JsonSchemaLike | JsonSchemaLike[];
    anyOf?: JsonSchemaLike[];
    oneOf?: JsonSchemaLike[];
    allOf?: JsonSchemaLike[];
    enum?: unknown[];
    [key: string]: unknown;
};

export type HealResult = {
    input: Record<string, unknown>;
    changed: boolean;
    /** Human-readable summary of each applied fix, for logging. */
    notes: string[];
};

/** Lowercase and strip separators so filePath / file_path / FILE-PATH all match. */
const normalizeKey = (key: string): string => key.toLowerCase().replace(/[^a-z0-9]/g, '');

/**
 * Common wrong parameter names → candidate canonical names, keyed by
 * normalized form. Only applied when the wrong key is NOT a schema property
 * and the candidate IS one, so e.g. Grep's real `path` param is never touched
 * while Read's `path` heals to `file_path`.
 */
const KEY_ALIASES: Record<string, string[]> = {
    path: ['file_path'],
    file: ['file_path'],
    filename: ['file_path'],
    targetfile: ['file_path'],
    targetpath: ['file_path'],
    absolutepath: ['file_path'],
    startline: ['offset'],
    fromline: ['offset'],
    numlines: ['limit'],
    maxlines: ['limit'],
    linecount: ['limit'],
    globpattern: ['pattern'],
    searchpattern: ['pattern'],
    glob: ['pattern'],
    regex: ['pattern'],
    regexp: ['pattern'],
    keyword: ['pattern', 'query'],
    query: ['pattern'],
    targetdirectory: ['path'],
    directory: ['path'],
    dir: ['path'],
    folder: ['path'],
    caseinsensitive: ['i'],
    ignorecase: ['i'],
    linenumbers: ['n'],
    showlinenumbers: ['n'],
    aftercontext: ['a'],
    beforecontext: ['b'],
    context: ['c'],
    contextlines: ['c'],
    include: ['glob'],
    filepattern: ['glob'],
    globfilter: ['glob'],
    uri: ['url'],
    link: ['url'],
    maxresults: ['head_limit', 'limit'],
    maxcount: ['head_limit', 'limit'],
    cmd: ['command'],
    shellcommand: ['command'],
    bashcommand: ['command'],
    script: ['command'],
    desc: ['description'],
    summary: ['description'],
    background: ['run_in_background'],
    async: ['run_in_background'],
    shellid: ['shell_id', 'bash_id'],
    bashid: ['bash_id', 'shell_id'],
    id: ['bash_id', 'shell_id', 'task_id'],
    skillname: ['skill'],
    name: ['skill'],
    contents: ['content'],
    body: ['content'],
    text: ['content'],
    data: ['content'],
    oldstr: ['old_string'],
    oldtext: ['old_string'],
    original: ['old_string'],
    originalstring: ['old_string'],
    targetstring: ['old_string'],
    searchtext: ['old_string'],
    find: ['old_string'],
    before: ['old_string'],
    search: ['old_string', 'pattern', 'query'],
    newstr: ['new_string'],
    newtext: ['new_string'],
    replacement: ['new_string'],
    replacementstring: ['new_string'],
    replacetext: ['new_string'],
    replace: ['new_string'],
    updated: ['new_string'],
    after: ['new_string'],
    all: ['replace_all'],
    global: ['replace_all'],
};

/** Common wrong tool names → candidate canonical tool names (normalized keys). */
const TOOL_NAME_ALIASES: Record<string, string[]> = {
    readfile: ['Read'],
    readfilecontent: ['Read'],
    openfile: ['Read'],
    viewfile: ['Read'],
    getfile: ['Read'],
    showfile: ['Read'],
    cat: ['Read'],
    writefile: ['Write'],
    writetofile: ['Write'],
    createfile: ['Write'],
    savefile: ['Write'],
    createorupdatefile: ['Write'],
    editfile: ['Edit'],
    strreplace: ['Edit'],
    strreplaceeditor: ['Edit'],
    searchreplace: ['Edit'],
    replaceinfile: ['Edit'],
    patchfile: ['Edit'],
    modifyfile: ['Edit'],
    updatefile: ['Edit'],
    grepsearch: ['Grep'],
    ripgrep: ['Grep'],
    rg: ['Grep'],
    searchcontent: ['Grep'],
    searchtext: ['Grep'],
    findinfiles: ['Grep'],
    textsearch: ['Grep'],
    findfiles: ['Glob'],
    listfiles: ['Glob'],
    searchfiles: ['Glob'],
    globfiles: ['Glob'],
    globsearch: ['Glob'],
    fileglob: ['Glob'],
    fetch: ['WebFetch'],
    fetchurl: ['WebFetch'],
    searchweb: ['WebSearch'],
    googlesearch: ['WebSearch'],
    internetsearch: ['WebSearch'],
    shell: ['Bash'],
    terminal: ['Bash'],
    runcommand: ['Bash'],
    bashcommand: ['Bash'],
    exec: ['Bash'],
    execute: ['Bash'],
    executecommand: ['Bash'],
    runbash: ['Bash'],
    runshell: ['Bash'],
    runterminalcommand: ['Bash'],
    runcmd: ['Bash'],
    useskill: ['Skill'],
    invokeskill: ['Skill'],
    loadskill: ['Skill'],
    runskill: ['Skill'],
};

const summarizeFirstLine = (raw: unknown, maxRunes: number, fallback: string, minRunes = 1): string => {
    if (typeof raw !== 'string') return fallback;
    const first = raw
        .split(/\r?\n/)
        .map(line => line.trim().replace(/\s+/g, ' '))
        .find(line => line.length > 0);
    if (!first) return fallback;
    const chars = Array.from(first);
    if (chars.length < minRunes) return fallback;
    if (chars.length <= maxRunes) return first;
    return `${chars.slice(0, maxRunes - 3).join('')}...`;
};

/**
 * Safe generic values for required fields that models chronically omit.
 * Keyed by tool name; only used when the field is required and still missing
 * (or blank/null) after key renames, so it can never override a real value.
 * Returning undefined leaves the field unset.
 */
const REQUIRED_FALLBACKS: Record<string, Record<string, (input: Record<string, unknown>) => unknown>> = {
    WebFetch: {
        prompt: input =>
            typeof input.url === 'string' && input.url
                ? `Extract the main content of ${input.url} as concise markdown.`
                : 'Extract the main content of this page as concise markdown.',
    },
    Bash: {
        description: input =>
            typeof input.command === 'string' && input.command.trim() !== ''
                ? summarizeFirstLine(input.command, 80, 'Run shell command')
                : undefined,
    },
    Task: {
        description: input =>
            typeof input.prompt === 'string' && input.prompt.trim() !== ''
                ? summarizeFirstLine(input.prompt, 80, 'Run subtask', 3)
                : undefined,
    },
};

const collectCandidateTypes = (prop: JsonSchemaLike | undefined): Set<string> => {
    const types = new Set<string>();
    const visit = (node: JsonSchemaLike | undefined) => {
        if (!node || typeof node !== 'object') return;
        if (typeof node.type === 'string') types.add(node.type);
        else if (Array.isArray(node.type)) for (const t of node.type) if (typeof t === 'string') types.add(t);
        for (const combiner of [node.anyOf, node.oneOf, node.allOf]) {
            if (Array.isArray(combiner)) for (const branch of combiner) visit(branch);
        }
    };
    visit(prop);
    return types;
};

const matchesType = (value: unknown, type: string): boolean => {
    switch (type) {
        case 'string':
            return typeof value === 'string';
        case 'number':
            return typeof value === 'number';
        case 'integer':
            return typeof value === 'number' && Number.isInteger(value);
        case 'boolean':
            return typeof value === 'boolean';
        case 'array':
            return Array.isArray(value);
        case 'object':
            return typeof value === 'object' && value !== null && !Array.isArray(value);
        case 'null':
            return value === null;
        default:
            return false;
    }
};

const NUMERIC_RE = /^[+-]?(\d+\.?\d*|\.\d+)$/;

/** Coerce a value toward one of the schema-declared types. Returns the original value when no safe coercion applies. */
const coerceValue = (value: unknown, prop: JsonSchemaLike | undefined): unknown => {
    if (!prop) return value;
    const types = collectCandidateTypes(prop);
    if (types.size === 0) return value;
    for (const t of types) if (matchesType(value, t)) return maybeFixEnumCase(value, prop);

    if (typeof value === 'string') {
        const trimmed = value.trim();
        if ((types.has('number') || types.has('integer')) && NUMERIC_RE.test(trimmed)) {
            const num = Number(trimmed);
            if (Number.isFinite(num) && (!types.has('integer') || types.has('number') || Number.isInteger(num))) {
                return num;
            }
        }
        if (types.has('boolean')) {
            const lower = trimmed.toLowerCase();
            if (['true', '1', 'yes', 'on'].includes(lower)) return true;
            if (['false', '0', 'no', 'off'].includes(lower)) return false;
        }
        if (types.has('array') && trimmed.startsWith('[')) {
            try {
                const parsed = JSON.parse(trimmed);
                if (Array.isArray(parsed)) return parsed;
            } catch {
                // not JSON — leave the string as-is
            }
        }
        if (types.has('object') && trimmed.startsWith('{')) {
            try {
                const parsed = JSON.parse(trimmed);
                if (typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed)) return parsed;
            } catch {
                // not JSON — leave the string as-is
            }
        }
        return maybeFixEnumCase(value, prop);
    }

    if (types.has('string') && (typeof value === 'number' || typeof value === 'boolean')) {
        return String(value);
    }

    return value;
};

/** Fix wrong-cased enum strings, e.g. output_mode: 'Content' → 'content'. */
const maybeFixEnumCase = (value: unknown, prop: JsonSchemaLike): unknown => {
    if (typeof value !== 'string' || !Array.isArray(prop.enum)) return value;
    if (prop.enum.includes(value)) return value;
    const match = prop.enum.find(candidate => typeof candidate === 'string' && candidate.toLowerCase() === value.toLowerCase());
    return match !== undefined ? match : value;
};

const isProtoKey = (key: string): boolean => key === '__proto__' || key === 'constructor' || key === 'prototype';

const isPlainObject = (value: unknown): value is Record<string, unknown> => {
    if (typeof value !== 'object' || value === null || Array.isArray(value)) return false;
    const proto = Object.getPrototypeOf(value);
    return proto === Object.prototype || proto === null;
};

const hasProtoKeyDeep = (value: unknown, seen = new Set<unknown>()): boolean => {
    if (typeof value !== 'object' || value === null) return false;
    if (seen.has(value)) return false;
    seen.add(value);
    if (Array.isArray(value)) return value.some(item => hasProtoKeyDeep(item, seen));
    for (const key of Object.keys(value)) {
        if (isProtoKey(key) || hasProtoKeyDeep((value as Record<string, unknown>)[key], seen)) {
            return true;
        }
    }
    return false;
};

/**
 * Wrapper keys models leak when they embed an OpenAI/Anthropic/MCP envelope
 * inside a tool call's arguments (e.g. `{"arguments": "{\"command\": ...}"}`).
 * Only unwrapped when the key is not a property (or alias) of the tool's own
 * schema and the unwrapped object contains at least one schema-matching key.
 */
const WRAPPER_KEYS = new Set(['arguments', 'args', 'parameters', 'params', 'input', 'kwargs']);
const MAX_UNWRAP_DEPTH = 2;

const stripMarkdownFence = (s: string): string => {
    const m = /^```(?:json|jsonc|json5)?[ \t]*\r?\n([\s\S]*?)\r?\n?```$/i.exec(s);
    return m ? m[1].trim() : s;
};

/**
 * Trim excess trailing `}` (e.g. `{"command":"ls"}}`) or append up to 2 missing
 * closing `}` when the object stopped cleanly outside a string literal.
 */
const normalizeObjectBraces = (s: string): string | null => {
    if (!s.startsWith('{')) return null;
    let inStr: '"' | "'" | null = null;
    let escaped = false;
    let depth = 0;
    let firstBalancedEnd = -1;
    for (let i = 0; i < s.length; i++) {
        const c = s[i];
        if (inStr) {
            if (escaped) {
                escaped = false;
            } else if (c === '\\') {
                escaped = true;
            } else if (c === inStr) {
                inStr = null;
            }
            continue;
        }
        if (c === '"' || c === "'") {
            inStr = c;
        } else if (c === '{') {
            depth++;
        } else if (c === '}') {
            depth--;
            if (depth === 0) {
                firstBalancedEnd = i + 1;
                break;
            }
            if (depth < 0) return null;
        }
    }
    if (firstBalancedEnd > 0) {
        const tail = s.slice(firstBalancedEnd).trim();
        if (tail === '' || /^\}+$/u.test(tail)) {
            return s.slice(0, firstBalancedEnd);
        }
        return null;
    }
    if (!inStr && depth > 0 && depth <= 2) {
        const last = s[s.length - 1];
        if (last === '"' || last === "'" || last === ']' || last === '}' || (last >= '0' && last <= '9') || last === 'e' || last === 'l') {
            return s + '}'.repeat(depth);
        }
    }
    return null;
};

const parseObjectStrictSafe = (s: string): Record<string, unknown> | null => {
    let sawProto = false;
    try {
        const parsed = JSON.parse(s, (key, value) => {
            if (isProtoKey(key)) {
                sawProto = true;
                return undefined;
            }
            return value;
        });
        if (!sawProto && typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed)) {
            return parsed as Record<string, unknown>;
        }
    } catch {
        // ignore
    }
    return null;
};

const isHexByte = (c: string): boolean => (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');

/**
 * Inside quoted string literals, preserve invalid backslash escapes (such as
 * regex `\d`, `\s`, `\(` or Windows `C:\Users`) by doubling the backslash
 * instead of letting `jsonrepair` silently strip it, and escape raw ASCII
 * control characters (`\n`, `\r`, `\t`, etc.).
 */
export const sanitizeRelaxedStringLiterals = (s: string): string => {
    let out = '';
    let inStr: '"' | "'" | null = null;
    let changed = false;
    let lastFlush = 0;
    for (let i = 0; i < s.length; i++) {
        const c = s[i];
        if (inStr) {
            if (c === '\\') {
                if (i + 1 < s.length) {
                    const next = s[i + 1];
                    if (next === inStr || next === '\\' || next === '/' || next === 'b' || next === 'f' || next === 'n' || next === 'r' || next === 't') {
                        i++;
                        continue;
                    }
                    if (
                        next === 'u' &&
                        i + 5 < s.length &&
                        isHexByte(s[i + 2]) &&
                        isHexByte(s[i + 3]) &&
                        isHexByte(s[i + 4]) &&
                        isHexByte(s[i + 5])
                    ) {
                        i += 5;
                        continue;
                    }
                }
                out += s.slice(lastFlush, i) + '\\\\';
                lastFlush = i + 1;
                changed = true;
                continue;
            }
            if (c === inStr) {
                inStr = null;
                continue;
            }
            const code = c.charCodeAt(0);
            if (code < 0x20) {
                const rep =
                    code === 0x0a ? '\\n' : code === 0x0d ? '\\r' : code === 0x09 ? '\\t' : `\\u00${code.toString(16).padStart(2, '0')}`;
                out += s.slice(lastFlush, i) + rep;
                lastFlush = i + 1;
                changed = true;
            }
            continue;
        }
        if (c === '"' || c === "'") {
            inStr = c;
        }
    }
    if (!changed) return s;
    return out + s.slice(lastFlush);
};

const tryParseRelaxedObject = (raw: string): Record<string, unknown> | null => {
    const unfenced = stripMarkdownFence(raw.trim());
    const candidate = normalizeObjectBraces(unfenced);
    if (!candidate) return null;
    const strict = parseObjectStrictSafe(candidate);
    if (strict) return strict;
    const sanitized = sanitizeRelaxedStringLiterals(candidate);
    if (sanitized !== candidate) {
        const sanitizedStrict = parseObjectStrictSafe(sanitized);
        if (sanitizedStrict) return sanitizedStrict;
    }
    try {
        const repaired = jsonrepair(sanitized);
        return parseObjectStrictSafe(repaired);
    } catch {
        return null;
    }
};

const parseRawInput = (rawInput: unknown): { parsed: Record<string, unknown> | null; reparsed: boolean; note?: string } => {
    if (typeof rawInput === 'string') {
        const trimmed = rawInput.trim();
        if (trimmed === '') return { parsed: {}, reparsed: true, note: 'recovered empty/invalid input as {}' };
        try {
            const parsed = JSON.parse(trimmed);
            if (typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed)) {
                return { parsed: parsed as Record<string, unknown>, reparsed: false };
            }
            if (typeof parsed === 'string') {
                const unwrapped = tryParseRelaxedObject(parsed);
                if (unwrapped) {
                    return { parsed: unwrapped, reparsed: true, note: 'recovered double-encoded JSON tool input' };
                }
            }
        } catch {
            const relaxed = tryParseRelaxedObject(trimmed);
            if (relaxed) {
                return { parsed: relaxed, reparsed: true, note: 'recovered malformed JSON tool input' };
            }
        }
        return { parsed: null, reparsed: false };
    }
    if (typeof rawInput === 'object' && rawInput !== null && !Array.isArray(rawInput)) {
        return { parsed: { ...(rawInput as Record<string, unknown>) }, reparsed: false };
    }
    if (rawInput === undefined || rawInput === null) return { parsed: {}, reparsed: false };
    return { parsed: null, reparsed: false };
};

const parseWrappedObject = (value: unknown): Record<string, unknown> | null => {
    if (isPlainObject(value)) {
        return hasProtoKeyDeep(value) ? null : { ...value };
    }
    if (typeof value === 'string') {
        const trimmed = value.trim();
        if (!trimmed) return null;
        const direct = tryParseRelaxedObject(trimmed);
        if (direct) return direct;
        try {
            const parsed = JSON.parse(trimmed);
            if (typeof parsed === 'string') {
                return tryParseRelaxedObject(parsed);
            }
        } catch {
            // ignore
        }
    }
    return null;
};

const keyMatchesSchema = (key: string, properties: Record<string, JsonSchemaLike>, normalizedToCanonical: Map<string, string>, toolName?: string): boolean => {
    if (Object.prototype.hasOwnProperty.call(properties, key)) return true;
    if (toolName === 'Bash' && hasBashTimeoutAlias({ [key]: true }) && Object.prototype.hasOwnProperty.call(properties, 'timeout_ms')) return true;
    const norm = normalizeKey(key);
    if (normalizedToCanonical.has(norm)) return true;
    if (Object.prototype.hasOwnProperty.call(KEY_ALIASES, norm)) {
        for (const candidate of KEY_ALIASES[norm]) {
            if (normalizedToCanonical.has(normalizeKey(candidate))) return true;
        }
    }
    return false;
};

const unwrapEnvelope = (
    parsed: Record<string, unknown>,
    properties: Record<string, JsonSchemaLike>,
    normalizedToCanonical: Map<string, string>,
    toolName?: string
): { unwrapped: Record<string, unknown>; keys: string[] } | null => {
    let cur = parsed;
    const unwrappedKeys: string[] = [];
    for (let depth = 0; depth < MAX_UNWRAP_DEPTH; depth++) {
        const keys = Object.keys(cur);
        if (keys.length !== 1) break;
        const outerKey = keys[0];
        if (!WRAPPER_KEYS.has(normalizeKey(outerKey))) break;
        if (keyMatchesSchema(outerKey, properties, normalizedToCanonical, toolName)) break;
        const inner = parseWrappedObject(cur[outerKey]);
        if (!inner) break;
        cur = inner;
        unwrappedKeys.push(outerKey);
    }
    if (unwrappedKeys.length === 0) return null;
    if (!Object.keys(cur).some(key => keyMatchesSchema(key, properties, normalizedToCanonical, toolName))) {
        return null;
    }
    return { unwrapped: cur, keys: unwrappedKeys };
};

/**
 * Deterministically repair a tool input against its JSON Schema:
 * recover malformed/relaxed JSON, unwrap leaked envelope keys (e.g.
 * `{"arguments": "{\"command\": ...}"}`), rename obviously-misnamed keys,
 * strip null optional fields, coerce scalar types, fix enum casing, and fill
 * curated fallbacks for missing required fields.
 */
export function healToolInput(schema: JsonSchemaLike | undefined, rawInput: unknown, toolName?: string): HealResult {
    const notes: string[] = [];
    const raw = parseRawInput(rawInput);
    const { reparsed, note } = raw;
    let parsed = raw.parsed;
    if (parsed === null) {
        return { input: {}, changed: false, notes };
    }
    if (reparsed && note) notes.push(note);

    const properties = schema?.properties && typeof schema.properties === 'object' ? schema.properties : undefined;
    if (!properties) {
        return { input: parsed, changed: reparsed, notes };
    }

    const normalizedToCanonical = new Map<string, string>();
    for (const propName of Object.keys(properties)) {
        normalizedToCanonical.set(normalizeKey(propName), propName);
    }

    const healed: Record<string, unknown> = {};
    let changed = reparsed;

    const envelope = unwrapEnvelope(parsed, properties, normalizedToCanonical, toolName);
    if (envelope) {
        parsed = envelope.unwrapped;
        changed = true;
        for (const k of envelope.keys) {
            notes.push(`unwrapped '${k}'`);
        }
    }

    // Bash's limit under its old name or another harness's, seconds and all (a
    // script's call has no schema to read it).
    if (toolName === 'Bash' && hasBashTimeoutAlias(parsed) && 'timeout_ms' in properties) {
        parsed = bashInput(parsed) as Record<string, unknown>;
        changed = true;
        notes.push("read the time limit as 'timeout_ms'");
    }

    // Pass 1: rename misnamed keys onto schema properties.
    for (const [key, value] of Object.entries(parsed)) {
        if (key in properties) {
            healed[key] = value;
            continue;
        }
        let target: string | undefined = normalizedToCanonical.get(normalizeKey(key));
        if (!target) {
            for (const candidate of KEY_ALIASES[normalizeKey(key)] ?? []) {
                const canonical = normalizedToCanonical.get(normalizeKey(candidate));
                if (canonical) {
                    target = canonical;
                    break;
                }
            }
        }
        if (target && !(target in parsed) && !(target in healed)) {
            healed[target] = value;
            changed = true;
            notes.push(`renamed '${key}' -> '${target}'`);
        } else {
            // Unknown key with no safe destination: keep it (zod strips unknowns).
            healed[key] = value;
        }
    }

    const required = Array.isArray(schema?.required) ? schema.required : [];
    const requiredSet = new Set(required);

    // Pass 2: strip null on optional non-nullable fields and coerce values toward declared types.
    for (const [key, value] of Object.entries(healed)) {
        const prop = properties[key];
        if (!prop) continue;
        if (value === null && !requiredSet.has(key)) {
            const types = collectCandidateTypes(prop);
            if (types.size > 0 && !types.has('null')) {
                delete healed[key];
                changed = true;
                notes.push(`stripped null optional '${key}'`);
                continue;
            }
        }
        const coerced = coerceValue(value, prop);
        if (coerced !== value) {
            healed[key] = coerced;
            changed = true;
            notes.push(`coerced '${key}' (${typeof value} -> ${Array.isArray(coerced) ? 'array' : typeof coerced})`);
        }
    }

    // Pass 3: fill curated fallbacks for still-missing (or blank/null) required fields.
    const fallbacks = toolName ? REQUIRED_FALLBACKS[toolName] : undefined;
    if (fallbacks) {
        for (const field of required) {
            const current = healed[field];
            const missing = current === undefined || current === null || (typeof current === 'string' && current.trim() === '');
            if (missing && fallbacks[field]) {
                const fb = fallbacks[field](healed);
                if (fb !== undefined) {
                    healed[field] = fb;
                    changed = true;
                    notes.push(`filled required '${field}' with fallback`);
                }
            }
        }
    }

    // Task.description enforces maxLength: 80; trim verbose descriptions rather than failing the call.
    if (toolName === 'Task' && typeof healed.description === 'string') {
        const collapsed = healed.description.trim().replace(/\s+/g, ' ');
        const chars = Array.from(collapsed);
        if (chars.length > 80) {
            healed.description = `${chars.slice(0, 77).join('')}...`;
            changed = true;
            notes.push("truncated 'description' to 80 chars");
        }
    }

    return { input: healed, changed, notes };
}

/** Resolve a wrong tool name (casing, separators, common aliases) to an available one. */
export function resolveToolName(requested: string, availableNames: string[]): string | null {
    if (availableNames.includes(requested)) return requested;
    const normalizedToCanonical = new Map<string, string>();
    for (const name of availableNames) {
        normalizedToCanonical.set(normalizeKey(name), name);
    }
    const requestedNorm = normalizeKey(requested);
    const direct = normalizedToCanonical.get(requestedNorm);
    if (direct) return direct;
    for (const candidate of TOOL_NAME_ALIASES[requestedNorm] ?? []) {
        const canonical = normalizedToCanonical.get(normalizeKey(candidate));
        if (canonical) return canonical;
    }
    // Gemini sometimes namespaces the name it calls ("default_api:AttemptCompletion",
    // "functions.Read"); retry with the bare name.
    const bare = stripToolNamespace(requested);
    if (bare !== requested) return resolveToolName(bare, availableNames);
    return null;
}

/** "default_api:AttemptCompletion" / "functions.Read" → the name after the last ':' or '.'. */
export function stripToolNamespace(name: string): string {
    const m = /^[A-Za-z0-9_-]+(?:[:.][A-Za-z0-9_-]+)*[:.]([A-Za-z0-9_-]+)$/.exec(name);
    return m ? m[1] : name;
}

/**
 * Extract the JSON Schema from an AI SDK tool's inputSchema. Both zodSchema()
 * and jsonSchema() wrappers expose a `.jsonSchema` getter; anything else
 * (raw zod, standard schema) returns undefined and healing is skipped.
 */
export function getToolInputJsonSchema(tool: unknown): JsonSchemaLike | undefined {
    const inputSchema = (tool as { inputSchema?: unknown } | null | undefined)?.inputSchema;
    if (!inputSchema || typeof inputSchema !== 'object') return undefined;
    const jsonSchema = (inputSchema as { jsonSchema?: unknown }).jsonSchema;
    if (jsonSchema && typeof jsonSchema === 'object') return jsonSchema as JsonSchemaLike;
    return undefined;
}

/**
 * streamText repairToolCall hook: heals NoSuchToolError (wrong
 * tool name) and InvalidToolInputError (wrong param names / types / missing
 * required with safe fallback). Returns null when nothing was repairable so
 * the original error flows back to the model unchanged.
 */
export const repairToolCall: ToolCallRepairFunction<ToolSet> = async ({ toolCall, tools, inputSchema, error }) => {
    try {
        let toolName = toolCall.toolName;
        if (NoSuchToolError.isInstance(error)) {
            const resolved = resolveToolName(toolName, Object.keys(tools));
            if (!resolved) return null;
            toolName = resolved;
        }

        const schema = (await inputSchema({ toolName })) as JsonSchemaLike;
        const { input, changed, notes } = healToolInput(schema, toolCall.input, toolName);
        const renamedTool = toolName !== toolCall.toolName;
        if (!renamedTool && !changed) return null;

        const summary = [...(renamedTool ? [`tool '${toolCall.toolName}' -> '${toolName}'`] : []), ...notes].join('; ');
        console.log(`[ToolCallRepair] healed ${toolCall.toolName} call: ${summary}`);

        return {
            ...toolCall,
            toolName,
            input: JSON.stringify(input),
        };
    } catch (repairError) {
        console.warn('[ToolCallRepair] repair attempt failed:', repairError);
        return null;
    }
};
