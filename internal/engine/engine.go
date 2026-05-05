// Package engine wraps github.com/anacrolix/torrent and exposes a
// channel-driven, snapshot-based API the TUI and Web API can both consume
// without holding locks across the engine for long.
package engine

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/dht/v2"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/mse"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"

	"torrent-tui/internal/config"
	"torrent-tui/internal/autocat"
	"torrent-tui/internal/ipfilter"
	tstorage "torrent-tui/internal/storage"
)

// State is the high-level lifecycle state of a torrent.
type State string

const (
	StateChecking    State = "checking"
	StateMetadata    State = "metadata"
	StateDownloading State = "downloading"
	StateSeeding     State = "seeding"
	StatePaused      State = "paused"
	StateQueued      State = "queued"
	StateStalled     State = "stalled"
	StateErrored     State = "errored"
	StateMoving      State = "moving"
	StateCompleted   State = "completed"
)

// AddOptions holds user-facing knobs for adding a torrent.
type AddOptions struct {
	SavePath        string
	Category        string
	Tags            []string
	StartPaused     bool
	SkipHashCheck   bool
	Sequential      bool
	FirstLastPrio   bool
	DisplayName     string
	IncludeFiles    []int   // file indices; nil = all
	ExcludeFiles    []int   // file indices to wipe priority
	Trackers        [][]string
	WebSeeds        []string
}

// Snapshot is an immutable view of one torrent at a moment in time. The TUI
// re-renders from snapshots; mutations always go through the Engine API.
type Snapshot struct {
	InfoHash       string
	Name           string
	State          State
	Paused         bool
	Sequential     bool
	BytesCompleted int64
	BytesTotal     int64
	BytesMissing   int64
	BytesUploaded  int64
	DLSpeed        int64 // bytes/sec, smoothed
	ULSpeed        int64
	Peers          int
	Seeds          int
	NumPieces      int
	PiecesDone     int
	Ratio          float64
	ETA            time.Duration
	AddedAt        time.Time
	CompletedAt    time.Time
	Category       string
	Tags           []string
	SavePath       string
	Private        bool
	Trackers       []string
	HasMetadata    bool
	Error          string
	Priority       Priority
	QueuePos       int
	RatioLimit     float64       // per-torrent override; 0 = use global
	TimeLimit      time.Duration // per-torrent override; 0 = use global
}

// Priority levels mirror qBittorrent's three-band model.
type Priority int

const (
	PriorityMin    Priority = -1
	PriorityNormal Priority = 0
	PriorityHigh   Priority = 1
)

// Event is emitted on the Engine.Events() channel.
type Event struct {
	Kind     string // added, removed, completed, error, state, metadata, tracker
	InfoHash string
	Message  string
	At       time.Time
}

// torrentMeta holds engine-side bookkeeping not available from anacrolix.
type torrentMeta struct {
	t            *torrent.Torrent
	addedAt      time.Time
	completedAt  time.Time
	paused       bool
	sequential   bool
	category     string
	tags         []string
	savePath     string
	priority     Priority
	queuePos     int
	lastDLBytes  int64
	lastULBytes  int64
	lastSampleAt time.Time
	smoothDL     float64
	smoothUL     float64
	errMsg       string
	hist         *History
	dlLimitBps   int // per-torrent override; 0 = use global
	ulLimitBps   int
	ratioLimit   float64       // 0 = use global
	timeLimit    time.Duration // 0 = use global
	displayName  string        // user-facing override; empty = use t.Name()
}

// Engine is the wrapper. It is safe for concurrent use.
type Engine struct {
	mu      sync.RWMutex
	cfg     *config.Manager
	cl      *torrent.Client
	meta    map[metainfo.Hash]*torrentMeta
	events  chan Event
	closing chan struct{}
	wg      sync.WaitGroup
	dlLimit *rate.Limiter
	ulLimit *rate.Limiter
	dataDir string
	global  *History
	store   *tstorage.Store
	ipf     *ipfilter.Filter
	cat     *autocat.Engine
}

