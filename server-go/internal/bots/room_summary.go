package bots

// A round of a room ends here: one bot reads what the members said since the
// human's last word and posts the conclusion as a message of its own.
//
// Nothing about who closes a round is stored: PR1 keeps the room's schema
// untouched, so an unset summarizer means "the first enabled member to have
// joined". The lock is in memory for the same reason it is not a column: a
// crash must not leave a room that can never be closed again.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Closed set of failure codes. The desktop button (PR2) and the CLI dispatch
// key off these, so a code never changes meaning once it ships.
const (
	// SummaryTooFewSpeakers: fewer than two members spoke this round.
	SummaryTooFewSpeakers = "too_few_speakers"
	// SummaryNoEnabledMember: the room has no member that could close it.
	SummaryNoEnabledMember = "no_enabled_member"
	// SummaryInFlight: a close is already running for this room.
	SummaryInFlight = "summary_in_flight"
	// SummaryFailed: the model call or the write into the room failed.
	SummaryFailed = "summary_failed"
	// SummaryTimeout: the model call ran out of time.
	SummaryTimeout = "summary_timeout"
	// SummaryBotNotInRoom: the asked-for bot is not an enabled member here.
	SummaryBotNotInRoom = "bot_not_in_room"
)

// SummaryKind marks the message that closes a round. The desktop reads it at
// the top level (metadata.kind), not inside metadata.personal.
const SummaryKind = "summary"

// SummaryError is a refusal a person can read: Code is for the client, Message
// is the one sentence shown as-is.
type SummaryError struct {
	Code    string `json:"error"`
	Message string `json:"message"`
}

func (e *SummaryError) Error() string { return e.Message }

// SummarizeResult is what POST /api/rooms/{threadId}/summarize answers.
type SummarizeResult struct {
	BotID     string `json:"botId"`
	BotName   string `json:"botName"`
	MessageID string `json:"messageId"`
	// EffectiveSummarizerID is the bot that actually closed, and Defaulted
	// says it was picked for the room rather than asked for by the caller.
	EffectiveSummarizerID string `json:"effectiveSummarizerId"`
	Defaulted             bool   `json:"defaulted"`
	// RoundStartFallback says the human's last word was not in the window any
	// more, so the whole window was treated as the round. Absent (false) means
	// the round was delimited exactly.
	RoundStartFallback bool   `json:"roundStartFallback,omitempty"`
	Kind               string `json:"kind"`
	Text               string `json:"text"`
}

// summaryInFlight is one flag per room thread. Read-only of the room's state:
// it is released by defer on every path (failure, timeout, panic).
var summaryInFlight sync.Map

func summaryRetryable(msg string) error {
	return &SummaryError{Code: SummaryFailed, Message: "收口失败：" + msg + "。可以重试，这不算消耗了一轮"}
}

// SummarizeRoom reads the current round and posts the conclusion.
// botID is the caller's optional choice of who closes; empty means default.
func (o *Orchestrator) SummarizeRoom(ctx context.Context, roomThreadID, botID string) (*SummarizeResult, error) {
	roomThreadID = strings.TrimSpace(roomThreadID)
	if roomThreadID == "" {
		return nil, berr(400, "Room thread id is required")
	}
	if _, busy := summaryInFlight.LoadOrStore(roomThreadID, struct{}{}); busy {
		return nil, &SummaryError{Code: SummaryInFlight, Message: "这个房间正在收口，等当前这一轮结束。"}
	}
	defer summaryInFlight.Delete(roomThreadID)

	host := o.getHost()
	if host == nil {
		return nil, summaryRetryable("这台机器上没有可用的模型服务")
	}
	room, err := o.GetRoom(ctx, roomThreadID)
	if err != nil {
		return nil, err
	}
	if room == nil {
		return nil, berr(404, "Bot room not found")
	}
	bot, defaulted, err := o.summaryBot(ctx, room, strings.TrimSpace(botID))
	if err != nil {
		return nil, err
	}

	transcript, speakers, roundFallback := roomRoundTranscript(host.RoomLog(ctx, roomThreadID, roomLogWindow))
	if len(speakers) < 2 {
		return nil, &SummaryError{
			Code:    SummaryTooFewSpeakers,
			Message: fmt.Sprintf("本轮只有 %d 个 bot 发过言，至少需要 2 个才能收口。", len(speakers)),
		}
	}

	system := summarySystemPrompt
	header := "房间对话记录（从主人最后一句话开始）："
	if roundFallback {
		header = "房间对话记录（窗口里没有主人这一轮的开头，下面是最近的完整记录，可能含上一轮）："
	}
	prompt := header + "\n\n" + transcript
	text, costUsd, err := host.SummarizeText(ctx, system, prompt, o.botTurnModel(ctx, host, bot, roomThreadID))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, &SummaryError{Code: SummaryTimeout, Message: "收口超时，可以重试。"}
		}
		return nil, summaryRetryable(err.Error())
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, summaryRetryable("模型没有给出结论")
	}

	author := o.Registry.AuthorOf(bot)
	msgID := host.PostRoomMessage(ctx, roomThreadID, text, &author, map[string]any{
		"kind":         SummaryKind,
		"summarizedBy": bot.ID,
	}, "room-summary")
	if msgID == "" {
		return nil, summaryRetryable("结论没能写进房间")
	}
	o.emitRoomChanged(ctx, roomThreadID)
	// Bill the room the real tokens this close spent. It happens after the
	// message is in the room and its change is out, so a billing hiccup can
	// never undo a summary a person already sees.
	if costUsd > 0 {
		o.Registry.RecordSpend(bot.ID, costUsd)
		o.recordRoomSpend(context.WithoutCancel(ctx), roomThreadID, costUsd)
	}
	return &SummarizeResult{
		BotID:                 bot.ID,
		BotName:               bot.Name,
		MessageID:             msgID,
		EffectiveSummarizerID: bot.ID,
		Defaulted:             defaulted,
		RoundStartFallback:    roundFallback,
		Kind:                  SummaryKind,
		Text:                  text,
	}, nil
}

