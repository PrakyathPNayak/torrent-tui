package engine

import (
	"bytes"
	"fmt"

	"github.com/anacrolix/torrent/metainfo"

	tstorage "torrent-tui/internal/storage"
)

// persistRecord writes the user-facing torrent state to the state store.
// Called on add, on metadata receipt, on completion, and on remove.
func (e *Engine) persistRecord(tm *torrentMeta, magnet string) {
	if e.store == nil {
		return
	}
	t := tm.t
	r := &tstorage.Record{
		InfoHash:   t.InfoHash().HexString(),
		Name:       t.Name(),
		Magnet:     magnet,
		SavePath:   tm.savePath,
		Category:   tm.category,
		Tags:       append([]string(nil), tm.tags...),
		Sequential: tm.sequential,
		Paused:     tm.paused,
		Priority:   int(tm.priority),
		QueuePos:   tm.queuePos,
		AddedAt:    tm.addedAt,
		CompletedAt: tm.completedAt,
		RatioLimit: tm.ratioLimit,
		TimeLimit:  tm.timeLimit,
		DisplayName: tm.displayName,
	}
	if t.Info() != nil {
		var buf bytes.Buffer
		mi := t.Metainfo()
		if err := mi.Write(&buf); err == nil {
			r.Metainfo = buf.Bytes()
		}
	}
	_ = e.store.Save(r)
}

// LoadAll restores torrents from the state store. Run once at startup before
// Start(). Returns the number of torrents restored and the first non-fatal
// error (if any).
func (e *Engine) LoadAll() (int, error) {
	if e.store == nil {
		return 0, nil
	}
	records, err := e.store.All()
	if err != nil {
		return 0, err
	}
	var firstErr error
	count := 0
	for _, r := range records {
		opts := AddOptions{
			SavePath:    r.SavePath,
			Category:    r.Category,
			Tags:        r.Tags,
			StartPaused: r.Paused,
			Sequential:  r.Sequential,
		}
		var t *torrentMeta
		switch {
		case len(r.Metainfo) > 0:
			mi, err := metainfo.Load(bytes.NewReader(r.Metainfo))
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("metainfo decode %s: %w", r.InfoHash, err)
				}
				continue
			}
			tor, err := e.cl.AddTorrent(mi)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			t = e.attach(tor, opts, "")
		case r.Magnet != "":
			tor, err := e.cl.AddMagnet(r.Magnet)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			t = e.attach(tor, opts, r.Magnet)
		default:
			var ih metainfo.Hash
			if err := ih.FromHexString(r.InfoHash); err != nil {
				continue
			}
			tor, _ := e.cl.AddTorrentInfoHash(ih)
			t = e.attach(tor, opts, "")
		}
		if t != nil {
			t.addedAt = r.AddedAt
			t.completedAt = r.CompletedAt
			t.ratioLimit = r.RatioLimit
			t.timeLimit = r.TimeLimit
			t.displayName = r.DisplayName
			count++
		}
	}
	return count, firstErr
}