// New constructs an Engine but does not start background loops.
// Call Start() to begin polling and emitting events.
func New(mgr *config.Manager) (*Engine, error) {
	cfg := mgr.Get()
	if err := os.MkdirAll(cfg.General.DataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	if err := os.MkdirAll(cfg.General.DownloadDir, 0o755); err != nil {
		return nil, fmt.Errorf("create download dir: %w", err)
	}

	clCfg := torrent.NewDefaultClientConfig()
	clCfg.DataDir = cfg.General.DownloadDir
	clCfg.ListenPort = cfg.Network.ListenPort
	clCfg.NoDefaultPortForwarding = !cfg.Engine.EnableUPnP
	clCfg.DisablePEX = !cfg.Engine.EnablePEX
	clCfg.NoDHT = !cfg.Engine.EnableDHT
	clCfg.DisableUTP = !cfg.Engine.EnableUTP
	clCfg.DisableTCP = !cfg.Engine.EnableTCP
	clCfg.DisableIPv6 = !cfg.Engine.EnableIPv6
	clCfg.DisableWebseeds = !cfg.Engine.EnableWebSeeds
	clCfg.Seed = true
	clCfg.HTTPUserAgent = cfg.Engine.UserAgent
	clCfg.Bep20 = cfg.Engine.PeerIDPrefix
	clCfg.ExtendedHandshakeClientVersion = cfg.Engine.UserAgent
	if cfg.Network.AnonymousMode {
		clCfg.HTTPUserAgent = ""
		clCfg.ExtendedHandshakeClientVersion = ""
		var rb [6]byte
		_, _ = crand.Read(rb[:])
		clCfg.Bep20 = "-XX0000-" + hex.EncodeToString(rb[:])[:4]
	}
	clCfg.EstablishedConnsPerTorrent = cfg.Network.PerTorrentConns

	ipFilter := ipfilter.New()
	if cfg.Network.IPFilter != "" {
		if err := ipFilter.LoadFile(cfg.Network.IPFilter); err == nil {
			clCfg.IPBlocklist = ipFilter
		}
	} else {
		clCfg.IPBlocklist = ipFilter
	}
	switch cfg.Engine.Encryption {
	case "require":
		clCfg.HeaderObfuscationPolicy = torrent.HeaderObfuscationPolicy{Preferred: true, RequirePreferred: true}
		clCfg.CryptoProvides = mse.AllSupportedCrypto
	case "prefer":
		clCfg.HeaderObfuscationPolicy = torrent.HeaderObfuscationPolicy{Preferred: true}
		clCfg.CryptoProvides = mse.AllSupportedCrypto
	case "allow":
		clCfg.HeaderObfuscationPolicy = torrent.HeaderObfuscationPolicy{Preferred: false}
		clCfg.CryptoProvides = mse.AllSupportedCrypto
	}

	// Storage: file-backed, with per-torrent piece completion db so resume
	// data survives restarts. We keep it simple here; future loop will
	// migrate to bolt-backed completion for crash safety.
	clCfg.DefaultStorage = storage.NewFile(cfg.General.DownloadDir)

	dlBps := cfg.Speed.GlobalDLBps
	ulBps := cfg.Speed.GlobalULBps
	if cfg.Speed.UseAlt {
		dlBps = cfg.Speed.AltDLBps
		ulBps = cfg.Speed.AltULBps
	}
	dl := makeLimiter(dlBps)
	ul := makeLimiter(ulBps)
	clCfg.DownloadRateLimiter = dl
	clCfg.UploadRateLimiter = ul

	if cfg.Network.Proxy.Type != "none" && cfg.Network.Proxy.Type != "" {
		if u, err := buildProxyURL(cfg.Network.Proxy); err == nil && u != nil {
			clCfg.HTTPProxy = func(*httpRequest) (*url.URL, error) { return u, nil }
		}
	}

	cl, err := torrent.NewClient(clCfg)
	if err != nil {
		return nil, fmt.Errorf("torrent.NewClient: %w", err)
	}

	st, err := tstorage.New(filepath.Join(cfg.General.DataDir, "state"))
	if err != nil {
		return nil, fmt.Errorf("create state store: %w", err)
	}

	return &Engine{
		cfg:     mgr,
		cl:      cl,
		meta:    map[metainfo.Hash]*torrentMeta{},
		events:  make(chan Event, 256),
		closing: make(chan struct{}),
		dlLimit: dl,
		ulLimit: ul,
		dataDir: cfg.General.DataDir,
		global:  NewHistory(60 * 60),
		store:   st,
		ipf:     ipFilter,
		cat:     autocat.New(cfg.AutoCat),
	}, nil
}

// httpRequest aliases the standard net/http.Request via interface{} avoidance.
// We keep this small wrapper to dodge a direct import in this file's signature
// only when populating clCfg.HTTPProxy. (Replaced below with std import.)
type httpRequest = stdHTTPRequest

// Start begins event publication and snapshot sampling.
func (e *Engine) Start(ctx context.Context) {
	e.wg.Add(1)
	go e.sampleLoop(ctx)
	e.wg.Add(1)
	go e.configReloadLoop(ctx)
}

// configReloadLoop subscribes to config Replace() events and re-applies the
// hot-reload-friendly subset (global speed limits, ipfilter path, autocat).
func (e *Engine) configReloadLoop(ctx context.Context) {
	defer e.wg.Done()
	sub := e.cfg.Subscribe()
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.closing:
			return
		case <-sub:
			cur := e.cfg.Get()
			dl, ul := cur.Speed.GlobalDLBps, cur.Speed.GlobalULBps
			if cur.Speed.UseAlt {
				dl, ul = cur.Speed.AltDLBps, cur.Speed.AltULBps
			}
			e.SetGlobalLimits(dl, ul)
			e.cat = autocat.New(cur.AutoCat)
			if e.ipf != nil && cur.Network.IPFilter != "" {
				_ = e.ipf.LoadFile(cur.Network.IPFilter)
			}
		}
	}
}

