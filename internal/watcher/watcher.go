// Package watcher polls configured watch folders for new .torrent files.
package watcher

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"torrent-tui/internal/config"
	"torrent-tui/internal/engine"
)

type Watcher struct {
	cfg *config.Manager
	eng *engine.Engine

	stop chan struct{}
	wg   sync.WaitGroup
}

func New(cfg *config.Manager, eng *engine.Engine) *Watcher {
	return &Watcher{cfg: cfg, eng: eng, stop: make(chan struct{})}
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
	for {
		c := w.cfg.Get().Watch
		interval := time.Duration(c.IntervalSecs) * time.Second
		if interval <= 0 {
			interval = 30 * time.Second
		}
		t := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-w.stop:
			t.Stop()
			return
		case <-t.C:
		}
		w.scan()
	}
}

// scan iterates each configured folder and ingests *.torrent files, deleting
// each on successful add so we don't re-process the same file.
func (w *Watcher) scan() {
	c := w.cfg.Get().Watch
	for dir, savePath := range c.Folders {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".torrent") {
				continue
			}
			full := filepath.Join(dir, e.Name())
			opts := engine.AddOptions{SavePath: savePath}
			if _, err := w.eng.AddFile(full, opts); err == nil {
				_ = os.Remove(full)
			}
		}
	}
}
