package app

import (
	"slices"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// Web Search → MCP server lists connected servers that expose a web search
// tool (including Tavily, Keenable, Firecrawl, etc.) while excluding memory
// and non-web domain search servers (#1227).
func TestWSSearchServers(t *testing.T) {
	got := wsSearchServers([]api.CmpMCPTool{
		{ServerName: "Tavily", Name: "tavily_extract"},
		{ServerName: "Tavily", Name: "tavily_research"},
		{ServerName: "Tavily", Name: "tavily_search"},
		{ServerName: "keenable", Name: "fetch_page_content"},
		{ServerName: "keenable", Name: "search_web_pages"},
		{ServerName: "keenable", Name: "get_billing"},
		{ServerName: "firecrawl", Name: "firecrawl_search"},
		{ServerName: "magpie", Name: "web_search"},
		{ServerName: "memory", Name: "memory_search"},
		{ServerName: "memory", Name: "search_memories"},
		{ServerName: "github", Name: "search_repositories"},
		{ServerName: "github", Name: "code_search"},
		{ServerName: "local", Name: "brave_local_search"},
		{ServerName: "research", Name: "tavily_research"},
		{ServerName: "files", Name: "file_search"},
		{ServerName: "notion", Name: "notion_search"},
		{ServerName: "webhook", Name: "search_webhook"},
	})
	if want := []string{"Tavily", "firecrawl", "keenable", "magpie"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