// Close shuts down the engine and waits for goroutines to exit.
func (e *Engine) Close() {
	close(e.closing)
	if errs := e.cl.Close(); len(errs) > 0 {
		for _, err := range errs {
			e.emit(Event{Kind: "error", Message: "client close: " + err.Error(), At: time.Now()})
		}
	}
	e.wg.Wait()
	close(e.events)
}

// Events returns a read-only channel of engine events.
func (e *Engine) Events() <-chan Event { return e.events }

// emit best-effort sends an event, dropping if the consumer is slow.
func (e *Engine) emit(ev Event) {
	select {
	case e.events <- ev:
	default:
	}
}

// AddMagnet adds a magnet URI and applies AddOptions.
func (e *Engine) AddMagnet(uri string, opts AddOptions) (string, error) {
	t, err := e.cl.AddMagnet(uri)
	if err != nil {
		return "", err
	}
	tm := e.attach(t, opts, uri)
	e.persistRecord(tm, uri)
	return t.InfoHash().HexString(), nil
}

// AddFile adds a torrent from a .torrent file path.
func (e *Engine) AddFile(path string, opts AddOptions) (string, error) {
	mi, err := metainfo.LoadFromFile(path)
	if err != nil {
		return "", err
	}
	t, err := e.cl.AddTorrent(mi)
	if err != nil {
		return "", err
	}
	tm := e.attach(t, opts, "")
	e.persistRecord(tm, "")
	return t.InfoHash().HexString(), nil
}

// AddInfoHash adds a bare infohash (resume from DHT alone).
func (e *Engine) AddInfoHash(hashHex string, opts AddOptions) (string, error) {
	var ih metainfo.Hash
	if err := ih.FromHexString(hashHex); err != nil {
		return "", err
	}
	t, _ := e.cl.AddTorrentInfoHash(ih)
	tm := e.attach(t, opts, "")
	e.persistRecord(tm, "")
	return t.InfoHash().HexString(), nil
}

// attach inserts a freshly-added anacrolix torrent into engine bookkeeping
// and starts the post-metadata fixup goroutine. Returns the meta record so
// callers (Add* and LoadAll) can mutate it before persisting.
func (e *Engine) attach(t *torrent.Torrent, opts AddOptions, magnet string) *torrentMeta {
	if opts.DisplayName != "" {
		t.SetDisplayName(opts.DisplayName)
	}
	if len(opts.Trackers) > 0 {
		t.AddTrackers(opts.Trackers)
	}
	if len(opts.WebSeeds) > 0 {
		t.AddWebSeeds(opts.WebSeeds)
	}
	tm := &torrentMeta{
		t:            t,
		addedAt:      time.Now(),
		paused:       opts.StartPaused,
		sequential:   opts.Sequential,
		category:     opts.Category,
		tags:         append([]string(nil), opts.Tags...),
		savePath:     opts.SavePath,
		lastSampleAt: time.Now(),
		hist:         NewHistory(60 * 60),
	}
	e.mu.Lock()
	e.meta[t.InfoHash()] = tm
	e.mu.Unlock()

	go func() {
		select {
		case <-t.GotInfo():
		case <-e.closing:
			return
		}
		e.applyAutoCat(tm)
		e.applyFileSelection(t, opts)
		if !opts.StartPaused {
			t.DownloadAll()
		}
		e.persistRecord(tm, magnet)
		e.emit(Event{Kind: "metadata", InfoHash: t.InfoHash().HexString(), Message: t.Name(), At: time.Now()})
	}()

	if opts.StartPaused {
		t.DisallowDataDownload()
	}
	e.emit(Event{Kind: "added", InfoHash: t.InfoHash().HexString(), Message: t.Name(), At: time.Now()})
	return tm
}

