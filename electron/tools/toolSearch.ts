import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { generateText } from 'ai';
import { mcpClientManager, buildMCPToolId } from '../mcp-client';
import { getEffectiveToolModel } from '../tool-model';
import { parseModelString } from '../model-utils';
import { getAIModelByProviderId } from '../ai-model';
import { builtInTools } from './builtInTools';
import crypto from 'node:crypto';
import { getPluginToolsInfo, pluginToolIdToApiName } from './pluginTools';
import { tagNativeTool } from './nativeTool';
import { toolHooksContext } from './toolHooks';
import { searchableBuiltins } from '../turn-skill-gate';

const TOOLSEARCH_CACHE_TTL_MS = 30 * 60 * 1000;

type CachedToolSearch = {
    expiresAt: number;
    value: z.infer<typeof toolSearchOutputSchema>;
};

const toolSearchCache = new Map<string, CachedToolSearch>();

function stableToolsSnapshotHash(mcpTools: MCPToolInfo[], pluginTools: PluginToolInfo[], builtinNames: string[]): string {
    const payload = {
        mcp: mcpTools.map(t => ({ id: t.id, name: t.name, serverName: t.serverName })).sort((a, b) => a.id.localeCompare(b.id)),
        plugin: pluginTools.map(t => ({ id: t.id, pluginId: t.pluginId })).sort((a, b) => a.id.localeCompare(b.id)),
        builtin: [...builtinNames].sort(),
    };

    return crypto.createHash('sha1').update(JSON.stringify(payload)).digest('hex');
}

function getCachedResult(cacheKey: string): z.infer<typeof toolSearchOutputSchema> | undefined {
    const cached = toolSearchCache.get(cacheKey);
    if (!cached) return undefined;
    if (Date.now() > cached.expiresAt) {
        toolSearchCache.delete(cacheKey);
        return undefined;
    }
    return cached.value;
}

function setCachedResult(cacheKey: string, value: z.infer<typeof toolSearchOutputSchema>): void {
    toolSearchCache.set(cacheKey, {
        expiresAt: Date.now() + TOOLSEARCH_CACHE_TTL_MS,
        value,
    });
}

// Tool type enum
const ToolType = z.enum(['builtin', 'mcp', 'plugin', 'all']);

// Input schema for tool search
const toolSearchInputSchema = z.object({
    query: z.string().min(1).describe('Search query to find tools - describe what you want to do or the type of tool you need'),
    type: ToolType.optional()
        .default('all')
        .describe('Filter by tool type: "builtin" for built-in tools, "mcp" for MCP server tools, "plugin" for plugin-registered tools, or "all" for all'),
    limit: z.number().int().positive().max(50).optional().default(20).describe('Maximum number of tools to return'),
});

// Tool result schema
const toolResultSchema = z.object({
    id: z.string(),
    name: z.string(),
    type: z.enum(['builtin', 'mcp', 'plugin']),
    description: z.string().optional(),
    serverName: z.string().optional(),
    pluginId: z.string().optional(),
    inputSchema: z.any().optional(),
});

// Output schema for tool search
const toolSearchOutputSchema = z.object({
    query: z.string(),
    found: z.number(),
    tools: z.array(toolResultSchema),
    reasoning: z.string().optional(),
    error: z.string().optional(),
});

// Built-in tool descriptions (core tools only — extended capabilities are skills)
const BUILTIN_TOOL_DESCRIPTIONS: Record<string, string> = {
    Bash: 'Run shell commands - useful when user asks to run commands, scripts, or system operations',
    BashOutput: 'Get output from running shell commands - useful for checking command results',
    KillShell: 'Terminate running shell commands - useful when user wants to stop a process',
    Read: 'Read file contents - useful when user mentions specific files or asks about file content',
    Write: 'Create or overwrite files - useful when user asks to create new files',
    Edit: 'Modify files using structured patches - useful when user asks to modify or edit code/files',
    Glob: 'Find files matching glob patterns - useful when user mentions file patterns or asks to find files',
    Grep: 'Search file contents with ripgrep - useful when user asks to search for text in files',
    Task: 'Launch sub-agents for complex multi-step tasks - useful for complex operations requiring multiple steps',
    TaskOutput: 'Get the output of a running or finished sub-agent task - pairs with Task',
    Skill: 'Invoke skills for extended capabilities (web search, memory, voice, todos, notebooks, etc.)',
    SlashCommand: 'Execute custom slash commands - useful when user types slash commands',
    ToolSearch: 'Search and discover available tools by name or description',
};

interface MCPToolInfo {
    id: string;
    name: string;
    description: string;
    serverName: string;
    inputSchema?: Record<string, unknown>;
}

/**
 * Get all available MCP tools
 */
