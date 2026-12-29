export interface ModelCapabilities {
    vision?: boolean;
    imageOutput?: boolean;
    /** Model natively supports function/tool calling */
    functionCalling?: boolean;
    /** Model supports function calling via XML middleware (when native functionCalling is false) */
    functionCallingViaXml?: boolean;
    jsonMode?: boolean;
    streaming?: boolean;
    reasoning?: boolean;
    /** Thinking levels the model offers; absent = the standard low…xhigh scale */
    reasoningLevels?: string[];
    /** ACP: the agent's thinking-depth values, set once it advertised them for the model */
    acpEffortLevels?: string[];
    /** ACP: the agent offers a Fast switch for the model (codex-acp "fast-mode"); the chat's Fast goes to it */
    acpFastMode?: boolean;
    /** Service tiers offered beyond the default; 'priority' = Fast mode */
    serviceTiers?: string[];
    /** The tier used when a chat makes no choice (e.g. the plugin's own Fast setting). */
    defaultServiceTier?: string;
    /** Model is an embedding model (for generating vector embeddings) */
    embedding?: boolean;
    contextWindow?: number;
    maxOutputTokens?: number;
    /** Unit prices in USD per million tokens. */
    pricing?: ModelPricing;
}

export interface ModelPricing {
    input?: number;
    output?: number;
    cacheRead?: number;
    cacheWrite?: number;
}

export interface ModelWithProvider {
    providerId: string;
    providerName: string;
    providerType:
        | 'openai'
        | 'anthropic'
        | 'google'
        | 'aihubmix'
        | 'openrouter'
        | 'deepseek'
        | 'copilot'
        | 'azure'
        | 'moonshot'
        | 'custom'
        | 'acp'
        | 'claude-subscription'
        | 'zai-coding-plan'
        | 'kimi-coding-plan'
        | 'opencode-go'
        | 'gemini-web';
    /** Custom provider icon: an @lobehub/icons brand id; only set for custom providers */
    providerIcon?: string | null;
    id: string;
    name: string;
    /** Optional model description/subtitle (e.g. ACP agents expose one per model). */
    description?: string;
    capabilities?: ModelCapabilities;
}

export interface ProviderModel {
    id: string;
    name: string;
    capabilities?: ModelCapabilities;
    isManual?: boolean;
    /** Per-model wire protocol for mixed-protocol providers such as OpenCode Go. */
    apiFormat?: 'openai-chat' | 'openai-responses' | 'anthropic';
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    providerOptions?: Record<string, any>; // AI SDK provider-specific options
    /** Per-model custom HTTP headers (JSON string) — merged over provider-level customHeaders. */
    customHeaders?: string | null;
    /** Per-model extra JSON body fields (JSON string) merged into every request body. */
    extraBody?: string | null;
    /** Override the provider-level image generation request mode. */
    imageGenerationMode?: 'sync' | 'async' | null;
}

export interface ModelWithCapabilities {
    id: string;
    name: string;
    capabilities: ModelCapabilities;
    /** Auto-detected capabilities from models.dev (without user overrides) */
    autoDetectedCapabilities?: ModelCapabilities;
    isManual?: boolean;
    apiFormat?: 'openai-chat' | 'openai-responses' | 'anthropic';
}

/** Model quota information */
export interface ModelQuota {
    /** Model name */
    name: string;
    /** Remaining percentage (0-100) */
    percentage: number;
    /** Reset time in ISO 8601 format */
    resetTime: string;
}

/** Account information for multi-account providers */
export interface ProviderAccountInfo {
    /** Unique identifier for this account */
    id: string;
    /** Account email address */
    email?: string;
    /** Display label for the account */
    label?: string;
    /** Avatar image URL (http(s) or data URI) */
    avatarUrl?: string;
    /** Whether this account is currently rate limited */
    isRateLimited?: boolean;
    /** Timestamp when rate limit expires (ms since epoch) */
    rateLimitResetAt?: number;
    /** Model quota information */
    quota?: {
        models: ModelQuota[];
        lastUpdated?: number;
    };
}

