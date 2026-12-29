package server

// Followed herdr tasks of bots. A bot's `alma herdr new/send/follow`, in a
// Bot Room or in its own 1:1 chat, is followed as the main conversation's
// are (g141_herdrfollow.go), and a stop goes back to where it came from: in
// a room to the one member that started it (bots.WakeMember), in a 1:1 chat
// as a turn of that chat, like a finished background task's. A bot that can't
// be told now stays owed the stop (herdr/botfollow.go).

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"

	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
)

// herdrFollower is who follows the herdr chats a conversation starts: the
// main conversation its own and its work's, a bot those of its room lane and
// its own chats. A routine's or another task's run ends with its turn: nobody.
func (s *Server) herdrFollower(thread string) (herdr.Follower, bool) {
	if to, ok := s.herdrFollowerOf(thread); ok {
		return herdr.Follower{ThreadID: to}, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), herdrStopTimeout)
	defer cancel()
	bot, room := s.resolveTurnBot(ctx, thread, "", "")
	if bot == nil || !bot.Enabled || room == "" && bot.IsDefault {
		return herdr.Follower{}, false
	}
	if md, _ := s.threadMeta(ctx, thread); md == nil || md.Has("botRoutine") || md.Has("personalRun") {
		return herdr.Follower{}, false
	}
	if room != "" {
		thread = room // its hidden lane there is replaced as it grows
	}
	return herdr.Follower{ThreadID: thread, BotID: bot.ID, RoomID: room}, true
}

// herdrBotStopped sees that a bot is told of its stops; one that was removed
// or turned off follows nothing any more.
func (s *Server) herdrBotStopped(watch *jsonx.Object) {
	ctx, cancel := context.WithTimeout(context.Background(), herdrStopTimeout)
	defer cancel()
	who, there, err := herdr.FollowerOf(watch), true, error(nil)
	md, merr := s.threadMeta(ctx, who.ThreadID)
	away := md == nil || md.Val("gtdStatus") == "archived"
	switch {
	case merr != nil:
		err = merr
	case who.RoomID == "":
		there, err = s.herdrBotDM(ctx, who, away)
	case md == nil || !away:
		there, err = s.Bots.WakeMember(ctx, who.RoomID, who.BotID)
	}
	if err != nil {
		log.Printf("[HerdrFollow] bot %s is not told yet: %v", who.BotID, err)
	}
	if !there {
		log.Printf("[HerdrFollow] bot %s is not there to be told; no longer followed", who.BotID)
		s.herdrSvc.Runtime.Watches.Unwatch(jsonx.ToString(watch.Val("paneId")))
	}
}

// herdrBotDM tells a bot of its stops in the chat it started them in, or
// (elsewhere) in its current one. there is false for a bot that is not.
func (s *Server) herdrBotDM(ctx context.Context, who herdr.Follower, elsewhere bool) (there bool, err error) {
	bot, err := s.Bots.Registry.GetBot(ctx, who.BotID)
	if err != nil || bot == nil || !bot.Enabled {
		return err != nil, err
	}
	text, told := s.herdrBotNews(who)
	if text == "" {
		return true, nil
	}
	to := who.ThreadID
	if elsewhere {
		if to, err = s.ensureBotDMThread(ctx, bot); err != nil {
			return true, err
		}
	}
	sent, err := s.herdrBotTurn(ctx, to, personal.SystemReminder(text))
	if sent {
		told()
	}
	return true, err
}

// herdrBotNews is what a bot was not told of its chats yet ("": nothing);
// told is to be called once it was.
func (s *Server) herdrBotNews(who herdr.Follower) (text string, told func()) {
	if s.herdrSvc == nil || s.herdrSvc.Runtime == nil {
		return "", nil
	}
	stops := s.herdrSvc.Runtime.Follow.BotStops(who)
	var briefs []string
	for _, stop := range stops {
		// A chat's own words may have the tag this is told in.
		briefs = append(briefs, strings.ReplaceAll(herdr.StopBrief(stop), "system-reminder>", "system-reminder >"))
	}
	if len(briefs) > 1 {
		briefs = append(briefs, "Several chats stopped: see to each. Your one reply is what 1 and 4 call for; it is \"(no output)\" only when no chat calls for any.")
	}
	return strings.Join(briefs, "\n\n"), func() {
		for _, stop := range stops {
			s.herdrSvc.Runtime.Watches.Told(stop.Watch)
		}
	}
}

// MemberNews is bots' roomNewsHost.
func (h *serverBotHost) MemberNews(roomThreadID, botID string) (string, func()) {
	return h.s.herdrBotNews(herdr.Follower{ThreadID: roomThreadID, BotID: botID, RoomID: roomThreadID})
}

// threadMeta is a thread's metadata, nil for one that was deleted.
func (s *Server) threadMeta(ctx context.Context, id string) (*jsonx.Object, error) {
	db := s.DB()
	if db == nil {
		return nil, errors.New("database unavailable")
	}
	var raw sql.NullString
	err := db.QueryRowContext(ctx, `SELECT "metadata" FROM "chat_threads" WHERE "id" = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return roomRowMeta(raw), err
}

// herdrBotTurn starts a turn told text in an idle thread, as a finished
// background task does (startBgResume); false without an error: it is busy.
func (s *Server) herdrBotTurn(ctx context.Context, thread, text string) (sent bool, err error) {
	if s.herdrSay != nil {
		return s.herdrSay(thread, text), nil
	}
	row, ok := readThreadSendRow(ctx, s.DB(), thread)
	if !ok || row == nil || s.Threads == nil || s.Threads.Gen() == nil {
		return false, errors.New("its chat is not ready")
	}
	if s.Threads.Gen().Busy(thread) {
		return false, nil
	}
	model, standIn, why := s.automatedTurnPick(ctx, s.DB(), thread, "HerdrFollow", "", row.model)
	if model == "" {
		return false, errors.New("no model: " + why)
	}
	_, sent, _ = s.Threads.StartTurn(thread, resumeFrame(thread, model, standIn, text))
	return sent, nil
}
