// Package storage persists per-torrent state so the engine can recover after
// a restart. It writes one JSON file per torrent, keyed by lowercase infohash,
// in <DataDir>/state/.
package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Record is the persisted form of a torrent's user-facing metadata.
// Anacrolix already stores piece data; we only persist what it cannot.
type Record struct {
	InfoHash    string    `json:"info_hash"`
	Name        string    `json:"name"`
	Magnet      string    `json:"magnet,omitempty"`     // empty if added from .torrent file
	Metainfo    []byte    `json:"metainfo,omitempty"`   // raw .torrent bytes if available
	SavePath    string    `json:"save_path"`
	Category    string    `json:"category"`
	Tags        []string  `json:"tags"`
	Sequential  bool      `json:"sequential"`
	Paused      bool      `json:"paused"`
	Priority    int       `json:"priority"`
	QueuePos    int       `json:"queue_pos"`
	AddedAt     time.Time `json:"added_at"`
	CompletedAt time.Time `json:"completed_at,omitempty"`
	UploadedAll int64     `json:"uploaded_all"`
	DownloadedAll int64   `json:"downloaded_all"`
	SeedingTime time.Duration `json:"seeding_time"`
	RatioLimit  float64   `json:"ratio_limit,omitempty"`
	TimeLimit   time.Duration `json:"time_limit,omitempty"`
	DisplayName string    `json:"display_name,omitempty"`
	Trackers    [][]string `json:"trackers,omitempty"`
	WebSeeds    []string   `json:"web_seeds,omitempty"`
}

// Store is a directory-backed JSON store. Safe for concurrent use.
type Store struct {
	mu  sync.Mutex
	dir string
}

func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Path returns the on-disk file path for an infohash.
func (s *Store) Path(infoHash string) string {
	h := strings.ToLower(strings.TrimSpace(infoHash))
	return filepath.Join(s.dir, h+".json")
}

// Save atomically writes the record. Per-record file → safe against partial
// writes affecting other records.
func (s *Store) Save(r *Record) error {
	if r == nil || r.InfoHash == "" {
		return errors.New("record missing infohash")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	p := s.Path(r.InfoHash)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Load reads one record. Returns os.ErrNotExist semantics if missing.
func (s *Store) Load(infoHash string) (*Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.Path(infoHash))
	if err != nil {
		return nil, err
	}
	r := &Record{}
	if err := json.Unmarshal(data, r); err != nil {
		return nil, err
	}
	return r, nil
}

// Delete removes a record. Missing files are not an error.
func (s *Store) Delete(infoHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.Path(infoHash))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// All returns every record in the store, skipping unreadable files.
func (s *Store) All() ([]*Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	out := []*Record{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.dir, e.Name()))
		if err != nil {
			continue
		}
		r := &Record{}
		if err := json.Unmarshal(data, r); err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}
