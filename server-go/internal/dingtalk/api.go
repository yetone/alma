// Package dingtalk is Alma's DingTalk (钉钉) channel, all in Go: an
// enterprise internal robot (企业内部机器人) reached over Stream mode — a
// WebSocket the robot dials out, so it needs no public callback address —
// with each chat (a direct chat, or a group that @-mentions the robot) fed
// to an Alma thread and the turn's answer sent back
// (yetone/alma-releases#960).
//
// api.go is the OpenAPI: the access token, the sends (the message's
// session webhook while it lasts, else the robot's one-to-one or group
// send), the media upload and the download of a file a user sent.
package dingtalk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// DefaultAPIBase is the new OpenAPI; DefaultOAPIBase the old one, which
	// still holds the media upload.
	DefaultAPIBase  = "https://api.dingtalk.com"
	DefaultOAPIBase = "https://oapi.dingtalk.com"

	// maxChunk is how much of a reply goes in one markdown message (a
	// robot's message is limited to about 20 000 bytes; CJK is 3 each).
	maxChunk = 5000
)

// API is one robot's OpenAPI client.
type API struct {
	ClientID, ClientSecret string
	// RobotCode is the robot's code, the ClientID for an internal robot
	// ("": the ClientID).
	RobotCode string
	HTTP      *http.Client
	APIBase   string // "": DefaultAPIBase
	OAPIBase  string // "": DefaultOAPIBase
	Now       func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

func (a *API) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *API) robot() string {
	if a.RobotCode != "" {
		return a.RobotCode
	}
	return a.ClientID
}

func (a *API) http() *http.Client {
	if a.HTTP != nil {
		return a.HTTP
	}
	return http.DefaultClient
}

func base(v, def string) string {
	if v == "" {
		return def
	}
	return strings.TrimRight(v, "/")
}

// Error is an answer the OpenAPI refused.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if e.Code != "" {
		return fmt.Sprintf("DingTalk %s: %s", e.Code, msg)
	}
	return "DingTalk: " + msg
}

// call sends body as JSON and decodes the answer into out (nil: none).
func (a *API) call(ctx context.Context, method, u string, token string, body, out any) error {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("x-acs-dingtalk-access-token", token)
	}
	return a.do(req, out)
}

func (a *API) do(req *http.Request, out any) error {
	resp, err := a.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	// The new OpenAPI answers an error with a status and {code, message};
	// the old one, and a session webhook, with 200 and {errcode, errmsg}.
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	_ = json.Unmarshal(raw, &e)
	if resp.StatusCode/100 != 2 {
		return &Error{Status: resp.StatusCode, Code: e.Code, Message: e.Message}
	}
	if e.ErrCode != nil && *e.ErrCode != 0 {
		return &Error{Status: resp.StatusCode, Code: fmt.Sprint(*e.ErrCode), Message: e.ErrMsg}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("DingTalk: unreadable answer: %w", err)
		}
	}
	return nil
}

// Token is the robot's access token, fetched again a few minutes before it
// expires (it lasts two hours).
func (a *API) Token(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" && a.now().Before(a.expires) {
		return a.token, nil
	}
	if a.ClientID == "" || a.ClientSecret == "" {
		return "", errors.New("DingTalk: Client ID and Client Secret are required")
	}
	var out struct {
		AccessToken string `json:"accessToken"`
		ExpireIn    int64  `json:"expireIn"`
	}
	err := a.call(ctx, "POST", base(a.APIBase, DefaultAPIBase)+"/v1.0/oauth2/accessToken", "",
		map[string]string{"appKey": a.ClientID, "appSecret": a.ClientSecret}, &out)
	if err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", errors.New("DingTalk: no access token in the answer")
	}
	life := time.Duration(out.ExpireIn) * time.Second
	if life <= 0 {
		life = 2 * time.Hour
	}
	a.token, a.expires = out.AccessToken, a.now().Add(life-5*time.Minute)
	return a.token, nil
}

// Target is where a message goes: a user (one-to-one, by staff id) or a
// group (by its open conversation id). Webhook, when set and not expired,
// is the session webhook of the message being answered.
type Target struct {
	UserID         string
	ConversationID string
	Webhook        string
	WebhookExpires time.Time
}

