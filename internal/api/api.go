// Package api implements a qBittorrent v5 WebUI-compatible HTTP API. It is
// optional and gated by config.WebAPI.Enabled. The TUI never depends on it.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"torrent-tui/internal/config"
	"torrent-tui/internal/engine"
)

// Server is the qBittorrent-compatible HTTP server.
type Server struct {
	cfg    *config.Manager
	eng    *engine.Engine
	srv    *http.Server
	mu     sync.Mutex
	tokens map[string]time.Time // simple session-id -> expiry map
}

// New constructs a Server. Call Start to begin listening.
func New(cfg *config.Manager, eng *engine.Engine) *Server {
	return &Server{cfg: cfg, eng: eng, tokens: map[string]time.Time{}}
}

// Start binds the HTTP listener if WebAPI is enabled. Returns immediately;
// the server runs in a goroutine until Stop or ctx cancellation.
func (s *Server) Start(ctx context.Context) error {
	wcfg := s.cfg.Get().WebAPI
	if !wcfg.Enabled {
		return nil
	}
	mux := http.NewServeMux()
	s.routes(mux)
	s.srv = &http.Server{
		Addr:              wcfg.Bind,
		Handler:           withCORS(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.srv.Shutdown(shutdownCtx)
	}()
	go func() {
		var err error
		if wcfg.HTTPS && wcfg.CertFile != "" && wcfg.KeyFile != "" {
			err = s.srv.ListenAndServeTLS(wcfg.CertFile, wcfg.KeyFile)
		} else {
			err = s.srv.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "webapi:", err)
		}
	}()
	return nil
}

func (s *Server) Stop() {
	if s.srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
}

func withCORS(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key")
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// routes registers the qBittorrent v2 API endpoints used by the bulk of
// existing clients (qbtui, qbittorrent-cli, mobile apps, automation scripts).
func (s *Server) routes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v2/auth/login", s.authLogin)
	mux.HandleFunc("/api/v2/auth/logout", s.authLogout)
	mux.HandleFunc("/api/v2/app/version", s.requireAuth(s.appVersion))
	mux.HandleFunc("/api/v2/app/webapiVersion", s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "2.9.3")
	}))
	mux.HandleFunc("/api/v2/app/buildInfo", s.requireAuth(s.appBuildInfo))
	mux.HandleFunc("/api/v2/app/preferences", s.requireAuth(s.appPreferences))
	mux.HandleFunc("/api/v2/transfer/info", s.requireAuth(s.transferInfo))
	mux.HandleFunc("/api/v2/torrents/info", s.requireAuth(s.torrentsInfo))
	mux.HandleFunc("/api/v2/torrents/properties", s.requireAuth(s.torrentsProperties))
	mux.HandleFunc("/api/v2/torrents/files", s.requireAuth(s.torrentsFiles))
	mux.HandleFunc("/api/v2/torrents/trackers", s.requireAuth(s.torrentsTrackers))
	mux.HandleFunc("/api/v2/torrents/pause", s.requireAuth(s.torrentsPause))
	mux.HandleFunc("/api/v2/torrents/resume", s.requireAuth(s.torrentsResume))
	mux.HandleFunc("/api/v2/torrents/delete", s.requireAuth(s.torrentsDelete))
	mux.HandleFunc("/api/v2/torrents/recheck", s.requireAuth(s.torrentsRecheck))
	mux.HandleFunc("/api/v2/torrents/reannounce", s.requireAuth(s.torrentsReannounce))
	mux.HandleFunc("/api/v2/torrents/setDownloadLimit", s.requireAuth(s.torrentsSetDownloadLimit))
	mux.HandleFunc("/api/v2/torrents/setUploadLimit", s.requireAuth(s.torrentsSetUploadLimit))
	mux.HandleFunc("/api/v2/torrents/downloadLimit", s.requireAuth(s.torrentsDownloadLimit))
	mux.HandleFunc("/api/v2/torrents/uploadLimit", s.requireAuth(s.torrentsUploadLimit))
	mux.HandleFunc("/api/v2/torrents/setCategory", s.requireAuth(s.torrentsSetCategory))
	mux.HandleFunc("/api/v2/torrents/setLocation", s.requireAuth(s.torrentsSetLocation))
	mux.HandleFunc("/api/v2/torrents/rename", s.requireAuth(s.torrentsRename))
	mux.HandleFunc("/api/v2/torrents/renameFile", s.requireAuth(s.torrentsRenameFile))
	mux.HandleFunc("/api/v2/torrents/addTags", s.requireAuth(s.torrentsAddTags))
	mux.HandleFunc("/api/v2/torrents/removeTags", s.requireAuth(s.torrentsRemoveTags))
	mux.HandleFunc("/api/v2/torrents/categories", s.requireAuth(s.torrentsCategories))
	mux.HandleFunc("/api/v2/torrents/createCategory", s.requireAuth(s.torrentsCreateCategory))
	mux.HandleFunc("/api/v2/torrents/editCategory", s.requireAuth(s.torrentsCreateCategory))
	mux.HandleFunc("/api/v2/torrents/removeCategories", s.requireAuth(s.torrentsRemoveCategories))
	mux.HandleFunc("/api/v2/torrents/tags", s.requireAuth(s.torrentsTags))
	mux.HandleFunc("/api/v2/torrents/createTags", s.requireAuth(s.torrentsCreateTags))
	mux.HandleFunc("/api/v2/torrents/deleteTags", s.requireAuth(s.torrentsDeleteTags))
	mux.HandleFunc("/api/v2/torrents/add", s.requireAuth(s.torrentsAdd))
}

