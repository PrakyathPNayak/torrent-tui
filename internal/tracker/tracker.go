// Package tracker implements a minimal BEP-3 announce-only HTTP tracker.
// Suitable for LAN swarms; not intended for public deployment. Supports
// compact responses (BEP 23), the `event=stopped/completed` lifecycle, and
// expires peers that haven't announced within MaxStaleness.
package tracker

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent/bencode"
)

// Config tunes the tracker.
type Config struct {
	Bind         string
	Interval     time.Duration
	MinInterval  time.Duration
	MaxStaleness time.Duration
}

type peer struct {
	id        string
	ip        net.IP
	port      uint16
	left      int64
	announce  time.Time
	completed bool
}

type swarm struct {
	mu    sync.Mutex
	peers map[string]peer
}

type Tracker struct {
	cfg      Config
	mu       sync.Mutex
	swarms   map[string]*swarm
	srv      *http.Server
	listener net.Listener
}

func New(cfg Config) *Tracker {
	if cfg.Interval <= 0 {
		cfg.Interval = 30 * time.Minute
	}
	if cfg.MinInterval <= 0 {
		cfg.MinInterval = time.Minute
	}
	if cfg.MaxStaleness <= 0 {
		cfg.MaxStaleness = 45 * time.Minute
	}
	if cfg.Bind == "" {
		cfg.Bind = ":6969"
	}
	return &Tracker{cfg: cfg, swarms: map[string]*swarm{}}
}

func (t *Tracker) Start(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/announce", t.handleAnnounce)
	mux.HandleFunc("/scrape", t.handleScrape)
	mux.HandleFunc("/stats", t.handleStats)
	t.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	ln, err := net.Listen("tcp", t.cfg.Bind)
	if err != nil {
		return err
	}
	t.listener = ln
	go func() { _ = t.srv.Serve(ln) }()
	go t.gcLoop(ctx)
	go func() {
		<-ctx.Done()
		_ = t.Stop()
	}()
	return nil
}

func (t *Tracker) Stop() error {
	if t.srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return t.srv.Shutdown(ctx)
}

func (t *Tracker) Addr() string {
	if t.listener == nil {
		return ""
	}
	return t.listener.Addr().String()
}

func (t *Tracker) gcLoop(ctx context.Context) {
	tk := time.NewTicker(t.cfg.MaxStaleness / 4)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			t.gc()
		}
	}
}

func (t *Tracker) gc() {
	cutoff := time.Now().Add(-t.cfg.MaxStaleness)
	t.mu.Lock()
	defer t.mu.Unlock()
	for ih, sw := range t.swarms {
		sw.mu.Lock()
		for id, p := range sw.peers {
			if p.announce.Before(cutoff) {
				delete(sw.peers, id)
			}
		}
		empty := len(sw.peers) == 0
		sw.mu.Unlock()
		if empty {
			delete(t.swarms, ih)
		}
	}
}

func (t *Tracker) handleAnnounce(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ih := q.Get("info_hash")
	pid := q.Get("peer_id")
	if len(ih) != 20 || len(pid) != 20 {
		failure(w, "invalid info_hash or peer_id")
		return
	}
	port, _ := strconv.Atoi(q.Get("port"))
	if port <= 0 || port > 65535 {
		failure(w, "invalid port")
		return
	}
	left, _ := strconv.ParseInt(q.Get("left"), 10, 64)
	event := q.Get("event")
	numwant := 50
	if v := q.Get("numwant"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n < 200 {
			numwant = n
		}
	}
	ip := clientIP(r, q.Get("ip"))
	if ip == nil {
		failure(w, "could not derive ip")
		return
	}

	t.mu.Lock()
	sw := t.swarms[ih]
	if sw == nil {
		sw = &swarm{peers: map[string]peer{}}
		t.swarms[ih] = sw
	}
	t.mu.Unlock()

	sw.mu.Lock()
	if event == "stopped" {
		delete(sw.peers, pid)
	} else {
		sw.peers[pid] = peer{
			id: pid, ip: ip, port: uint16(port), left: left,
			announce: time.Now(), completed: event == "completed" || left == 0,
		}
	}
	peers := make([]peer, 0, len(sw.peers))
	for _, p := range sw.peers {
		if p.id == pid {
			continue
		}
		peers = append(peers, p)
	}
	if len(peers) > numwant {
		peers = peers[:numwant]
	}
	complete, incomplete := 0, 0
	for _, p := range sw.peers {
		if p.left == 0 || p.completed {
			complete++
		} else {
			incomplete++
		}
	}
	sw.mu.Unlock()

	resp := map[string]any{
		"interval":     int(t.cfg.Interval.Seconds()),
		"min interval": int(t.cfg.MinInterval.Seconds()),
		"complete":     complete,
		"incomplete":   incomplete,
	}
	if q.Get("compact") == "1" || q.Get("compact") == "" {
		resp["peers"] = compactIPv4(peers)
	} else {
		resp["peers"] = dictPeers(peers)
	}
	encoded, err := bencode.Marshal(resp)
	if err != nil {
		failure(w, "encode")
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write(encoded)
}

func (t *Tracker) handleScrape(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	files := map[string]any{}
	for _, ih := range q["info_hash"] {
		if len(ih) != 20 {
			continue
		}
		t.mu.Lock()
		sw := t.swarms[ih]
		t.mu.Unlock()
		c, ic := 0, 0
		if sw != nil {
			sw.mu.Lock()
			for _, p := range sw.peers {
				if p.left == 0 || p.completed {
					c++
				} else {
					ic++
				}
			}
			sw.mu.Unlock()
		}
		files[ih] = map[string]any{
			"complete": c, "downloaded": c, "incomplete": ic,
		}
	}
	encoded, err := bencode.Marshal(map[string]any{"files": files})
	if err != nil {
		failure(w, "encode")
		return
	}
	_, _ = w.Write(encoded)
}

func (t *Tracker) handleStats(w http.ResponseWriter, r *http.Request) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "swarms: %d\n", len(t.swarms))
	for ih, sw := range t.swarms {
		sw.mu.Lock()
		fmt.Fprintf(&b, "  %x peers=%d\n", ih, len(sw.peers))
		sw.mu.Unlock()
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte(b.String()))
}

func failure(w http.ResponseWriter, reason string) {
	_ = bencode.NewEncoder(w).Encode(map[string]any{"failure reason": reason})
}

func compactIPv4(ps []peer) []byte {
	var buf bytes.Buffer
	for _, p := range ps {
		v4 := p.ip.To4()
		if v4 == nil {
			continue
		}
		buf.Write(v4)
		buf.WriteByte(byte(p.port >> 8))
		buf.WriteByte(byte(p.port & 0xff))
	}
	return buf.Bytes()
}

func dictPeers(ps []peer) []map[string]any {
	out := make([]map[string]any, 0, len(ps))
	for _, p := range ps {
		out = append(out, map[string]any{
			"peer id": p.id, "ip": p.ip.String(), "port": int(p.port),
		})
	}
	return out
}

func clientIP(r *http.Request, override string) net.IP {
	if override != "" {
		if ip := net.ParseIP(override); ip != nil {
			return ip
		}
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first := strings.SplitN(xff, ",", 2)[0]
		if ip := net.ParseIP(strings.TrimSpace(first)); ip != nil {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return nil
	}
	return net.ParseIP(host)
}

func (t *Tracker) SwarmCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.swarms)
}
