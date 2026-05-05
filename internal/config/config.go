package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the root user-facing configuration. Each substruct corresponds
// to a feature area in the spec. Defaults are filled in by Defaults().
type Config struct {
	General   General   `toml:"general"`
	Engine    Engine    `toml:"engine"`
	Network   Network   `toml:"network"`
	Storage   Storage   `toml:"storage"`
	Queue     Queue     `toml:"queue"`
	Speed     Speed     `toml:"speed"`
	UI        UI        `toml:"ui"`
	WebAPI    WebAPI    `toml:"web_api"`
	RSS       RSS       `toml:"rss"`
	Search    Search    `toml:"search"`
	Hooks     Hooks     `toml:"hooks"`
	Security  Security  `toml:"security"`
	Watch     Watch     `toml:"watch"`
	Tracker   Tracker   `toml:"tracker"`
	AutoCat   []AutoCatRule `toml:"auto_categorize"`
	Categories map[string]string `toml:"categories"` // name -> default save path
	Profile   string    `toml:"profile"` // active profile name (informational)
}

// AutoCatRule applies a category and tags to newly added torrents whose
// metadata matches the rule. Rules are evaluated top-to-bottom; the first
// match wins. An empty field is "any". NameRegex/TrackerRegex are RE2.
type AutoCatRule struct {
	Name         string   `toml:"name"`
	NameRegex    string   `toml:"name_regex"`
	TrackerRegex string   `toml:"tracker_regex"`
	Extension    string   `toml:"extension"`     // e.g. ".mkv"
	MinSizeMB    int64    `toml:"min_size_mb"`
	MaxSizeMB    int64    `toml:"max_size_mb"`
	Category     string   `toml:"category"`
	Tags         []string `toml:"tags"`
	SavePath     string   `toml:"save_path"`
}

// Tracker is the embedded announce-only HTTP tracker config.
type Tracker struct {
	Enabled         bool `toml:"enabled"`
	Bind            string `toml:"bind"`              // e.g. ":6969"
	IntervalSecs    int  `toml:"interval_secs"`       // default 1800
	MinIntervalSecs int  `toml:"min_interval_secs"`   // default 60
	MaxStalenessSecs int `toml:"max_staleness_secs"`  // default 2700
}

type General struct {
	DataDir       string `toml:"data_dir"`        // resume data, db
	DownloadDir   string `toml:"download_dir"`    // default save path
	IncompleteDir string `toml:"incomplete_dir"`  // optional, empty = same as download_dir
	TorrentArchiveDir string `toml:"torrent_archive_dir"`
	LogLevel      string `toml:"log_level"`       // trace,debug,info,warn,error
	LogFile       string `toml:"log_file"`        // empty = stderr
}

type Engine struct {
	EnableDHT     bool `toml:"enable_dht"`
	EnablePEX     bool `toml:"enable_pex"`
	EnableLSD     bool `toml:"enable_lsd"`
	EnableUTP     bool `toml:"enable_utp"`
	EnableTCP     bool `toml:"enable_tcp"`
	EnableIPv6    bool `toml:"enable_ipv6"`
	EnableUPnP    bool `toml:"enable_upnp"`
	EnableNATPMP  bool `toml:"enable_natpmp"`
	EnableWebSeeds bool `toml:"enable_web_seeds"`
	Encryption    string `toml:"encryption"` // prefer | require | allow
	UserAgent     string `toml:"user_agent"`
	PeerIDPrefix  string `toml:"peer_id_prefix"`
	DHTBootstrap  []string `toml:"dht_bootstrap"`
}