// =====================================================================
// Auth
// =====================================================================

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get().WebAPI
	_ = r.ParseForm()
	user := r.FormValue("username")
	pass := r.FormValue("password")
	if cfg.Username == "" && cfg.Password == "" {
		s.issueToken(w)
		_, _ = io.WriteString(w, "Ok.")
		return
	}
	if subtle.ConstantTimeCompare([]byte(user), []byte(cfg.Username)) == 1 &&
		subtle.ConstantTimeCompare([]byte(pass), []byte(cfg.Password)) == 1 {
		s.issueToken(w)
		_, _ = io.WriteString(w, "Ok.")
		return
	}
	w.WriteHeader(http.StatusForbidden)
	_, _ = io.WriteString(w, "Fails.")
}

func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("SID"); err == nil {
		s.mu.Lock()
		delete(s.tokens, c.Value)
		s.mu.Unlock()
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) issueToken(w http.ResponseWriter) {
	tok := strconv.FormatInt(time.Now().UnixNano(), 36)
	s.mu.Lock()
	s.tokens[tok] = time.Now().Add(24 * time.Hour)
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "SID", Value: tok, Path: "/", HttpOnly: true})
}

func (s *Server) requireAuth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := s.cfg.Get().WebAPI
		if cfg.APIKey != "" && r.Header.Get("X-API-Key") == cfg.APIKey {
			h(w, r)
			return
		}
		if cfg.Username == "" && cfg.Password == "" {
			h(w, r)
			return
		}
		c, err := r.Cookie("SID")
		if err != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		s.mu.Lock()
		exp, ok := s.tokens[c.Value]
		s.mu.Unlock()
		if !ok || time.Now().After(exp) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// =====================================================================
// App / Transfer
// =====================================================================

func (s *Server) appVersion(w http.ResponseWriter, r *http.Request) {
	_, _ = io.WriteString(w, "v5.0.0")
}

func (s *Server) appBuildInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]string{
		"qt":         "torrent-tui",
		"libtorrent": "anacrolix",
		"boost":      "n/a",
		"openssl":    "n/a",
		"bitness":    "64",
	})
}

