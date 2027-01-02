package weixinbridge

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/weixinbot"
)

func TestBuildWeixinParts(t *testing.T) {
	img := weixinbot.Media{Type: "image", Data: []byte("IMG"), MimeType: "image/jpeg"}
	file := weixinbot.Media{Type: "file", Data: []byte("F"), MimeType: "text/plain", FileName: "a.txt"}
	cases := []struct {
		text  string
		media []weixinbot.Media
		want  string
	}{
		{"hi", nil, `[{"type":"text","text":"hi"}]`},
		{"  ", nil, `[]`},
		{"look", []weixinbot.Media{img}, `[{"type":"text","text":"look"},{"type":"file","mediaType":"image/jpeg","url":"data:image/jpeg;base64,SU1H"}]`},
		{"", []weixinbot.Media{img}, `[{"type":"file","mediaType":"image/jpeg","url":"data:image/jpeg;base64,SU1H"}]`},
		{" \t", []weixinbot.Media{img, img}, `[{"type":"file","mediaType":"image/jpeg","url":"data:image/jpeg;base64,SU1H"},{"type":"file","mediaType":"image/jpeg","url":"data:image/jpeg;base64,SU1H"}]`},
		{"What is in this image?", []weixinbot.Media{img}, `[{"type":"text","text":"What is in this image?"},{"type":"file","mediaType":"image/jpeg","url":"data:image/jpeg;base64,SU1H"}]`},
		{"", []weixinbot.Media{{Type: "audio", Data: []byte("A"), MimeType: "audio/silk"}}, `[{"type":"text","text":"Please transcribe this audio."},{"type":"file","mediaType":"audio/silk","url":"data:audio/silk;base64,QQ=="}]`},
		{"", []weixinbot.Media{file}, `[{"type":"text","text":"Received a file file: a.txt."},{"type":"file","mediaType":"text/plain","url":"data:text/plain;base64,Rg==","filename":"a.txt"}]`},
		{"", []weixinbot.Media{{Type: "video", Data: []byte("V"), MimeType: "video/mp4"}}, `[{"type":"text","text":"Received a video file."},{"type":"file","mediaType":"video/mp4","url":"data:video/mp4;base64,Vg=="}]`},
	}
	for _, c := range cases {
		if got := jsonx.MarshalString(buildWeixinParts(c.text, c.media)); got != c.want {
			t.Errorf("%q %v:\n got %s\nwant %s", c.text, c.media, got, c.want)
		}
	}
}

func TestTransportStatusAndSends(t *testing.T) {
	dir := t.TempDir()
	var got []string
	tts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type")+" "+string(b))
		if strings.Contains(string(b), "fail") {
			w.WriteHeader(500)
			return
		}
		w.Write([]byte("MP3"))
	}))
	defer tts.Close()
	s := New(Config{BotInGo: true, DataDir: dir, BaseURL: func() string { return tts.URL }, Logf: func(string, ...any) {}})

	if st := jsonx.MarshalString(s.Status()); st != `{"running":false,"loggedIn":false,"startedAt":null,"lastEventTime":null,"logFile":"","bridgeLogFile":""}` {
		t.Fatalf("no bridge: %s", st)
	}
	if s.Logout() {
		t.Fatal("logout without a bot")
	}
	if s.Prepare() {
		t.Fatal("logged in without credentials")
	}
	st := s.Status()
	if st.Val("running") != false || st.Val("loggedIn") != false || !strings.HasSuffix(jsonx.ToString(st.Val("bridgeLogFile")), ".log") || !strings.Contains(jsonx.ToString(st.Val("logFile")), "weixin-bot-") {
		t.Fatalf("bridge: %s", jsonx.MarshalString(st))
	}
	if err := s.CronSend(context.Background(), "u", "x"); err == nil || err.Error() != "WeChat bot not active (Settings → WeChat)" {
		t.Fatalf("cron send: %v", err)
	}
	req := jsonx.NewObject()
	req.Set("platform", "weixin")
	req.Set("kind", "photo")
	req.Set("chatId", "u")
	req.Set("filePath", "/x.png")
	if out, ok := s.ChatSend(context.Background(), req); !ok || jsonx.MarshalString(out) != `{"inactive":true}` {
		t.Fatalf("chat send: %v %s", ok, jsonx.MarshalString(out))
	}
	req.Set("filePath", 3.0)
	if _, ok := s.ChatSend(context.Background(), req); ok {
		t.Fatal("a non-string path is Node's")
	}

	// TTS: the text capped at 4000 UTF-16 units + '...'; a failure is nil.
	long := strings.Repeat("é", 4001)
	if v := s.textToSpeech(long); string(v) != "MP3" {
		t.Fatalf("tts: %q", v)
	}
	if want := "POST /api/tts/generate application/json " + jsonx.MarshalString(obj("text", strings.Repeat("é", 4000)+"...")); got[0] != want {
		t.Fatalf("tts request:\n got %.80s\nwant %.80s", got[0], want)
	}
	if v := s.textToSpeech("fail"); v != nil {
		t.Fatalf("tts failure: %q", v)
	}

	// The pending reply: deliver settles it, with a voice file's bytes in
	// place of the text; turn-input takes the media once.
	b := &Bot{s: s}
	pr := &pendingReply{ch: make(chan weixinbot.Reply, 1), media: []weixinbot.Media{{Type: "image", Data: []byte("I"), MimeType: "image/jpeg"}}}
	s.pending["wx-1"] = pr
	if p := jsonx.MarshalString(b.turnPartsLocal("wx-1", "")); p != `[{"type":"file","mediaType":"image/jpeg","url":"data:image/jpeg;base64,SQ=="}]` {
		t.Fatalf("turn parts: %s", p)
	}
	if p := jsonx.MarshalString(b.turnPartsLocal("wx-1", "again")); p != `[{"type":"text","text":"again"}]` {
		t.Fatalf("media taken twice: %s", p)
	}
	voice := filepath.Join(dir, "v.mp3")
	os.WriteFile(voice, []byte("VOICE"), 0o644)
	b.deliverLocal("wx-1", "u", reply{text: "spoken", voiceFile: voice, mediaFiles: []string{"/a.png"}})
	r := <-pr.ch
	if r.Text != "" || string(r.Voice) != "VOICE" || len(r.MediaFiles) != 1 {
		t.Fatalf("deliver: %+v", r)
	}
	if _, still := s.pending["wx-1"]; still {
		t.Fatal("pending kept")
	}
}