type Network struct {
	ListenPort        int      `toml:"listen_port"`         // 0 = random
	ListenInterfaces  []string `toml:"listen_interfaces"`   // bind addresses
	OutgoingPortLow   int      `toml:"outgoing_port_low"`
	OutgoingPortHigh  int      `toml:"outgoing_port_high"`
	GlobalConnections int      `toml:"global_connections"`
	PerTorrentConns   int      `toml:"per_torrent_connections"`
	UploadSlotsTotal  int      `toml:"upload_slots_total"`
	UploadSlotsPerT   int      `toml:"upload_slots_per_torrent"`
	Proxy             Proxy    `toml:"proxy"`
	IPFilter          string   `toml:"ip_filter"`           // path to .p2p/.dat
	AnonymousMode     bool     `toml:"anonymous_mode"`
	HTTPSValidate     bool     `toml:"https_validate"`
	KillSwitch        bool     `toml:"kill_switch"`
	KillSwitchIface   string   `toml:"kill_switch_interface"` // empty = first non-loopback
}

type Proxy struct {
	Type     string `toml:"type"` // none|socks4|socks4a|socks5|http
	Host     string `toml:"host"`
	Port     int    `toml:"port"`
	Username string `toml:"username"`
	Password string `toml:"password"`
	DNSOverProxy bool `toml:"dns_over_proxy"`
}

type Storage struct {
	Preallocate     bool   `toml:"preallocate"`
	IncompleteExt   string `toml:"incomplete_extension"`
	DiskCacheMiB    int    `toml:"disk_cache_mib"`
	DiskCacheExpiry int    `toml:"disk_cache_expiry_secs"`
	UseOSCache      bool   `toml:"use_os_cache"`
	AsyncIOThreads  int    `toml:"async_io_threads"`
	FilePoolSize    int    `toml:"file_pool_size"`
}

type Queue struct {
	MaxActiveDownloads int `toml:"max_active_downloads"`
	MaxActiveSeeds     int `toml:"max_active_seeds"`
	MaxActiveTotal     int `toml:"max_active_total"`
	SlowSpeedThreshold int `toml:"slow_speed_threshold_bytes"`
	SlowDuration       int `toml:"slow_duration_secs"`
	GlobalSeedRatio    float64 `toml:"global_seed_ratio"`
	GlobalSeedTimeMins int `toml:"global_seed_time_mins"`
	OnSeedLimit        string `toml:"on_seed_limit"` // pause|remove|remove_with_files
}

type Speed struct {
	GlobalDLBps int    `toml:"global_dl_bps"` // 0 = unlimited
	GlobalULBps int    `toml:"global_ul_bps"`
	AltDLBps    int    `toml:"alt_dl_bps"`
	AltULBps    int    `toml:"alt_ul_bps"`
	UseAlt      bool   `toml:"use_alt"`
	Schedule    []SpeedRule `toml:"schedule"`
}

type SpeedRule struct {
	Cron string `toml:"cron"` // 5-field cron
	Mode string `toml:"mode"` // normal|alt
}

type UI struct {
	Theme            string `toml:"theme"`
	Mouse            bool   `toml:"mouse"`
	RefreshMillis    int    `toml:"refresh_millis"`
	GraphWindowMins  int    `toml:"graph_window_mins"`
	ShowCountryFlags bool   `toml:"show_country_flags"`
	Vim              bool   `toml:"vim_keys"`
}

type WebAPI struct {
	Enabled  bool   `toml:"enabled"`
	Bind     string `toml:"bind"`
	Username string `toml:"username"`
	Password string `toml:"password"`
	APIKey   string `toml:"api_key"`
	HTTPS    bool   `toml:"https"`
	CertFile string `toml:"cert_file"`
	KeyFile  string `toml:"key_file"`
}

type RSS struct {
	Enabled     bool       `toml:"enabled"`
	RefreshMins int        `toml:"refresh_mins"`
	Feeds       []RSSFeed  `toml:"feeds"`
	Rules       []RSSRule  `toml:"rules"`
}

// RSSFeed is one URL polled on a schedule.
type RSSFeed struct {
	Name        string `toml:"name"`
	URL         string `toml:"url"`
	Enabled     bool   `toml:"enabled"`
	RefreshMins int    `toml:"refresh_mins"` // 0 = use global default
}

