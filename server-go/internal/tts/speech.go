package tts

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/speechtext"
)

// optBody is `req.body ?? {}`: no body is an empty object.
func optBody(r *http.Request, raw []byte, over bool) (*jsonx.Object, bool) {
	if len(raw) == 0 && !over && r.Header.Get("Content-Encoding") == "" {
		return jsonx.NewObject(), true
	}
	return body(r, raw, over)
}

// blank is `typeof v !== 'string' || v.trim() === ”`.
func blank(v any) bool {
	s, ok := v.(string)
	return !ok || jsonx.TrimJS(s) == ""
}

// nodeAnswer turns an op's {error} into a 500 (the route's catch).
func nodeAnswer(w http.ResponseWriter, r *http.Request, o *jsonx.Object) bool {
	if e, ok := o.Get("error"); ok {
		httpx.Error(w, r, http.StatusInternalServerError, jsonx.ToString(e))
		return true
	}
	return false
}

// POST /api/tts/speech/synthesize: one chunk, base64 WAV.
func (s *Service) synthesize(w http.ResponseWriter, r *http.Request, raw []byte, over bool) error {
	b, ok := optBody(r, raw, over)
	if !ok {
		return httpx.ErrDefer
	}
	text := b.Val("text")
	if blank(text) {
		httpx.Error(w, r, http.StatusBadRequest, "text is required")
		return nil
	}
	args := jsonx.NewObject()
	args.Set("text", text)
	// The whole message the chunk is part of, for a cloud voice's derived
	// speaking style (electron/speech/style.ts).
	about, _ := b.Val("context").(string)
	if c, ok := b.Val("context").(string); ok {
		args.Set("context", c)
	}
	// G196: synthesizeSpeechWav's cloud voice, in Go.
	if s.Cloud != nil && speechtext.StripMarkdown(text.(string)) == "" {
		httpx.Error(w, r, http.StatusInternalServerError, "no speakable text")
		return nil
	}
	step := s.speakCloud(r.Context(), text.(string), about)
	if step.wav != nil {
		out := jsonx.NewObject()
		out.Set("audio", base64.StdEncoding.EncodeToString(step.wav))
		httpx.JSON(w, r, http.StatusOK, out)
		return nil
	}
	if step.failed != "" && canceled(r) {
		return nil
	}
	// G344: the on-device engine, in Go.
	if wav, ok := s.speakLocal(r.Context(), text.(string), step); ok {
		out := jsonx.NewObject()
		out.Set("audio", base64.StdEncoding.EncodeToString(wav))
		httpx.JSON(w, r, http.StatusOK, out)
		return nil
	}
	if canceled(r) {
		return nil
	}
	o, err := s.Node(r.Context(), "synthesize", withFailure(args, step.failed))
	if err != nil {
		if canceled(r) {
			return nil
		}
		return httpx.ErrDefer
	}
	if nodeAnswer(w, r, o) {
		return nil
	}
	out := jsonx.NewObject()
	out.Set("audio", o.Val("audio"))
	httpx.JSON(w, r, http.StatusOK, out)
	return nil
}

// POST /api/tts/speech/prewarm
func (s *Service) prewarm(w http.ResponseWriter, r *http.Request, raw []byte, over bool) error {
	b, ok := optBody(r, raw, over)
	if !ok {
		return httpx.ErrDefer
	}
	res := true
	if text := b.Val("text"); !blank(text) && !s.prewarmLocal(r.Context()) {
		args := jsonx.NewObject()
		args.Set("text", text)
		o, err := s.Node(r.Context(), "prewarm", args)
		if err != nil {
			return httpx.ErrDefer
		}
		res = o.Val("ok") == true
	}
	out := jsonx.NewObject()
	out.Set("ok", res)
	httpx.JSON(w, r, http.StatusOK, out)
	return nil
}

