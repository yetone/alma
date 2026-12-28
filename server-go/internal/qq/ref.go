package qq

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// FileRefStore implements RefStore with a bounded in-memory LRU backed by a JSON file.
type FileRefStore struct {
	path  string
	cap   int
	mu    sync.RWMutex
	items map[string]RefEntry
	order []string
}

// NewFileRefStore creates a quote reference store persisted at path and loads
// any previously saved entries.
func NewFileRefStore(path string, cap int) *FileRefStore {
	if cap <= 0 {
		cap = 1000
	}
	s := &FileRefStore{
		path:  path,
		cap:   cap,
		items: make(map[string]RefEntry, cap),
	}
	s.load()
	return s
}

func (s *FileRefStore) Record(idx string, entry RefEntry) {
	if idx == "" {
		return
	}
	s.mu.Lock()
	if _, exists := s.items[idx]; !exists {
		s.order = append(s.order, idx)
		if len(s.order) > s.cap {
			oldest := s.order[0]
			s.order = s.order[1:]
			delete(s.items, oldest)
		}
	}
	s.items[idx] = entry
	snapshot := s.snapshotLocked()
	s.mu.Unlock()

	s.persist(snapshot)
}

func (s *FileRefStore) Resolve(idx string) (RefEntry, bool) {
	if idx == "" {
		return RefEntry{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.items[idx]
	return e, ok
}

func (s *FileRefStore) load() {
	if s.path == "" {
		return
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var saved struct {
		Order []string            `json:"order"`
		Items map[string]RefEntry `json:"items"`
	}
	if json.Unmarshal(raw, &saved) != nil || len(saved.Items) == 0 {
		return
	}
	s.items = saved.Items
	s.order = saved.Order
}

func (s *FileRefStore) snapshotLocked() []byte {
	if s.path == "" {
		return nil
	}
	raw, _ := json.Marshal(struct {
		Order []string            `json:"order"`
		Items map[string]RefEntry `json:"items"`
	}{Order: s.order, Items: s.items})
	return raw
}

func (s *FileRefStore) persist(raw []byte) {
	if s.path == "" || len(raw) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, s.path)
	}
}
