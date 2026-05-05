// Package stats tracks all-time and session-level transfer counters,
// persisting them to <DataDir>/stats.json. Counters survive restarts.
//
// Session deltas are derived from anacrolix per-torrent stats by sampling
// every tick: any positive delta is added to the all-time total; negative
// deltas (occur after torrent removal or restart) are clamped to zero so
// the all-time counter is monotonic.
package stats

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"torrent-tui/internal/engine"
)

// Persistent is the on-disk shape of all-time counters.
type Persistent struct {
	AllTimeDownloaded int64         `json:"all_time_downloaded"`
	AllTimeUploaded   int64         `json:"all_time_uploaded"`
	TotalRuntime      time.Duration `json:"total_runtime"`
	SessionsRun       int64         `json:"sessions_run"`
	LastSavedAt       time.Time     `json:"last_saved_at"`
	PerTorrent        map[string]TorrentStats `json:"per_torrent"`
}

// TorrentStats is the per-info-hash all-time accumulator.
type TorrentStats struct {
	Downloaded   int64         `json:"downloaded"`
	Uploaded     int64         `json:"uploaded"`
	SeedingTime  time.Duration `json:"seeding_time"`
	LastSeenAt   time.Time     `json:"last_seen_at"`
}

// Tracker is the live stats engine.
type Tracker struct {
	mu      sync.Mutex
	path    string
	data    Persistent
	prev    map[string]engine.Snapshot
	startAt time.Time

	// session deltas (reset on each process start)
	sessionDL int64
	sessionUL int64

	eng  *engine.Engine
	stop chan struct{}
	wg   sync.WaitGroup
}

func New(dataDir string, eng *engine.Engine) (*Tracker, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	t := &Tracker{
		path:    filepath.Join(dataDir, "stats.json"),
		eng:     eng,
		prev:    map[string]engine.Snapshot{},
		startAt: time.Now(),
		stop:    make(chan struct{}),
	}
	t.data.PerTorrent = map[string]TorrentStats{}
	t.load()
	t.data.SessionsRun++
	return t, nil
}

func (t *Tracker) load() {
	data, err := os.ReadFile(t.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			// other read errors silently ignored; we start fresh
		}
		return
	}
	_ = json.Unmarshal(data, &t.data)
	if t.data.PerTorrent == nil {
		t.data.PerTorrent = map[string]TorrentStats{}
	}
}

// save writes the current counters atomically.
func (t *Tracker) save() {
	t.data.LastSavedAt = time.Now()
	data, err := json.MarshalIndent(t.data, "", "  ")
	if err != nil {
		return
	}
	tmp := t.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, t.path)
}

// Start begins the sampling loop. tick = sample interval, save = persist interval.
func (t *Tracker) Start(tick, save time.Duration) {
	if tick <= 0 {
		tick = 5 * time.Second
	}
	if save <= 0 {
		save = 30 * time.Second
	}
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		tt := time.NewTicker(tick)
		defer tt.Stop()
		ss := time.NewTicker(save)
		defer ss.Stop()
		for {
			select {
			case <-t.stop:
				t.mu.Lock()
				t.data.TotalRuntime += time.Since(t.startAt)
				t.save()
				t.mu.Unlock()
				return
			case <-tt.C:
				t.sample()
			case <-ss.C:
				t.mu.Lock()
				t.data.TotalRuntime += time.Since(t.startAt)
				t.startAt = time.Now()
				t.save()
				t.mu.Unlock()
			}
		}
	}()
}

func (t *Tracker) Stop() {
	close(t.stop)
	t.wg.Wait()
}

// sample collects the latest snapshots and accumulates positive deltas.
func (t *Tracker) sample() {
	snaps := t.eng.Snapshots()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, s := range snaps {
		prev, ok := t.prev[s.InfoHash]
		var dDL, dUL int64
		if ok {
			dDL = s.BytesCompleted - prev.BytesCompleted
			dUL = s.BytesUploaded - prev.BytesUploaded
		}
		if dDL < 0 {
			dDL = 0
		}
		if dUL < 0 {
			dUL = 0
		}
		t.sessionDL += dDL
		t.sessionUL += dUL
		t.data.AllTimeDownloaded += dDL
		t.data.AllTimeUploaded += dUL

		ts := t.data.PerTorrent[s.InfoHash]
		ts.Downloaded += dDL
		ts.Uploaded += dUL
		ts.LastSeenAt = time.Now()
		if s.State == engine.StateSeeding || s.State == engine.StateCompleted {
			ts.SeedingTime += time.Duration(5) * time.Second // tick interval
		}
		t.data.PerTorrent[s.InfoHash] = ts
		t.prev[s.InfoHash] = s
	}
}

// Snapshot returns a copy of the current totals for display.
type Snapshot struct {
	SessionDownloaded int64
	SessionUploaded   int64
	AllTimeDownloaded int64
	AllTimeUploaded   int64
	SessionUptime     time.Duration
	TotalRuntime      time.Duration
	PerTorrent        map[string]TorrentStats
}

func (t *Tracker) Snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	pt := make(map[string]TorrentStats, len(t.data.PerTorrent))
	for k, v := range t.data.PerTorrent {
		pt[k] = v
	}
	return Snapshot{
		SessionDownloaded: t.sessionDL,
		SessionUploaded:   t.sessionUL,
		AllTimeDownloaded: t.data.AllTimeDownloaded,
		AllTimeUploaded:   t.data.AllTimeUploaded,
		SessionUptime:     time.Since(t.startAt),
		TotalRuntime:      t.data.TotalRuntime + time.Since(t.startAt),
		PerTorrent:        pt,
	}
}