// POST /api/tts/speech/cancel-model: stop downloading a sherpa voice model.
func (s *Service) cancelModel(w http.ResponseWriter, r *http.Request, raw []byte, over bool) error {
	lang, ok := langOf(r, raw, over)
	if !ok {
		return httpx.ErrDefer
	}
	args := jsonx.NewObject()
	args.Set("lang", lang)
	if _, err := s.Node(r.Context(), "cancel-model", args); err != nil {
		if canceled(r) {
			return nil
		}
		return httpx.ErrDefer
	}
	okJSON(w, r)
	return nil
}

// POST /api/tts/speech/ensure-model: download and load a voice model.
func (s *Service) ensureModel(w http.ResponseWriter, r *http.Request, raw []byte, over bool) error {
	lang, ok := langOf(r, raw, over)
	if !ok {
		return httpx.ErrDefer
	}
	// sherpaDownloadUseless: an MLX engine reads every language and sherpa
	// can't run here, so the files would never be used.
	active, ok := s.activeEngine(r.Context())
	if !ok {
		return httpx.ErrDefer
	}
	if active != "" {
		p, ok := s.appPaths(r.Context())
		if !ok {
			return httpx.ErrDefer
		}
		if !p.sherpa {
			okJSON(w, r)
			return nil
		}
	}
	args := jsonx.NewObject()
	args.Set("lang", lang)
	o, err := s.Node(r.Context(), "ensure-model", args)
	if err != nil {
		if canceled(r) {
			return nil
		}
		return httpx.ErrDefer
	}
	if nodeAnswer(w, r, o) {
		return nil
	}
	okJSON(w, r)
	return nil
}

// POST /api/tts/generate: the configured voice (textToSpeech) as WAV.
func (s *Service) generate(w http.ResponseWriter, r *http.Request, raw []byte, over bool) error {
	// `const { text } = req.body`: no body is Node's TypeError.
	b, ok := body(r, raw, over)
	if !ok {
		return httpx.ErrDefer
	}
	text := b.Val("text")
	if !jsonx.Truthy(text) {
		httpx.Error(w, r, http.StatusBadRequest, "text is required")
		return nil
	}
	if _, ok := text.(string); !ok {
		return httpx.ErrDefer
	}
	args := jsonx.NewObject()
	args.Set("text", text)
	// G196: textToSpeech's cloud voice, in Go (the test-only voice file
	// stays Node's).
	if cut, ok := capText(text.(string)); ok && s.getenv("ALMA_TEST_AUTH_BASE") == "" {
		step := s.speakCloud(r.Context(), cut, "")
		if step.wav != nil {
			httpx.Send(w, r, http.StatusOK, "audio/wav", step.wav)
			return nil
		}
		if step.failed != "" && canceled(r) {
			return nil
		}
		// G344: the on-device engine, in Go.
		if wav, ok := s.speakLocal(r.Context(), cut, step); ok {
			httpx.Send(w, r, http.StatusOK, "audio/wav", wav)
			return nil
		}
		if canceled(r) {
			return nil
		}
		args = withFailure(args, step.failed)
	}
	o, err := s.Node(r.Context(), "generate", args)
	if err != nil {
		if canceled(r) {
			return nil
		}
		return httpx.ErrDefer
	}
	if nodeAnswer(w, r, o) {
		return nil
	}
	audio, isStr := o.Val("audio").(string) // null: textToSpeech gave nothing
	if !isStr {
		httpx.Error(w, r, http.StatusInternalServerError, "TTS generation failed")
		return nil
	}
	buf, err := base64.StdEncoding.DecodeString(audio)
	if err != nil {
		return httpx.ErrDefer
	}
	httpx.Send(w, r, http.StatusOK, "audio/wav", buf)
	return nil
}

// plain is a value String() turns into text this port reproduces.
func plain(v any) bool {
	switch v.(type) {
	case nil, string, bool, float64:
		return true
	}
	return false
}

