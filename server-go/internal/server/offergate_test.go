package server

import (
	"context"
	"testing"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestOfferGateBothSkills(t *testing.T) {
	for _, name := range []string{"herdr", "board", "Board"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ALMA_NODE_GEN_OFFER_GATE", "")
			t.Setenv("ALMA_NODE_GEN_OWNER", "")
			t.Setenv("ALMA_NODE_GEN_REGISTRY", "")
			if !offerGated[lower(name)] {
				t.Fatalf("%s has no offer gate", name)
			}
			up := func() (bool, string) { return true, "online" }
			down := func() (bool, string) { return false, "offline" }
			// Node idle: Go decides.
			if got, why := offerGate("th", name, false, false, up); !got || why != "" {
				t.Fatalf("no Node body, herdr up: %v %q", got, why)
			}
			if got, why := offerGate("th", name, false, true, down); got || why != "" {
				t.Fatalf("no Node body, herdr down: %v %q", got, why)
			}
			// Node's body there: its answer stays the one used, agree or not.
			if got, _ := offerGate("th", name, true, false, up); got {
				t.Fatalf("Node says not offered, Go says up: got offered")
			}
			if got, _ := offerGate("th", name, true, true, down); !got {
				t.Fatalf("Node says offered, Go says down: got not offered")
			}
			// Kill switch: Node's alone; no Node body is not built in Go.
			t.Setenv("ALMA_NODE_GEN_OFFER_GATE", "1")
			if _, why := offerGate("th", name, false, false, up); why == "" {
				t.Fatalf("kill switch with no Node body built in Go")
			}
			if got, why := offerGate("th", name, true, true, down); !got || why != "" {
				t.Fatalf("kill switch, Node offered: %v %q", got, why)
			}
		})
	}
	for _, name := range []string{"image-gen", "personal-agent", "references"} {
		if offerGated[name] {
			t.Fatalf("%s has an offer gate", name)
		}
	}
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func TestBoardSkillWithoutHerdr(t *testing.T) {
	db := routetest.DB(t, `CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL);`)
	if _, err := db.Exec(`INSERT INTO app_settings VALUES ('default', '{"general":{"herdrEnabled":false}}')`); err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	ctx := context.Background()
	if ok, why := s.skillOfferGate(ctx, db, "board")(); ok {
		t.Fatalf("legacy boards without Herdr offered: %s", why)
	}
	s.boards = &board.Service{}
	if ok, why := s.skillOfferGate(ctx, db, "Board")(); !ok {
		t.Fatalf("Go boards hidden without Herdr: %s", why)
	}
	if ok, why := s.skillOfferGate(ctx, db, "herdr")(); ok {
		t.Fatalf("boards re-enabled Herdr: %s", why)
	}
}

// be1ff6b0b: Use Herdr off hides herdr and legacy boards. Coding Agent
// set to Built-in hides just herdr.
func TestHerdrOfferGateSettings(t *testing.T) {
	old := herdrGate
	t.Cleanup(func() { herdrGate = old })
	herdrGate = &herdr.Availability{
		Env:     func(string) string { return "" },
		Home:    "/h",
		GOOS:    "darwin",
		Exists:  func(string) bool { return true },
		Answers: func(string) bool { return true },
	}
	db := routetest.DB(t, `CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL);`)
	ctx := context.Background()
	for _, c := range []struct {
		data         string
		herdr, board bool
	}{
		{"", true, true},
		{`{}`, true, true},
		{`not json`, true, true},
		{`{"general":{"herdrEnabled":false}}`, false, false},
		{`{"general":{"herdrEnabled":true},"chat":{"coderAgentProviderId":"__builtin__"}}`, false, true},
		{`{"chat":{"coderAgentProviderId":"__auto__"}}`, true, true},
		{`{"chat":{"coderAgentProviderId":" __builtin__"}}`, true, true}, // === '__builtin__'
		{`{"chat":"x"}`, true, true},
	} {
		db.Exec(`DELETE FROM app_settings`)
		if c.data != "" {
			if _, err := db.Exec(`INSERT INTO app_settings VALUES ('default', ?)`, c.data); err != nil {
				t.Fatal(err)
			}
		}
		if got, why := herdrOfferGate(ctx, db, "herdr")(); got != c.herdr {
			t.Errorf("%s: herdr %v (%s)", c.data, got, why)
		}
		if got, why := herdrOfferGate(ctx, db, "Board")(); got != c.board {
			t.Errorf("%s: board %v (%s)", c.data, got, why)
		}
	}
}

func TestPlatformSkillOffered(t *testing.T) {
	for _, c := range []struct {
		goos, goarch    string
		shot, cu, voice bool
	}{
		{"darwin", "arm64", true, true, true},
		{"darwin", "amd64", true, true, false},
		{"windows", "amd64", false, false, false},
		{"linux", "arm64", false, false, false},
	} {
		got := platformSkillOffered(c.goos, c.goarch)
		if got["screenshot"] != c.shot || got["computer-use"] != c.cu || got["voice"] != c.voice {
			t.Fatalf("%s/%s: %v", c.goos, c.goarch, got)
		}
		for name := range got {
			if !offerGated[name] {
				t.Fatalf("%s has no offer gate", name)
			}
		}
	}
}
