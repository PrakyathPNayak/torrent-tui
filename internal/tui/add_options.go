package tui

import (
	"torrent-tui/internal/config"
	"torrent-tui/internal/engine"
)

// defaultAddOptions builds AddOptions from the live config. Used by the
// add-prompt path; a future "rich add" modal will let the user customise.
func defaultAddOptions(cfg *config.Config) engine.AddOptions {
	return engine.AddOptions{
		SavePath: cfg.General.DownloadDir,
	}
}
