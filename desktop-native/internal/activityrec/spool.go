package activityrec

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SpoolKind identifies the type of queued ingest operation.
type SpoolKind string

const (
	SpoolSession  SpoolKind = "session"
	SpoolEvents   SpoolKind = "events"
	SpoolSnapshot SpoolKind = "snapshot"
)

// SpoolItem is one persisted ingest request awaiting delivery to the host.
type SpoolItem struct {
	Seq       uint64          `json:"seq"`
	Kind      SpoolKind       `json:"kind"`
	CreatedAt int64           `json:"createdAt"`
	Payload   json.RawMessage `json:"payload"`
	ImageFile string          `json:"imageFile,omitempty"` // relative filename inside spool dir
	// internal filename on disk (not serialized)
	metaFile string
}

// Spool is a bounded FIFO disk queue for offline/paused activity ingest items.
type Spool struct {
	dir      string
	maxBytes int64
	mu       sync.Mutex
	seq      atomic.Uint64
}

// NewSpool initializes a disk spool under dir with a byte cap (default 200 MiB).
func NewSpool(dir string, maxBytes int64) (*Spool, error) {
	if maxBytes <= 0 {
		maxBytes = 200 << 20
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Spool{dir: dir, maxBytes: maxBytes}
	s.seq.Store(uint64(time.Now().UnixMicro()))
	return s, nil
}

// Enqueue persists one ingest item (and optional JPEG bytes) to disk.
func (s *Spool) Enqueue(kind SpoolKind, payload any, imgBytes []byte) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	seq := s.seq.Add(1)
	base := fmt.Sprintf("%020d_%s", seq, kind)

	s.mu.Lock()
	defer s.mu.Unlock()

	imgFile := ""
	if len(imgBytes) > 0 {
		imgFile = base + ".jpg"
		if err := writeAtomic(filepath.Join(s.dir, imgFile), imgBytes); err != nil {
			return err
		}
	}
	item := SpoolItem{
		Seq:       seq,
		Kind:      kind,
		CreatedAt: time.Now().UnixMilli(),
		Payload:   b,
		ImageFile: imgFile,
	}
	metaBytes, err := json.Marshal(item)
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(s.dir, base+".json"), metaBytes); err != nil {
		if imgFile != "" {
			_ = os.Remove(filepath.Join(s.dir, imgFile))
		}
		return err
	}
	s.enforceQuotaLocked()
	return nil
}

// Peek returns up to limit oldest queued items in FIFO order.
func (s *Spool) Peek(limit int) ([]SpoolItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, err := s.metaFilesLocked()
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(files) > limit {
		files = files[:limit]
	}
	out := make([]SpoolItem, 0, len(files))
	for _, name := range files {
		raw, err := os.ReadFile(filepath.Join(s.dir, name))
		if err != nil {
			continue
		}
		var item SpoolItem
		if err := json.Unmarshal(raw, &item); err != nil {
			// Corrupt entry: remove it so the queue never stalls.
			_ = os.Remove(filepath.Join(s.dir, name))
			continue
		}
		item.metaFile = name
		out = append(out, item)
	}
	return out, nil
}

// ReadImage returns the spooled JPEG bytes for item, or nil if none.
func (s *Spool) ReadImage(item SpoolItem) ([]byte, error) {
	if item.ImageFile == "" {
		return nil, nil
	}
	b, err := os.ReadFile(filepath.Join(s.dir, item.ImageFile))
	if os.IsNotExist(err) {
		return nil, nil
	}
	return b, err
}

// Ack removes a delivered item (and its image file if any) from disk.
func (s *Spool) Ack(item SpoolItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item.metaFile != "" {
		_ = os.Remove(filepath.Join(s.dir, item.metaFile))
	}
	if item.ImageFile != "" {
		_ = os.Remove(filepath.Join(s.dir, item.ImageFile))
	}
}

// Count returns the number of pending items in the spool.
func (s *Spool) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, err := s.metaFilesLocked()
	if err != nil {
		return 0
	}
	return len(files)
}

func (s *Spool) metaFilesLocked() ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

func (s *Spool) enforceQuotaLocked() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	var total int64
	var metas []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if info, err := e.Info(); err == nil {
			total += info.Size()
		}
		if strings.HasSuffix(e.Name(), ".json") {
			metas = append(metas, e.Name())
		}
	}
	if total <= s.maxBytes {
		return
	}
	sort.Strings(metas)
	for _, name := range metas {
		if total <= s.maxBytes {
			break
		}
		metaPath := filepath.Join(s.dir, name)
		if info, err := os.Stat(metaPath); err == nil {
			total -= info.Size()
		}
		imgPath := strings.TrimSuffix(metaPath, ".json") + ".jpg"
		if info, err := os.Stat(imgPath); err == nil {
			total -= info.Size()
			_ = os.Remove(imgPath)
		}
		_ = os.Remove(metaPath)
	}
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
