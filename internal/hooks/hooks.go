// Package hooks runs three side-effects of the engine:
//   1. Watch folders for .torrent files and add them automatically.
//   2. React to engine events with shell commands and desktop notifications.
//
// All hooks are best-effort and never block the engine's event loop.
package hooks

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"torrent-tui/internal/config"
	"torrent-tui/internal/engine"
)

// Service drives watch-folder polling and event-driven hooks.
type Service struct {
	cfg  *config.Manager
	eng  *engine.Engine
	mu   sync.Mutex
	seen map[string]time.Time
	stop chan struct{}
	wg   sync.WaitGroup
}

func New(cfg *config.Manager, eng *engine.Engine) *Service {
	return &Service{cfg: cfg, eng: eng, seen: map[string]time.Time{}, stop: make(chan struct{})}
}

func (s *Service) Start(ctx context.Context) {
	s.wg.Add(2)
	go s.runWatch(ctx)
	go s.runEvents(ctx)
}

func (s *Service) Stop() {
	close(s.stop)
	s.wg.Wait()
}

func (s *Service) runWatch(ctx context.Context) {
	defer s.wg.Done()
	s.scanWatch(ctx)
	for {
		cfg := s.cfg.Get().Watch
		interval := time.Duration(cfg.IntervalSecs) * time.Second
		if interval <= 0 {
			interval = 30 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		case <-time.After(interval):
			s.scanWatch(ctx)
		}
	}
}

func (s *Service) scanWatch(ctx context.Context) {
	cfg := s.cfg.Get()
	for watchDir, savePath := range cfg.Watch.Folders {
		if watchDir == "" {
			continue
		}
		entries, err := os.ReadDir(watchDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if !strings.HasSuffix(strings.ToLower(name), ".torrent") {
				continue
			}
			full := filepath.Join(watchDir, name)
			info, err := e.Info()
			if err != nil {
				continue
			}
			s.mu.Lock()
			lastAdd, ok := s.seen[full]
			if ok && !info.ModTime().After(lastAdd) {
				s.mu.Unlock()
				continue
			}
			s.seen[full] = time.Now()
			s.mu.Unlock()

			opts := engine.AddOptions{SavePath: savePath}
			if _, err := s.eng.AddFile(full, opts); err == nil {
				done := filepath.Join(watchDir, ".processed")
				_ = os.MkdirAll(done, 0o755)
				_ = os.Rename(full, filepath.Join(done, name))
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		default:
		}
	}
}

func (s *Service) runEvents(ctx context.Context) {
	defer s.wg.Done()
	ch := s.eng.Events()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			s.handleEvent(ev)
		}
	}
}

func (s *Service) handleEvent(ev engine.Event) {
	cfg := s.cfg.Get().Hooks
	snap, _ := s.eng.Snapshot(ev.InfoHash)
	env := []string{
		"TT_HASH=" + ev.InfoHash,
		"TT_NAME=" + snap.Name,
		"TT_PATH=" + snap.SavePath,
		"TT_CATEGORY=" + snap.Category,
		"TT_TAGS=" + strings.Join(snap.Tags, ","),
		"TT_EVENT=" + ev.Kind,
	}
	switch ev.Kind {
	case "added":
		runShell(cfg.OnAdded, env)
		notifySend(cfg, "Torrent added", snap.Name)
	case "completed":
		runShell(cfg.OnFinished, env)
		notifySend(cfg, "Torrent finished", snap.Name)
		emailNotify(cfg.Email, "torrent-tui: "+snap.Name+" finished",
			fmt.Sprintf("Torrent %q finished downloading to %s", snap.Name, snap.SavePath))
	case "removed":
		runShell(cfg.OnRemoved, env)
	case "error":
		runShell(cfg.OnError, env)
		notifySend(cfg, "Torrent error", snap.Name+": "+ev.Message)
		emailNotify(cfg.Email, "torrent-tui: "+snap.Name+" error", snap.Name+": "+ev.Message)
	case "metadata":
		runShell(cfg.OnHashCheck, env)
	case "tracker":
		runShell(cfg.OnTrackerError, env)
	}
}

// runShell launches a shell command in the background. cmd is interpreted by
// `sh -c`. Stdout/stderr are silenced; a 30s wall-clock cap prevents zombies.
func runShell(cmd string, env []string) {
	if cmd == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, "sh", "-c", cmd)
		c.Env = append(os.Environ(), env...)
		c.Stdout = io.Discard
		c.Stderr = io.Discard
		_ = c.Run()
	}()
}

// notifySend best-effort delivers a desktop notification.
func notifySend(cfg config.Hooks, title, body string) {
	if !cfg.NotifySend {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := exec.LookPath("notify-send"); err == nil {
			_ = exec.CommandContext(ctx, "notify-send", title, body).Run()
			return
		}
		if _, err := exec.LookPath("osascript"); err == nil {
			script := fmt.Sprintf(`display notification %q with title %q`, body, title)
			_ = exec.CommandContext(ctx, "osascript", "-e", script).Run()
			return
		}
	}()
}
