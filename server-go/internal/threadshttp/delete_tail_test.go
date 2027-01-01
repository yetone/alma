package threadshttp

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/routetest"
)

// Older steers could share a parent with the answer that continued the
// conversation. Both were already visible, in distinct slots. Exercise
// DELETE and successive GETs: the first GET alone used to look correct.
func TestDeleteTailKeepsActivePath(t *testing.T) {
	for _, c := range []struct {
		name, selection    string
		continued, deleted int
		readBetween        bool
	}{
		{"one", "both", 133, 1, false},
		{"several", "both", 133, 10, false},
		{"read between deletes", "both", 133, 2, true},
		{"read after each delete", "both", 133, 5, true},
		{"pages", "both", 400, 1, false},
		{"page between deletes", "both", 400, 2, true},
		{"equal branches", "both", 2, 1, false},
		{"short selected", "short", 133, 1, false},
		{"long selected", "long", 133, 1, false},
		{"linear", "", 0, 1, false},
		{"no deletion", "both", 133, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, reg, _ := setupB22(t, nil)
			thread(t, db, "t", "T", "{}")
			chain := func(prefix, parent string, n int) []string {
				var ids []string
				for i := range n {
					id := fmt.Sprintf("%s%d", prefix, i)
					role := "assistant"
					if id == "steer0" || (prefix == "m" && i%2 == 0) {
						role = "user"
					}
					row(t, db, id, "t", parent, t1, fmt.Sprintf(`{"id":"%s","role":"%s","parts":[]}`, id, role))
					ids = append(ids, id)
					parent = id
				}
				return ids
			}
			want := chain("m", "", 15)
			if c.continued > 0 {
				steer := chain("steer", "m14", 2)
				reply := chain("reply", "m14", c.continued)
				if c.selection != "long" {
					want = append(want, steer...)
				}
				if c.selection != "short" {
					want = append(want, reply...)
				}
			}
			tail := chain("tail", want[len(want)-1], c.deleted)
			path := slices.Concat(want, tail)
			exec(t, db, `UPDATE chat_threads SET metadata = ?`, `{"activePath":`+js(strs(path))+`,"_activePathRebuilt":true}`)
			for c.readBetween && len(tail) > 1 {
				// Drop the missing ID with a read, then delete again
				// before the pending migration.
				routetest.Want(t, reg, "DELETE", "/api/messages/"+tail[len(tail)-1], "", 204)
				tail = tail[:len(tail)-1]
				between := path[:len(want)+len(tail)]
				url := "/api/threads/t"
				if len(between) > 300 {
					url += "?tail=300"
				}
				got := routetest.Obj(t, reg, "GET", url, "", 200)
				if g458IDs(got) != strings.Join(between[max(0, len(between)-300):], ",") {
					t.Fatal("wrong page between deletes")
				}
			}
			for _, id := range tail {
				routetest.Want(t, reg, "DELETE", "/api/messages/"+id, "", 204)
			}
			if c.readBetween && len(want) > 300 {
				anchor := len(want) + 1 - 300
				page := routetest.Obj(t, reg, "GET", "/api/threads/t?before="+want[anchor]+"&limit=300", "", 200)
				if g458IDs(page) != strings.Join(want[:anchor], ",") {
					t.Fatal("lost the anchor from between deletes")
				}
			}

			if len(want) > 300 {
				start := len(want) - 300
				last := routetest.Obj(t, reg, "GET", "/api/threads/t?tail=300", "", 200)
				if last.Val("messagesOffset") != float64(start) || last.Val("messagesTotal") != float64(len(want)) || g458IDs(last) != strings.Join(want[start:], ",") {
					t.Fatal("wrong tail page")
				}
				first := routetest.Obj(t, reg, "GET", "/api/threads/t?before="+want[start]+"&limit=300", "", 200)
				if first.Val("messagesOffset") != float64(0) || first.Val("messagesTotal") != float64(len(want)) || g458IDs(first) != strings.Join(want[:start], ",") {
					t.Fatal("wrong earlier page")
				}
				routetest.Obj(t, reg, "GET", "/api/threads/t?before=tail0", "", 409)
			}
			for i := 1; i <= 3; i++ {
				got := routetest.Obj(t, reg, "GET", "/api/threads/t", "", 200)
				if ids := g458IDs(got); ids != strings.Join(want, ",") {
					t.Fatalf("read %d: got %d messages (%s), want original %d", i, len(got.Val("messages").([]any)), ids, len(want))
				}
				var stored string
				if err := db.QueryRow(`SELECT json_extract(metadata, '$.activePath') FROM chat_threads WHERE id = 't'`).Scan(&stored); err != nil || stored != js(strs(want)) {
					t.Fatalf("read %d stored %s: %v", i, stored, err)
				}
			}
		})
	}
}

