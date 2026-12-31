package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type sleepTransport struct{ t *testing.T }

func (tr sleepTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if deadline, ok := r.Context().Deadline(); ok {
		tr.t.Errorf("%s is cut off after %v", r.URL.Path, time.Until(deadline).Round(time.Second))
	}
	body := `{"success":true,"report":{"synthesisProposed":[{"content":"merged"}]}}`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// A cycle takes as long as its model does: neither a run nor a preview is cut
// off, and the client keeps its own timeout for everything else.
func TestMemorySleepHasNoTimeout(t *testing.T) {
	c := NewClient("http://alma.test")
	c.HTTP.Transport = sleepTransport{t}
	original := c.HTTP.Timeout
	if fail, err := c.MemorySleepRun(context.Background()); err != nil || fail != "" {
		t.Errorf("run: %q, %v", fail, err)
	}
	rep, fail, err := c.MemorySleepPreview(context.Background())
	if err != nil || fail != "" || rep == nil || len(rep.SynthesisProposed) != 1 {
		t.Errorf("preview: %+v, %q, %v", rep, fail, err)
	}
	if c.HTTP.Timeout != original {
		t.Errorf("the client's own limit is now %v", c.HTTP.Timeout)
	}
}
