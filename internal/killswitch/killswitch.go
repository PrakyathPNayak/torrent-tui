// Package killswitch monitors a network interface and pauses all torrents
// when it goes down, resuming the ones that were active when the interface
// returns. The intent is to harden VPN setups: if the VPN tunnel drops, the
// engine stops sending traffic that would leak over the default route.
package killswitch

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"

	"torrent-tui/internal/engine"
)

// Watcher polls a network interface every Interval and pauses/resumes the
// engine to match its up/down state.
type Watcher struct {
	Iface    string
	Interval time.Duration
	eng      *engine.Engine

	mu        sync.Mutex
	wasUp     bool
	suspended map[string]bool
	stopped   chan struct{}
	stop      context.CancelFunc
}

func New(eng *engine.Engine, iface string) *Watcher {
	return &Watcher{
		Iface:    iface,
		Interval: 3 * time.Second,
		eng:      eng,
		wasUp:    true,
		stopped:  make(chan struct{}),
	}
}

func (w *Watcher) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	w.stop = cancel
	go w.run(ctx)
}

func (w *Watcher) Stop() {
	if w.stop != nil {
		w.stop()
	}
	select {
	case <-w.stopped:
	case <-time.After(2 * time.Second):
	}
}

func (w *Watcher) run(ctx context.Context) {
	defer close(w.stopped)
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.tick()
		}
	}
}

func (w *Watcher) tick() {
	up := ifaceUp(w.Iface)
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case up && !w.wasUp:
		for h := range w.suspended {
			_ = w.eng.Resume(h)
		}
		w.suspended = nil
	case !up && w.wasUp:
		w.suspended = map[string]bool{}
		for _, s := range w.eng.Snapshots() {
			if s.State == engine.StateDownloading || s.State == engine.StateSeeding {
				w.suspended[s.InfoHash] = true
				_ = w.eng.Pause(s.InfoHash)
			}
		}
	}
	w.wasUp = up
}

// ifaceUp returns true when the named interface exists and is up. If name is
// empty, the watcher is satisfied if any non-loopback interface is up.
func ifaceUp(name string) bool {
	if strings.TrimSpace(name) == "" {
		ifs, err := net.Interfaces()
		if err != nil {
			return true
		}
		for _, f := range ifs {
			if f.Flags&net.FlagLoopback != 0 {
				continue
			}
			if f.Flags&net.FlagUp != 0 {
				return true
			}
		}
		return false
	}
	f, err := net.InterfaceByName(name)
	if err != nil {
		return false
	}
	return f.Flags&net.FlagUp != 0
}
