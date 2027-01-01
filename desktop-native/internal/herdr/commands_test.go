package herdr

import (
	"math/rand"
	"testing"
	"unicode/utf8"
)

func TestSlashQueryNonEmptyAndFalsePositives(t *testing.T) {
	wantMatch := []struct {
		text  string
		query string
		at    int
		pick  string
		want  string
	}{
		{"/", "", 0, "compact", "/compact "},
		{"/compact", "compact", 0, "compact", "/compact "},
		{"/skill:br", "skill:br", 0, "skill:brainstorm", "/skill:brainstorm "},
		{"hello /", "", 6, "compact", "hello /compact "},
		{"hello /co", "co", 6, "compact", "hello /compact "},
		{"hello /skill:foo.bar-1", "skill:foo.bar-1", 6, "skill:foo.bar-1", "hello /skill:foo.bar-1 "},
		{"line 1\n/sk", "sk", 7, "skill:review", "line 1\n/skill:review "},
		{"line 1\r\n/co", "co", 8, "compact", "line 1\r\n/compact "},
		{"hello\t/rev", "rev", 6, "review", "hello\t/review "},
		{"请看\u3000/rev", "rev", len("请看\u3000"), "review", "请看\u3000/review "},
		{"use $pdf /co", "co", 9, "compact", "use $pdf /compact "},
		{"   /sk", "sk", 3, "skill:review", "   /skill:review "},
		{"a /", "", 2, "compact", "a /compact "},
	}
	for _, tc := range wantMatch {
		q, ok := SlashQuery(tc.text)
		if !ok || q != tc.query {
			t.Errorf("SlashQuery(%q) = (%q, %v), want (%q, true)", tc.text, q, ok, tc.query)
		}
		qAt, at, okAt := SlashQueryAt(tc.text)
		if !okAt || qAt != tc.query || at != tc.at {
			t.Errorf("SlashQueryAt(%q) = (%q, %d, %v), want (%q, %d, true)", tc.text, qAt, at, okAt, tc.query, tc.at)
		}
		if got := ReplaceSlashQuery(tc.text, at, tc.pick); got != tc.want {
			t.Errorf("ReplaceSlashQuery(%q, %d, %q) = %q, want %q", tc.text, at, tc.pick, got, tc.want)
		}
	}

	wantNoMatch := []string{
		"",
		"hello",
		"/ ",
		"a / b",
		"hello / ",
		"hello /compact now",
		"foo/bar",
		"a/b",
		"and/or",
		"10/2",
		"10 / 2",
		"src/main.go",
		"./foo",
		"../foo",
		"~/foo",
		"https://example.com/",
		"https://example.com/foo",
		"see https://example.com/compact",
		"/tmp/me/shot.png",
		"check /usr/local/bin",
		"foo /bar/baz",
		"hello //",
		"hello /foo/",
		"check $a/b",
		"check /a$b",
		"check /a@b",
		"帮我看看/skill:",
	}
	for _, text := range wantNoMatch {
		if q, ok := SlashQuery(text); ok {
			t.Errorf("SlashQuery(%q) = (%q, true), want (_, false)", text, q)
		}
		if q, at, ok := SlashQueryAt(text); ok {
			t.Errorf("SlashQueryAt(%q) = (%q, %d, true), want (_, _, false)", text, q, at)
		}
	}
}

func TestReplaceSlashQueryOutOfRange(t *testing.T) {
	if got := ReplaceSlashQuery("hello", -1, "compact"); got != "/compact " {
		t.Fatalf("ReplaceSlashQuery negative at = %q, want %q", got, "/compact ")
	}
	if got := ReplaceSlashQuery("hello", 99, "compact"); got != "/compact " {
		t.Fatalf("ReplaceSlashQuery oversized at = %q, want %q", got, "/compact ")
	}
}