// summaryBot resolves who closes. With no name, it defaults to the first
// enabled member in joined order. A name is honoured only when it belongs to
// an enabled member of this room; anything else is refused outright — a bot
// from outside may not post here in this room's name, and a caller that named
// someone is never quietly handed a different bot.
func (o *Orchestrator) summaryBot(ctx context.Context, room *BotRoomSummary, want string) (*BotProfile, bool, error) {
	if want != "" {
		// Only this room's own enabled members may close it: an id from another
		// room would post into this one under someone else's name, and a
		// disabled one would slip past the rule the default pick honours. The
		// ask is refused rather than quietly redirected — a caller that named
		// someone must not get a different bot's message without being told.
		if !roomHasMember(room, want) {
			return nil, false, &SummaryError{
				Code:    SummaryBotNotInRoom,
				Message: "指定的 bot 不是这个房间启用的成员，换一个再收口。",
			}
		}
		bot, err := o.Registry.GetBot(ctx, want)
		if err != nil {
			return nil, false, err
		}
		if bot == nil || !bot.Enabled {
			return nil, false, &SummaryError{
				Code:    SummaryBotNotInRoom,
				Message: "指定的 bot 不是这个房间启用的成员，换一个再收口。",
			}
		}
		return bot, false, nil
	}
	for _, m := range room.Members {
		if !m.Enabled {
			continue
		}
		bot, err := o.Registry.GetBot(ctx, m.BotID)
		if err != nil {
			return nil, true, err
		}
		if bot != nil && bot.Enabled {
			return bot, true, nil
		}
	}
	return nil, true, &SummaryError{Code: SummaryNoEnabledMember, Message: "这个房间里没有启用的 bot，先启用一个再收口。"}
}

// summarySystemPrompt is the one instruction the closing call gets.
const summarySystemPrompt = `你是这个房间里负责收口的人。下面是从主人最后一句话开始、成员们这一轮的发言。

写一段本轮结论：
- 先给结论，再列 2-4 条要点，每条一句话，需要时注明是谁提出的。
- 只写记录里已经说过的内容，不补充新事实，不逐条复述原话。
- 用成员们这一轮使用的语言写，不超过 200 字。`

// roomRoundTranscript renders the round — every line after the human's last
// word — and lists which bots spoke in it, in speaking order. fallback is true
// when the human's last word is not in the window at all: there is no known
// start then, so the whole window is used and the reply says so instead of
// pretending the round was delimited.
func roomRoundTranscript(lines []RoomLine) (string, []string, bool) {
	start, found := 0, false
	for i, l := range lines {
		if l.Kind == "human" {
			start, found = i, true
		}
	}
	var b strings.Builder
	var speakers []string
	seen := map[string]bool{}
	for _, l := range lines[start:] {
		text := strings.TrimSpace(l.Text)
		if text == "" {
			continue
		}
		switch l.Kind {
		case "human":
			b.WriteString("主人：" + text + "\n")
		case "bot":
			name := l.Name
			if name == "" {
				name = l.Slug
			}
			if !seen[l.BotID] {
				seen[l.BotID] = true
				speakers = append(speakers, l.BotID)
			}
			b.WriteString(name + "：" + text + "\n")
		}
	}
	return strings.TrimSpace(b.String()), speakers, !found
}