// A previous read may already have dropped the deleted IDs. Only that
// second pass (explicit false) has a prior selection to protect. An
// unmarked path still follows branch-both-in-path in the G7 contract.
func TestMigrateAfterPathCleanup(t *testing.T) {
	t.Run("switch retry before migration", func(t *testing.T) {
		db, reg, _ := setupB22(t, nil)
		g458Thread(t, db, `{"activePath":["u","steer","a2","follow","tail"],"_activePathRebuilt":true}`)
		row(t, db, "steer", "t", "u", t1, userHello)
		row(t, db, "follow", "t", "a2", t2, userHello)
		row(t, db, "tail", "t", "follow", t2, asstMsg)
		routetest.Want(t, reg, "DELETE", "/api/messages/tail", "", 204)
		routetest.Obj(t, reg, "GET", "/api/threads/t", "", 200)
		routetest.Obj(t, reg, "POST", "/api/messages/a2/switch-version", `{"toMessageId":"a"}`, 200)
		if ids := g458IDs(routetest.Obj(t, reg, "GET", "/api/threads/t", "", 200)); ids != "u,steer,a" {
			t.Fatalf("switched path = %s", ids)
		}
		routetest.Obj(t, reg, "POST", "/api/messages/a/switch-version", `{"toMessageId":"a2"}`, 200)
		if ids := g458IDs(routetest.Obj(t, reg, "GET", "/api/threads/t", "", 200)); ids != "u,steer,a2,follow" {
			t.Fatalf("restored path = %s", ids)
		}
	})

	for _, c := range []struct{ name, path, want string }{
		{"already cleaned", "u,a,b2,b3,u2,a3", "u,a,b2,b3,u2,a3"},
		{"first migration", "u,a,b2,u2", "u,a,u2,a3"},
		{"missing ancestor", "u,a,b3,u2", "u,a,u2,a3"},
		{"reversed ancestry", "u,a,b3,b2,u2", "u,a,u2,a3"},
		{"prefix", "u,a,u2", "u,a,u2,a3"},
		{"prefix with missing tail", "u,a,u2,gone", "u,a,u2,a3"},
		{"missing ancestor and tail", "u,a,b3,u2,gone", "u,a,u2,a3"},
		{"retry versions", "u,a,u2,retry", "u,a,retry"},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, _, _ := setupB22(t, nil)
			settled(t, db)
			row(t, db, "u2", "t", "a", t1, userHello)
			row(t, db, "a3", "t", "u2", t1, asstMsg)
			row(t, db, "b2", "t", "a", t2, userHello)
			row(t, db, "b3", "t", "b2", t2, asstMsg)
			row(t, db, "retry", "t", "a", t2, userHello)
			exec(t, db, `UPDATE chat_messages SET slot_id = 'u2' WHERE id = 'retry'`)
			meta := `{"activePath":` + js(strs(strings.Split(c.path, ",")))
			if c.name != "first migration" {
				meta += `,"_activePathRebuilt":false`
			}
			exec(t, db, `UPDATE chat_threads SET metadata = ?`, meta+"}")
			got, err := ReadThreadRepaired(context.Background(), db, "t")
			if err != nil || got == nil {
				t.Fatalf("read: %v", err)
			}
			if ids := g458IDs(got); ids != c.want {
				t.Fatalf("got %s, want %s", ids, c.want)
			}
		})
	}
}
