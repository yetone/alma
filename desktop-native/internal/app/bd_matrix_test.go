package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestBdMatrixPlan(t *testing.T) {
	st := bdState{boardID: "b", cardsFor: "b", boards: []bdBoard{{ID: "b"}}}
	if st.matrixView() {
		t.Fatal("不支持个人任务的服务不能开启矩阵")
	}
	st.boards[0].SupportsPlanning = true
	st.view = bdViewPriority
	for q := range 4 {
		st.newTask(q)
		plan := st.planForm.plan.bdPlan
		if plan.quadrant() != q || plan.Minutes != 45 {
			t.Fatalf("象限 %d 默认值错误 %+v", q, plan)
		}
		plan.Date = "2026-12-28"
		plan.Tags = "计划，文档, 计划"
		st.cards = append(st.cards, bdCard{ID: fmt.Sprint(q), Column: "todo", Plan: plan})
	}
	st.cards = append(st.cards, bdCard{ID: "old", Column: "review"}, bdCard{ID: "closed", Column: "done"})
	today := "2026-12-28"
	groups := st.quadrants(today, "")
	if len(groups[3].cards) != 2 || groups[3].minutes != 45 {
		t.Fatal("未标记的旧任务应显示在右下角，不虚构估时")
	}
	counts := st.planCounts(today, "0")
	if counts.urgent != 2 || counts.important != 2 || counts.tags["计划"] != 4 || counts.today != 4 || counts.done != 1 || counts.doing != 1 {
		t.Fatalf("计数错误 %+v", counts)
	}
	st.filters = bdFilters{today: true, tag: "文档", important: true, urgent: true, query: "计划"}
	groups = st.quadrants(today, "")
	if len(groups[0].cards) != 1 || groups[1].minutes+groups[2].minutes+groups[3].minutes != 0 {
		t.Fatal("组合筛选结果错误")
	}
	st.cardsFor = "previous"
	if len(st.quadrants(today, "")[0].cards) != 0 {
		t.Fatal("切换时不能显示其他看板的任务")
	}
	f := bdEditPlan(st.cards[0].Plan)
	f.minutes = "-1"
	if f.validate() == "" {
		t.Fatal("不应接受负数估时")
	}
	f.minutes = "90"
	f.move(2)
	if f.validate() != "" || !reflect.DeepEqual(f.changes(f.original), map[string]any{"important": false, "minutes": 90}) {
		t.Fatal("只应提交修改的字段")
	}
	if bdEstimate(135) != "2h 15m" || bdEstimate(60) != "1h" || bdEstimate(45) != "45m" {
		t.Fatal("估时格式错误")
	}
}

func TestBdCollabQuadrants(t *testing.T) {
	st := bdState{boardID: "b", cardsFor: "b", boards: []bdBoard{{ID: "b", SupportsPlanning: true}}}
	st.cards = []bdCard{
		{ID: "todo", Column: "todo"},
		{ID: "working", Column: "doing", Chat: &bdChat{PaneID: "pane-working", Status: "working"}},
		{ID: "blocked", Column: "doing", Chat: &bdChat{Status: "blocked"}},
		{ID: "needs", Column: "doing", NeedsYou: true, Chat: &bdChat{Status: "working"}},
		{ID: "review", Column: "review"},
		{ID: "done", Column: "done"},
	}
	st.view = bdViewCollab
	groups := st.quadrants("2026-12-28", "")
	if len(groups[0].cards) != 1 || groups[0].cards[0].ID != "todo" {
		t.Fatalf("待安排分组错误 %#v", groups[0].cards)
	}
	if len(groups[1].cards) != 1 || groups[1].cards[0].ID != "working" {
		t.Fatalf("工作中分组错误 %#v", groups[1].cards)
	}
	if len(groups[2].cards) != 2 || groups[2].cards[0].ID != "blocked" || groups[2].cards[1].ID != "needs" {
		t.Fatalf("等你处理分组错误 %#v", groups[2].cards)
	}
	if len(groups[3].cards) != 1 || groups[3].cards[0].ID != "review" {
		t.Fatalf("待验收分组错误 %#v", groups[3].cards)
	}
}

