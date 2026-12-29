package app

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// 计划与执行状态分开。旧卡片的零值自然落在右下角。
type bdPlan struct {
	Important bool   `json:"important"`
	Urgent    bool   `json:"urgent"`
	Minutes   int    `json:"minutes"`
	Date      string `json:"date"`
	Project   string `json:"project"`
	Tags      string `json:"tags"`
}

func (p bdPlan) quadrant() int {
	q := 3
	if p.Important {
		q -= 2
	}
	if p.Urgent {
		q--
	}
	return q
}

func (p *bdPlan) move(q int) { p.Important, p.Urgent = q < 2, q%2 == 0 }

func (p bdPlan) project() string {
	if s := strings.TrimSpace(p.Project); s != "" {
		return s
	}
	return "Inbox"
}

func (p bdPlan) tags() []string {
	var tags []string
	for _, tag := range strings.Split(strings.ReplaceAll(p.Tags, "，", ","), ",") {
		if s := strings.TrimSpace(tag); s != "" && !slices.Contains(tags, s) {
			tags = append(tags, s)
		}
	}
	return tags
}

// 只提交本人改过的字段，保留编辑期间其他设备对计划的修改。
func (p bdPlan) changes(was bdPlan) map[string]any {
	patch := map[string]any{}
	if p.Important != was.Important {
		patch["important"] = p.Important
	}
	if p.Urgent != was.Urgent {
		patch["urgent"] = p.Urgent
	}
	if p.Date != was.Date {
		patch["date"] = p.Date
	}
	if p.Minutes != was.Minutes {
		patch["minutes"] = p.Minutes
	}
	if p.Project != was.Project {
		patch["project"] = strings.TrimSpace(p.Project)
	}
	if p.Tags != was.Tags {
		patch["tags"] = strings.TrimSpace(p.Tags)
	}
	return patch
}

type bdPlanForm struct {
	bdPlan
	original bdPlan
	minutes  string
}

func bdEditPlan(plan bdPlan) bdPlanForm {
	f := bdPlanForm{bdPlan: plan, original: plan}
	if plan.Minutes > 0 {
		f.minutes = strconv.Itoa(plan.Minutes)
	}
	return f
}

func (f *bdPlanForm) validate() string {
	text := strings.TrimSpace(f.minutes)
	n, err := strconv.Atoi(text)
	if text != "" && (err != nil || n < 0 || n > 525600) {
		return i18n.T("board.matrix.invalidTime", "Enter a whole number of minutes from 0 to 525600.")
	}
	if _, err := time.Parse(time.DateOnly, f.Date); f.Date != "" && err != nil {
		return i18n.T("board.matrix.invalidDate", "Choose a valid date.")
	}
	if len(utf16.Encode([]rune(f.Project))) > 500 || len(utf16.Encode([]rune(f.Tags))) > 500 {
		return i18n.T("board.matrix.tooLong", "Project and tags can each have up to 500 characters.")
	}
	f.Minutes = n
	return ""
}

func bdEstimate(n int) string {
	switch {
	case n < 60:
		return strconv.Itoa(n) + "m"
	case n%60 == 0:
		return strconv.Itoa(n/60) + "h"
	default:
		return fmt.Sprintf("%dh %dm", n/60, n%60)
	}
}

type bdFilters struct {
	today, important, urgent, doing, done bool
	project, tag, query                   string
}

func (f bdFilters) match(cd *bdCard, today string, running bool) bool {
	p := cd.Plan
	if (cd.Column == "done") != f.done || f.today && p.Date != today {
		return false
	}
	if f.important && !p.Important || f.urgent && !p.Urgent || f.doing && cd.Column != "doing" && !running {
		return false
	}
	if f.project != "" && p.project() != f.project || f.tag != "" && !slices.Contains(p.tags(), f.tag) {
		return false
	}
	query := strings.ToLower(strings.TrimSpace(f.query))
	return query == "" || strings.Contains(strings.ToLower(cd.Title+" "+cd.Body+" "+p.project()+" "+p.Tags), query)
}

func (f bdFilters) newPlan(q int, today string) bdPlan {
	p := bdPlan{Minutes: 45, Date: today, Project: f.project, Tags: f.tag}
	p.move(q)
	return p
}

type bdQuadrant struct {
	cards   []*bdCard
	minutes int
}

