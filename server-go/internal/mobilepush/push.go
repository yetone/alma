package mobilepush

// G37b: MobilePushService.notify / handleResult in Go. The Go server sends
// a phone push through its own relay runtime while the lazy Node child is
// idle (a reply, a question card), and handles every `pushed` answer the
// relay sends back: dead tokens are dropped from mobile_push_devices.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nooutput"
)

// Sound is MOBILE_PUSH_SOUND, Alma's chime in the iOS app bundle.
const Sound = "alma-chime.wav"

const (
	titleMax = 80
	bodyMax  = 180
	// payloadMax is PAYLOAD_MAX_BYTES: APNs refuses over 4 KiB.
	payloadMax = 3500
)

// Content is MobilePushContent.
type Content struct {
	ThreadID string
	Title    string
	Body     string
	Kind     string // reply | question | agent
	// Data is extra keys the phone reads on tap, in order.
	Data [][2]string
	// Category is a notification category (its buttons); "" for none.
	Category string
	// Mesh is the terminal's key across an hc mesh (nil: not a core pane).
	Mesh *Mesh
}

// PairingKey is mobilePairingKey: the first 16 hex digits of the trimmed
// connect code's SHA-256, "" for none.
func PairingKey(connectCode string) string {
	code := jsonx.TrimJS(connectCode)
	if code == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])[:16]
}

// Sender is the Go half of MobilePushService: notify and handleResult.
type Sender struct {
	DB func() *sql.DB
	// Send hands a frame to the live relay client (false: none).
	Send func(frame *jsonx.Object) bool
	// PairingKey names this Mac to the phone ("" for none).
	PairingKey func() string
	// Now is the clock (tests).
	Now func() time.Time
	// After is time.AfterFunc (tests).
	After func(d time.Duration, f func())
	// Mute drops a push before any phone is told (nil: none muted): a
	// Lead child's, when Settings → Notifications mutes them.
	Mute func(ctx context.Context, c Content) bool

	mu              sync.Mutex
	counter         int
	lastUnsupported time.Time
	digests         map[string]*digestState
}

// digestState is one phone's summary window (DigestState).
type digestState struct {
	last  time.Time
	held  []Content
	timed bool
}

func (s *Sender) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Sender) frameID() string {
	s.mu.Lock()
	s.counter++
	n := s.counter
	s.mu.Unlock()
	return "p" + strconv.Itoa(n) + "-" + strconv.FormatInt(s.now().UnixMilli(), 36)
}