function getMCPTools(): MCPToolInfo[] {
    const allMCPTools = mcpClientManager.getAllTools();
    return allMCPTools.map(({ serverName, tool: mcpTool }) => ({
        id: buildMCPToolId(serverName, mcpTool.name),
        name: mcpTool.name,
        description: mcpTool.description || `Tool from MCP server: ${serverName}`,
        serverName,
        inputSchema: mcpTool.inputSchema,
    }));
}

interface PluginToolInfo {
    id: string;
    name: string;
    pluginId: string;
    description: string;
}

/**
 * Build the tool search prompt
 */
function buildToolSearchPrompt(
    mcpTools: MCPToolInfo[],
    pluginTools: PluginToolInfo[],
    searchType: 'builtin' | 'mcp' | 'plugin' | 'all',
    builtinNames: string[]
): string {
    let toolDescriptions = '';

    // Add built-in tools
    if (searchType === 'builtin' || searchType === 'all') {
        const builtinDescriptions = builtinNames
            .map(name => `- ${name}: [builtin] ${BUILTIN_TOOL_DESCRIPTIONS[name] || `Built-in tool: ${name}`}`)
            .join('\n');
        toolDescriptions += `Built-in tools:\n${builtinDescriptions}`;
    }

    // Add MCP tools
    if ((searchType === 'mcp' || searchType === 'all') && mcpTools.length > 0) {
        const mcpDescriptions = mcpTools.map(tool => `- ${tool.id}: [MCP:${tool.serverName}] ${tool.description}`).join('\n');
        if (toolDescriptions) {
            toolDescriptions += '\n\n';
        }
        toolDescriptions += `MCP tools:\n${mcpDescriptions}`;
    }

    // Add plugin tools — listed under their CALLABLE (API-safe) name. The internal
    // id ("pluginId.toolName") is not a valid tool name at runtime; returning it
    // made ToolSearch results uncallable and broke dynamic activation (which
    // checks the returned id against the catalog keys).
    if ((searchType === 'plugin' || searchType === 'all') && pluginTools.length > 0) {
        const pluginDescriptions = pluginTools.map(tool => `- ${pluginToolIdToApiName(tool.id)}: [plugin:${tool.pluginId}] ${tool.description}`).join('\n');
        if (toolDescriptions) {
            toolDescriptions += '\n\n';
        }
        toolDescriptions += `Plugin tools:\n${pluginDescriptions}`;
    }

    return `You are a tool search assistant. Your task is to find tools that match the user's search query.

Available tools:
${toolDescriptions}

Based on the search query, select all tools that are relevant. Return your response as a JSON object with:
- "tools": an array of tool IDs that match the search query
- "reasoning": a brief explanation of why these tools were selected

Guidelines:
1. Select tools that semantically match what the user is looking for
2. Include tools that could help accomplish the described task
3. If the query is broad, include multiple relevant tools
4. If no tools match, return an empty array
5. For MCP tools, use the full tool ID (e.g., "serverName__toolName")
6. For plugin tools, use the full tool ID exactly as listed (e.g., "plugin--pluginId--toolName")

Example responses:
- Query "file operations": {"tools": ["Read", "Write", "Edit", "Glob"], "reasoning": "These tools handle file reading, writing, editing, and searching"}
- Query "web scraping": {"tools": ["WebFetch", "WebSearch"], "reasoning": "WebFetch retrieves URL contents, WebSearch finds information online"}
- Query "run scripts": {"tools": ["Bash", "BashOutput"], "reasoning": "Bash executes shell commands, BashOutput retrieves their output"}
- Query "nothing related": {"tools": [], "reasoning": "No tools match this query"}`;
}

