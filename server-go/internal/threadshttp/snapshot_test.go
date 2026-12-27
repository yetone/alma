package threadshttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/snapshots"
)

func TestServeSnapshotTimeout(t *testing.T) {
	oldTimeout, oldCreate := snapshotTimeout, snapshotCreate
	snapshotTimeout = 20 * time.Millisecond
	snapshotCreate = func(ctx context.Context, root, message string) (*snapshots.Snapshot, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	t.Cleanup(func() { snapshotTimeout, snapshotCreate = oldTimeout, oldCreate })

	req := httptest.NewRequest(http.MethodPost, SnapshotPath, strings.NewReader(`{"workspacePath":"/w","message":"m"}`))
	rec := httptest.NewRecorder()
	ServeSnapshot(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["error"] != "snapshot timed out after 20ms" {
		t.Fatalf("response %s", rec.Body.String())
	}
}
