import fs from 'node:fs/promises';
import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { resolveWorkspacePath, relativeToWorkspace, WORKSPACE_ROOT } from './utils';
import { getTodos, getTodosForThread, getCurrentThreadId } from './todoState';
import { toolHooksContext } from './toolHooks';
import { tagNativeTool } from './nativeTool';

const slashCommandInputSchema = z.object({
    command: z.string().min(1),
});

const slashCommandOutputSchema = z.object({
    command: z.string(),
    success: z.boolean(),
    output: z.string(),
});

const tokenize = (input: string): string[] => {
    const tokens: string[] = [];
    let current = '';
    let inQuotes = false;
    for (let i = 0; i < input.length; i++) {
        const char = input[i];
        if (char === '"') {
            inQuotes = !inQuotes;
            continue;
        }
        if (char === ' ' && !inQuotes) {
            if (current) {
                tokens.push(current);
                current = '';
            }
            continue;
        }
        current += char;
    }
    if (current) tokens.push(current);
    return tokens;
};

const handlePwd = () => relativeToWorkspace(WORKSPACE_ROOT) || '.';

const handleLs = async (pathArg?: string) => {
    const resolved = resolveWorkspacePath(pathArg ?? '.');
    const entries = await fs.readdir(resolved, { withFileTypes: true });
    return entries
        .slice(0, 200)
        .map(entry => `${entry.isDirectory() ? 'd' : '-'} ${entry.name}`)
        .join('\n');
};

const handleCat = async (pathArg?: string) => {
    if (!pathArg) {
        throw new Error('Usage: /cat <path>');
    }
    const resolved = resolveWorkspacePath(pathArg);
    const buffer = await fs.readFile(resolved, 'utf8');
    return buffer.slice(0, 2000);
};

const handleTodo = () => {
    // Use AsyncLocalStorage-based context for proper thread isolation
    const hooksContext = toolHooksContext.getContext();
    const threadId = hooksContext?.threadId ?? getCurrentThreadId();
    const todos = threadId ? getTodosForThread(threadId) : getTodos();
    if (!todos.length) return 'Todo list is empty.';
    return todos.map(todo => `- [${todo.status}] ${todo.content}`).join('\n');
};

const handlers: Record<string, (args: string[]) => Promise<string> | string> = {
    pwd: () => handlePwd(),
    ls: args => handleLs(args[0]),
    cat: args => handleCat(args[0]),
    todo: () => handleTodo(),
};

export const slashCommandTool = tool({
    description: 'Execute a built-in slash command starting with `/` (e.g. `/pwd`, `/ls`, `/cat`, `/todo`). Returns `{command, success, output}`.',
    inputSchema: zodSchema(slashCommandInputSchema),
    outputSchema: zodSchema(slashCommandOutputSchema),
    execute: async ({ command }) => {
        const trimmed = command.trim();
        if (!trimmed.startsWith('/')) {
            throw new Error('Slash commands must start with /.');
        }
        const withoutSlash = trimmed.slice(1);
        const [name, ...rest] = tokenize(withoutSlash);
        if (!name) {
            throw new Error('Missing slash command name.');
        }
        const handler = handlers[name];
        if (!handler) {
            return {
                command,
                success: false,
                output: `Unknown slash command: /${name}`,
            };
        }
        try {
            const result = await handler(rest);
            return {
                command,
                success: true,
                output: result,
            };
        } catch (error) {
            return {
                command,
                success: false,
                output: (error as Error).message,
            };
        }
    },
});

// go-bridge(turns): native_slash.go runs /pwd, /ls and /cat in a Go turn.
tagNativeTool(slashCommandTool, 'SlashCommand');
