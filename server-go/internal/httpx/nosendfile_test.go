package httpx

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestWithoutSendFileHidesReaderFrom(t *testing.T) {
	if WithoutSendFile(nil) != nil {
		t.Fatal("WithoutSendFile(nil) != nil")
	}
	rec := httptest.NewRecorder()
	w := WithoutSendFile(rec)
	if _, ok := w.(io.ReaderFrom); ok {
		t.Fatal("wrapped ResponseWriter still implements io.ReaderFrom")
	}
	if WithoutSendFile(w) != w {
		t.Fatal("WithoutSendFile is not idempotent")
	}
	if _, ok := w.(http.Flusher); !ok {
		t.Fatal("wrapped ResponseWriter lost http.Flusher")
	}
	if _, ok := w.(http.Hijacker); !ok {
		t.Fatal("wrapped ResponseWriter lost http.Hijacker")
	}
	if u, ok := w.(interface{ Unwrap() http.ResponseWriter }); !ok || u.Unwrap() != rec {
		t.Fatal("wrapped ResponseWriter lost Unwrap")
	}
}

func TestWithoutSendFilePreservesHTTPResponseOrder(t *testing.T) {
	dir := t.TempDir()
	sizes := []int{512, 513, 4096}
	files := make(map[int]string, len(sizes))
	payloads := make(map[int][]byte, len(sizes))
	for _, sz := range sizes {
		data := make([]byte, sz)
		for i := range data {
			data[i] = byte((i*29 + 7) % 256)
		}
		p := filepath.Join(dir, fmt.Sprintf("f-%d.bin", sz))
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		files[sz] = p
		payloads[sz] = data
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/copy", func(w http.ResponseWriter, r *http.Request) {
		w = WithoutSendFile(w)
		sz, _ := strconv.Atoi(r.URL.Query().Get("size"))
		f, err := os.Open(files[sz])
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(sz))
		w.WriteHeader(http.StatusOK)
		_, _ = io.CopyN(w, f, int64(sz))
	})
	mux.HandleFunc("/serve-content", func(w http.ResponseWriter, r *http.Request) {
		w = WithoutSendFile(w)
		f, err := os.Open(files[4096])
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		defer f.Close()
		http.ServeContent(w, r, "f-4096.bin", time.Unix(1700000000, 0), f)
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()
	addr := ts.Listener.Addr().String()

	fetchRaw := func(path string) []byte {
		t.Helper()
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", path, addr); err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(conn)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	for _, sz := range sizes {
		raw := fetchRaw(fmt.Sprintf("/copy?size=%d", sz))
		if !bytes.HasPrefix(raw, []byte("HTTP/1.1 200 OK\r\n")) {
			t.Fatalf("size=%d: response does not start with HTTP/1.1 200 OK (HTTP/1 at %d)", sz, bytes.Index(raw, []byte("HTTP/1")))
		}
		_, body, ok := bytes.Cut(raw, []byte("\r\n\r\n"))
		if !ok || !bytes.Equal(body, payloads[sz]) {
			t.Fatalf("size=%d: body mismatch (got %d bytes, want %d)", sz, len(body), sz)
		}
	}

	raw := fetchRaw("/serve-content")
	if !bytes.HasPrefix(raw, []byte("HTTP/1.1 200 OK\r\n")) {
		t.Fatalf("serve-content: response does not start with HTTP/1.1 200 OK (HTTP/1 at %d)", bytes.Index(raw, []byte("HTTP/1")))
	}
	_, body, ok := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !ok || !bytes.Equal(body, payloads[4096]) {
		t.Fatalf("serve-content: body mismatch (got %d bytes, want 4096)", len(body))
	}
}
