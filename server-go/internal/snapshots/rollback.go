package snapshots

// G232: rollbackToSnapshot(snapshotId, true), the file half of a message
// rollback, in Go. One scan of the workspace as it is now; only what
// differs from the snapshot is backed up (under backups/backup-<ms>),
// written or deleted; the current index becomes the snapshot's.
//
// Divergences: an I/O error after the first write is answered with Go's
// error text, where Node's message reads "EACCES: permission denied, ...".

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// ErrRollbackNode: a rollback Go leaves to Node (it has touched nothing).
var ErrRollbackNode = errors.New("snapshots: rollback left to Node")

// protoKeys are Object.prototype's names: Node's `filePath in index` is
// true for them in any index, which Go does not reproduce.
var protoKeys = map[string]bool{
	"constructor": true, "toString": true, "toLocaleString": true, "valueOf": true,
	"hasOwnProperty": true, "isPrototypeOf": true, "propertyIsEnumerable": true,
	"__proto__": true, "__defineGetter__": true, "__defineSetter__": true,
	"__lookupGetter__": true, "__lookupSetter__": true,
}

func isHash(v any) bool {
	h, ok := v.(string)
	if !ok || len(h) != 64 {
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func failed(msg string) *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("success", false)
	o.Set("restoredFiles", []any{})
	o.Set("error", msg)
	return o
}

// Rollback is rollbackToSnapshot(snapshotID, true): Node's RollbackResult
// ({success, restoredFiles, backupPath} or {success: false, restoredFiles:
// [], error}), or ErrRollbackNode.
func (s *Service) Rollback(snapshotID string) (*jsonx.Object, error) {
	s.op.Lock()
	defer s.op.Unlock()
	s.disarmIdle()
	defer s.armIdle()
	if err := s.initialize(); err != nil {
		return nil, ErrRollbackNode // Node's initialize throws past its catch
	}
	s.reloadIndex()

	b, err := os.ReadFile(filepath.Join(s.snaps, snapshotID+".json"))
	var snap any
	if err == nil {
		snap, err = jsonx.Parse([]byte(jsonx.DecodeUTF8(b)))
	}
	if err != nil || !jsonx.Truthy(snap) {
		return failed(fmt.Sprintf("Snapshot %s not found", snapshotID)), nil
	}
	so, ok := jsonx.AsObject(snap)
	if !ok {
		return nil, ErrRollbackNode
	}
	target, ok := jsonx.AsObject(so.Val("index"))
	if !ok {
		return nil, ErrRollbackNode
	}
	for _, k := range target.Keys() {
		if !isHash(target.Val(k)) || protoKeys[k] {
			return nil, ErrRollbackNode
		}
	}

	now, _ := s.scan()
	if now == nil {
		return failed((&TooLargeError{s.root}).Error()), nil
	}
	for _, k := range now.Keys() {
		if protoKeys[k] {
			return nil, ErrRollbackNode
		}
	}
	var toWrite, toDelete []string
	writes := map[string]bool{}
	for _, k := range target.Keys() {
		if cur, has := now.Get(k); !has || cur != target.Val(k) {
			toWrite = append(toWrite, k)
			writes[k] = true
		}
	}
	for _, k := range now.Keys() {
		if !target.Has(k) {
			toDelete = append(toDelete, k)
		}
	}

	res, err := s.apply(snapshotID, target, now, toWrite, toDelete, writes)
	if err != nil {
		return failed(err.Error()), nil
	}
	return res, nil
}

func (s *Service) apply(snapshotID string, target, now *jsonx.Object, toWrite, toDelete []string, writes map[string]bool) (*jsonx.Object, error) {
	backup := filepath.Join(s.dir, "backups", fmt.Sprintf("backup-%d", time.Now().UnixMilli()))
	if err := os.MkdirAll(backup, 0o755); err != nil {
		return nil, err
	}
	var touched []string
	for _, k := range toWrite {
		if now.Has(k) {
			touched = append(touched, k)
		}
	}
	touched = append(touched, toDelete...)
	for _, k := range touched {
		dst := filepath.Join(backup, k)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		copyFile(s.abs(k), dst) // a file deleted meanwhile is skipped
	}

	restored := []any{}
	for _, k := range target.Keys() {
		hash := target.Val(k).(string)
		if !writes[k] {
			if _, err := os.Stat(s.objectPath(hash)); err == nil {
				restored = append(restored, k)
			}
			continue
		}
		content, ok := s.readObject(hash)
		if !ok {
			continue
		}
		abs := s.abs(k)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(abs, content, 0o666); err != nil {
			return nil, err
		}
		restored = append(restored, k)
	}
	for _, k := range toDelete {
		os.Remove(s.abs(k)) //nolint:errcheck // Node ignores deletion errors
	}

	s.current = target
	s.mtime = map[string]int64{}
	_ = os.Remove(filepath.Join(s.dir, mtimesFile))
	if err := s.saveIndex(); err != nil {
		return nil, err
	}
	log.Printf("[Snapshot] Rolled back to %s, restored %d files", snapshotID, len(restored))
	o := jsonx.NewObject()
	o.Set("success", true)
	o.Set("restoredFiles", restored)
	o.Set("backupPath", backup)
	return o, nil
}

// abs is resolveToAbsolute.
func (s *Service) abs(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(s.root, p)
}

// readObject is readObject: the gunzipped object, false when it is
// missing or not a gzip stream.
func (s *Service) readObject(hash string) ([]byte, bool) {
	f, err := os.Open(s.objectPath(hash))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, false
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		return nil, false
	}
	return b, true
}

// copyFile is fs.copyFile: content and mode; false on any error.
func copyFile(src, dst string) bool {
	in, err := os.Open(src)
	if err != nil {
		return false
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, st.Mode().Perm())
	if err != nil {
		return false
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err == nil
}
