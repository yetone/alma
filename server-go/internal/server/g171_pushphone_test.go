package server

import (
	"context"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/personal"
)

// G171: the personal agent's phone push goes out through Go's sender, not
// Node; at the desk or with no phone it sends nothing, and with no Go
// sender Node is asked.
func TestG171PushPhone(t *testing.T) {
	s, db, sent := pushServer(t)
	var collapseIDs []string
	origSend := s.Push.Send
	s.Push.Send = func(f *jsonx.Object) bool {
		n, _ := jsonx.AsObject(f.Val("notifications").([]any)[0])
		collapseIDs = append(collapseIDs, n.Val("collapseId").(string))
		return origSend(f)
	}
	var asked []string
	h := &personal.NodeHost{DB: s.DB, Call: func(_ context.Context, body any, _ bool) (any, error) {
		asked = append(asked, "node")
		return nil, nil
	}}
	s.personalPushPhoneGo(h)
	ctx := context.Background()

	h.PushPhone(ctx, "main", "Alma", "at the desk", "m0")
	if len(*sent) != 0 || len(asked) != 0 {
		t.Fatal(*sent, asked)
	}
	t.Setenv("ALMA_MOBILE_PUSH_IGNORE_IDLE", "1")
	h.PushPhone(ctx, "main", "Alma", "The build is green.", "m1")
	h.PushPhone(ctx, "main", "Alma", "Second reminder.", "m2")
	if len(*sent) != 2 || (*sent)[0] != "reply|Alma|The build is green." || (*sent)[1] != "reply|Alma|Second reminder." || len(asked) != 0 {
		t.Fatal(*sent, asked)
	}
	if strings.Join(collapseIDs, ",") != "reply:main:m1,reply:main:m2" {
		t.Fatalf("collapseIds = %v", collapseIDs)
	}
	if _, err := db.Exec(`DELETE FROM mobile_push_devices`); err != nil {
		t.Fatal(err)
	}
	h.PushPhone(ctx, "main", "Alma", "no phone", "m3")
	if len(*sent) != 2 || len(asked) != 0 {
		t.Fatal(*sent, asked)
	}
	s.Push = nil
	h.PushPhone(ctx, "main", "Alma", "Node's", "m4")
	if len(asked) != 1 {
		t.Fatal(asked)
	}

	t.Setenv(personalNoticesNodeKey, "1")
	h2 := &personal.NodeHost{}
	s.personalPushPhoneGo(h2)
	if h2.GoPushPhone != nil {
		t.Fatal("kill switch: want Node")
	}
}
