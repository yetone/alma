package server

import (
	"context"
	"database/sql"
	"log"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// offerGated are the skills server.ts gives an offer gate
// (skillsManager.setOfferGate): herdr, board and the skills that need a Mac.
var offerGated = map[string]bool{"herdr": true, "board": true, "screenshot": true, "computer-use": true, "voice": true}

// platformSkillOffered is electron/skills/skillsManager.ts's: screenshot and
// computer-use only on a Mac, voice (Qwen3-TTS) only on Apple silicon.
func platformSkillOffered(goos, goarch string) map[string]bool {
	mac := goos == "darwin"
	return map[string]bool{"screenshot": mac, "computer-use": mac, "voice": mac && goarch == "arm64"}
}

// skillOfferGate is the gate server.ts sets for the gated skill name.
func (s *Server) skillOfferGate(ctx context.Context, db *sql.DB, name string) func() (bool, string) {
	// On Go a board can dispatch a bot, room or squad without a running
	// Herdr. The legacy Node service still needs Herdr for every card.
	if s.boards != nil && strings.EqualFold(name, "board") {
		return func() (bool, string) { return true, "Go boards" }
	}
	if offered, ok := platformSkillOffered(runtime.GOOS, runtime.GOARCH)[strings.ToLower(name)]; ok {
		return func() (bool, string) { return offered, runtime.GOOS + "/" + runtime.GOARCH }
	}
	return herdrOfferGate(ctx, db, name)
}

// herdrGate is herdrAvailable in Go (herdr.Availability), cached like
// core-setup's binary lookup.
var herdrGate = &herdr.Availability{CacheFor: 5 * time.Second}

// offerGateInGo: ALMA_NODE_GEN_OFFER_GATE=1 (or OWNER / REGISTRY) leaves
// the gate Node's alone, so a turn with no Node body is not built in Go.
func offerGateInGo() bool {
	return os.Getenv("ALMA_NODE_GEN_OFFER_GATE") != "1" && os.Getenv("ALMA_NODE_GEN_OWNER") != "1" &&
		os.Getenv("ALMA_NODE_GEN_REGISTRY") != "1"
}

// offerGate is the offer of a gated skill (offerGated) for the body. Go
// decides herdrAvailable itself; with Node's body there (nodeHas), its
// answer (nodeOffered) is compared and stays the one used. why != "": the
// body is not built in Go.
func offerGate(threadID, name string, nodeHas, nodeOffered bool, gate func() (bool, string)) (offered bool, why string) {
	lname := strings.ToLower(name)
	if !offerGateInGo() {
		if !nodeHas {
			return false, lname + "'s offer gate (Node's) with no Node body to borrow it from"
		}
		return nodeOffered, ""
	}
	goOffered, decided := gate()
	switch {
	case !nodeHas:
		log.Printf("[GoPrepare] thread %s: %s's offer gate decided in Go (%v: %s)", threadID, lname, goOffered, decided)
		return goOffered, ""
	case goOffered == nodeOffered:
		log.Printf("[GoPrepare] thread %s: %s's offer gate agrees with Go (%v)", threadID, lname, goOffered)
	default:
		log.Printf("[GoPrepare] thread %s: %s's offer gate differs from Go: go %v (%s), node %v", threadID, lname, goOffered, decided, nodeOffered)
	}
	return nodeOffered, ""
}

// herdrOfferGate is the gate server.ts sets for a gated skill (be1ff6b0b):
// herdrAvailable, which is off with Settings → General → Use Herdr off
// (herdrWanted), and for the herdr skill also Settings → Coding Agent not
// set to Built-in (builtinCoderChosen).
func herdrOfferGate(ctx context.Context, db *sql.DB, name string) func() (bool, string) {
	return func() (bool, string) {
		if !herdrEnabledStored(ctx, db) {
			return false, "Use Herdr off"
		}
		ok, why := herdrGate.Available()
		if ok && strings.ToLower(name) == "herdr" && !storedSettingOn(ctx, db, builtinCoderNotChosen) {
			return false, "the built-in coding agent chosen"
		}
		return ok, why
	}
}

// builtinCoderNotChosen is !builtinCoderChosen(chat.coderAgentProviderId).
func builtinCoderNotChosen(settings *jsonx.Object) bool {
	cv, _ := settings.Get("chat")
	c, ok := jsonx.AsObject(cv)
	if !ok {
		return true
	}
	v, _ := c.Get("coderAgentProviderId")
	return v != "__builtin__"
}