func (s *Server) appPreferences(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get()
	writeJSON(w, map[string]any{
		"save_path":           cfg.General.DownloadDir,
		"dl_limit":            cfg.Speed.GlobalDLBps,
		"up_limit":            cfg.Speed.GlobalULBps,
		"dht":                 cfg.Engine.EnableDHT,
		"pex":                 cfg.Engine.EnablePEX,
		"lsd":                 cfg.Engine.EnableLSD,
		"listen_port":         cfg.Network.ListenPort,
		"web_ui_port":         portFromBind(cfg.WebAPI.Bind),
		"queueing_enabled":    true,
		"max_active_downloads": cfg.Queue.MaxActiveDownloads,
		"max_active_uploads":   cfg.Queue.MaxActiveSeeds,
	})
}

func (s *Server) transferInfo(w http.ResponseWriter, r *http.Request) {
	dl, ul := int64(0), int64(0)
	for _, snap := range s.eng.Snapshots() {
		dl += snap.DLSpeed
		ul += snap.ULSpeed
	}
	writeJSON(w, map[string]any{
		"dl_info_speed": dl,
		"up_info_speed": ul,
		"dl_info_data":  dl, // qBit reports cumulative; we expose instantaneous as approximation until stats accumulator lands.
		"up_info_data":  ul,
		"connection_status": "connected",
		"dht_nodes":     0,
	})
}

// =====================================================================
// Torrents
// =====================================================================

// torrentInfo is the qBit-shaped dict for /torrents/info.
type torrentInfo struct {
	Hash         string  `json:"hash"`
	InfohashV1   string  `json:"infohash_v1"`
	Name         string  `json:"name"`
	Size         int64   `json:"size"`
	Progress     float64 `json:"progress"`
	DLSpeed      int64   `json:"dlspeed"`
	UpSpeed      int64   `json:"upspeed"`
	Priority     int     `json:"priority"`
	NumSeeds     int     `json:"num_seeds"`
	NumLeechs    int     `json:"num_leechs"`
	Ratio        float64 `json:"ratio"`
	ETA          int64   `json:"eta"`
	State        string  `json:"state"`
	SeqDL        bool    `json:"seq_dl"`
	FLPiecePrio  bool    `json:"f_l_piece_prio"`
	Category     string  `json:"category"`
	Tags         string  `json:"tags"`
	SuperSeeding bool    `json:"super_seeding"`
	ForceStart   bool    `json:"force_start"`
	SavePath     string  `json:"save_path"`
	AddedOn      int64   `json:"added_on"`
	CompletionOn int64   `json:"completion_on"`
	TotalSize    int64   `json:"total_size"`
	Uploaded     int64   `json:"uploaded"`
	Completed    int64   `json:"completed"`
}

func snapshotToTorrentInfo(s engine.Snapshot) torrentInfo {
	return torrentInfo{
		Hash:         s.InfoHash,
		InfohashV1:   s.InfoHash,
		Name:         s.Name,
		Size:         s.BytesTotal,
		Progress:     progress(s),
		DLSpeed:      s.DLSpeed,
		UpSpeed:      s.ULSpeed,
		Priority:     int(s.Priority),
		NumLeechs:    s.Peers,
		NumSeeds:     s.Seeds,
		Ratio:        s.Ratio,
		ETA:          int64(s.ETA.Seconds()),
		State:        qbitState(s),
		SeqDL:        s.Sequential,
		Category:     s.Category,
		Tags:         strings.Join(s.Tags, ","),
		SavePath:     s.SavePath,
		AddedOn:      s.AddedAt.Unix(),
		CompletionOn: s.CompletedAt.Unix(),
		TotalSize:    s.BytesTotal,
		Uploaded:     s.BytesUploaded,
		Completed:    s.BytesCompleted,
	}
}

func progress(s engine.Snapshot) float64 {
	if s.BytesTotal <= 0 {
		return 0
	}
	return float64(s.BytesCompleted) / float64(s.BytesTotal)
}

