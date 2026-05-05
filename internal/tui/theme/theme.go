// Package theme defines color palettes for the TUI.
package theme

import "github.com/charmbracelet/lipgloss"

type Theme struct {
	Name        string
	Bg          lipgloss.Color
	Fg          lipgloss.Color
	Subtle      lipgloss.Color
	Accent      lipgloss.Color
	Warn        lipgloss.Color
	Err         lipgloss.Color
	Ok          lipgloss.Color
	BorderFocus lipgloss.Color
	BorderIdle  lipgloss.Color
	StatusBg    lipgloss.Color
	StatusFg    lipgloss.Color
}

func Dark() Theme {
	return Theme{
		Name:        "dark",
		Bg:          lipgloss.Color("#0b0d12"),
		Fg:          lipgloss.Color("#dcdde0"),
		Subtle:      lipgloss.Color("#7c8088"),
		Accent:      lipgloss.Color("#5fafff"),
		Warn:        lipgloss.Color("#d7af5f"),
		Err:         lipgloss.Color("#ff5f5f"),
		Ok:          lipgloss.Color("#5fd75f"),
		BorderFocus: lipgloss.Color("#5fafff"),
		BorderIdle:  lipgloss.Color("#3a3f4b"),
		StatusBg:    lipgloss.Color("#1a1d24"),
		StatusFg:    lipgloss.Color("#dcdde0"),
	}
}

func Light() Theme {
	return Theme{
		Name:        "light",
		Bg:          lipgloss.Color("#fafafa"),
		Fg:          lipgloss.Color("#222222"),
		Subtle:      lipgloss.Color("#777777"),
		Accent:      lipgloss.Color("#005fff"),
		Warn:        lipgloss.Color("#aa7700"),
		Err:         lipgloss.Color("#cc0000"),
		Ok:          lipgloss.Color("#007733"),
		BorderFocus: lipgloss.Color("#005fff"),
		BorderIdle:  lipgloss.Color("#cccccc"),
		StatusBg:    lipgloss.Color("#e8e8e8"),
		StatusFg:    lipgloss.Color("#222222"),
	}
}

func Dracula() Theme {
	return Theme{
		Name:        "dracula",
		Bg:          lipgloss.Color("#282a36"),
		Fg:          lipgloss.Color("#f8f8f2"),
		Subtle:      lipgloss.Color("#6272a4"),
		Accent:      lipgloss.Color("#bd93f9"),
		Warn:        lipgloss.Color("#f1fa8c"),
		Err:         lipgloss.Color("#ff5555"),
		Ok:          lipgloss.Color("#50fa7b"),
		BorderFocus: lipgloss.Color("#bd93f9"),
		BorderIdle:  lipgloss.Color("#44475a"),
		StatusBg:    lipgloss.Color("#1e1f29"),
		StatusFg:    lipgloss.Color("#f8f8f2"),
	}
}

func ByName(name string) Theme {
	switch name {
	case "light":
		return Light()
	case "dracula":
		return Dracula()
	case "catppuccin":
		return Catppuccin()
	case "nord":
		return Nord()
	case "gruvbox":
		return Gruvbox()
	case "solarized":
		return Solarized()
	default:
		return Dark()
	}
}
