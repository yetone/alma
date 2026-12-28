package qq

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/qrpng"
)

const (
	defaultQRBaseURL  = "https://q.qq.com"
	qrPollInterval    = 2 * time.Second
	qrPollMaxDuration = 10 * time.Minute
	qrHTTPTimeout     = 10 * time.Second
	qrSource          = "alma"

	bindStatusNone      = 0
	bindStatusPending   = 1
	bindStatusCompleted = 2
	bindStatusExpired   = 3
)

// qrState holds the in-flight QQ QR bind session on Service.
type qrState struct {
	mu         sync.Mutex
	phase      string // "idle" | "waiting" | "completed" | "expired" | "error"
	taskID     string
	aesKey     string
	connectURL string
	qrDataURL  string
	appID      string
	appSecret  string
	userOpenid string
	errMsg     string
	cancel     context.CancelFunc
	seq        uint64
}

func (q *qrState) snapshot() *jsonx.Object {
	q.mu.Lock()
	defer q.mu.Unlock()
	phase := q.phase
	if phase == "" {
		phase = "idle"
	}
	o := obj(
		"phase", phase,
		"url", q.connectURL,
		"qrDataUrl", q.qrDataURL,
		"error", q.errMsg,
	)
	if phase == "completed" {
		o.Set("appId", q.appID)
		o.Set("appSecret", q.appSecret)
		if q.userOpenid != "" {
			o.Set("userOpenid", q.userOpenid)
		}
	}
	return o
}

func (q *qrState) cancelLocked() {
	if q.cancel != nil {
		q.cancel()
		q.cancel = nil
	}
}

func (q *qrState) reset() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cancelLocked()
	q.seq++
	q.phase = "idle"
	q.taskID = ""
	q.aesKey = ""
	q.connectURL = ""
	q.qrDataURL = ""
	q.appID = ""
	q.appSecret = ""
	q.userOpenid = ""
	q.errMsg = ""
}

func (s *Service) qrBaseURL() string {
	if s.cfg.QRBaseURL != "" {
		return strings.TrimRight(s.cfg.QRBaseURL, "/")
	}
	return defaultQRBaseURL
}

func (s *Service) qrStart(ctx context.Context) (*jsonx.Object, error) {
	keyBytes := make([]byte, 32)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, err
	}
	aesKey := base64.StdEncoding.EncodeToString(keyBytes)

	taskID, err := s.createBindTask(ctx, aesKey)
	if err != nil {
		return nil, err
	}

	connectURL := buildQQConnectURL(taskID, qrSource)
	qrDataURL, ok := qrpng.DataURL(connectURL, 256, 2)
	if !ok {
		return nil, errors.New("failed to encode QQ QR code")
	}

	pollCtx, cancel := context.WithTimeout(context.Background(), qrPollMaxDuration)

	s.qr.mu.Lock()
	s.qr.cancelLocked()
	s.qr.seq++
	seq := s.qr.seq
	s.qr.phase = "waiting"
	s.qr.taskID = taskID
	s.qr.aesKey = aesKey
	s.qr.connectURL = connectURL
	s.qr.qrDataURL = qrDataURL
	s.qr.appID = ""
	s.qr.appSecret = ""
	s.qr.userOpenid = ""
	s.qr.errMsg = ""
	s.qr.cancel = cancel
	s.qr.mu.Unlock()

	go s.runQRPoll(pollCtx, seq, taskID, aesKey)
	return s.qr.snapshot(), nil
}

func (s *Service) runQRPoll(ctx context.Context, seq uint64, taskID, aesKey string) {
	interval := s.cfg.QRPollInterval
	if interval <= 0 {
		interval = qrPollInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				s.qr.mu.Lock()
				if s.qr.seq == seq && s.qr.phase == "waiting" {
					s.qr.phase = "expired"
					s.qr.cancel = nil
				}
				s.qr.mu.Unlock()
			}
			return
		case <-ticker.C:
		}

		res, err := s.pollBindResult(ctx, taskID)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}

		switch res.Status {
		case bindStatusCompleted:
			secret, derr := decryptBindSecret(res.BotEncryptSecret, aesKey)
			s.qr.mu.Lock()
			if s.qr.seq == seq {
				if derr != nil {
					s.qr.phase = "error"
					s.qr.errMsg = "failed to decrypt appSecret: " + derr.Error()
				} else {
					s.qr.phase = "completed"
					s.qr.appID = res.BotAppID
					s.qr.appSecret = secret
					s.qr.userOpenid = res.UserOpenid
				}
				s.qr.cancel = nil
			}
			s.qr.mu.Unlock()
			return
		case bindStatusExpired:
			s.qr.mu.Lock()
			if s.qr.seq == seq {
				s.qr.phase = "expired"
				s.qr.cancel = nil
			}
			s.qr.mu.Unlock()
			return
		}
	}
}

