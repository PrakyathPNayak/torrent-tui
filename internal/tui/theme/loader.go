package theme

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/charmbracelet/lipgloss"
)

// fileTheme is the on-disk shape; keys are hex strings parsed into Color.
type fileTheme struct {
	Name        string `toml:"name"`
	Bg          string `toml:"bg"`
	Fg          string `toml:"fg"`
	Subtle      string `toml:"subtle"`
	Accent      string `toml:"accent"`
	Warn        string `toml:"warn"`
	Err         string `toml:"err"`
	Ok          string `toml:"ok"`
	BorderFocus string `toml:"border_focus"`
	BorderIdle  string `toml:"border_idle"`
	StatusBg    string `toml:"status_bg"`
	StatusFg    string `toml:"status_fg"`
}

// LoadDir reads every *.toml in dir as a theme. Returns name->Theme.
func LoadDir(dir string) map[string]Theme {
	out := map[string]Theme{}
	if dir == "" {
		return out
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".toml") {
			continue
		}
		var ft fileTheme
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		if err := toml.Unmarshal(data, &ft); err != nil {
			continue
		}
		t := ft.toTheme()
		if t.Name == "" {
			t.Name = strings.TrimSuffix(e.Name(), ".toml")
		}
		out[t.Name] = t
	}
	return out
}

func (f fileTheme) toTheme() Theme {
	return Theme{
		Name:        f.Name,
		Bg:          lipgloss.Color(f.Bg),
		Fg:          lipgloss.Color(f.Fg),
		Subtle:      lipgloss.Color(f.Subtle),
		Accent:      lipgloss.Color(f.Accent),
		Warn:        lipgloss.Color(f.Warn),
		Err:         lipgloss.Color(f.Err),
		Ok:          lipgloss.Color(f.Ok),
		BorderFocus: lipgloss.Color(f.BorderFocus),
		BorderIdle:  lipgloss.Color(f.BorderIdle),
		StatusBg:    lipgloss.Color(f.StatusBg),
		StatusFg:    lipgloss.Color(f.StatusFg),
	}
}

// Names returns all known theme names: built-ins plus any loaded from dir.
func Names(extra map[string]Theme) []string {
	base := []string{"dark", "light", "dracula", "catppuccin", "nord", "gruvbox", "solarized"}
	for k := range extra {
		base = append(base, k)
	}
	return base
}
