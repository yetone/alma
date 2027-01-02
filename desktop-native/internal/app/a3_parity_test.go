package app

import "testing"

func a3Line(s string) *vtLine {
	l := &vtLine{}
	for _, r := range s {
		l.Cells = append(l.Cells, vtCell{R: r, W: 1})
	}
	return l
}

func TestA3TermURLAt(t *testing.T) {
	line := `see https://example.com/a?b=1). and "http://x.io" end`
	cases := []struct {
		col  int
		want string
	}{
		{0, ""},
		{6, "https://example.com/a?b=1"},
		{20, "https://example.com/a?b=1"},
		{29, ""}, // the trailing ")" is not part of the link
		{38, "http://x.io"},
		{50, ""},
	}
	for _, c := range cases {
		if got := artA3TermURLAt(a3Line(line), c.col); got != c.want {
			t.Errorf("col %d (%q): got %q, want %q", c.col, line[c.col:c.col+1], got, c.want)
		}
	}
	if got := artA3TermURLAt(a3Line("x https:// y"), 4); got != "" {
		t.Errorf("bare scheme: %q", got)
	}
	if got := artA3TermURLAt(nil, 0); got != "" {
		t.Errorf("nil line: %q", got)
	}
}

func TestA3TermURLAtCJKAndWideCells(t *testing.T) {
	vtLineOf := func(cols int, text string) *vtLine {
		vt := newVT(cols, 2)
		vt.Write([]byte(text))
		return vt.AbsLine(0)
	}

	t.Run("trailing and surrounding CJK punctuation excluded", func(t *testing.T) {
		cases := []struct {
			name        string
			line        string
			wantURL     string
			wantC0      int
			wantC1      int
			outsideCols []int
		}{
			{
				name:        "colon and ideographic period",
				line:        "服务已启动：http://localhost:5173。",
				wantURL:     "http://localhost:5173",
				wantC0:      12,
				wantC1:      33,
				outsideCols: []int{0, 1, 10, 11, 33, 34, 35},
			},
			{
				name:        "fullwidth parentheses",
				line:        "预览（http://127.0.0.1:8080/）已就绪",
				wantURL:     "http://127.0.0.1:8080/",
				wantC0:      6,
				wantC1:      28,
				outsideCols: []int{0, 4, 5, 28, 29, 30, 31},
			},
			{
				name:        "fullwidth comma",
				line:        "http://localhost:3000/app，继续",
				wantURL:     "http://localhost:3000/app",
				wantC0:      0,
				wantC1:      25,
				outsideCols: []int{25, 26, 27, 28},
			},
			{
				name:        "corner brackets",
				line:        "「https://example.com/a」",
				wantURL:     "https://example.com/a",
				wantC0:      2,
				wantC1:      23,
				outsideCols: []int{0, 1, 23, 24},
			},
			{
				name:        "lenticular brackets",
				line:        "【https://example.com/b】",
				wantURL:     "https://example.com/b",
				wantC0:      2,
				wantC1:      23,
				outsideCols: []int{0, 1, 23, 24},
			},
			{
				name:        "book title marks",
				line:        "《https://example.com/c》",
				wantURL:     "https://example.com/c",
				wantC0:      2,
				wantC1:      23,
				outsideCols: []int{0, 1, 23, 24},
			},
			{
				name:        "smart quotes and fullwidth question",
				line:        "“https://example.com/d”？",
				wantURL:     "https://example.com/d",
				wantC0:      1,
				wantC1:      22,
				outsideCols: []int{0, 22, 23, 24},
			},
			{
				name:        "ideographic space",
				line:        "http://localhost:5173　下一个",
				wantURL:     "http://localhost:5173",
				wantC0:      0,
				wantC1:      21,
				outsideCols: []int{21, 22, 23},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				l := vtLineOf(80, tc.line)
				for col := tc.wantC0; col < tc.wantC1; col++ {
					if got := artA3TermURLAt(l, col); got != tc.wantURL {
						t.Fatalf("col %d: artA3TermURLAt = %q, want %q", col, got, tc.wantURL)
					}
					c0, c1, u := w1TermLinkRange(l, col)
					if c0 != tc.wantC0 || c1 != tc.wantC1 || u != tc.wantURL {
						t.Fatalf("col %d: w1TermLinkRange = (%d, %d, %q), want (%d, %d, %q)", col, c0, c1, u, tc.wantC0, tc.wantC1, tc.wantURL)
					}
				}
				for _, col := range tc.outsideCols {
					if got := artA3TermURLAt(l, col); got != "" {
						t.Fatalf("outside col %d: artA3TermURLAt = %q, want empty", col, got)
					}
					if c0, c1, u := w1TermLinkRange(l, col); u != "" || c0 != 0 || c1 != 0 {
						t.Fatalf("outside col %d: w1TermLinkRange = (%d, %d, %q), want empty", col, c0, c1, u)
					}
				}
			})
		}
	})

	t.Run("Chinese URL path spans all wide cells", func(t *testing.T) {
		const want = "https://zh.wikipedia.org/wiki/北京大学"
		// 30 ASCII cells + 4 wide chars (8 cells) = 38 cells [0, 38).
		l := vtLineOf(80, want)
		for col := 0; col < 38; col++ {
			if got := artA3TermURLAt(l, col); got != want {
				t.Fatalf("col %d: artA3TermURLAt = %q, want %q", col, got, want)
			}
			c0, c1, u := w1TermLinkRange(l, col)
			if c0 != 0 || c1 != 38 || u != want {
				t.Fatalf("col %d: w1TermLinkRange = (%d, %d, %q), want (0, 38, %q)", col, c0, c1, u, want)
			}
		}
		if got := artA3TermURLAt(l, 38); got != "" {
			t.Fatalf("trailing blank col 38: got %q, want empty", got)
		}
	})

	t.Run("glued CJK prefix and trailing ASCII plus CJK punctuation", func(t *testing.T) {
		const want = "https://zh.wikipedia.org/wiki/北京大学"
		// "请访问" = 6 cells [0,6); URL = 38 cells [6,44); ").。" follows.
		l := vtLineOf(80, "请访问"+want+").。")
		for col := 0; col < 6; col++ {
			if got := artA3TermURLAt(l, col); got != "" {
				t.Fatalf("prefix col %d: got %q, want empty", col, got)
			}
		}
		for col := 6; col < 44; col++ {
			c0, c1, u := w1TermLinkRange(l, col)
			if c0 != 6 || c1 != 44 || u != want {
				t.Fatalf("col %d: w1TermLinkRange = (%d, %d, %q), want (6, 44, %q)", col, c0, c1, u, want)
			}
		}
		for col := 44; col < 48; col++ {
			if got := artA3TermURLAt(l, col); got != "" {
				t.Fatalf("trailing col %d: got %q, want empty", col, got)
			}
		}
	})

	t.Run("wide character at exact right edge of line", func(t *testing.T) {
		const want = "https://zh.wikipedia.org/wiki/北京大学"
		l := vtLineOf(38, want)
		c0, c1, u := w1TermLinkRange(l, 37) // right half of "学" at last column
		if c0 != 0 || c1 != 38 || u != want {
			t.Fatalf("last col 37: got (%d, %d, %q), want (0, 38, %q)", c0, c1, u, want)
		}
	})

	t.Run("middle dot and combining mark in URL preserved", func(t *testing.T) {
		const wiki = "https://zh.wikipedia.org/wiki/阿尔伯特·爱因斯坦"
		l := vtLineOf(80, wiki+"。")
		if got := artA3TermURLAt(l, 35); got != wiki {
			t.Fatalf("middle dot URL: got %q, want %q", got, wiki)
		}

		const comb = "https://example.com/cafe\u0301"
		lc := vtLineOf(80, comb+"。")
		c0, c1, u := w1TermLinkRange(lc, 23)
		if c0 != 0 || c1 != 24 || u != comb {
			t.Fatalf("combining mark URL: got (%d, %d, %q), want (0, 24, %q)", c0, c1, u, comb)
		}
	})

	t.Run("bare scheme before CJK punctuation ignored", func(t *testing.T) {
		l := vtLineOf(40, "http://。")
		for col := 0; col < 9; col++ {
			if got := artA3TermURLAt(l, col); got != "" {
				t.Fatalf("col %d: got %q, want empty", col, got)
			}
		}
	})
}

