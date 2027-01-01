package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChatUploadToPane(t *testing.T) {
	data := bytes.Repeat([]byte("abc"), 200_000)
	received := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var part struct {
			Pane, Machine, Name string
			Data                []byte
			Offset              int
			Done                bool
		}
		if err := json.NewDecoder(r.Body).Decode(&part); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if r.URL.Path != "/api/herdr/put" || part.Pane != "pane" || part.Machine != "ubuntu" || part.Name != "image.png" || part.Offset != received || len(part.Data) > len(data)-received || !bytes.Equal(part.Data, data[received:received+len(part.Data)]) {
			t.Error("unexpected upload part")
			w.WriteHeader(400)
			return
		}
		received += len(part.Data)
		if part.Done {
			io.WriteString(w, `{"path":"/home/test/image.png","machine":"ubuntu"}`)
		} else {
			io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()
	backend := &ChatBackend{Base: srv.URL, HTTP: srv.Client()}
	path, err := backend.UploadToPane(context.Background(), "pane", "ubuntu", data, "image/png", "")
	if err != nil || path != "/home/test/image.png" || received != len(data) {
		t.Fatalf("path %q bytes %d error %v", path, received, err)
	}
}