func TestBdViewPreferenceRoundTrip(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	t.Cleanup(a.Close)
	st := a.bdSt()
	if st.view != bdViewCollab {
		t.Fatalf("首次打开应默认协作矩阵，得到 %d", st.view)
	}
	st.setView(bdViewPriority)
	a.bd = bdHosts{}
	if got := a.bdSt().view; got != bdViewPriority {
		t.Fatalf("优先级矩阵偏好未恢复，得到 %d", got)
	}
	st = a.bdSt()
	st.setView(bdViewBoard)
	a.bd = bdHosts{}
	if got := a.bdSt().view; got != bdViewBoard {
		t.Fatalf("看板偏好未恢复，得到 %d", got)
	}
}

func TestBdRunCardUsesExplicitRun(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	st := a.bdSt()
	st.boards = []bdBoard{{ID: "b", SupportsPlanning: true}}
	st.boardID, st.cardsFor = "b", "b"
	st.cards = []bdCard{{ID: "c", BoardID: "b", Manual: true, Column: "todo"}}
	card := st.cards[0]
	var method, requestPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			method, requestPath = r.Method, r.URL.Path
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"card": card})
	}))
	t.Cleanup(srv.Close)
	st.be = &herdr.Backend{Base: srv.URL, HTTP: srv.Client()}
	posted := make(chan func(), 3) // 操作和随后的两次刷新
	a.post = func(fn func()) { posted <- fn }
	a.bdRunCard(st, "c")
	select {
	case fn := <-posted:
		fn()
	case <-time.After(4 * time.Second):
		t.Fatal("显式委派请求未返回")
	}
	if method != http.MethodPost || requestPath != "/api/boards/cards/c/run" {
		t.Fatalf("手动任务错误地使用了 %s %s", method, requestPath)
	}
}

func TestBdMatrixTimer(t *testing.T) {
	var timer bdTimer
	start := time.Unix(1, 0)
	timer.toggle("a", start)
	timer.toggle("b", start.Add(time.Minute))
	timer.toggle("b", start.Add(2*time.Minute))
	timer.toggle("a", start.Add(3*time.Minute))
	end := start.Add(4 * time.Minute)
	if timer.running("b") || timer.elapsed("b", end) != time.Minute || timer.elapsed("a", end) != 2*time.Minute {
		t.Fatal("切换任务后只应累计当前任务的时间")
	}
	timer.toggle("", end)
	if timer.Key != "" || bdTimeText(timer.elapsed("a", end)) != "02:00" || bdTimeText(time.Hour) != "1:00:00" {
		t.Fatal("暂停或格式化错误")
	}
}

