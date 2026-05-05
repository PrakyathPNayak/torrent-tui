package tui

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"torrent-tui/internal/engine"
)

// exportSpeedHistoryCSV writes a 3-column (timestamp, dl_bps, ul_bps) CSV to
// the user's cache dir; returns the resulting path. Used by the stats palette
// action so users can chart historical bandwidth in a spreadsheet.
func exportSpeedHistoryCSV(hist []engine.HistorySample) (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "torrent-tui")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("speed-history-%s.csv", time.Now().Format("20060102-150405"))
	path := filepath.Join(dir, name)
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	if err := w.Write([]string{"timestamp_rfc3339", "dl_bps", "ul_bps"}); err != nil {
		return "", err
	}
	for _, h := range hist {
		_ = w.Write([]string{
			h.At.UTC().Format(time.RFC3339),
			strconv.FormatInt(h.DL, 10),
			strconv.FormatInt(h.UL, 10),
		})
	}
	return path, nil
}