func TestA3PopupURLOK(t *testing.T) {
	for u, want := range map[string]bool{
		"https://a.b": true, "HTTP://a.b": true, "file:///tmp/x.html": true,
		"about:blank": false, "": false, "javascript:alert(1)": false, "mailto:x@y": false, "alma://team": false,
	} {
		if bpPopupURLOK(u) != want {
			t.Errorf("%q: want %v", u, want)
		}
	}
}

func TestA3TabTip(t *testing.T) {
	a := New()
	if got := a.bpTabTip(&bpTab{origin: "agent", url: "https://x.io"}, "X"); got != "Opened by agent · https://x.io" {
		t.Errorf("agent tab: %q", got)
	}
	if got := a.bpTabTip(&bpTab{}, "New tab"); got != "New tab" {
		t.Errorf("blank tab: %q", got)
	}
}

func TestA3SurfaceRoute(t *testing.T) {
	for in, want := range map[string]string{"/chat/t1": "t1", "/date/2026-01-01": "/date/2026-01-01", "/team": "/team"} {
		if got := artA3Route(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string][2]string{
		"/chat/t1":            {"t1", ""},
		"/chat/t1#msg-m2":     {"t1", "m2"},
		"/chat/t1?message=m3": {"t1", "m3"},
		"/chat/t%201#msg-m4":  {"t 1", "m4"},
	} {
		th, msg, ok := artA3ChatRoute(in)
		if !ok || th != want[0] || msg != want[1] {
			t.Errorf("%q: got %q %q %v, want %q %q", in, th, msg, ok, want[0], want[1])
		}
	}
	if _, _, ok := artA3ChatRoute("/team"); ok {
		t.Error("/team is not a chat route")
	}
	if artMentionSurfaceHook == nil {
		t.Fatal("artMentionSurfaceHook is not registered")
	}
}

func TestA3TeamScrollMemory(t *testing.T) {
	defer func() { cvTeamScrollMem = map[string]float32{} }()
	cvTeamScrollMem = map[string]float32{}
	if cvTeamScrollRecall("c1") != -1 {
		t.Fatal("an unseen channel starts at the bottom")
	}
	st := &cvTeamState{shown: "c1", restoreY: -1}
	st.scroll.MaxY, st.scroll.Y = 500, 120
	cvTeamScrollRemember(st)
	if cvTeamScrollMem["c1"] != 120 {
		t.Fatalf("remembered %v", cvTeamScrollMem["c1"])
	}
	st.pinned = true
	cvTeamScrollRemember(st)
	if cvTeamScrollMem["c1"] != -1 {
		t.Fatal("a pinned reader is remembered as bottom")
	}
	// Restore waits for layout, clamps, and a jump target cancels it.
	st = &cvTeamState{shown: "c2", restoreY: 900}
	cvTeamScrollRestore(st)
	if st.restoreY != 900 {
		t.Fatal("restored before layout")
	}
	st.scroll.MaxY = 400
	cvTeamScrollRestore(st)
	if st.scroll.Y != 400 || st.restoreY != -1 || !st.pinned {
		t.Fatalf("clamp: y=%v restore=%v pinned=%v", st.scroll.Y, st.restoreY, st.pinned)
	}
	st = &cvTeamState{shown: "c3", restoreY: 50, highlight: "m1"}
	st.scroll.MaxY = 400
	cvTeamScrollRestore(st)
	if st.scroll.Y != 0 || st.restoreY != -1 {
		t.Fatal("a highlight must win over the memory")
	}
}

func TestA3TeamScrollWheelUpUnpins(t *testing.T) {
	st := &cvTeamState{pinned: true}
	st.scroll.MaxY = 600
	st.scroll.Y = 580 // 20px above bottom, inside the 48px pin slack
	// An upward mouse wheel notch inside the 48px slack must unpin and NOT snap back to MaxFloat32.
	cvTeamUpdatePin(st, true, true)
	if st.pinned || !st.wheelLeft || st.scroll.Y != 580 {
		t.Fatalf("after wheel up: pinned=%v wheelLeft=%v y=%v", st.pinned, st.wheelLeft, st.scroll.Y)
	}
	// Subsequent frame after wheel settles still above bottom must remain unpinned.
	cvTeamUpdatePin(st, false, false)
	if st.pinned || !st.wheelLeft || st.scroll.Y != 580 {
		t.Fatalf("after wheel settle: pinned=%v wheelLeft=%v y=%v", st.pinned, st.wheelLeft, st.scroll.Y)
	}
	// Reaching the very bottom again re-enables bottom pinning.
	st.scroll.Y = 600
	cvTeamUpdatePin(st, false, false)
	if !st.pinned || st.wheelLeft {
		t.Fatalf("at bottom again: pinned=%v wheelLeft=%v", st.pinned, st.wheelLeft)
	}
}

func TestA3TeamHooks(t *testing.T) {
	if palHooks["open-team"] == nil || palTeamJoin == nil {
		t.Fatal("Team entry points are not registered")
	}
}

func TestA3AnnotateRemoveNoRedo(t *testing.T) {
	an := &gwAnno{regions: []*gwRegion{{id: 1}, {id: 2}}}
	an.remove(1)
	if len(an.regions) != 1 || len(an.redo) != 0 {
		t.Fatalf("regions=%d redo=%d", len(an.regions), len(an.redo))
	}
	if got := gwAnnoT(&gwAnno{herdr: true}, "h", "herdr", "k", "thread"); got != "herdr" {
		t.Errorf("herdr wording: %q", got)
	}
	if got := gwAnnoT(&gwAnno{}, "h", "herdr", "k", "thread"); got != "thread" {
		t.Errorf("thread wording: %q", got)
	}
}

func TestA3QuickChatFocusOnce(t *testing.T) {
	a := New()
	a.qw.quick, a.qw.focus = true, true
	if !a.qwQcTakeFocus() || a.qwQcTakeFocus() {
		t.Fatal("the focus request is taken exactly once")
	}
	m := New()
	m.qw.focus = true
	if m.qwQcTakeFocus() {
		t.Fatal("the main window's composer never takes the Quick Chat focus")
	}
}
