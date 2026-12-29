package board

import (
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestProjectManualCardPlan(t *testing.T) {
	p := newProjRig(t)
	b := p.create("name", "Shared", "cwd", p.proj, "project", true, "parallel", 0)
	bid := str(b, "id")
	p.add(bid, "title", "Personal", "manual", true, "plan", in("urgent", true, "minutes", 30))
	p.herdr.spaces = []Workspace{{ID: "w7", Label: "app", Folder: p.proj}}
	other := p.other(filepath.Join(p.root, "other.json"))
	card := getCards(t, other, bid)[0]
	plan, ok := jsonx.AsObject(card.Val("plan"))
	if !ok || card.Val("manual") != true || plan.Val("urgent") != true || plan.Val("minutes") != float64(30) {
		t.Fatalf("未从项目加载手动任务及估时 %v", card)
	}
	p.edit(func(root *jsonx.Object) {
		entry := entryCards(entries(root)[0])[0]
		entry.Set("title", "Edited")
		entry.Delete("manual")
		entry.Delete("plan")
	})
	card = getCards(t, other, bid)[0]
	eq(t, str(card, "title"), "Edited")
	eq(t, card.Val("manual") == true, true)
	eq(t, jsonx.MarshalString(card.Val("plan")), jsonx.MarshalString(plan))
}

func TestManualCardPlan(t *testing.T) {
	file := filepath.Join(t.TempDir(), "boards.json")
	r := newRig(t, Options{File: file})
	b := r.board("parallel", 1)
	c, _ := r.add(b, "title", "personal", "manual", true, "plan", in("date", "2028-02-29", "minutes", 45, "urgent", true))
	id := str(c, "id")
	r.update(id, "plan", in("urgent", false, "important", true))
	_, err := r.svc.UpdateCard(id, in("plan", in("date", "2027-02-29")), From{})
	wantErr(t, err, "invalid card plan")
	r.add(b, "title", "next")
	eqList(t, titlesIn(r.cards(b), "doing"), "next")
	eq(t, len(r.herdr.starts()), 1)
	saved := newRig(t, Options{File: file}).card(id)
	eq(t, str(saved, "column"), "todo")
	eq(t, saved.Val("manual") == true, true)
	plan, ok := jsonx.AsObject(saved.Val("plan"))
	if !ok {
		t.Fatal("未保存计划")
	}
	eq(t, str(plan, "date"), "2028-02-29")
	eq(t, plan.Val("minutes") == float64(45), true)
	eq(t, plan.Val("urgent") == false && plan.Val("important") == true, true)
}