func TestBdMatrixActions(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	old := i18n.Language()
	defer i18n.SetLanguage(old)
	a := New()
	t.Cleanup(a.Close)
	i18n.SetLanguage("en")
	board := bdBoard{ID: "b", Name: "Inbox", SupportsPlanning: true, Parallel: 5}
	var card bdCard
	var lock sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodPost, http.MethodPatch:
			if err := json.NewDecoder(r.Body).Decode(&card); err != nil {
				t.Error(err)
			}
			if r.Method == http.MethodPost {
				card.ID, card.BoardID, card.Column = "c", "b", "todo"
			}
		case http.MethodGet:
		default:
			t.Errorf("未预期的请求 %s", r.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"card": card, "board": board, "boards": []bdBoard{board}, "cards": []bdCard{card}})
	}))
	defer srv.Close()
	posted := make(chan func(), 32)
	a.post = func(fn func()) { posted <- fn }
	st := a.bdSt()
	st.view = bdViewPriority
	st.boards = []bdBoard{board}
	st.boardID, st.cardsFor = "b", "b"
	st.be = &herdr.Backend{Base: srv.URL, HTTP: srv.Client()}
	st.probed, st.avail, st.prefRead = true, true, true
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { a.bdMatrix(c, p, 900) })
		a.bdNewTaskDialog(c, p)
	}, 900, 650)
	frames := func() {
		for range 4 {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v %v", err, tt.Texts())
		}
		frames()
	}
	settle := func() {
		t.Helper()
		if st.inflight == 0 {
			t.Fatalf("操作未发送 %v", tt.Texts())
		}
		for range 3 {
			select {
			case fn := <-posted:
				fn()
			case <-time.After(4 * time.Second):
				t.Fatal("未收到卡片或刷新结果")
			}
		}
		frames()
	}
	frames()
	click("Add task · " + bdQuadrantName(0))
	tt.Type("Book a meeting room")
	tt.Key(0, ui.KeyEnter)
	frames()
	settle()
	cd := st.card("c")
	if cd == nil || cd.Manual || cd.Plan.Minutes != 45 || cd.Plan.quadrant() != 0 {
		t.Fatalf("任务创建错误 %+v", cd)
	}
	// 模拟重启后直接打开矩阵。此时只有上次选中的看板 ID，没有任务缓存。
	artPrefSet(st.lastKey(), board.ID)
	a.bd = bdHosts{}
	st = a.bdSt()
	st.view = bdViewPriority
	st.be = &herdr.Backend{Base: srv.URL, HTTP: srv.Client()}
	a.bdProbeOf(st)
	for st.cardsFor != board.ID {
		select {
		case fn := <-posted:
			fn()
			if st.probed && st.cardsFor == "" && !st.loading {
				t.Fatal("已恢复看板但未请求任务")
			}
		case <-time.After(4 * time.Second):
			t.Fatal("重启后未加载看板任务")
		}
	}
	frames()
	if cd = st.card("c"); cd == nil || cd.Title != "Book a meeting room" {
		t.Fatal("重启后任务不可见")
	}
	src, _ := tt.Find(cd.Title)
	dst, _ := tt.Find(bdQuadrantName(3))
	tt.Press(src.X+8, src.Y+8)
	tt.Move(src.X+28, src.Y+8)
	tt.Move(dst.X+40, dst.Y+70)
	tt.Release(dst.X+40, dst.Y+70)
	frames()
	settle()
	if cd = st.card("c"); cd.Plan.quadrant() != 3 || cd.Column != "todo" || cd.Plan.Minutes != 45 {
		t.Fatalf("拖动任务错误 %+v", cd)
	}
	click("Start timer")
	if !a.bdClock().running(st.timerKey(cd.ID)) {
		t.Fatal("未开始计时")
	}
	click("Done · " + cd.Title)
	settle()
	if st.card("c").Column != "done" || a.bdClock().Key != "" {
		t.Fatal("勾选完成后未停止计时")
	}
	st.filters.done = true
	frames()
	click("Reopen task · " + cd.Title)
	settle()
	if st.card("c").Column != "todo" || st.card("c").Manual {
		t.Fatal("恢复任务后错误改变了委派标记")
	}
	st.setView(bdViewToday)
	frames()
	click("Add task")
	tt.Type("[self] Read notes")
	tt.Key(0, ui.KeyEnter)
	frames()
	settle()
	if !st.card("c").Manual || !tt.HasText("[self] Read notes") {
		t.Fatalf("今天新建的个人待办不可见 %v", tt.Texts())
	}
	click("Complete · [self] Read notes")
	settle()
	if st.card("c").Column != "done" || tt.HasText("[self] Read notes") {
		t.Fatal("已完成的任务不应留在今天的清单里")
	}
}

