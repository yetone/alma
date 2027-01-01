package httpx

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
)

// WithoutSendFile wraps w so it does not implement io.ReaderFrom, keeping
// io.Copy / io.CopyN / http.ServeContent on the regular Write path instead of
// net/http.(*response).ReadFrom's sendfile(2) shortcut.
//
// On macOS (arm64) with Go 1.27, (*response).ReadFrom can emit file[512:] via
// sendfile before the buffered HTTP status line, headers, and first 512 bytes
// are flushed to the socket, corrupting any file response larger than 512
// bytes.
//
// Flusher, Hijacker, and Unwrap are preserved so SSE streams, WebSocket
// upgrades, and http.ResponseController keep working.
func WithoutSendFile(w http.ResponseWriter) http.ResponseWriter {
	if w == nil {
		return nil
	}
	if _, ok := w.(*noSendFileWriter); ok {
		return w
	}
	return &noSendFileWriter{w: w}
}

type noSendFileWriter struct {
	w http.ResponseWriter
}

func (w *noSendFileWriter) Header() http.Header        { return w.w.Header() }
func (w *noSendFileWriter) Write(p []byte) (int, error) { return w.w.Write(p) }
func (w *noSendFileWriter) WriteHeader(statusCode int)  { w.w.WriteHeader(statusCode) }
func (w *noSendFileWriter) Unwrap() http.ResponseWriter { return w.w }

func (w *noSendFileWriter) Flush() {
	_ = http.NewResponseController(w.w).Flush()
}

func (w *noSendFileWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := w.w.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("httpx: underlying ResponseWriter does not support hijacking")
	}
	return hj.Hijack()
}
