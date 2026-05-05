package engine

import (
	"net"
	"strings"

	"github.com/anacrolix/torrent/metainfo"
)

// PeerDetail is a TUI/API-friendly snapshot of one peer connection.
type PeerDetail struct {
	IP         string
	Port       int
	ClientName string
	PeerID     string
	Encrypted  bool
	UTP        bool
	Incoming   bool
	Choked     bool
	Interested bool
	Snubbed    bool
	Progress   float64 // 0..1
	DLSpeed    int64
	ULSpeed    int64
	Downloaded int64
	Uploaded   int64
	Country    string // populated by GeoIP layer in a later loop
}

// TrackerDetail is one tracker URL's status for one torrent.
type TrackerDetail struct {
	URL    string
	Tier   int
	Status string // working|updating|not_contacted|error
	Msg    string
}

// FileDetail describes one file in the torrent for the Content tab.
type FileDetail struct {
	Index    int
	Path     string
	Length   int64
	Done     int64
	Priority string // none|normal|high|now
}

// Peers returns connected peers for the given torrent. Empty slice if not loaded.
func (e *Engine) Peers(hash string) ([]PeerDetail, error) {
	_, t, err := e.lookup(hash)
	if err != nil {
		return nil, err
	}
	conns := t.PeerConns()
	out := make([]PeerDetail, 0, len(conns))
	for _, p := range conns {
		ipStr, port := splitAddr(p.RemoteAddr)
		bm := p.PeerPieces()
		var prog float64
		if t.NumPieces() > 0 && bm != nil {
			prog = float64(bm.GetCardinality()) / float64(t.NumPieces())
		}
		var clientName string
		if v := p.PeerClientName.Load(); v != nil {
			if s, ok := v.(string); ok {
				clientName = s
			}
		}
		out = append(out, PeerDetail{
			IP:         ipStr,
			Port:       port,
			ClientName: clientName,
			PeerID:     string(p.PeerID[:]),
			Progress:   prog,
		})
	}
	return out, nil
}

// Trackers returns the tracker tiers for the torrent.
func (e *Engine) Trackers(hash string) ([]TrackerDetail, error) {
	_, t, err := e.lookup(hash)
	if err != nil {
		return nil, err
	}
	mi := t.Metainfo()
	out := []TrackerDetail{}
	if mi.Announce != "" {
		out = append(out, TrackerDetail{URL: mi.Announce, Tier: 0, Status: "not_contacted"})
	}
	for tier, urls := range mi.AnnounceList {
		for _, u := range urls {
			out = append(out, TrackerDetail{URL: u, Tier: tier, Status: "not_contacted"})
		}
	}
	return out, nil
}

// Files returns per-file details for the Content tab.
func (e *Engine) Files(hash string) ([]FileDetail, error) {
	_, t, err := e.lookup(hash)
	if err != nil {
		return nil, err
	}
	if t.Info() == nil {
		return nil, nil
	}
	files := t.Files()
	out := make([]FileDetail, 0, len(files))
	for i, f := range files {
		out = append(out, FileDetail{
			Index:    i,
			Path:     f.DisplayPath(),
			Length:   f.Length(),
			Done:     f.BytesCompleted(),
			Priority: priorityName(f.Priority()),
		})
	}
	return out, nil
}

// SetFilePriority adjusts download priority for a single file by index.
// Use "none" to skip a file, "high" for first-class scheduling.
func (e *Engine) SetFilePriority(hash string, idx int, name string) error {
	_, t, err := e.lookup(hash)
	if err != nil {
		return err
	}
	files := t.Files()
	if idx < 0 || idx >= len(files) {
		return nil
	}
	files[idx].SetPriority(parsePriority(name))
	return nil
}

// PieceBitmap returns a compact done/inprogress map suitable for the heatmap renderer.
// Each byte in the slice represents one piece with the encoding:
//   0 = missing, 1 = partial, 2 = done.
func (e *Engine) PieceBitmap(hash string) ([]byte, error) {
	_, t, err := e.lookup(hash)
	if err != nil {
		return nil, err
	}
	if t.Info() == nil {
		return nil, nil
	}
	n := t.NumPieces()
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		ps := t.PieceState(i)
		switch {
		case ps.Complete:
			out[i] = 2
		case ps.Partial:
			out[i] = 1
		default:
			out[i] = 0
		}
	}
	return out, nil
}

// Hash parses a hex infohash for callers that want to validate before calling.
func ParseHash(s string) (metainfo.Hash, error) {
	var ih metainfo.Hash
	err := ih.FromHexString(strings.TrimSpace(s))
	return ih, err
}

func splitAddr(addr interface{ String() string }) (string, int) {
	if addr == nil {
		return "", 0
	}
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String(), 0
	}
	p := 0
	for _, c := range port {
		if c < '0' || c > '9' {
			return host, 0
		}
		p = p*10 + int(c-'0')
	}
	return host, p
}
