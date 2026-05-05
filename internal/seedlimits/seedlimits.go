// Package seedlimits enforces global seed-ratio and seed-time limits.
package seedlimits

import (
	"context"
	"sync"
	"time"

	"torrent-tui/internal/config"
	"torrent-tui/internal/engine"
)

type Watcher struct {
	cfg      *config.Manager
	eng      *engine.Engine
	interval time.Duration
	stop     chan struct{}
	wg       sync.WaitGroup
	acted    map[string]bool
	mu       sync.Mutex
}

func New(cfg *config.Manager, eng *engine.Engine) *Watcher {
	return &Watcher{
		cfg: cfg, eng: eng, interval: 30 * time.Second,
		stop: make(chan struct{}), acted: map[string]bool{},
	}
}

func (w *Watcher) Start(ctx context.Context) {
	w.wg.Add(1)
	go w.loop(ctx)
}

func (w *Watcher) Stop() {
	select {
	case <-w.stop:
	default:
		close(w.stop)
	}
	w.wg.Wait()
}

func (w *Watcher) loop(ctx context.Context) {
	defer w.wg.Done()
	t := time.NewTicker(w.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.stop:
			return
		case <-t.C:
			w.tick()
		}
	}
}

func (w *Watcher) tick() {
	c := w.cfg.Get().Queue
	maxRatio := c.GlobalSeedRatio
	maxSeedSecs := c.GlobalSeedTimeMins * 60
	action := c.OnSeedLimit
	if action == "" {
		action = "pause"
	}
	if maxRatio <= 0 && maxSeedSecs <= 0 {
		// Even if no global limits, per-torrent overrides may apply.
	}
	for _, s := range w.eng.Snapshots() {
		if s.State != "seeding" && s.State != "completed" {
			continue
		}
		w.mu.Lock()
		already := w.acted[s.InfoHash]
		w.mu.Unlock()
		if already {
			continue
		}
		hit := false
		ratioLim := maxRatio
		if s.RatioLimit > 0 {
			ratioLim = s.RatioLimit
		}
		timeLim := time.Duration(maxSeedSecs) * time.Second
		if s.TimeLimit > 0 {
			timeLim = s.TimeLimit
		}
		if ratioLim > 0 && s.Ratio >= ratioLim {
			hit = true
		}
		if timeLim > 0 && !s.CompletedAt.IsZero() &&
			time.Since(s.CompletedAt) >= timeLim {
			hit = true
		}
		if !hit {
			continue
		}
		switch action {
		case "remove":
			_ = w.eng.Remove(s.InfoHash, false)
		case "remove_with_files":
			_ = w.eng.Remove(s.InfoHash, true)
		default:
			_ = w.eng.Pause(s.InfoHash)
		}
		w.mu.Lock()
		w.acted[s.InfoHash] = true
		w.mu.Unlock()
	}
}
