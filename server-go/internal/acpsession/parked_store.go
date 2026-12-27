package acpsession

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// ParkedSessionsFile is where the idle reaper's parked agent sessions are
// kept inside the data directory, so a restarted server can resume them.
const ParkedSessionsFile = "acp-parked-sessions.json"

const parkedFileVersion = 1

// parkedTTL bounds how long a parked session may be resumed after it was
// parked. Older entries are dropped on load and not resumed.
const parkedTTL = 30 * 24 * time.Hour

// parkedFingerprint is the part of a session's config that decides whether
// a parked agent session may be resumed: the same checks unparkFor made in
// memory (command, cwd, API-provider env, additional directories and the
// thread's compaction mark). It is hashed so no API key is written to disk.
func parkedFingerprint(cfg SessionConfig) string {
	b, _ := json.Marshal(struct {
		Command               string   `json:"command"`
		Cwd                   string   `json:"cwd"`
		APIProviderEnv        string   `json:"apiProviderEnv"`
		AdditionalDirectories []string `json:"additionalDirectories"`
		CompactionMark        string   `json:"compactionMark"`
	}{cfg.Command, cfg.Cwd, envJSON(cfg.APIProviderEnv), cfg.AdditionalDirectories, cfg.CompactionMark})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

type parkedFileEntry struct {
	ID          string    `json:"id"`
	System      string    `json:"system,omitempty"`
	ThreadID    string    `json:"threadId"`
	ProviderID  string    `json:"providerId"`
	Fingerprint string    `json:"fingerprint"`
	At          time.Time `json:"at"`
}

type parkedFile struct {
	Version  int                        `json:"version"`
	Sessions map[string]parkedFileEntry `json:"sessions"`
}

// loadParked reads the parked sessions saved by an earlier server process.
// Missing, unreadable or invalid entries are ignored; expired entries and
// entries past maxParked are dropped and the file is rewritten.
func (m *Manager) loadParked() {
	if m.d.DataDir == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(m.d.DataDir, ParkedSessionsFile))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			m.d.Log("[ACP] Reading parked sessions: %v", err)
		}
		return
	}
	var f parkedFile
	if err := json.Unmarshal(b, &f); err != nil {
		m.d.Log("[ACP] Ignoring unreadable parked sessions file: %v", err)
		return
	}
	if f.Version != parkedFileVersion {
		m.d.Log("[ACP] Ignoring parked sessions file with version %d", f.Version)
		return
	}
	now := m.d.Now()
	for key, e := range f.Sessions {
		if e.ID == "" || e.ThreadID == "" || e.ProviderID == "" || e.Fingerprint == "" || e.At.IsZero() {
			continue
		}
		if key != SessionKey(e.ThreadID, e.ProviderID) {
			continue
		}
		if now.Sub(e.At) > parkedTTL {
			continue
		}
		m.parked[key] = parkedSession{id: e.ID, system: e.System, threadID: e.ThreadID, providerID: e.ProviderID, fingerprint: e.Fingerprint, at: e.At}
	}
	before := len(m.parked)
	m.evictParkedLocked()
	if len(m.parked) != len(f.Sessions) || len(m.parked) != before {
		m.saveParkedLocked()
	}
}

// saveParkedLocked writes m.parked to the data directory atomically. A
// write failure is logged and leaves the in-memory map usable.
func (m *Manager) saveParkedLocked() {
	if m.d.DataDir == "" {
		return
	}
	f := parkedFile{Version: parkedFileVersion, Sessions: make(map[string]parkedFileEntry, len(m.parked))}
	for key, p := range m.parked {
		f.Sessions[key] = parkedFileEntry{ID: p.id, System: p.system, ThreadID: p.threadID, ProviderID: p.providerID, Fingerprint: p.fingerprint, At: p.at}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		m.d.Log("[ACP] Encoding parked sessions: %v", err)
		return
	}
	b = append(b, '\n')
	if err := os.MkdirAll(m.d.DataDir, 0o700); err != nil {
		m.d.Log("[ACP] Saving parked sessions: %v", err)
		return
	}
	tmp, err := os.CreateTemp(m.d.DataDir, ".acp-parked-*.tmp")
	if err != nil {
		m.d.Log("[ACP] Saving parked sessions: %v", err)
		return
	}
	tmpName := tmp.Name()
	fail := func(err error) {
		tmp.Close()
		os.Remove(tmpName)
		m.d.Log("[ACP] Saving parked sessions: %v", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		fail(err)
		return
	}
	if _, err := tmp.Write(b); err != nil {
		fail(err)
		return
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		m.d.Log("[ACP] Saving parked sessions: %v", err)
		return
	}
	if err := os.Rename(tmpName, filepath.Join(m.d.DataDir, ParkedSessionsFile)); err != nil {
		os.Remove(tmpName)
		m.d.Log("[ACP] Saving parked sessions: %v", err)
	}
}