export const toolSearchTool = tool({
    description: `Search and discover available tools using semantic search.
Use this tool to find relevant tools when you need to:
- Discover what tools are available for a specific task
- Find MCP server tools by describing what you want to do
- Get tool definitions and input schemas before using them
- Explore capabilities across built-in and MCP tools

This tool uses AI to understand your query and find matching tools semantically.`,
    inputSchema: zodSchema(toolSearchInputSchema),
    outputSchema: zodSchema(toolSearchOutputSchema),
    execute: async ({ query, type = 'all', limit = 20 }) => {
        try {
            // Get MCP tools
            const mcpTools = getMCPTools();

            // Get plugin tools
            const pluginTools = getPluginToolsInfo();

            // The built-ins the turn can call (ToolSearch itself excluded): a tool left
            // out of the turn's catalog (Skill with skills off) is never offered.
            const builtinNames = searchableBuiltins(Object.keys(builtInTools), toolHooksContext.getContext()?.toolCatalog);
            const toolsHash = stableToolsSnapshotHash(mcpTools, pluginTools, builtinNames);
            const cacheKey = `${type}|${limit}|${query.trim()}|${toolsHash}`;
            const cached = getCachedResult(cacheKey);
            if (cached) {
                return cached;
            }
            // Get tool model
            const toolModelResult = await getEffectiveToolModel();
            const toolModelString = toolModelResult.model ?? undefined;

            if (!toolModelString) {
                return {
                    query,
                    found: 0,
                    tools: [],
                    error: 'No tool model configured',
                };
            }

            const parsedModel = parseModelString(toolModelString);
            if (!parsedModel) {
                return {
                    query,
                    found: 0,
                    tools: [],
                    error: 'Invalid tool model format',
                };
            }

            const { providerId, modelId } = parsedModel;

            // Get AI model (handles both database and plugin providers)
            const aiModel = await getAIModelByProviderId(providerId, modelId, { minimalReasoning: true });
            if (!aiModel) {
                return {
                    query,
                    found: 0,
                    tools: [],
                    error: 'Tool model provider not available',
                };
            }

            // Build search prompt
            const systemPrompt = buildToolSearchPrompt(mcpTools, pluginTools, type, builtinNames);
            const result = await generateText({
                model: aiModel,
                instructions: systemPrompt,
                prompt: `Search query: "${query}"\n\nFind all tools that match this query and return as JSON.`,
            });

            // Parse response
            const responseText = result.text.trim();
            let parsed: { tools?: string[]; reasoning?: string };

            try {
                const jsonMatch = responseText.match(/\{[\s\S]*\}/);
                if (jsonMatch) {
                    parsed = JSON.parse(jsonMatch[0]);
                } else {
                    parsed = JSON.parse(responseText);
                }
            } catch {
                console.warn('[ToolSearch] Failed to parse response:', responseText);
                return {
                    query,
                    found: 0,
                    tools: [],
                    error: 'Failed to parse search results',
                };
            }

            // Build result tools with full info
            const selectedToolIds = parsed.tools || [];
            const mcpToolMap = new Map(mcpTools.map(t => [t.id, t]));
            // Index plugin tools by BOTH the callable API name and the internal id —
            // the search model may echo either form.
            const pluginToolMap = new Map(pluginTools.flatMap(t => [[pluginToolIdToApiName(t.id), t] as const, [t.id, t] as const]));
            const results: Array<z.infer<typeof toolResultSchema>> = [];

            const seenResultIds = new Set<string>();
            for (const toolId of selectedToolIds) {
                if (results.length >= limit) break;

                // Check if it's a built-in tool
                if (builtinNames.includes(toolId)) {
                    if (type === 'builtin' || type === 'all') {
                        results.push({
                            id: toolId,
                            name: toolId,
                            type: 'builtin',
                            description: BUILTIN_TOOL_DESCRIPTIONS[toolId],
                        });
                    }
                }
                // Check if it's an MCP tool
                else if (mcpToolMap.has(toolId)) {
                    if (type === 'mcp' || type === 'all') {
                        const mcpTool = mcpToolMap.get(toolId)!;
                        results.push({
                            id: mcpTool.id,
                            name: mcpTool.name,
                            type: 'mcp',
                            description: mcpTool.description,
                            serverName: mcpTool.serverName,
                            inputSchema: mcpTool.inputSchema,
                        });
                    }
                }
                // Check if it's a plugin tool
                else if (pluginToolMap.has(toolId)) {
                    if (type === 'plugin' || type === 'all') {
                        const pluginTool = pluginToolMap.get(toolId)!;
                        results.push({
                            // The CALLABLE name — matches the catalog key, so the model can
                            // invoke it directly and dynamic activation recognizes it.
                            id: pluginToolIdToApiName(pluginTool.id),
                            name: pluginTool.name,
                            type: 'plugin',
                            description: pluginTool.description,
                            pluginId: pluginTool.pluginId,
                        });
                    }
                }
            }

            const dedupedResults = results.filter(r => {
                if (seenResultIds.has(r.id)) return false;
                seenResultIds.add(r.id);
                return true;
            });

            const finalResult = {
                query,
                found: dedupedResults.length,
                tools: dedupedResults,
                reasoning: parsed.reasoning,
            };

            setCachedResult(cacheKey, finalResult);
            return finalResult;
        } catch (error) {
            const errorMessage = error instanceof Error ? error.message : 'Unknown error occurred';
            console.error('[ToolSearch] Error:', error);
            return {
                query,
                found: 0,
                tools: [],
                error: errorMessage,
            };
        }
    },
});

// go-bridge(turns): native_toolsearch.go runs this in a Go turn.
tagNativeTool(toolSearchTool, 'ToolSearch');