export interface ProviderConfig {
    id: string;
    name: string;
    type:
        | 'openai'
        | 'anthropic'
        | 'google'
        | 'aihubmix'
        | 'openrouter'
        | 'deepseek'
        | 'copilot'
        | 'azure'
        | 'moonshot'
        | 'custom'
        | 'acp'
        | 'claude-subscription'
        | 'zai-coding-plan'
        | 'kimi-coding-plan'
        | 'opencode-go'
        | 'cloudflare-ai-gateway'
        | 'ollama'
        | 'volcengine'
        | 'gemini-web'
        | 'plugin';
    apiKey: string;
    baseURL?: string | null;
    apiVersion?: string | null; // API version for Azure OpenAI
    isResponseAPI?: boolean | null; // Use Azure OpenAI Responses API instead of Chat Completions API
    useMaxCompletionTokens?: boolean | null; // Use max_completion_tokens instead of max_tokens for custom providers
    customHeaders?: string | null; // Custom HTTP headers in JSON format
    imageGenerationMode?: 'sync' | 'async' | null; // Whether image generation returns an image inline or an async task ID
    apiFormat?: 'openai-chat' | 'openai-responses' | 'anthropic' | null; // API format for custom providers
    // ACP (Agent Communication Protocol) provider fields
    acpCommand?: string | null; // The command to run (e.g., 'claude-code-acp', 'gemini')
    acpArgs?: string[] | null; // Command arguments (e.g., ['--experimental-acp'])
    acpMcpServerIds?: string[] | null; // IDs of MCP servers to include in session
    acpAuthMethodId?: string | null; // Authentication method ID for ACP provider (e.g., 'chatgpt', 'codex-api-key')
    acpApiProviderId?: string | null; // ID of a compatible API provider to use (e.g., Anthropic-compatible for Claude Code, OpenAI-compatible for Codex)
    // Model mapping for ACP providers using third-party APIs
    acpModelMapping?: {
        defaultModel?: string; // ANTHROPIC_MODEL
        opusModel?: string; // ANTHROPIC_DEFAULT_OPUS_MODEL
        sonnetModel?: string; // ANTHROPIC_DEFAULT_SONNET_MODEL
        haikuModel?: string; // ANTHROPIC_DEFAULT_HAIKU_MODEL
        subagentModel?: string; // CLAUDE_CODE_SUBAGENT_MODEL
    } | null;
    // GitHub Copilot multi-account: links this provider to a specific GitHub account
    copilotAccountId?: string | null;
    // Custom provider icon: an @lobehub/icons brand id (e.g. 'Mistral'); falls back to default when unset
    icon?: string | null;
    models: string[]; // Enabled model IDs (references availableModels)
    availableModels?: ProviderModel[]; // All available models with full data (single source of truth)
    enabled: boolean;
    createdAt: string;
    updatedAt: string;
    // Plugin provider fields
    pluginId?: string; // ID of the plugin that provides this provider
    authType?: 'none' | 'api-key' | 'oauth'; // Authentication type for plugin providers
    isAuthenticated?: boolean; // Whether the plugin provider is authenticated
    description?: string; // Provider description
    // Multi-account support for plugin providers
    supportsMultiAccount?: boolean; // Whether the provider supports multiple accounts
    accounts?: ProviderAccountInfo[]; // List of connected accounts
    // SDK type for plugin providers (determines proxy API support)
    sdkType?: 'openai' | 'google' | 'anthropic';
}

export interface APIChatMessage {
    role: 'system' | 'user' | 'assistant';
    content: string;
}

export interface ChatCompletionRequest {
    messages: APIChatMessage[];
    model: string;
    stream?: boolean;
    temperature?: number;
    max_tokens?: number;
}

export interface APIServerInfo {
    port: number | null;
    baseURL: string | null;
}