// RSSRule auto-downloads matching items.
type RSSRule struct {
	Name           string `toml:"name"`
	Feed           string `toml:"feed"`            // "" = all feeds
	Match          string `toml:"match"`           // substring (lowercase)
	MatchRegex     string `toml:"match_regex"`     // optional regex
	Reject         string `toml:"reject"`          // optional substring
	RejectRegex    string `toml:"reject_regex"`    // optional regex
	Category       string `toml:"category"`
	Tags           []string `toml:"tags"`
	SavePath       string `toml:"save_path"`
	SmartEpisode   bool   `toml:"smart_episode"`   // skip seen S/E
	MinIntervalSec int    `toml:"min_interval_sec"`
	Enabled        bool   `toml:"enabled"`
}

type Search struct {
	PluginsDir   string             `toml:"plugins_dir"`
	JackettURL   string             `toml:"jackett_url"`
	JackettKey   string             `toml:"jackett_key"`
	ProwlarrURL  string             `toml:"prowlarr_url"`
	ProwlarrKey  string             `toml:"prowlarr_key"`
	TimeoutSecs  int                `toml:"timeout_secs"`
	Torznab      []TorznabIndexer   `toml:"torznab"`
}

// TorznabIndexer is a single user-defined torznab endpoint.
type TorznabIndexer struct {
	Name    string `toml:"name"`
	URL     string `toml:"url"`
	APIKey  string `toml:"api_key"`
	Enabled bool   `toml:"enabled"`
}

type Hooks struct {
	OnAdded     string `toml:"on_added"`
	OnFinished  string `toml:"on_finished"`
	OnError     string `toml:"on_error"`
	OnRemoved   string `toml:"on_removed"`
	OnHashCheck string `toml:"on_hash_check"`
	OnTrackerError string `toml:"on_tracker_error"`
	OnRSSMatch  string `toml:"on_rss_match"`
	NotifySend  bool   `toml:"notify_send"`
	Email       Email  `toml:"email"`
}

type Email struct {
	Enabled bool   `toml:"enabled"`
	Host    string `toml:"host"`
	Port    int    `toml:"port"`
	Username string `toml:"username"`
	Password string `toml:"password"`
	From    string `toml:"from"`
	To      string `toml:"to"`
	TLS     string `toml:"tls"` // none|tls|starttls
}

type Security struct {
	UILockHash string `toml:"ui_lock_hash"`
	NoTelemetry bool  `toml:"no_telemetry"`
}

type Watch struct {
	Folders map[string]string `toml:"folders"` // watchpath -> save_path
	IntervalSecs int          `toml:"interval_secs"`
}

