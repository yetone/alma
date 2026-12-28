package qq

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

// Register mounts /api/qq/* and /api/settings/test-qq on Alma's HTTP router.
func (s *Service) Register(r *router.Registry) {
	r.Handle(http.MethodGet, "/api/qq/status", Group, false, s.serveStatus)
	r.Handle(http.MethodPost, "/api/qq/restart", Group, false, s.serveRestart)
	r.Handle(http.MethodPost, "/api/qq/qr/start", Group, false, s.serveQRStart)
	r.Handle(http.MethodGet, "/api/qq/qr/status", Group, false, s.serveQRStatus)
	r.Handle(http.MethodPost, "/api/qq/qr/cancel", Group, false, s.serveQRCancel)
	r.Handle(http.MethodPost, "/api/settings/test-qq", Group, true, s.serveTest)
	r.Handle(http.MethodPost, "/api/qq/chats/:chatId/send", Group, true, s.serveSend)
}

func (s *Service) serveQRStart(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	st, err := s.qrStart(r.Context())
	if err != nil {
		httpx.JSON(w, r, http.StatusOK, obj("phase", "error", "error", err.Error()))
		return nil
	}
	httpx.JSON(w, r, http.StatusOK, st)
	return nil
}

func (s *Service) serveQRStatus(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	httpx.JSON(w, r, http.StatusOK, s.qr.snapshot())
	return nil
}

func (s *Service) serveQRCancel(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	s.qr.reset()
	httpx.JSON(w, r, http.StatusOK, obj("ok", true))
	return nil
}

func (s *Service) serveStatus(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	httpx.JSON(w, r, http.StatusOK, s.Status())
	return nil
}

func (s *Service) serveRestart(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	s.Restart()
	httpx.JSON(w, r, http.StatusOK, obj("ok", true))
	return nil
}

func (s *Service) serveTest(w http.ResponseWriter, r *http.Request, raw []byte, over bool) error {
	in, _ := httpx.JSONBody(r, raw, over)
	id, secret := str(in.Val("appId")), str(in.Val("appSecret"))
	if id == "" || secret == "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		saved := ReadSettings(s.settings(ctx))
		cancel()
		if id == "" {
			id = saved.AppID
		}
		if secret == "" {
			secret = saved.AppSecret
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := s.Test(ctx, id, secret); err != nil {
		httpx.JSON(w, r, http.StatusOK, obj("ok", false, "error", err.Error()))
		return nil
	}
	httpx.JSON(w, r, http.StatusOK, obj("ok", true))
	return nil
}

func (s *Service) serveSend(w http.ResponseWriter, r *http.Request, raw []byte, over bool) error {
	in, ok := httpx.JSONBody(r, raw, over)
	if !ok || in == nil {
		httpx.Error(w, r, http.StatusBadRequest, "JSON body required")
		return nil
	}
	req := obj("chatId", router.Param(r, "chatId"))
	switch {
	case str(in.Val("filePath")) != "":
		kind := "document"
		if isImagePath(str(in.Val("filePath"))) {
			kind = "photo"
		}
		req.Set("kind", kind)
		req.Set("filePath", in.Val("filePath"))
		req.Set("caption", in.Val("text"))
	case strings.TrimSpace(str(in.Val("text"))) != "":
		kind := "text"
		if in.Val("markdown") == true {
			kind = "markdown"
		}
		req.Set("kind", kind)
		req.Set("text", in.Val("text"))
	default:
		httpx.Error(w, r, http.StatusBadRequest, "text or filePath required")
		return nil
	}
	out, _ := s.ChatSend(r.Context(), req)
	switch {
	case out.Val("inactive") == true:
		httpx.Error(w, r, http.StatusBadRequest, "QQ bot not active")
	case out.Val("sent") == true:
		httpx.JSON(w, r, http.StatusOK, obj("ok", true))
	default:
		httpx.JSON(w, r, http.StatusInternalServerError, obj("error", out.Val("message")))
	}
	return nil
}

// ChatSend implements chatsend.Service.QQ: {chatId, kind, text?, filePath?, caption?}
// -> {inactive} | {sent} | {failed, message}.
func (s *Service) ChatSend(ctx context.Context, req *jsonx.Object) (*jsonx.Object, bool) {
	api := s.runningAPI()
	if api == nil {
		return obj("inactive", true), true
	}
	chatID := jsonx.ToString(req.Val("chatId"))
	if chatID == "" {
		return obj("failed", true, "message", "chatId required"), true
	}
	target := s.TargetFor(chatID)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	var err error
	switch kind := str(req.Val("kind")); kind {
	case "text", "markdown":
		_, err = api.SendMessage(ctx, SendOptions{
			Target:   target,
			Content:  str(req.Val("text")),
			Markdown: kind == "markdown",
		})
	case "photo", "document", "video", "voice":
		p := str(req.Val("filePath"))
		if p == "" {
			err = errors.New("filePath required")
			break
		}
		if capText := strings.TrimSpace(str(req.Val("caption"))); capText != "" {
			if _, err = api.SendMessage(ctx, SendOptions{Target: target, Content: capText}); err != nil {
				break
			}
		}
		ft := mediaTypeForKind(kind, p)
		var up *UploadResult
		if up, err = api.UploadMedia(ctx, target, ft, p); err == nil {
			_, err = api.SendMessage(ctx, SendOptions{Target: target, MsgType: MsgTypeMedia, FileInfo: up.FileInfo})
		}
	default:
		err = errors.New("unknown send kind")
	}
	if err != nil {
		return obj("failed", true, "message", err.Error()), true
	}
	return obj("sent", true), true
}

// CronSend delivers scheduled routine output to a QQ chat.
func (s *Service) CronSend(ctx context.Context, chatID, text string) error {
	kind := "markdown"
	out, _ := s.ChatSend(ctx, obj("chatId", chatID, "kind", kind, "text", text))
	switch {
	case out.Val("inactive") == true:
		return errors.New("QQ bot not active")
	case out.Val("failed") == true:
		return errors.New(jsonx.ToString(out.Val("message")))
	}
	return nil
}

func isImagePath(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

func mediaTypeForKind(kind, p string) MediaFileType {
	switch kind {
	case "photo":
		if isImagePath(p) {
			return MediaImage
		}
		return MediaFile
	case "video":
		return MediaVideo
	case "voice":
		return MediaVoice
	default:
		return MediaFile
	}
}