// qbitState maps engine state strings to qBit's enum.
func qbitState(s engine.Snapshot) string {
	if s.Paused {
		if progress(s) >= 1 {
			return "pausedUP"
		}
		return "pausedDL"
	}
	switch s.State {
	case engine.StateChecking:
		return "checkingDL"
	case engine.StateMetadata:
		return "metaDL"
	case engine.StateDownloading:
		return "downloading"
	case engine.StateSeeding, engine.StateCompleted:
		return "uploading"
	case engine.StateStalled:
		return "stalledDL"
	case engine.StateErrored:
		return "error"
	case engine.StateMoving:
		return "moving"
	case engine.StateQueued:
		return "queuedDL"
	}
	return "unknown"
}

func (s *Server) torrentsInfo(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	filter := r.FormValue("filter")
	category := r.FormValue("category")
	hashes := r.FormValue("hashes")
	wanted := splitHashes(hashes)
	all := s.eng.Snapshots()
	out := make([]torrentInfo, 0, len(all))
	for _, snap := range all {
		if len(wanted) > 0 {
			if _, ok := wanted[snap.InfoHash]; !ok {
				continue
			}
		}
		if category != "" && snap.Category != category {
			continue
		}
		if filter != "" && filter != "all" {
			if !filterMatch(filter, snap) {
				continue
			}
		}
		out = append(out, snapshotToTorrentInfo(snap))
	}
	writeJSON(w, out)
}

func filterMatch(filter string, s engine.Snapshot) bool {
	switch filter {
	case "downloading":
		return s.State == engine.StateDownloading || s.State == engine.StateMetadata
	case "seeding", "completed":
		return s.State == engine.StateSeeding || s.State == engine.StateCompleted
	case "paused":
		return s.Paused
	case "active":
		return s.DLSpeed > 0 || s.ULSpeed > 0
	case "inactive":
		return s.DLSpeed == 0 && s.ULSpeed == 0
	case "stalled":
		return s.State == engine.StateStalled
	case "errored":
		return s.State == engine.StateErrored
	}
	return true
}

func (s *Server) torrentsProperties(w http.ResponseWriter, r *http.Request) {
	hash := r.FormValue("hash")
	snap, ok := s.eng.Snapshot(hash)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{
		"save_path":          snap.SavePath,
		"creation_date":      snap.AddedAt.Unix(),
		"piece_size":         0,
		"comment":            "",
		"total_wasted":       0,
		"total_uploaded":     snap.BytesUploaded,
		"total_downloaded":   snap.BytesCompleted,
		"up_limit":           -1,
		"dl_limit":           -1,
		"time_elapsed":       int64(time.Since(snap.AddedAt).Seconds()),
		"seeding_time":       0,
		"nb_connections":     snap.Peers,
		"nb_connections_limit": 0,
		"share_ratio":        snap.Ratio,
		"addition_date":      snap.AddedAt.Unix(),
		"completion_date":    snap.CompletedAt.Unix(),
		"created_by":         "torrent-tui",
		"dl_speed_avg":       snap.DLSpeed,
		"dl_speed":           snap.DLSpeed,
		"eta":                int64(snap.ETA.Seconds()),
		"last_seen":          time.Now().Unix(),
		"peers":              snap.Peers,
		"peers_total":        snap.Peers,
		"pieces_have":        snap.PiecesDone,
		"pieces_num":         snap.NumPieces,
		"reannounce":         0,
		"seeds":              snap.Seeds,
		"seeds_total":        snap.Seeds,
		"total_size":         snap.BytesTotal,
		"up_speed_avg":       snap.ULSpeed,
		"up_speed":           snap.ULSpeed,
	})
}

func (s *Server) torrentsFiles(w http.ResponseWriter, r *http.Request) {
	hash := r.FormValue("hash")
	files, err := s.eng.Files(hash)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	out := make([]map[string]any, 0, len(files))
	for i, f := range files {
		prog := 0.0
		if f.Length > 0 {
			prog = float64(f.Done) / float64(f.Length)
		}
		out = append(out, map[string]any{
			"index":       i,
			"name":        f.Path,
			"size":        f.Length,
			"progress":    prog,
			"priority":    priorityNameToInt(f.Priority),
			"is_seed":     prog >= 1,
			"piece_range": []int{0, 0},
			"availability": 1.0,
		})
	}
	writeJSON(w, out)
}