// POST /api/tts/test: one sample in the configured provider's voice.
func (s *Service) test(w http.ResponseWriter, r *http.Request, raw []byte, over bool) error {
	b, ok := body(r, raw, over)
	if !ok {
		return httpx.ErrDefer
	}
	text, has := b.Get("text")
	if !has {
		text = "Hello, this is a test voice message."
	}
	voice := b.Val("voice")
	settings, err := s.Settings(r.Context())
	if err != nil {
		return httpx.ErrDefer
	}
	var tts any
	if settings != nil {
		tts = settings.Val("tts")
	}
	if !plain(text) || !plain(voice) || !plain(field(tts, "voiceId")) || !plain(field(tts, "provider")) || !proxySettingsPlain(settings) {
		return httpx.ErrDefer
	}
	provider := or(field(tts, "provider"), "local")
	switch provider {
	case "local":
		return s.testLocal(w, r, settings, text, or(voice, or(field(tts, "voiceId"), "serena")))
	case "openai":
		return s.testOpenAI(w, r, tts, text, or(voice, or(field(tts, "voiceId"), "nova")))
	}
	httpx.Error(w, r, http.StatusBadRequest, "Unsupported TTS provider: "+jsonx.ToString(provider))
	return nil
}

func (s *Service) testLocal(w http.ResponseWriter, r *http.Request, settings *jsonx.Object, text, voice any) error {
	ttsDir := s.ttsRoot()
	python := s.resolvePythonPath(ttsDir)
	script := filepath.Join(ttsDir, "tts_cli.py")
	out := filepath.Join(os.TempDir(), "alma-tts-test-"+strconv.FormatInt(time.Now().UnixMilli(), 10)+".wav")
	if python == "" || !exists(script) {
		httpx.Error(w, r, http.StatusBadRequest, "Local TTS not set up. Model download required (~2.2GB).")
		return nil
	}
	ts, vs := jsonx.ToString(text), jsonx.ToString(voice)
	if strings.ContainsRune(ts, 0) || strings.ContainsRune(vs, 0) {
		return httpx.ErrDefer // execFile refuses these with an error of its own
	}
	// execFile is not cancelled by the client going away; neither is this.
	ctx := context.WithoutCancel(r.Context())
	if err := execFile(ctx, 2*time.Minute, s.proxyEnv(settings), python, script, "--text", ts, "--voice", vs, "--output", out); err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, err.Error())
		return nil
	}
	buf, err := os.ReadFile(out)
	if err != nil {
		httpx.Error(w, r, http.StatusInternalServerError, "TTS generation failed - no output file")
		return nil
	}
	_ = os.RemoveAll(out)
	httpx.Send(w, r, http.StatusOK, "audio/wav", buf)
	return nil
}

func (s *Service) testOpenAI(w http.ResponseWriter, r *http.Request, tts, text, voice any) error {
	key := field(tts, "apiKey")
	if !jsonx.Truthy(key) {
		httpx.Error(w, r, http.StatusBadRequest, "OpenAI API key not configured")
		return nil
	}
	if !plain(key) || !plain(field(tts, "modelId")) {
		return httpx.ErrDefer
	}
	payload := jsonx.NewObject()
	payload.Set("model", or(field(tts, "modelId"), "tts-1"))
	payload.Set("input", text)
	payload.Set("voice", voice)
	url := s.OpenAISpeechURL
	if url == "" {
		url = DefaultOpenAISpeechURL
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, url, bytes.NewReader(jsonx.Marshal(payload)))
	if err != nil {
		return httpx.ErrDefer
	}
	req.Header.Set("Authorization", "Bearer "+jsonx.ToString(key))
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.HTTP().Do(req)
	if err != nil {
		if errors.Is(err, providers.ErrUnportedFetch) {
			return httpx.ErrDefer
		}
		if canceled(r) {
			return nil
		}
		httpx.Error(w, r, http.StatusInternalServerError, "fetch failed")
		return nil
	}
	defer resp.Body.Close()
	data, err := providers.ReadBody(resp)
	if err != nil {
		if errors.Is(err, providers.ErrUnportedFetch) {
			return httpx.ErrDefer
		}
		httpx.Error(w, r, http.StatusInternalServerError, "terminated")
		return nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		httpx.Error(w, r, resp.StatusCode, jsonx.DecodeUTF8(data))
		return nil
	}
	httpx.Send(w, r, http.StatusOK, "audio/mpeg", data)
	return nil
}