// IsGroup says whether the target is a group.
func (t Target) IsGroup() bool { return t.UserID == "" }

func (a *API) webhookLive(t Target) bool {
	return t.Webhook != "" && (t.WebhookExpires.IsZero() || a.now().Add(time.Minute).Before(t.WebhookExpires))
}

// SendMarkdown sends text as markdown, in as many messages as it takes.
func (a *API) SendMarkdown(ctx context.Context, t Target, title, text string) error {
	for _, c := range Chunks(text, maxChunk) {
		if err := a.sendMsg(ctx, t, "sampleMarkdown", map[string]string{"title": mdTitle(title, c), "text": c},
			map[string]any{"msgtype": "markdown", "markdown": map[string]string{"title": mdTitle(title, c), "text": c}}); err != nil {
			return err
		}
	}
	return nil
}

// SendText sends text as plain text.
func (a *API) SendText(ctx context.Context, t Target, text string) error {
	for _, c := range Chunks(text, maxChunk) {
		if err := a.sendMsg(ctx, t, "sampleText", map[string]string{"content": c},
			map[string]any{"msgtype": "text", "text": map[string]string{"content": c}}); err != nil {
			return err
		}
	}
	return nil
}

// SendImage uploads an image and sends it.
func (a *API) SendImage(ctx context.Context, t Target, path string) error {
	id, err := a.Upload(ctx, "image", path)
	if err != nil {
		return err
	}
	return a.sendMsg(ctx, t, "sampleImageMsg", map[string]string{"photoURL": id}, nil)
}

// SendFile uploads a file and sends it.
func (a *API) SendFile(ctx context.Context, t Target, path string) error {
	id, err := a.Upload(ctx, "file", path)
	if err != nil {
		return err
	}
	name := filepath.Base(path)
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	if ext == "" {
		ext = "file"
	}
	return a.sendMsg(ctx, t, "sampleFile", map[string]string{"mediaId": id, "fileName": name, "fileType": ext}, nil)
}

// sendMsg sends one message: through the session webhook when there is
// one (hook, when not nil, is its body), else as the robot.
func (a *API) sendMsg(ctx context.Context, t Target, msgKey string, param map[string]string, hook map[string]any) error {
	if hook != nil && a.webhookLive(t) {
		err := a.call(ctx, "POST", t.Webhook, "", hook, nil)
		if err == nil {
			return nil
		}
		// An expired or refused webhook: the robot sends it instead.
	}
	tok, err := a.Token(ctx)
	if err != nil {
		return err
	}
	p, _ := json.Marshal(param)
	b := base(a.APIBase, DefaultAPIBase)
	if t.IsGroup() {
		if t.ConversationID == "" {
			return errors.New("DingTalk: no chat to send to")
		}
		return a.call(ctx, "POST", b+"/v1.0/robot/groupMessages/send", tok, map[string]string{
			"robotCode": a.robot(), "openConversationId": t.ConversationID, "msgKey": msgKey, "msgParam": string(p),
		}, nil)
	}
	return a.call(ctx, "POST", b+"/v1.0/robot/oToMessages/batchSend", tok, map[string]any{
		"robotCode": a.robot(), "userIds": []string{t.UserID}, "msgKey": msgKey, "msgParam": string(p),
	}, nil)
}