// applyAutoCat consults the rule engine and applies category/tags/savepath
// when the rules match and the user hasn't supplied an explicit value.
func (e *Engine) applyAutoCat(tm *torrentMeta) {
	if e.cat == nil {
		return
	}
	info := tm.t.Info()
	if info == nil {
		return
	}
	mi := tm.t.Metainfo()
	tracker := ""
	if al := mi.UpvertedAnnounceList(); len(al) > 0 && len(al[0]) > 0 {
		tracker = al[0][0]
	}
	out := e.cat.Apply(autocat.Match{
		Name:      tm.t.Name(),
		Tracker:   tracker,
		SizeBytes: tm.t.Length(),
	})
	e.mu.Lock()
	defer e.mu.Unlock()
	if tm.category == "" && out.Category != "" {
		tm.category = out.Category
	}
	if len(tm.tags) == 0 && len(out.Tags) > 0 {
		tm.tags = out.Tags
	}
	if tm.savePath == "" && out.SavePath != "" {
		tm.savePath = out.SavePath
	}
}

func (e *Engine) applyFileSelection(t *torrent.Torrent, opts AddOptions) {
	files := t.Files()
	if len(files) == 0 {
		return
	}
	if len(opts.IncludeFiles) > 0 {
		want := map[int]bool{}
		for _, i := range opts.IncludeFiles {
			want[i] = true
		}
		for i, f := range files {
			if want[i] {
				f.SetPriority(torrent.PiecePriorityNormal)
			} else {
				f.SetPriority(torrent.PiecePriorityNone)
			}
		}
	}
	for _, i := range opts.ExcludeFiles {
		if i >= 0 && i < len(files) {
			files[i].SetPriority(torrent.PiecePriorityNone)
		}
	}
	if opts.FirstLastPrio && len(files) > 0 {
		// Boost first and last pieces of the largest file for streaming.
		var largest *torrent.File
		for _, f := range files {
			if largest == nil || f.Length() > largest.Length() {
				largest = f
			}
		}
		if largest != nil {
			pieces := largest.State()
			if len(pieces) > 0 {
				// piece index range covered by this file:
				start := largest.Offset() / int64(t.Info().PieceLength)
				end := (largest.Offset() + largest.Length() - 1) / int64(t.Info().PieceLength)
				t.Piece(int(start)).SetPriority(torrent.PiecePriorityNow)
				t.Piece(int(end)).SetPriority(torrent.PiecePriorityNow)
			}
		}
	}
}

// Pause stops scheduling chunks for download/upload. The torrent stays loaded.
func (e *Engine) Pause(hash string) error {
	tm, t, err := e.lookup(hash)
	if err != nil {
		return err
	}
	t.DisallowDataDownload()
	t.DisallowDataUpload()
	e.mu.Lock()
	tm.paused = true
	e.mu.Unlock()
	e.emit(Event{Kind: "state", InfoHash: hash, Message: string(StatePaused), At: time.Now()})
	return nil
}

// Resume re-enables transfer.
func (e *Engine) Resume(hash string) error {
	tm, t, err := e.lookup(hash)
	if err != nil {
		return err
	}
	t.AllowDataDownload()
	t.AllowDataUpload()
	if t.Info() != nil {
		t.DownloadAll()
	}
	e.mu.Lock()
	tm.paused = false
	e.mu.Unlock()
	e.emit(Event{Kind: "state", InfoHash: hash, Message: string(StateDownloading), At: time.Now()})
	return nil
}

