/**
 * The MCP SDK, loaded on first use. Evaluating it builds hundreds of zod
 * schemas (~8 MB of heap) that a server with no MCP server configured, or
 * one behind the Go server (which runs MCP itself), never touches.
 */
export async function loadMcpSdk(): Promise<McpSdk> {
    sdk ??= (async () => {
        const [client, stdio, streamableHttp, sse, types, auth, errors] = await Promise.all([
            import('@modelcontextprotocol/sdk/client/index.js'),
            import('@modelcontextprotocol/sdk/client/stdio.js'),
            import('@modelcontextprotocol/sdk/client/streamableHttp.js'),
            import('@modelcontextprotocol/sdk/client/sse.js'),
            import('@modelcontextprotocol/sdk/types.js'),
            import('@modelcontextprotocol/sdk/client/auth.js'),
            import('@modelcontextprotocol/sdk/server/auth/errors.js'),
        ]);
        acceptDatedProtocolVersions(types.SUPPORTED_PROTOCOL_VERSIONS);
        loaded = {
            Client: client.Client,
            StdioClientTransport: stdio.StdioClientTransport,
            StreamableHTTPClientTransport: streamableHttp.StreamableHTTPClientTransport,
            SSEClientTransport: sse.SSEClientTransport,
            ResourceListChangedNotificationSchema: types.ResourceListChangedNotificationSchema,
            ResourceUpdatedNotificationSchema: types.ResourceUpdatedNotificationSchema,
            McpError: types.McpError,
            auth: auth.auth,
            InvalidGrantError: errors.InvalidGrantError,
            InvalidClientError: errors.InvalidClientError,
            ServerError: errors.ServerError,
            OAuthError: errors.OAuthError,
        };
        return loaded;
    })();
    return sdk;
}

/**
 * MCP revisions are named by date (YYYY-MM-DD). The SDK's Client refuses a
 * server whose initialize answer names one it does not list ("Server's
 * protocol version is not supported"), so a server on a newer (or older)
 * revision never connects though the methods Alma uses are the same in
 * every one. Its check is `SUPPORTED_PROTOCOL_VERSIONS.includes(v)`, so the
 * list also takes any dated version (Discord: LagunAPaTa).
 */
export function acceptDatedProtocolVersions(list: string[]): void {
    const known = list.includes.bind(list);
    Object.defineProperty(list, 'includes', {
        configurable: true,
        value: (v: unknown, from?: number) =>
            known(v as string, from) || (typeof v === 'string' && DATED_PROTOCOL_VERSION.test(v)),
    });
}

const DATED_PROTOCOL_VERSION = /^\d{4}-\d{2}-\d{2}$/;

export interface McpSdk {
    Client: typeof import('@modelcontextprotocol/sdk/client/index.js').Client;
    StdioClientTransport: typeof import('@modelcontextprotocol/sdk/client/stdio.js').StdioClientTransport;
    StreamableHTTPClientTransport: typeof import('@modelcontextprotocol/sdk/client/streamableHttp.js').StreamableHTTPClientTransport;
    SSEClientTransport: typeof import('@modelcontextprotocol/sdk/client/sse.js').SSEClientTransport;
    ResourceListChangedNotificationSchema: typeof import('@modelcontextprotocol/sdk/types.js').ResourceListChangedNotificationSchema;
    ResourceUpdatedNotificationSchema: typeof import('@modelcontextprotocol/sdk/types.js').ResourceUpdatedNotificationSchema;
    McpError: typeof import('@modelcontextprotocol/sdk/types.js').McpError;
    auth: typeof import('@modelcontextprotocol/sdk/client/auth.js').auth;
    InvalidGrantError: typeof import('@modelcontextprotocol/sdk/server/auth/errors.js').InvalidGrantError;
    InvalidClientError: typeof import('@modelcontextprotocol/sdk/server/auth/errors.js').InvalidClientError;
    ServerError: typeof import('@modelcontextprotocol/sdk/server/auth/errors.js').ServerError;
    OAuthError: typeof import('@modelcontextprotocol/sdk/server/auth/errors.js').OAuthError;
}

let sdk: Promise<McpSdk> | undefined;
let loaded: McpSdk | undefined;

/** The SDK, for code that runs only after loadMcpSdk() (it holds a Client). */
export function mcpSdk(): McpSdk {
    if (!loaded) throw new Error('MCP SDK used before loadMcpSdk()');
    return loaded;
}