func (s *Server) torrentsTrackers(w http.ResponseWriter, r *http.Request) {
	hash := r.FormValue("hash")
	tk, err := s.eng.Trackers(hash)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	out := make([]map[string]any, 0, len(tk))
	for _, t := range tk {
		out = append(out, map[string]any{
			"url":            t.URL,
			"status":         t.Status,
			"tier":           t.Tier,
			"num_peers":      0,
			"num_seeds":      0,
			"num_leeches":    0,
			"num_downloaded": 0,
			"msg":            t.Msg,
		})
	}
	writeJSON(w, out)
}

func (s *Server) torrentsPause(w http.ResponseWriter, r *http.Request) {
	for h := range splitHashes(r.FormValue("hashes")) {
		_ = s.eng.Pause(h)
	}
	_, _ = io.WriteString(w, "Ok.")
}

func (s *Server) torrentsResume(w http.ResponseWriter, r *http.Request) {
	for h := range splitHashes(r.FormValue("hashes")) {
		_ = s.eng.Resume(h)
	}
	_, _ = io.WriteString(w, "Ok.")
}

func (s *Server) torrentsDelete(w http.ResponseWriter, r *http.Request) {
	withFiles := r.FormValue("deleteFiles") == "true"
	for h := range splitHashes(r.FormValue("hashes")) {
		_ = s.eng.Remove(h, withFiles)
	}
	_, _ = io.WriteString(w, "Ok.")
}

func (s *Server) torrentsRecheck(w http.ResponseWriter, r *http.Request) {
	for h := range splitHashes(r.FormValue("hashes")) {
		_ = s.eng.Recheck(h)
	}
	_, _ = io.WriteString(w, "Ok.")
}

func (s *Server) torrentsReannounce(w http.ResponseWriter, r *http.Request) {
	for h := range splitHashes(r.FormValue("hashes")) {
		_ = s.eng.Reannounce(h)
	}
	_, _ = io.WriteString(w, "Ok.")
}

func (s *Server) torrentsSetDownloadLimit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.FormValue("limit"))
	for h := range splitHashes(r.FormValue("hashes")) {
		_, curUL, _ := s.eng.TorrentLimits(h)
		_ = s.eng.SetTorrentLimits(h, limit, curUL)
	}
	_, _ = io.WriteString(w, "Ok.")
}

func (s *Server) torrentsSetUploadLimit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.FormValue("limit"))
	for h := range splitHashes(r.FormValue("hashes")) {
		curDL, _, _ := s.eng.TorrentLimits(h)
		_ = s.eng.SetTorrentLimits(h, curDL, limit)
	}
	_, _ = io.WriteString(w, "Ok.")
}