func TestSlashQueryAtMatchesWholeRegex(t *testing.T) {
	parts := []string{"a", "_", "é", "中", "/", " ", "\n", "\t", "\u3000", "\u00a0", ":", ".", "-", "@", "\xff", "x/y", "//"}
	rng := rand.New(rand.NewSource(42))
	for range 5000 {
		var s string
		for n := rng.Intn(12); n > 0; n-- {
			s += parts[rng.Intn(len(parts))]
		}
		gotQ, gotAt, gotOK := SlashQueryAt(s)
		m := reSlashQuery.FindStringSubmatchIndex(s)
		wantOK := m != nil
		var wantQ string
		var wantAt int
		if wantOK {
			wantQ, wantAt = s[m[4]:m[5]], m[4]-1
		}
		if gotOK != wantOK || gotQ != wantQ || gotAt != wantAt {
			t.Fatalf("SlashQueryAt(%q) = (%q, %d, %v), want (%q, %d, %v)", s, gotQ, gotAt, gotOK, wantQ, wantAt, wantOK)
		}
	}
}

func TestSlashQueryAtCaretAndReplace(t *testing.T) {
	wantMatch := []struct {
		text      string
		caretByte int
		query     string
		at        int
		pick      string
		wantText  string
		wantCaret int
	}{
		{"/fix this", 1, "", 0, "review", "/review fix this", len("/review ")},
		{"/rev fix this", 4, "rev", 0, "review", "/review fix this", len("/review ")},
		{"/revfix this", 4, "rev", 0, "review", "/review fix this", len("/review ")},
		{"hello /co world", 9, "co", 6, "compact", "hello /compact world", len("hello /compact ")},
		{"hello /co\nline 2", 9, "co", 6, "compact", "hello /compact \nline 2", len("hello /compact ")},
		{"hello /co\r\nline 2", 9, "co", 6, "compact", "hello /compact \r\nline 2", len("hello /compact ")},
		{"/co /Users/me/shot.png", 3, "co", 0, "compact", "/compact /Users/me/shot.png", len("/compact ")},
		{"请看 /rev 这段代码", len("请看 /rev"), "rev", len("请看 "), "review", "请看 /review 这段代码", utf8.RuneCountInString("请看 /review ")},
		{"请看 /co\u3000世界", len("请看 /co"), "co", len("请看 "), "compact", "请看 /compact\u3000世界", utf8.RuneCountInString("请看 /compact ")},
		{"hello /co", -1, "co", 6, "compact", "hello /compact ", len("hello /compact ")},
	}
	for _, tc := range wantMatch {
		q, at, ok := SlashQueryAtCaret(tc.text, tc.caretByte)
		if !ok || q != tc.query || at != tc.at {
			t.Errorf("SlashQueryAtCaret(%q, %d) = (%q, %d, %v), want (%q, %d, true)", tc.text, tc.caretByte, q, at, ok, tc.query, tc.at)
			continue
		}
		gotText, gotCaret := ReplaceSlashQueryAt(tc.text, at, tc.caretByte, tc.pick)
		if gotText != tc.wantText || gotCaret != tc.wantCaret {
			t.Errorf("ReplaceSlashQueryAt(%q, %d, %d, %q) = (%q, %d), want (%q, %d)",
				tc.text, at, tc.caretByte, tc.pick, gotText, gotCaret, tc.wantText, tc.wantCaret)
		}
	}

	wantNoMatch := []struct {
		text      string
		caretByte int
	}{
		{"hello /co", 5},               // caret before slash token
		{"/Users/me/shot.png", 6},      // "/Users|/me/shot.png"
		{"/Users/me/shot.png", 3},      // "/Us|ers/me/shot.png"
		{"/Users/me/shot.png", 1},      // "/|Users/me/shot.png"
		{"open /usr/local/bin now", 9}, // "open /usr|/local/bin now"
		{"https://example.com/foo", len("https://example.com")},
	}
	for _, tc := range wantNoMatch {
		if q, at, ok := SlashQueryAtCaret(tc.text, tc.caretByte); ok {
			t.Errorf("SlashQueryAtCaret(%q, %d) = (%q, %d, true), want (_, _, false)", tc.text, tc.caretByte, q, at)
		}
	}
}
