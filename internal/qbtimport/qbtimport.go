// Package qbtimport reads a qBittorrent.ini config file and translates the
// subset of settings that map onto torrent-tui's own config into a Config
// patch. INI keys use literal backslashes (e.g. Session\Port=...) which we
// preserve verbatim during parsing.
package qbtimport

import (
	"bufio"
	"errors"
	"os"
	"strconv"
	"strings"

	"torrent-tui/internal/config"
)

// Import reads iniPath and returns a Config populated from recognized keys.
// Unrecognized keys are reported in the warnings slice for transparency.
func Import(iniPath string) (*config.Config, []string, error) {
	f, err := os.Open(iniPath)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	cfg := config.Defaults()
	warnings := []string{}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	var section string
	hadSection := false
	for sc.Scan() {
		raw := strings.TrimSpace(sc.Text())
		if raw == "" || strings.HasPrefix(raw, ";") || strings.HasPrefix(raw, "#") {
			continue
		}
		if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
			section = raw[1 : len(raw)-1]
			hadSection = true
			continue
		}
		eq := strings.Index(raw, "=")
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(raw[:eq])
		val := strings.TrimSpace(raw[eq+1:])
		val = strings.Trim(val, "\"")

		full := section + "/" + key
		if !applyKey(cfg, full, val) {
			warnings = append(warnings, full)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, warnings, err
	}
	if !hadSection {
		return nil, nil, errors.New("not a qBittorrent.ini")
	}
	return cfg, warnings, nil
}

// applyKey maps one qBittorrent ini key to a torrent-tui config field. KiB/s
// units in qBittorrent are converted to bytes-per-second for our config.
func applyKey(cfg *config.Config, key, val string) bool {
	switch key {
	case `BitTorrent/Session\DefaultSavePath`,
		`Preferences/Downloads\SavePath`:
		cfg.General.DownloadDir = val
		return true
	case `Preferences/Downloads\TempPath`,
		`BitTorrent/Session\TempPath`:
		cfg.General.IncompleteDir = val
		return true
	case `Preferences/Downloads\TempPathEnabled`,
		`BitTorrent/Session\TempPathEnabled`:
		return true

	case `BitTorrent/Session\Port`,
		`Preferences/Connection\PortRangeMin`:
		if n, err := strconv.Atoi(val); err == nil {
			cfg.Network.ListenPort = n
		}
		return true

	case `Preferences/Downloads\GlobalDLSpeedLimit`,
		`BitTorrent/Session\GlobalDLSpeedLimit`:
		if n, err := strconv.Atoi(val); err == nil {
			cfg.Speed.GlobalDLBps = n * 1024
		}
		return true
	case `Preferences/Downloads\GlobalUPSpeedLimit`,
		`BitTorrent/Session\GlobalUPSpeedLimit`:
		if n, err := strconv.Atoi(val); err == nil {
			cfg.Speed.GlobalULBps = n * 1024
		}
		return true
	case `BitTorrent/Session\AlternativeGlobalDLSpeedLimit`:
		if n, err := strconv.Atoi(val); err == nil {
			cfg.Speed.AltDLBps = n * 1024
		}
		return true
	case `BitTorrent/Session\AlternativeGlobalUPSpeedLimit`:
		if n, err := strconv.Atoi(val); err == nil {
			cfg.Speed.AltULBps = n * 1024
		}
		return true
	case `BitTorrent/Session\UseAlternativeGlobalSpeedLimit`:
		cfg.Speed.UseAlt = parseBool(val)
		return true

	case `BitTorrent/Session\MaxActiveDownloads`:
		if n, err := strconv.Atoi(val); err == nil {
			cfg.Queue.MaxActiveDownloads = n
		}
		return true
	case `BitTorrent/Session\MaxActiveUploads`:
		if n, err := strconv.Atoi(val); err == nil {
			cfg.Queue.MaxActiveSeeds = n
		}
		return true
	case `BitTorrent/Session\MaxActiveTorrents`:
		if n, err := strconv.Atoi(val); err == nil {
			cfg.Queue.MaxActiveTotal = n
		}
		return true

	case `BitTorrent/Session\DHTEnabled`:
		cfg.Engine.EnableDHT = parseBool(val)
		return true
	case `BitTorrent/Session\PeXEnabled`:
		cfg.Engine.EnablePEX = parseBool(val)
		return true
	case `BitTorrent/Session\LSDEnabled`:
		cfg.Engine.EnableLSD = parseBool(val)
		return true
	case `BitTorrent/Session\uTPEnabled`:
		cfg.Engine.EnableUTP = parseBool(val)
		return true

	case `Preferences/WebUI\Enabled`:
		cfg.WebAPI.Enabled = parseBool(val)
		return true
	case `Preferences/WebUI\Port`:
		if n, err := strconv.Atoi(val); err == nil {
			_ = n
			// our WebAPI uses Bind "host:port"; preserve port.
			host, _, _ := splitHostPort(cfg.WebAPI.Bind)
			cfg.WebAPI.Bind = host + ":" + strconv.Itoa(n)
		}
		return true
	case `Preferences/WebUI\Username`:
		cfg.WebAPI.Username = val
		return true
	}
	return false
}

func splitHostPort(s string) (host, port string, ok bool) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

func parseBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes", "on":
		return true
	}
	return false
}