// Upload sends a file to the media store (kind: image, file, voice,
// video) and returns its media id.
func (a *API) Upload(ctx context.Context, kind, path string) (string, error) {
	tok, err := a.Token(ctx)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("media", filepath.Base(path))
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(part, io.LimitReader(f, 20<<20+1)); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	if buf.Len() > 20<<20+4096 {
		return "", errors.New("DingTalk: the file is larger than 20 MB")
	}
	u := base(a.OAPIBase, DefaultOAPIBase) + "/media/upload?access_token=" + url.QueryEscape(tok) + "&type=" + url.QueryEscape(kind)
	req, err := http.NewRequestWithContext(ctx, "POST", u, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	var out struct {
		MediaID string `json:"media_id"`
	}
	if err := a.do(req, &out); err != nil {
		return "", err
	}
	if out.MediaID == "" {
		return "", errors.New("DingTalk: no media id in the answer")
	}
	return out.MediaID, nil
}

// Download saves a file a user sent (its downloadCode) under dir, and
// returns the path.
func (a *API) Download(ctx context.Context, code, dir, name string) (string, error) {
	tok, err := a.Token(ctx)
	if err != nil {
		return "", err
	}
	var out struct {
		DownloadURL string `json:"downloadUrl"`
	}
	if err := a.call(ctx, "POST", base(a.APIBase, DefaultAPIBase)+"/v1.0/robot/messageFiles/download", tok,
		map[string]string{"downloadCode": code, "robotCode": a.robot()}, &out); err != nil {
		return "", err
	}
	if out.DownloadURL == "" {
		return "", errors.New("DingTalk: no download url in the answer")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", out.DownloadURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := a.http().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", &Error{Status: resp.StatusCode}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name = filepath.Base(name)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "file"
	}
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, io.LimitReader(resp.Body, 100<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
		return "", err
	}
	return p, nil
}

// Emotion constants for the robot emotion API: emotionType 2 is a text
// emoji, and the client renders it from textEmotion, which names the same
// emoji again with these ids.
const (
	emotionType = 2
	emotionID   = "2659900"
	emotionBG   = "im_bg_1"
)

// AddEmotion puts an emoji reaction (its text, e.g. "🤔Thinking") on a
// user's message: /v1.0/robot/emotion/reply, with the message's and the
// chat's open ids from the message's callback.
func (a *API) AddEmotion(ctx context.Context, msgID, conversationID, name string) error {
	return a.emotion(ctx, "reply", msgID, conversationID, name)
}

// RecallEmotion takes an emoji reaction off a message again
// (/v1.0/robot/emotion/recall).
func (a *API) RecallEmotion(ctx context.Context, msgID, conversationID, name string) error {
	return a.emotion(ctx, "recall", msgID, conversationID, name)
}

func (a *API) emotion(ctx context.Context, action, msgID, conversationID, name string) error {
	tok, err := a.Token(ctx)
	if err != nil {
		return err
	}
	return a.call(ctx, "POST", base(a.APIBase, DefaultAPIBase)+"/v1.0/robot/emotion/"+action, tok, map[string]any{
		"robotCode": a.robot(), "openMsgId": msgID, "openConversationId": conversationID,
		"emotionType": emotionType, "emotionName": name,
		"textEmotion": map[string]string{"emotionId": emotionID, "emotionName": name, "text": name, "backgroundId": emotionBG},
	}, nil)
}

// mdTitle is a markdown message's title: the notification's text. The
// chunk's first line, unless title is given.
func mdTitle(title, text string) string {
	if title != "" {
		return title
	}
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(strings.TrimLeft(line, "#>*-` "))
	if r := []rune(line); len(r) > 40 {
		line = string(r[:40]) + "…"
	}
	if line == "" {
		line = "Alma"
	}
	return line
}

// Chunks splits text into pieces of at most n bytes, at a paragraph or a
// line break where there is one, never inside a rune, and keeping a
// fenced code block whole when it fits.
func Chunks(text string, n int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var out []string
	for len(text) > n {
		cut := strings.LastIndex(text[:n], "\n\n")
		if cut < n/2 {
			cut = strings.LastIndex(text[:n], "\n")
		}
		if cut < n/2 {
			cut = n
			for cut > 0 && !utf8.RuneStart(text[cut]) {
				cut--
			}
		}
		head := strings.TrimRight(text[:cut], "\n ")
		// A fence left open goes on in the next piece.
		if strings.Count(head, "```")%2 == 1 {
			head += "\n```"
			text = "```\n" + strings.TrimLeft(text[cut:], "\n")
		} else {
			text = strings.TrimLeft(text[cut:], "\n ")
		}
		if head != "" {
			out = append(out, head)
		}
	}
	if text != "" {
		out = append(out, text)
	}
	return out
}
