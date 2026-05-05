// Package torrentmaker creates .torrent files from a path on disk. Supports
// BitTorrent v1 (default), with hooks for v2/hybrid (via metainfo.Info's
// MetaVersion field — set MetaVersion=2 for v2, leave Pieces+MetaVersion=2
// alongside FileTree for hybrid). Most production trackers still consume v1,
// so v1 is the safe default; the caller may override via Options.MetaVersion.
package torrentmaker

import (
	"fmt"
	"os"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

// Options describes the torrent to build.
type Options struct {
	Path        string   // file or directory to include
	OutputPath  string   // where to write the .torrent
	Trackers    [][]string
	WebSeeds    []string
	Comment     string
	CreatedBy   string
	Source      string
	Private     bool
	PieceLength int64 // 0 = auto-pick based on total size
	MetaVersion int64 // 0 (v1) or 2 (v2). Hybrid is unsupported here.
}

// Build constructs the metainfo and writes it. Returns the resulting infohash.
func Build(o Options) (string, error) {
	if o.Path == "" {
		return "", fmt.Errorf("torrentmaker: empty source path")
	}
	if _, err := os.Stat(o.Path); err != nil {
		return "", err
	}
	info := metainfo.Info{
		PieceLength: o.PieceLength,
	}
	if o.PieceLength == 0 {
		info.PieceLength = autoPiece(totalSize(o.Path))
	}
	if o.Private {
		p := true
		info.Private = &p
	}
	if o.Source != "" {
		info.Source = o.Source
	}
	if o.MetaVersion == 2 {
		info.MetaVersion = 2
	}
	if err := info.BuildFromFilePath(o.Path); err != nil {
		return "", fmt.Errorf("hash pieces: %w", err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		return "", fmt.Errorf("encode info: %w", err)
	}
	mi := metainfo.MetaInfo{
		InfoBytes:    infoBytes,
		AnnounceList: o.Trackers,
		UrlList:      o.WebSeeds,
		Comment:      o.Comment,
		CreatedBy:    o.CreatedBy,
		CreationDate: time.Now().Unix(),
	}
	if len(o.Trackers) > 0 && len(o.Trackers[0]) > 0 {
		mi.Announce = o.Trackers[0][0]
	}
	out := o.OutputPath
	if out == "" {
		out = info.Name + ".torrent"
	}
	f, err := os.Create(out)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := mi.Write(f); err != nil {
		return "", err
	}
	return mi.HashInfoBytes().HexString(), nil
}

// totalSize returns the byte sum of a file or directory tree. Used to pick
// a sensible piece size if the caller didn't specify one.
func totalSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	if !fi.IsDir() {
		return fi.Size()
	}
	var sum int64
	_ = filepathWalk(path, func(p string, info os.FileInfo) {
		if info != nil && !info.IsDir() {
			sum += info.Size()
		}
	})
	return sum
}

// filepathWalk is a tiny wrapper to avoid importing path/filepath at package
// scope just for one helper.
func filepathWalk(root string, fn func(string, os.FileInfo)) error {
	return walkDir(root, fn)
}

// autoPiece picks a piece length close to ~1500 pieces, clamped between 16KiB
// and 16MiB and rounded up to the next power of two. This matches mktorrent's
// rule of thumb and keeps .torrent files reasonable.
func autoPiece(total int64) int64 {
	target := total / 1500
	if target < 16*1024 {
		return 16 * 1024
	}
	if target > 16*1024*1024 {
		return 16 * 1024 * 1024
	}
	p := int64(16 * 1024)
	for p < target {
		p <<= 1
	}
	return p
}
