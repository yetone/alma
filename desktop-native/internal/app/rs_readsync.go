package app

// A chat read on one device is read on all (Discord: Been, "已读的 Replies
// 电脑和移动端没有同步"): the unread dot was this computer's alone, so a
// reply read on the phone still waited here as unread. Clearing a dot
// here tells the server (POST /api/threads/:id/read), thread_read from
// another device clears it here, and metadata.readAt clears a dot whose
// reply was read elsewhere while this app was closed.

import (
	"context"
	"encoding/json"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// rsRead clears id's dot (and any room unread avatars), and tells the other
// devices when there was one.
func (a *App) rsRead(id string) {
	if id == "" {
		return
	}
	roomUnread := a.botRoomHasUnread(id)
	roomNeedsSeed := !roomUnread && a.botRoomNeedsReadSeed(id)
	if !a.unread[id] && !roomUnread && !roomNeedsSeed {
		return
	}
	delete(a.unread, id)
	delete(a.w8().manualUnread, id)
	if roomUnread {
		a.botRoomClearUnread(id)
	} else if roomNeedsSeed {
		a.botRoomMarkSeeded(id)
	}
	if cl := a.client; cl != nil {
		go func() {
			_ = cl.MarkThreadRead(context.WithoutCancel(a.ctx), id)
			if roomUnread {
				a.update(func() { a.botRoomRefreshReadFence(id) })
			}
		}()
	}
}

// rsOnRead is thread_read: read on another device.
func (a *App) rsOnRead(id string) {
	if id == "" || id == ux36Held {
		return
	}
	delete(a.unread, id)
	delete(a.w8().manualUnread, id)
	if a.botRoomFor(id) != nil {
		a.botRoomClearUnread(id)
	}
}

// rsReadAt is metadata.readAt (epoch ms), zero when unset.
func rsReadAt(t api.Thread) time.Time {
	if len(t.Metadata) == 0 {
		return time.Time{}
	}
	var m struct {
		ReadAt float64 `json:"readAt"`
	}
	if json.Unmarshal(t.Metadata, &m) != nil || m.ReadAt <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(int64(m.ReadAt))
}

// rsApplyReadAt drops each dot whose thread was read, anywhere, after its
// last change: a read never moves updatedAt, a reply does.
func (a *App) rsApplyReadAt(ts []api.Thread) {
	for _, t := range ts {
		if !a.unread[t.ID] || t.ID == ux36Held {
			continue
		}
		read := rsReadAt(t)
		if read.IsZero() {
			continue
		}
		up, err := time.Parse(time.RFC3339Nano, t.UpdatedAt)
		if err != nil || !read.Before(up) {
			delete(a.unread, t.ID)
		}
	}
	a.pruneLeadChildUnread()
}