func TestBdMatrixLayout(t *testing.T) {
	old := i18n.Language()
	defer i18n.SetLanguage(old)
	for _, tc := range []struct {
		name    string
		w       int
		palette *theme.Palette
		lang    string
	}{{"dark", 1180, theme.Dark(), "zh"}, {"light", 1000, theme.Light(), "en"}, {"narrow", 410, theme.Dark(), "zh"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
			a := New()
			t.Cleanup(a.Close)
			i18n.SetLanguage(tc.lang)
			st := a.bdSt()
			st.view = bdViewPriority
			st.boardID, st.cardsFor = "b", "b"
			st.boards = []bdBoard{{ID: "b", Name: "工作计划", SupportsPlanning: true, Parallel: 5}}
			today := time.Now().Format(time.DateOnly)
			for q, titles := range [][]string{{"跟进产品反馈", "准备演示文稿", "确认上线时间"}, {"复盘本周进度", "整理设计规范", "制定下周计划", "更新项目文档", "阅读技术周报"}, {"预约会议室"}, {"浏览行业资讯", "整理书签", "归档旧资料"}} {
				for j, title := range titles {
					plan := bdPlan{Minutes: 45, Date: today}
					plan.move(q)
					if j%2 == 1 {
						plan.Project = "产品设计"
					}
					if j == 0 {
						plan.Tags = "本周"
					}
					st.cards = append(st.cards, bdCard{ID: fmt.Sprintf("%d-%d", q, j), BoardID: "b", Manual: true, Title: title, Column: "todo", Plan: plan})
				}
			}
			a.bdClock().toggle(st.timerKey("0-1"), time.Now().Add(-12*time.Minute-18*time.Second))
			p := tc.palette
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Row(c).Fill().Background(p.Background).Children(func() {
					page := ui.Column(c.Key("page")).Grow(1).Basis(0).MinWidth(0).FillHeight()
					page.Children(func() { a.bdHeader(c, p); a.bdMatrix(c, p, page.LayoutBounds().W) })
				})
				a.bdNewTaskDialog(c, p)
				a.bdCardDialog(c, p)
			}, tc.w, 800)
			frames := func() {
				for range 5 {
					tt.Advance(100 * time.Millisecond)
					tt.Frame()
				}
			}
			frames()
			bdShot(t, tt, "matrix-"+tc.name)
			first, ok := tt.Find(bdQuadrantName(0))
			second, ok2 := tt.Find(bdQuadrantName(1))
			if !ok || !ok2 || !tt.HasText("2h 15m") || !tt.HasText("3h 45m") {
				t.Fatalf("缺少象限或总时长 %v", tt.Texts())
			}
			if tc.w > 500 && (first.Y != second.Y || first.X >= second.X) || tc.w < 500 && first.Y >= second.Y {
				t.Fatalf("布局错误 %+v %+v", first, second)
			}
			if tc.name != "dark" {
				return
			}
			click := func(label string) {
				if err := tt.Click(label); err != nil {
					t.Fatalf("%v %v", err, tt.Texts())
				}
				frames()
			}
			click("暂停计时")
			if a.bdClock().running(st.timerKey("0-1")) || st.detail != "" {
				t.Fatal("暂停计时没有生效")
			}
			click(i18n.T("board.matrix.filters", "Filters"))
			if err := tt.ChooseMenuItem(bdImportant() + "  ·  8"); err != nil {
				t.Fatalf("重要筛选菜单项不存在: %v %v", err, tt.Menu())
			}
			frames()
			if tt.HasText("预约会议室") || !tt.HasText("更新项目文档") {
				t.Fatal("重要筛选错误")
			}
			click("清除筛选")
			click("添加任务 · " + bdQuadrantName(2))
			if !st.planOpen || st.planForm.plan.quadrant() != 2 {
				t.Fatal("加号未打开对应象限")
			}
			bdShot(t, tt, "matrix-add")
			click("取消")
			click("归档旧资料")
			if st.detail != "3-2" || !tt.HasText("交给智能体运行") {
				t.Fatal("未打开详情")
			}
			bdShot(t, tt, "matrix-edit")
		})
	}
}
