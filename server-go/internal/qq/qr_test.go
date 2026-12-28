package qq

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func encryptBindSecretForTest(t *testing.T, plain, keyBase64 string) string {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(keyBase64)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	iv := []byte("0123456789ab") // 12 bytes
	ct := gcm.Seal(nil, iv, []byte(plain), nil)
	return base64.StdEncoding.EncodeToString(append(iv, ct...))
}

func TestQRBindFlowAndDecrypt(t *testing.T) {
	var mu sync.Mutex
	var savedKey string
	polls := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/lite/create_bind_task":
			var body struct {
				Key string `json:"key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			savedKey = body.Key
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"msg":     "ok",
				"data":    map[string]any{"task_id": "task-123"},
			})
		case "/lite/poll_bind_result":
			polls++
			if polls == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"retcode": 0,
					"data":    map[string]any{"status": bindStatusPending},
				})
				return
			}
			enc := encryptBindSecretForTest(t, "secret-xyz", savedKey)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"retcode": 0,
				"data": map[string]any{
					"status":             bindStatusCompleted,
					"bot_appid":          10248888,
					"bot_encrypt_secret": enc,
					"user_openid":        "OPENID_SCAN_1",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := New(Config{
		DataDir:        t.TempDir(),
		QRBaseURL:      srv.URL,
		QRPollInterval: 15 * time.Millisecond,
	})
	defer svc.Close()

	reg := router.New("")
	svc.Register(reg)

	start := routetest.Obj(t, reg, http.MethodPost, "/api/qq/qr/start", "", http.StatusOK)
	if str(start.Val("phase")) != "waiting" {
		t.Fatalf("start phase = %v", start)
	}
	if !strings.HasPrefix(str(start.Val("qrDataUrl")), "data:image/png;base64,") {
		t.Fatalf("unexpected qrDataUrl: %.40s", str(start.Val("qrDataUrl")))
	}
	if !strings.Contains(str(start.Val("url")), "task_id=task-123") {
		t.Fatalf("unexpected connect url: %v", start.Val("url"))
	}

	var donePhase string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := routetest.Obj(t, reg, http.MethodGet, "/api/qq/qr/status", "", http.StatusOK)
		donePhase = str(st.Val("phase"))
		if donePhase == "completed" {
			if str(st.Val("appId")) != "10248888" || str(st.Val("appSecret")) != "secret-xyz" || str(st.Val("userOpenid")) != "OPENID_SCAN_1" {
				t.Fatalf("unexpected completed credentials: %v", st)
			}
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if donePhase != "completed" {
		t.Fatalf("did not complete in time, phase=%q", donePhase)
	}

	routetest.Obj(t, reg, http.MethodPost, "/api/qq/qr/cancel", "", http.StatusOK)
	idle := routetest.Obj(t, reg, http.MethodGet, "/api/qq/qr/status", "", http.StatusOK)
	if str(idle.Val("phase")) != "idle" {
		t.Fatalf("expected idle after cancel, got %v", idle)
	}
}
