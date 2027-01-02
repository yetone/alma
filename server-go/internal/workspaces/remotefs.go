package workspaces

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"time"
)

// remoteFS reads a remote workspace's files through its host daemon, for
// the git routes that look at .git or the conflicted files beside running
// git (G388). Node reads those with the local fs even for a remote
// workspace (NODE-BUG): a remote rebase never showed as in progress and its
// conflicts came back empty.
type remoteFS struct {
	ctx  context.Context
	host string
	call func(ctx context.Context, hostID, method string, params map[string]any, timeout time.Duration) (json.RawMessage, error)
}

var errRemoteReadShape = errors.New("remote read shape")

func (f *remoteFS) exists(p string) bool {
	_, err := f.call(f.ctx, f.host, "stat", map[string]any{"path": p}, 60*time.Second)
	return err == nil
}

func (f *remoteFS) readFile(p string) ([]byte, error) {
	out, err := f.call(f.ctx, f.host, "readFile", map[string]any{"path": p}, 60*time.Second)
	if err != nil {
		return nil, err
	}
	var file struct {
		B64 *string `json:"b64"`
	}
	if json.Unmarshal(out, &file) != nil || file.B64 == nil {
		return nil, errRemoteReadShape
	}
	return base64.StdEncoding.DecodeString(*file.B64)
}

func (f *remoteFS) writeFile(p string, b []byte) error {
	_, err := f.call(f.ctx, f.host, "writeFile", map[string]any{"path": p, "b64": base64.StdEncoding.EncodeToString(b)}, 60*time.Second)
	return err
}

// pathJoin joins with the host's separators: POSIX for a remote workspace.
func (g *git) pathJoin(elem ...string) string {
	if g.remote() {
		return path.Join(elem...)
	}
	return filepath.Join(elem...)
}

// join is a path under the workspace.
func (g *git) join(elem ...string) string {
	return g.pathJoin(append([]string{g.cwd}, elem...)...)
}

func (g *git) exists(p string) bool {
	if g.rfs != nil {
		return g.rfs.exists(p)
	}
	return exists(p)
}

// writeFile is fs.writeFileSync; a local error is Node's message.
func (g *git) writeFile(p string, b []byte) error {
	if g.rfs != nil {
		return g.rfs.writeFile(p, b)
	}
	if err := os.WriteFile(p, b, 0o666); err != nil {
		return errors.New(nodeErr(err, "open", p))
	}
	return nil
}

func (g *git) readFile(p string) ([]byte, error) {
	if g.rfs != nil {
		return g.rfs.readFile(p)
	}
	return os.ReadFile(p)
}