func buildQQConnectURL(taskID, source string) string {
	return "https://q.qq.com/qqbot/openclaw/connect.html?task_id=" +
		url.QueryEscape(taskID) + "&source=" + url.QueryEscape(source) + "&_wv=2"
}

type createBindTaskResp struct {
	Retcode int    `json:"retcode"`
	Msg     string `json:"msg"`
	Data    struct {
		TaskID string `json:"task_id"`
	} `json:"data"`
}

func (s *Service) createBindTask(ctx context.Context, aesKey string) (string, error) {
	var resp createBindTaskResp
	if err := s.qrPostJSON(ctx, s.qrBaseURL()+"/lite/create_bind_task", map[string]string{"key": aesKey}, &resp); err != nil {
		return "", err
	}
	if resp.Retcode != 0 {
		msg := resp.Msg
		if msg == "" {
			msg = fmt.Sprintf("create_bind_task failed (retcode=%d)", resp.Retcode)
		}
		return "", errors.New(msg)
	}
	if resp.Data.TaskID == "" {
		return "", errors.New("create_bind_task: missing task_id")
	}
	return resp.Data.TaskID, nil
}

type pollBindResultResp struct {
	Retcode int    `json:"retcode"`
	Msg     string `json:"msg"`
	Data    struct {
		Status           int         `json:"status"`
		BotAppID         json.Number `json:"bot_appid"`
		BotEncryptSecret string      `json:"bot_encrypt_secret"`
		UserOpenid       string      `json:"user_openid"`
	} `json:"data"`
}

type pollBindResultData struct {
	Status           int
	BotAppID         string
	BotEncryptSecret string
	UserOpenid       string
}

func (s *Service) pollBindResult(ctx context.Context, taskID string) (*pollBindResultData, error) {
	var resp pollBindResultResp
	if err := s.qrPostJSON(ctx, s.qrBaseURL()+"/lite/poll_bind_result", map[string]string{"task_id": taskID}, &resp); err != nil {
		return nil, err
	}
	if resp.Retcode != 0 {
		msg := resp.Msg
		if msg == "" {
			msg = fmt.Sprintf("poll_bind_result failed (retcode=%d)", resp.Retcode)
		}
		return nil, errors.New(msg)
	}
	appID := strings.TrimSpace(resp.Data.BotAppID.String())
	if appID == "0" {
		appID = ""
	}
	// Strip quotes if server returned bot_appid as JSON string.
	if unq, err := strconv.Unquote(appID); err == nil {
		appID = unq
	}
	return &pollBindResultData{
		Status:           resp.Data.Status,
		BotAppID:         appID,
		BotEncryptSecret: resp.Data.BotEncryptSecret,
		UserOpenid:       strings.TrimSpace(resp.Data.UserOpenid),
	}, nil
}

func (s *Service) qrPostJSON(ctx context.Context, endpoint string, body any, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	tctx, cancel := context.WithTimeout(ctx, qrHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(tctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", s.userAgent())

	res, err := s.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d from %s", res.StatusCode, endpoint)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(out)
}

// decryptBindSecret decrypts QQ's AES-256-GCM bot_encrypt_secret.
// Ciphertext layout: IV(12 bytes) + ciphertext(N bytes) + AuthTag(16 bytes).
func decryptBindSecret(encryptedBase64, keyBase64 string) (string, error) {
	keyBuf, err := base64.StdEncoding.DecodeString(keyBase64)
	if err != nil {
		return "", fmt.Errorf("decode key: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(encryptedBase64)
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	if len(raw) < 12+16 {
		return "", errors.New("ciphertext too short")
	}
	block, err := aes.NewCipher(keyBuf)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, raw[:12], raw[12:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