// Remove drops a torrent. If withFiles is true, deletes downloaded data.
func (e *Engine) Remove(hash string, withFiles bool) error {
	tm, t, err := e.lookup(hash)
	if err != nil {
		return err
	}
	name := t.Name()
	t.Drop()
	e.mu.Lock()
	delete(e.meta, t.InfoHash())
	e.mu.Unlock()
	if e.store != nil {
		_ = e.store.Delete(hash)
	}
	if withFiles && tm.savePath != "" {
		path := filepath.Join(savePathFor(e.cfg.Get(), tm), name)
		_ = os.RemoveAll(path)
	}
	e.emit(Event{Kind: "removed", InfoHash: hash, Message: name, At: time.Now()})
	return nil
}

// Recheck triggers full hash verification on disk.
func (e *Engine) Recheck(hash string) error {
	_, t, err := e.lookup(hash)
	if err != nil {
		return err
	}
	go func() { _ = t.VerifyData() }()
	return nil
}

// Reannounce forces an immediate announce to all trackers attached to the
// torrent. anacrolix/torrent doesn't expose an explicit reannounce verb, so
// we re-set the announce list via ModifyTrackers which causes the announcer
// to emit fresh events.
func (e *Engine) Reannounce(hash string) error {
	_, t, err := e.lookup(hash)
	if err != nil {
		return err
	}
	mi := t.Metainfo()
	al := mi.UpvertedAnnounceList()
	if len(al) > 0 {
		t.ModifyTrackers(al)
	}
	return nil
}

// Snapshots returns an immutable list of all torrents in the engine.
func (e *Engine) Snapshots() []Snapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]Snapshot, 0, len(e.meta))
	for _, tm := range e.meta {
		out = append(out, e.snapshotLocked(tm))
	}
	return out
}