func (st *bdState) quadrants(today, running string) (out [4]bdQuadrant) {
	if st.cardsFor != st.boardID {
		return
	}
	for i := range st.cards {
		cd := &st.cards[i]
		if st.filters.match(cd, today, cd.ID == running) {
			index := cd.Plan.quadrant()
			if st.view == bdViewCollab {
				index = bdCollabQuadrant(cd)
			}
			q := &out[index]
			q.cards = append(q.cards, cd)
			q.minutes += cd.Plan.Minutes
		}
	}
	return
}

func (st *bdState) planning() bool {
	b := st.board()
	return b != nil && b.SupportsPlanning
}

func (st *bdState) matrixView() bool   { return st.planning() && st.view != bdViewBoard }
func (st *bdState) collabView() bool   { return st.planning() && st.view == bdViewCollab }
func (st *bdState) priorityView() bool { return st.planning() && st.view == bdViewPriority }
func (st *bdState) todayView() bool    { return st.planning() && st.view == bdViewToday }

func (st *bdState) setView(view bdViewMode) {
	st.view = view
	st.filters = bdFilters{}
	st.todayExpanded = ""
	artPrefSet(st.lastKey()+".view", view)
}

// “等你处理”由对话决定。只有运行中的对话才显示为正在工作。
func bdCollabQuadrant(cd *bdCard) int {
	switch cd.Column {
	case "review":
		return 3
	case "doing":
		if cd.NeedsYou || bdDockChat(cd) == "" || cd.Chat.Status != "working" {
			return 2
		}
		return 1
	default:
		return 0
	}
}

func (a *App) bdPatchPlan(st *bdState, id string, patch map[string]any) {
	if len(patch) == 0 {
		return
	}
	a.bdMutateOf(st, http.MethodPatch, bdPath("cards", id), map[string]any{"plan": patch}, a.bdPlanResult)
}

func (a *App) bdPlanResult(_ *bdCard, _ string, err error) {
	if err != nil {
		a.pushToast(toastError, i18n.T("board.matrix.failed", "Couldn't save the task: {{error}}", "error", err.Error()), "")
	}
}

// 计时属于当前使用者，不随团队看板同步。开始、暂停和切换时才写本地偏好。
type bdTimer struct {
	Key   string
	Since time.Time
	Spent map[string]time.Duration
}

func (st *bdState) timerKey(id string) string { return st.host + "/" + st.boardID + "/" + id }

func (t *bdTimer) running(key string) bool { return t.Key == key && !t.Since.IsZero() }

func (t *bdTimer) elapsed(key string, now time.Time) time.Duration {
	d := t.Spent[key]
	if t.running(key) {
		d += max(0, now.Sub(t.Since))
	}
	return d
}

func (t *bdTimer) toggle(key string, now time.Time) {
	if t.Spent == nil {
		t.Spent = map[string]time.Duration{}
	}
	pause := t.running(key)
	if t.Key != "" {
		t.Spent[t.Key] = t.elapsed(t.Key, now)
	}
	t.Key, t.Since = key, time.Time{}
	if !pause && key != "" {
		t.Since = now
	}
}

func (a *App) bdClock() *bdTimer {
	if a.bd.timer == nil {
		a.bd.timer = &bdTimer{}
		artPrefGet("alma.board.timer", a.bd.timer)
	}
	return a.bd.timer
}

func (a *App) bdToggleTimer(key string) {
	t := a.bdClock()
	t.toggle(key, time.Now())
	artPrefSet("alma.board.timer", t)
}

func (a *App) bdTimerCard(st *bdState) *bdCard {
	clock := a.bdClock()
	if clock.Key == "" || st.cardsFor != st.boardID {
		return nil
	}
	id, ok := strings.CutPrefix(clock.Key, st.timerKey(""))
	if !ok {
		return nil
	}
	return st.card(id)
}

// 只在服务端成功返回后停表。加载中或断网时的空列表不能证明任务已删除。
func (a *App) bdTimerSync(st *bdState) {
	clock := a.bdClock()
	if id, ok := strings.CutPrefix(clock.Key, st.timerKey("")); ok && st.cardsFor == st.boardID {
		if cd := st.card(id); cd == nil || cd.Column == "done" {
			a.bdToggleTimer("")
		}
	}
}

func (a *App) bdRunningID(st *bdState) string {
	if cd := a.bdTimerCard(st); cd != nil && !a.bdClock().Since.IsZero() {
		return cd.ID
	}
	return ""
}

func bdTimeText(span time.Duration) string {
	s := int(span.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}