// Defaults returns a fully-populated Config with sensible defaults.
// Code must call Defaults() and then overlay the user file on top.
func Defaults() *Config {
	home, _ := os.UserHomeDir()
	dataDir := filepath.Join(home, ".local", "share", "torrent-tui")
	dlDir := filepath.Join(home, "Downloads")
	return &Config{
		General: General{
			DataDir:           dataDir,
			DownloadDir:       dlDir,
			IncompleteDir:     "",
			TorrentArchiveDir: filepath.Join(dataDir, "torrents"),
			LogLevel:          "info",
		},
		Engine: Engine{
			EnableDHT: true, EnablePEX: true, EnableLSD: true,
			EnableUTP: true, EnableTCP: true, EnableIPv6: true,
			EnableUPnP: true, EnableNATPMP: true, EnableWebSeeds: true,
			Encryption: "prefer",
			UserAgent:  "torrent-tui/0.1",
			PeerIDPrefix: "-TT0001-",
			DHTBootstrap: []string{
				"router.bittorrent.com:6881",
				"router.utorrent.com:6881",
				"dht.transmissionbt.com:6881",
				"dht.aelitis.com:6881",
			},
		},
		Network: Network{
			ListenPort: 0,
			GlobalConnections: 500,
			PerTorrentConns:   80,
			UploadSlotsTotal:  20,
			UploadSlotsPerT:   4,
			HTTPSValidate:     true,
			Proxy: Proxy{Type: "none"},
		},
		Storage: Storage{
			Preallocate:     false,
			IncompleteExt:   ".!part",
			DiskCacheMiB:    64,
			DiskCacheExpiry: 60,
			UseOSCache:      true,
			AsyncIOThreads:  4,
			FilePoolSize:    256,
		},
		Queue: Queue{
			MaxActiveDownloads: 5,
			MaxActiveSeeds:     5,
			MaxActiveTotal:     10,
			SlowSpeedThreshold: 1024,
			SlowDuration:       300,
			OnSeedLimit:        "pause",
		},
		Speed: Speed{},
		UI: UI{
			Theme:            "dark",
			Mouse:            false,
			RefreshMillis:    500,
			GraphWindowMins:  10,
			ShowCountryFlags: true,
			Vim:              true,
		},
		WebAPI: WebAPI{Enabled: false, Bind: "127.0.0.1:8080"},
		RSS:    RSS{Enabled: true, RefreshMins: 30},
		Search: Search{
			PluginsDir:  filepath.Join(dataDir, "plugins"),
			TimeoutSecs: 30,
		},
		Hooks:    Hooks{NotifySend: true},
		Security: Security{NoTelemetry: true},
		Watch:    Watch{IntervalSecs: 30, Folders: map[string]string{}},
	}
}

// DefaultPath returns the canonical config path: $XDG_CONFIG_HOME/torrent-tui/config.toml
func DefaultPath() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "torrent-tui", "config.toml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "torrent-tui", "config.toml")
}

// Load reads a TOML config file. Missing file -> defaults written to disk.
// Missing fields in the file fall back to Defaults() values (toml.DecodeFile
// only sets present keys, and we start from a Defaults() base).
func Load(path string) (*Config, error) {
	cfg := Defaults()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir config: %w", err)
		}
		if err := Save(path, cfg); err != nil {
			return nil, fmt.Errorf("save default config: %w", err)
		}
		return cfg, nil
	}
	if _, err := toml.DecodeFile(path, cfg); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Save writes the config back to disk atomically (write+rename).
func Save(path string, cfg *Config) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	enc := toml.NewEncoder(f)
	if err := enc.Encode(cfg); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// Validate enforces invariants that, if broken, would corrupt the engine.
func (c *Config) Validate() error {
	if c.General.DownloadDir == "" {
		return errors.New("general.download_dir is required")
	}
	if c.Engine.Encryption != "prefer" && c.Engine.Encryption != "require" && c.Engine.Encryption != "allow" {
		return fmt.Errorf("invalid encryption mode %q", c.Engine.Encryption)
	}
	if c.Network.ListenPort < 0 || c.Network.ListenPort > 65535 {
		return fmt.Errorf("invalid listen_port %d", c.Network.ListenPort)
	}
	if c.UI.RefreshMillis < 50 {
		c.UI.RefreshMillis = 50
	}
	return nil
}

// Manager wraps a Config behind a RWMutex for safe hot-reload.
// Engine and TUI consumers obtain the current snapshot via Get().
type Manager struct {
	mu    sync.RWMutex
	cfg   *Config
	path  string
	stamp time.Time
	subs  []chan struct{}
}

func NewManager(path string, cfg *Config) *Manager {
	return &Manager{cfg: cfg, path: path, stamp: time.Now()}
}

func (m *Manager) Get() *Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

func (m *Manager) Path() string { return m.path }

// Replace swaps in a new config and notifies subscribers. Used by hot-reload.
func (m *Manager) Replace(c *Config) {
	m.mu.Lock()
	m.cfg = c
	m.stamp = time.Now()
	subs := append([]chan struct{}(nil), m.subs...)
	m.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Subscribe returns a channel that fires once per Replace().
func (m *Manager) Subscribe() <-chan struct{} {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	m.subs = append(m.subs, ch)
	m.mu.Unlock()
	return ch
}