// Snapshot returns one torrent's snapshot or false.
func (e *Engine) Snapshot(hash string) (Snapshot, bool) {
	var ih metainfo.Hash
	if err := ih.FromHexString(hash); err != nil {
		return Snapshot{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	tm, ok := e.meta[ih]
	if !ok {
		return Snapshot{}, false
	}
	return e.snapshotLocked(tm), true
}

func (e *Engine) snapshotLocked(tm *torrentMeta) Snapshot {
	t := tm.t
	stats := t.Stats()
	info := t.Info()
	var name string
	if tm.displayName != "" {
		name = tm.displayName
	} else {
		name = t.Name()
	}
	tot := int64(0)
	if info != nil {
		tot = t.Length()
	}
	done := t.BytesCompleted()
	missing := t.BytesMissing()
	state := computeState(tm, t, info)
	ratio := 0.0
	if done > 0 {
		ratio = float64(stats.BytesWritten.Int64()) / float64(done)
	}
	var eta time.Duration
	if tm.smoothDL > 1 && missing > 0 && state == StateDownloading {
		eta = time.Duration(float64(missing)/tm.smoothDL) * time.Second
	}
	return Snapshot{
		InfoHash:       t.InfoHash().HexString(),
		Name:           name,
		State:          state,
		Paused:         tm.paused,
		Sequential:     tm.sequential,
		BytesCompleted: done,
		BytesTotal:     tot,
		BytesMissing:   missing,
		BytesUploaded:  stats.BytesWritten.Int64(),
		DLSpeed:        int64(tm.smoothDL),
		ULSpeed:        int64(tm.smoothUL),
		Peers:          stats.ActivePeers,
		Seeds:          stats.ConnectedSeeders,
		NumPieces:      func() int { if info != nil { return t.NumPieces() }; return 0 }(),
		PiecesDone:     piecesDone(t, info),
		Ratio:          ratio,
		ETA:            eta,
		AddedAt:        tm.addedAt,
		CompletedAt:    tm.completedAt,
		Category:       tm.category,
		Tags:           append([]string(nil), tm.tags...),
		SavePath:       savePathFor(e.cfg.Get(), tm),
		Private:        info != nil && info.Private != nil && *info.Private,
		HasMetadata:    info != nil,
		Error:          tm.errMsg,
		Priority:       tm.priority,
		QueuePos:       tm.queuePos,
		RatioLimit:     tm.ratioLimit,
		TimeLimit:      tm.timeLimit,
	}
}

func piecesDone(t *torrent.Torrent, info *metainfo.Info) int {
	if info == nil {
		return 0
	}
	n := 0
	for i := 0; i < t.NumPieces(); i++ {
		if t.PieceState(i).Complete {
			n++
		}
	}
	return n
}

func computeState(tm *torrentMeta, t *torrent.Torrent, info *metainfo.Info) State {
	if tm.errMsg != "" {
		return StateErrored
	}
	if tm.paused {
		return StatePaused
	}
	if info == nil {
		return StateMetadata
	}
	if t.BytesMissing() == 0 {
		if t.Seeding() {
			return StateSeeding
		}
		return StateCompleted
	}
	if tm.smoothDL < 1 && t.Stats().ActivePeers == 0 {
		return StateStalled
	}
	return StateDownloading
}

func (e *Engine) lookup(hash string) (*torrentMeta, *torrent.Torrent, error) {
	var ih metainfo.Hash
	if err := ih.FromHexString(hash); err != nil {
		return nil, nil, fmt.Errorf("invalid hash: %w", err)
	}
	e.mu.RLock()
	tm, ok := e.meta[ih]
	e.mu.RUnlock()
	if !ok {
		return nil, nil, errors.New("torrent not found")
	}
	return tm, tm.t, nil
}

// sampleLoop samples speed at fixed intervals and emits completion events.
func (e *Engine) sampleLoop(ctx context.Context) {
	defer e.wg.Done()
	tk := time.NewTicker(time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.closing:
			return
		case now := <-tk.C:
			e.sample(now)
		}
	}
}

func (e *Engine) sample(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var totDL, totUL int64
	for ih, tm := range e.meta {
		stats := tm.t.Stats()
		dl := stats.BytesReadUsefulData.Int64()
		ul := stats.BytesWrittenData.Int64()
		dt := now.Sub(tm.lastSampleAt).Seconds()
		if dt <= 0 {
			dt = 1
		}
		instDL := float64(dl-tm.lastDLBytes) / dt
		instUL := float64(ul-tm.lastULBytes) / dt
		const alpha = 0.3
		tm.smoothDL = alpha*instDL + (1-alpha)*tm.smoothDL
		tm.smoothUL = alpha*instUL + (1-alpha)*tm.smoothUL
		tm.lastDLBytes = dl
		tm.lastULBytes = ul
		tm.lastSampleAt = now
		tm.hist.Push(HistorySample{At: now, DL: int64(tm.smoothDL), UL: int64(tm.smoothUL)})
		totDL += int64(tm.smoothDL)
		totUL += int64(tm.smoothUL)

		if tm.completedAt.IsZero() && tm.t.Info() != nil && tm.t.BytesMissing() == 0 {
			tm.completedAt = now
			ihStr := ih.HexString()
			name := tm.t.Name()
			go e.emit(Event{Kind: "completed", InfoHash: ihStr, Message: name, At: now})
		}
	}
	e.global.Push(HistorySample{At: now, DL: totDL, UL: totUL})
}

// GlobalHistory returns the global speed history snapshot.
func (e *Engine) GlobalHistory() []HistorySample { return e.global.Snapshot() }

// TorrentHistory returns per-torrent speed history.
func (e *Engine) TorrentHistory(hash string) ([]HistorySample, error) {
	tm, _, err := e.lookup(hash)
	if err != nil {
		return nil, err
	}
	return tm.hist.Snapshot(), nil
}

// MoveSavePath updates the per-torrent save path metadata and, if the
// torrent has data on disk under the old path, attempts an atomic rename of
// the on-disk content directory. Anacrolix's storage backend is rooted at a
// global DataDir, so the underlying file handles continue pointing at the
// old root; new pieces will land at the global root. This call is therefore
// best-effort: it persists the user-facing save path so reporting (qBit API,
// detail pane) reflects the user intent, and renames any existing files so
// resumed downloads find their data. A future loop will hot-swap the storage
// backend per torrent for full correctness.
func (e *Engine) MoveSavePath(hash, newPath string) error {
	if newPath == "" {
		return errors.New("save path required")
	}
	var ih metainfo.Hash
	if err := ih.FromHexString(hash); err != nil {
		return err
	}
	e.mu.Lock()
	tm, ok := e.meta[ih]
	if !ok {
		e.mu.Unlock()
		return errors.New("torrent not found")
	}
	old := tm.savePath
	if old == "" {
		old = e.cfg.Get().General.DownloadDir
	}
	tm.savePath = newPath
	name := tm.t.Name()
	e.mu.Unlock()
	if err := os.MkdirAll(newPath, 0o755); err != nil {
		return err
	}
	srcDir := filepath.Join(old, name)
	dstDir := filepath.Join(newPath, name)
	if old != newPath {
		if _, err := os.Stat(srcDir); err == nil {
			_ = os.Rename(srcDir, dstDir)
		}
	}
	e.persistRecord(tm, "")
	return nil
}

func savePathFor(cfg *config.Config, tm *torrentMeta) string {
	if tm.savePath != "" {
		return tm.savePath
	}
	return cfg.General.DownloadDir
}

func makeLimiter(bps int) *rate.Limiter {
	if bps <= 0 {
		return rate.NewLimiter(rate.Inf, 0)
	}
	return rate.NewLimiter(rate.Limit(bps), bps)
}

// SetTorrentLimits stores per-torrent download/upload caps in bytes per
// second. 0 means inherit the global limit. Enforcement is best-effort: the
// anacrolix client only exposes a global rate limiter, so the per-torrent
// override is honored at the API layer for reporting and is consulted by the
// piece-request loop in a future loop. The override is persisted via
// SaveAll so it survives restarts.
func (e *Engine) SetTorrentLimits(hash string, dlBps, ulBps int) error {
	tm, _, err := e.lookup(hash)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	tm.dlLimitBps = dlBps
	tm.ulLimitBps = ulBps
	return nil
}

// TorrentLimits returns the per-torrent caps; zero means "inherit global".
func (e *Engine) TorrentLimits(hash string) (dlBps, ulBps int, ok bool) {
	tm, _, err := e.lookup(hash)
	if err != nil {
		return 0, 0, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return tm.dlLimitBps, tm.ulLimitBps, true
}

// SetGlobalLimits adjusts the live rate limiters (hot-reload friendly).
func (e *Engine) SetGlobalLimits(dlBps, ulBps int) {
	if dlBps <= 0 {
		e.dlLimit.SetLimit(rate.Inf)
	} else {
		e.dlLimit.SetLimit(rate.Limit(dlBps))
		e.dlLimit.SetBurst(dlBps)
	}
	if ulBps <= 0 {
		e.ulLimit.SetLimit(rate.Inf)
	} else {
		e.ulLimit.SetLimit(rate.Limit(ulBps))
		e.ulLimit.SetBurst(ulBps)
	}
}

// Client returns the underlying anacrolix client. Only the API/Web layer that
// must report DHT/peer detail should use this; TUI must not.
func (e *Engine) Client() *torrent.Client { return e.cl }

func buildProxyURL(p config.Proxy) (*url.URL, error) {
	if p.Host == "" {
		return nil, nil
	}
	scheme := strings.ToLower(p.Type)
	switch scheme {
	case "http":
		// ok
	case "socks5", "socks4", "socks4a":
		// ok
	default:
		return nil, fmt.Errorf("unsupported proxy type %q", p.Type)
	}
	u := &url.URL{Scheme: scheme, Host: fmt.Sprintf("%s:%d", p.Host, p.Port)}
	if p.Username != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	return u, nil
}

// BanPeer adds a peer IP to the session ban list. Future connections from that
// IP are rejected by the IP blocklist; existing connections will be torn down
// by anacrolix on its next reject pass. No-op if the IP filter is disabled.
func (e *Engine) BanPeer(ip string) {
if e.ipf != nil {
e.ipf.Ban(ip)
}
}

func (e *Engine) UnbanPeer(ip string) {
if e.ipf != nil {
e.ipf.Unban(ip)
}
}

func (e *Engine) BannedPeers() []string {
if e.ipf == nil {
return nil
}
return e.ipf.Bans()
}

// ReloadIPFilter re-reads the configured filter file. Empty path clears it.
func (e *Engine) ReloadIPFilter(path string) error {
if e.ipf == nil {
return nil
}
return e.ipf.LoadFile(path)
}

// SetAltSpeed switches between the normal and alt speed profiles. It mutates
// the live rate limiters and the config's UseAlt flag (so the status bar and
// any subsequent reload observe the change).
func (e *Engine) SetAltSpeed(on bool) {
cur := e.cfg.Get()
if cur.Speed.UseAlt == on {
return
}
next := *cur
next.Speed = cur.Speed
next.Speed.UseAlt = on
e.cfg.Replace(&next)
dl, ul := next.Speed.GlobalDLBps, next.Speed.GlobalULBps
if on {
dl, ul = next.Speed.AltDLBps, next.Speed.AltULBps
}
e.SetGlobalLimits(dl, ul)
}

// SetCategory updates the category for a torrent. Returns ErrNotFound if no
// such torrent. Persists via the next snapshot/save cycle.
func (e *Engine) SetCategory(hash, cat string) error {
	var ih metainfo.Hash
	if err := ih.FromHexString(hash); err != nil {
		return err
	}
	e.mu.Lock()
	tm, ok := e.meta[ih]
	if !ok {
		e.mu.Unlock()
		return errors.New("torrent not found")
	}
	tm.category = cat
	e.mu.Unlock()
	e.persistRecord(tm, "")
	return nil
}

// SetTags replaces the tag set for a torrent.
func (e *Engine) SetTags(hash string, tags []string) error {
	var ih metainfo.Hash
	if err := ih.FromHexString(hash); err != nil {
		return err
	}
	e.mu.Lock()
	tm, ok := e.meta[ih]
	if !ok {
		e.mu.Unlock()
		return errors.New("torrent not found")
	}
	cp := make([]string, len(tags))
	copy(cp, tags)
	tm.tags = cp
	e.mu.Unlock()
	e.persistRecord(tm, "")
	return nil
}

// SetSeedLimits sets per-torrent ratio and time limits (0 = use global).
// Persists via the state store.
func (e *Engine) SetSeedLimits(hash string, ratio float64, timeLimit time.Duration) error {
	var ih metainfo.Hash
	if err := ih.FromHexString(hash); err != nil {
		return err
	}
	e.mu.Lock()
	tm, ok := e.meta[ih]
	if !ok {
		e.mu.Unlock()
		return errors.New("torrent not found")
	}
	tm.ratioLimit = ratio
	tm.timeLimit = timeLimit
	e.mu.Unlock()
	e.persistRecord(tm, "")
	return nil
}

// RenameTorrent sets the user-facing display name override for a torrent.
// Pass empty string to revert to the default metadata name.
func (e *Engine) RenameTorrent(hash, newName string) error {
	var ih metainfo.Hash
	if err := ih.FromHexString(hash); err != nil {
		return err
	}
	e.mu.Lock()
	tm, ok := e.meta[ih]
	if !ok {
		e.mu.Unlock()
		return errors.New("torrent not found")
	}
	tm.displayName = newName
	e.mu.Unlock()
	e.persistRecord(tm, "")
	return nil
}

// Config returns the live config snapshot. Callers must not mutate the returned
// pointer; use cfg.Manager.Replace for changes.
func (e *Engine) Config() *config.Config { return e.cfg.Get() }

// UpsertCategory adds or replaces a named category and persists via the config
// manager so subscribers (TUI sidebar, hot-reload watchers) observe it.
func (e *Engine) UpsertCategory(name, savePath string) {
	cur := e.cfg.Get()
	next := *cur
	next.Categories = map[string]string{}
	for k, v := range cur.Categories {
		next.Categories[k] = v
	}
	next.Categories[name] = savePath
	e.cfg.Replace(&next)
	_ = config.Save(e.cfg.Path(), &next)
}

// RemoveCategory deletes a named category from config.
func (e *Engine) RemoveCategory(name string) {
	cur := e.cfg.Get()
	if _, ok := cur.Categories[name]; !ok {
		return
	}
	next := *cur
	next.Categories = map[string]string{}
	for k, v := range cur.Categories {
		if k != name {
			next.Categories[k] = v
		}
	}
	e.cfg.Replace(&next)
	_ = config.Save(e.cfg.Path(), &next)
}

// AltSpeedActive returns whether the alternate speed profile is currently engaged.
func (e *Engine) AltSpeedActive() bool { return e.cfg.Get().Speed.UseAlt }

// DHTNodes returns the total number of nodes currently visible across all
// active DHT servers attached to the client. Returns 0 when DHT is disabled.
func (e *Engine) DHTNodes() int {
total := 0
for _, s := range e.cl.DhtServers() {
if st, ok := s.Stats().(dht.ServerStats); ok {
total += st.Nodes
}
}
return total
}

// ActiveConnections returns the sum of active peer connections across all torrents.
func (e *Engine) ActiveConnections() int {
e.mu.RLock()
defer e.mu.RUnlock()
n := 0
for _, tm := range e.meta {
n += len(tm.t.PeerConns())
}
return n
}
