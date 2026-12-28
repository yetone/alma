package turnprep

import "github.com/yetone/alma/server-go/internal/jsonx"

// channelEffortSections is channel-effort.ts CHANNEL_SECTION_BY_SOURCE: the
// settings section a chat channel's own reasoning effort is under.
var channelEffortSections = map[string]string{
	"telegram":       "telegram",
	"telegram-group": "telegram",
	"discord":        "discord",
	"feishu":         "feishu",
	"lark":           "lark",
	"weixin":         "weixin",
	"raft":           "raft",
	"dingtalk":       "dingtalk", // Go's alone (yetone/alma-releases#960)
	"qq":             "qq",       // Go's alone
}

// channelEfforts is channel-effort.ts EFFORTS.
var channelEfforts = map[string]bool{"off": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true, "ultra": true, "persistent": true}

// ChannelEffortSource: source has a channel effort section (Feishu, Lark
// and Raft too, which have no channel prompt section: ChannelSource).
func ChannelEffortSource(source string) bool {
	_, ok := channelEffortSections[source]
	return ok
}

// ChannelEffort is channelReasoningEffort(source, settings) over the stored
// settings: the channel's Settings → Channels → Reasoning effort, nil when
// source is no channel's or the setting is unset or not an effort (G220).
func ChannelEffort(source string, settings *jsonx.Object) any {
	section, ok := channelEffortSections[source]
	if !ok || settings == nil {
		return nil
	}
	sec, ok := jsonx.AsObject(settings.Val(section))
	if !ok || sec == nil {
		return nil
	}
	if v, ok := sec.Val("reasoningEffort").(string); ok && channelEfforts[v] {
		return v
	}
	return nil
}