func (s *Server) torrentsDownloadLimit(w http.ResponseWriter, r *http.Request) {
	out := map[string]int{}
	for h := range splitHashes(r.FormValue("hashes")) {
		dl, _, _ := s.eng.TorrentLimits(h)
		out[h] = dl
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) torrentsUploadLimit(w http.ResponseWriter, r *http.Request) {
	out := map[string]int{}
	for h := range splitHashes(r.FormValue("hashes")) {
		_, ul, _ := s.eng.TorrentLimits(h)
		out[h] = ul
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// torrentsSetLocation implements POST /api/v2/torrents/setLocation.
// Form fields: hashes (|-separated), location. Updates per-torrent save
// path metadata and renames any existing on-disk content directory.
func (s *Server) torrentsSetLocation(w http.ResponseWriter, r *http.Request) {
	loc := r.FormValue("location")
	if loc == "" {
		http.Error(w, "location required", http.StatusBadRequest)
		return
	}
	for h := range splitHashes(r.FormValue("hashes")) {
		_ = s.eng.MoveSavePath(h, loc)
	}
	w.WriteHeader(http.StatusOK)
}

// torrentsRename implements POST /api/v2/torrents/rename.
// Form fields: hash (single), newName. Updates the display name override.
func (s *Server) torrentsRename(w http.ResponseWriter, r *http.Request) {
	hash := r.FormValue("hash")
	if hash == "" {
		http.Error(w, "hash required", http.StatusBadRequest)
		return
	}
	newName := r.FormValue("newName")
	if err := s.eng.RenameTorrent(hash, newName); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// torrentsRenameFile implements POST /api/v2/torrents/renameFile.
// Form fields: hash (single), oldPath, newPath. Note: anacrolix/torrent
// storage backend does not support file rename. This is a no-op stub that
// returns OK for API compatibility. A future loop will implement per-torrent
// storage backends to enable actual file renames.
func (s *Server) torrentsRenameFile(w http.ResponseWriter, r *http.Request) {
	// Stub for qBit compatibility. File renames require custom storage backend.
	w.WriteHeader(http.StatusOK)
}

// torrentsSetCategory implements POST /api/v2/torrents/setCategory.
func (s *Server) torrentsSetCategory(w http.ResponseWriter, r *http.Request) {
	cat := r.FormValue("category")
	for h := range splitHashes(r.FormValue("hashes")) {
		_ = s.eng.SetCategory(h, cat)
	}
	w.WriteHeader(http.StatusOK)
}

// torrentsAddTags merges the supplied comma-separated tags into each torrent's
// existing tag set; SetTags is a replace, so we read-merge-write here.
func (s *Server) torrentsAddTags(w http.ResponseWriter, r *http.Request) {
	add := splitCSV(r.FormValue("tags"))
	for h := range splitHashes(r.FormValue("hashes")) {
		snap, ok := s.eng.Snapshot(h)
		if !ok {
			continue
		}
		seen := map[string]bool{}
		merged := []string{}
		for _, t := range snap.Tags {
			if t == "" || seen[t] {
				continue
			}
			seen[t] = true
			merged = append(merged, t)
		}
		for _, t := range add {
			if t == "" || seen[t] {
				continue
			}
			seen[t] = true
			merged = append(merged, t)
		}
		_ = s.eng.SetTags(h, merged)
	}
	w.WriteHeader(http.StatusOK)
}

// torrentsRemoveTags drops the supplied tags from each torrent.
func (s *Server) torrentsRemoveTags(w http.ResponseWriter, r *http.Request) {
	rm := map[string]bool{}
	for _, t := range splitCSV(r.FormValue("tags")) {
		rm[t] = true
	}
	for h := range splitHashes(r.FormValue("hashes")) {
		snap, ok := s.eng.Snapshot(h)
		if !ok {
			continue
		}
		kept := make([]string, 0, len(snap.Tags))
		for _, t := range snap.Tags {
			if !rm[t] {
				kept = append(kept, t)
			}
		}
		_ = s.eng.SetTags(h, kept)
	}
	w.WriteHeader(http.StatusOK)
}

// torrentsCategories returns {name: {name, savePath}} for the configured
// categories — qBittorrent compatibility for clients that read this map to
// populate their category dropdown.
func (s *Server) torrentsCategories(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		Name     string `json:"name"`
		SavePath string `json:"savePath"`
	}
	out := map[string]entry{}
	for name, sp := range s.eng.Config().Categories {
		out[name] = entry{Name: name, SavePath: sp}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// torrentsCreateCategory creates or replaces the named category and persists
// to config. editCategory shares the same handler — qBit semantics are
// upsert-on-name.
func (s *Server) torrentsCreateCategory(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("category"))
	if name == "" {
		http.Error(w, "missing category", http.StatusBadRequest)
		return
	}
	sp := r.FormValue("savePath")
	s.eng.UpsertCategory(name, sp)
	w.WriteHeader(http.StatusOK)
}

// torrentsRemoveCategories removes named categories (newline-separated).
func (s *Server) torrentsRemoveCategories(w http.ResponseWriter, r *http.Request) {
	for _, name := range strings.Split(r.FormValue("categories"), "\n") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		s.eng.RemoveCategory(name)
	}
	w.WriteHeader(http.StatusOK)
}

// torrentsTags returns the union of all tags across configured + applied tags.
// Unknown to qBit's exact spec details — emits a JSON array of strings.
func (s *Server) torrentsTags(w http.ResponseWriter, r *http.Request) {
	seen := map[string]bool{}
	out := []string{}
	for _, snap := range s.eng.Snapshots() {
		for _, t := range snap.Tags {
			if t == "" || seen[t] {
				continue
			}
			seen[t] = true
			out = append(out, t)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// torrentsCreateTags is a no-op accept — qBit creates tags on first use; we
// don't pre-register, but accepting the call keeps clients happy.
func (s *Server) torrentsCreateTags(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// torrentsDeleteTags removes the named tags from every torrent that has them.
func (s *Server) torrentsDeleteTags(w http.ResponseWriter, r *http.Request) {
	rm := map[string]bool{}
	for _, t := range splitCSV(r.FormValue("tags")) {
		rm[t] = true
	}
	for _, snap := range s.eng.Snapshots() {
		hit := false
		for _, t := range snap.Tags {
			if rm[t] {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		kept := make([]string, 0, len(snap.Tags))
		for _, t := range snap.Tags {
			if !rm[t] {
				kept = append(kept, t)
			}
		}
		_ = s.eng.SetTags(snap.InfoHash, kept)
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) torrentsAdd(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		_ = r.ParseForm()
	}
	urls := r.FormValue("urls")
	savePath := r.FormValue("savepath")
	category := r.FormValue("category")
	tagCSV := r.FormValue("tags")
	paused := r.FormValue("paused") == "true"
	seq := r.FormValue("sequentialDownload") == "true"

	opts := engine.AddOptions{
		SavePath:    savePath,
		Category:    category,
		Tags:        splitCSV(tagCSV),
		StartPaused: paused,
		Sequential:  seq,
	}

	added := 0
	for _, u := range strings.Fields(strings.ReplaceAll(urls, "\n", " ")) {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if _, err := s.eng.AddMagnet(u, opts); err == nil {
			added++
		}
	}
	if r.MultipartForm != nil {
		for _, fh := range r.MultipartForm.File["torrents"] {
			tmp, err := os.CreateTemp("", "torrent-*.torrent")
			if err != nil {
				continue
			}
			f, err := fh.Open()
			if err != nil {
				_ = tmp.Close()
				_ = os.Remove(tmp.Name())
				continue
			}
			_, _ = io.Copy(tmp, f)
			_ = f.Close()
			_ = tmp.Close()
			if _, err := s.eng.AddFile(tmp.Name(), opts); err == nil {
				added++
			}
			_ = os.Remove(tmp.Name())
		}
	}
	if added == 0 {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, "Fails.")
		return
	}
	_, _ = io.WriteString(w, "Ok.")
}

// =====================================================================
// helpers
// =====================================================================

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func splitHashes(s string) map[string]struct{} {
	out := map[string]struct{}{}
	if s == "" {
		return out
	}
	for _, h := range strings.Split(s, "|") {
		h = strings.TrimSpace(strings.ToLower(h))
		if h != "" && h != "all" {
			out[h] = struct{}{}
		}
	}
	return out
}

func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func portFromBind(bind string) int {
	_, p, err := net_SplitHostPort(bind)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// net_SplitHostPort wraps net.SplitHostPort so callers don't import net.
func net_SplitHostPort(s string) (string, string, error) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return "", "", fmt.Errorf("missing port")
	}
	return s[:i], s[i+1:], nil
}

// priorityNameToInt translates the engine's textual priority into qBit's int.
func priorityNameToInt(name string) int {
	switch name {
	case "none":
		return 0
	case "high":
		return 6
	case "now":
		return 7
	default:
		return 1
	}
}

// _ ensures filepath is used; future endpoints may need it.
var _ = filepath.Separator