// HasDevices is `hasDevices`: at least one row.
func HasDevices(ctx context.Context, db *sql.DB) (bool, error) {
	var one int
	err := db.QueryRowContext(ctx, `SELECT 1 FROM mobile_push_devices LIMIT 1`).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

// cut is clamp() for a notification: never fails. A cut through a
// surrogate pair drops its lone first half (Node sends it as "\ud83d").
func cut(text string, max int) string {
	t, _ := clamp(text, 1<<30) // whitespace collapsed and trimmed, never cut
	u := utf16.Encode([]rune(t))
	if len(u) <= max {
		return t
	}
	c := u[:max-1]
	if last := c[len(c)-1]; last >= 0xd800 && last < 0xdc00 {
		c = c[:len(c)-1]
	}
	return strings.TrimRightFunc(string(utf16.Decode(c)), jsonx.IsJSSpace) + "…"
}

// Notify is MobilePushService.notify: one notification per registered
// phone, as each asked (prefs.go): skipped, silent, or held for its next
// summary. The frame that went out, or nil when nothing was sent now (no
// phones, none that wants it now, an empty body, no relay socket).
func (s *Sender) Notify(ctx context.Context, c Content) (*jsonx.Object, error) {
	db := s.DB()
	if db == nil {
		return nil, nil
	}
	devs, err := devices(ctx, db)
	if err != nil {
		return nil, err
	}
	if len(devs) == 0 {
		return nil, nil
	}
	if cut(c.Body, bodyMax) == "" {
		return nil, nil
	}
	// "(no output)" says nothing: the clients hide such a reply, so no
	// phone buzzes for it (a reply, a run's notice, an agent's alert).
	if nooutput.IsWholeSentinel(c.Body) {
		return nil, nil
	}
	if s.Mute != nil && s.Mute(ctx, c) {
		return nil, nil
	}
	urgent := Urgent(c)
	now := s.now()
	notes := make([]any, 0, len(devs))
	for _, d := range devs {
		p := d.prefs()
		r := route(p, c)
		if r == "drop" {
			continue
		}
		if !urgent && p.Batch > 0 && s.hold(d.token, p.Batch, c, now) {
			continue
		}
		notes = append(notes, s.build(d, c, r == "quiet", false))
	}
	return s.sendFrame(notes), nil
}

func (s *Sender) sendFrame(notes []any) *jsonx.Object {
	if len(notes) == 0 {
		return nil
	}
	frame := jsonx.NewRecord(3)
	frame.Set("t", "push")
	frame.Set("id", s.frameID())
	frame.Set("notifications", notes)
	if s.Send == nil || !s.Send(frame) {
		return nil
	}
	return frame
}

func (d device) prefs() *Prefs {
	if d.notify != nil {
		return d.notify
	}
	return &DefaultPrefs
}

// hold is hold: the first push of a phone's window goes out (false); later
// ones wait (true) and leave together when the window ends.
func (s *Sender) hold(token string, minutes int, c Content, now time.Time) bool {
	window := time.Duration(minutes) * time.Minute
	s.mu.Lock()
	if s.digests == nil {
		s.digests = map[string]*digestState{}
	}
	st := s.digests[token]
	if st == nil || (len(st.held) == 0 && now.Sub(st.last) >= window) {
		if st == nil {
			st = &digestState{}
			s.digests[token] = st
		}
		st.last = now
		s.mu.Unlock()
		return false
	}
	st.held = append(st.held, c)
	if len(st.held) > 50 {
		st.held = st.held[1:]
	}
	timer := !st.timed
	st.timed = true
	wait := st.last.Add(window).Sub(now)
	s.mu.Unlock()
	if timer {
		if wait < 0 {
			wait = 0
		}
		after := s.After
		if after == nil {
			after = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
		}
		after(wait, func() { s.flush(token, st) })
	}
	return true
}

// flush is flush: what a phone's window held, as one notification.
func (s *Sender) flush(token string, st *digestState) {
	s.mu.Lock()
	held := st.held
	st.held, st.timed, st.last = nil, false, s.now()
	s.mu.Unlock()
	if len(held) == 0 {
		return
	}
	db := s.DB()
	if db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	devs, err := devices(ctx, db)
	if err != nil {
		return
	}
	for _, d := range devs {
		if d.token != token {
			continue
		}
		p := d.prefs()
		// The phone may have changed its mind while they waited.
		var kept []Content
		for _, c := range held {
			if route(p, c) != "drop" {
				kept = append(kept, c)
			}
		}
		if len(kept) == 0 {
			return
		}
		var n *jsonx.Object
		if len(kept) == 1 {
			n = s.build(d, kept[0], !p.Sound, false)
		} else {
			n = s.build(d, digestContent(kept, p.Lang), !p.Sound, true)
		}
		s.sendFrame([]any{n})
		return
	}
	s.mu.Lock()
	delete(s.digests, token)
	s.mu.Unlock()
}

// build is build: one phone's notification, as before for a phone with no
// prefs; quiet without the sound; a summary under its own collapse id.
func (s *Sender) build(d device, c Content, quiet, digest bool) *jsonx.Object {
	title := cut(c.Title, titleMax)
	if title == "" {
		title = "Alma"
	}
	body := cut(c.Body, bodyMax)
	collapseID := c.Kind + ":" + c.ThreadID
	if u := utf16.Encode([]rune(collapseID)); len(u) > 64 {
		collapseID = string(utf16.Decode(u[:64]))
	}
	if digest {
		collapseID = "digest"
	} else if c.Mesh != nil {
		collapseID = MeshCollapseID(c.Mesh.Key)
	} else if c.Kind == "reply" {
		if msgID := strings.TrimSpace(c.data("messageId")); msgID != "" {
			collapseID = ReplyCollapseID(c.ThreadID, msgID)
		}
	}
	category := c.Category
	if digest {
		category = ""
	}
	threadID := c.ThreadID
	if digest {
		threadID = "alma.digest"
	}
	mac := ""
	if s.PairingKey != nil {
		mac = s.PairingKey()
	}

	alert := jsonx.NewRecord(2)
	alert.Set("title", title)
	alert.Set("body", body)
	aps := jsonx.NewRecord(4)
	aps.Set("alert", alert)
	if quiet {
		aps.Set("interruption-level", "passive")
	} else {
		aps.Set("sound", Sound)
	}
	aps.Set("thread-id", threadID)
	if category != "" {
		aps.Set("category", category)
	}
	alma := jsonx.NewRecord(5 + len(c.Data))
	alma.Set("kind", c.Kind)
	alma.Set("threadId", c.ThreadID)
	if mac != "" {
		alma.Set("mac", mac)
	}
	for _, kv := range c.Data {
		alma.Set(kv[0], kv[1])
	}
	if c.Mesh != nil && !digest {
		alma.Set("mesh", c.Mesh.Key)
	}
	if quiet {
		alma.Set("quiet", "1")
	}
	payload := jsonx.NewRecord(2)
	payload.Set("aps", aps)
	payload.Set("alma", alma)
	if len(jsonx.Marshal(payload)) > payloadMax {
		body = cut(body, 100)
		alert.Set("body", body)
	}
	n := jsonx.NewRecord(5)
	n.Set("token", d.token)
	n.Set("environment", d.environment)
	if d.platform != "android" {
		n.Set("collapseId", collapseID)
		n.Set("payload", payload)
		return n
	}
	// FCM data messages are flat string maps: the alert, the category, then
	// the keys the iOS app reads under `alma`.
	data := jsonx.NewRecord(3 + alma.Len())
	data.Set("title", title)
	data.Set("body", body)
	if category != "" {
		data.Set("category", category)
	}
	for _, k := range alma.Keys() {
		v, _ := alma.Val(k).(string)
		data.Set(k, v)
	}
	android := jsonx.NewRecord(1)
	android.Set("data", data)
	n.Set("platform", "android")
	// FCM stores only four distinct collapse keys per token. Let the
	// phone coalesce retries of an individual data message by messageId.
	if digest || c.Mesh != nil || c.Kind != "reply" || strings.TrimSpace(c.data("messageId")) == "" {
		n.Set("collapseId", collapseID)
	}
	n.Set("payload", android)
	return n
}

// UpdateActivity is updateActivity: a Live Activity update, to the
// activity's own push token (not a device token); false when there is no
// relay socket to carry it.
func (s *Sender) UpdateActivity(update *jsonx.Object) bool {
	if update == nil {
		return false
	}
	n := update.Clone()
	n.Set("pushType", "liveactivity")
	frame := jsonx.NewRecord(3)
	frame.Set("t", "push")
	frame.Set("id", s.frameID())
	frame.Set("notifications", []any{n})
	return s.Send != nil && s.Send(frame)
}

var (
	deadAPNs = map[string]bool{"BadDeviceToken": true, "Unregistered": true, "DeviceTokenNotForTopic": true}
	deadFCM  = map[string]bool{"UNREGISTERED": true, "SENDER_ID_MISMATCH": true}
)

// HandleResult is MobilePushService.handleResult: the relay's answer to a
// push frame; tokens APNs or FCM will never deliver to again are dropped.
func (s *Sender) HandleResult(ctx context.Context, frame *jsonx.Object) {
	if frame == nil {
		return
	}
	if jsonx.Truthy(frame.Val("unsupported")) {
		s.mu.Lock()
		now := s.now()
		warn := now.Sub(s.lastUnsupported) > time.Hour
		if warn {
			s.lastUnsupported = now
		}
		s.mu.Unlock()
		if warn {
			log.Printf("[MobilePush] The relay has no APNs key configured; phone notifications are not delivered")
		}
		return
	}
	results, _ := frame.Val("results").([]any)
	for _, v := range results {
		r, ok := jsonx.AsObject(v)
		if !ok {
			continue
		}
		raw, _ := r.Val("token").(string)
		token := normaliseToken(raw)
		if token == "" {
			continue
		}
		status, _ := r.Val("status").(float64)
		reason, _ := r.Val("reason").(string)
		dead := status == 410 ||
			(status == 400 && deadAPNs[reason]) ||
			(!apnsRe.MatchString(token) && (status == 404 || deadFCM[reason]))
		switch {
		case dead:
			if db := s.DB(); db != nil {
				if _, err := db.ExecContext(ctx, `DELETE FROM mobile_push_devices WHERE token = ?`, token); err != nil {
					log.Printf("[MobilePush] Failed to drop a dead device token: %v", err)
					continue
				}
			}
			why := reason
			if why == "" {
				why = jsonx.FormatNumber(status)
			}
			log.Printf("[MobilePush] Dropped dead device token { reason: %s }", why)
		case status != 200:
			log.Printf("[MobilePush] Push service rejected a notification { status: %s, reason: %s }", jsonx.FormatNumber(status), reason)
		}
	}
}
