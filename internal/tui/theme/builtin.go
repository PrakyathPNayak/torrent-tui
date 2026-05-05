package theme

import "github.com/charmbracelet/lipgloss"

func Catppuccin() Theme {
	return Theme{
		Name:        "catppuccin",
		Bg:          lipgloss.Color("#1e1e2e"),
		Fg:          lipgloss.Color("#cdd6f4"),
		Subtle:      lipgloss.Color("#7f849c"),
		Accent:      lipgloss.Color("#cba6f7"),
		Warn:        lipgloss.Color("#f9e2af"),
		Err:         lipgloss.Color("#f38ba8"),
		Ok:          lipgloss.Color("#a6e3a1"),
		BorderFocus: lipgloss.Color("#cba6f7"),
		BorderIdle:  lipgloss.Color("#45475a"),
		StatusBg:    lipgloss.Color("#181825"),
		StatusFg:    lipgloss.Color("#cdd6f4"),
	}
}

func Nord() Theme {
	return Theme{
		Name:        "nord",
		Bg:          lipgloss.Color("#2e3440"),
		Fg:          lipgloss.Color("#eceff4"),
		Subtle:      lipgloss.Color("#7b8394"),
		Accent:      lipgloss.Color("#88c0d0"),
		Warn:        lipgloss.Color("#ebcb8b"),
		Err:         lipgloss.Color("#bf616a"),
		Ok:          lipgloss.Color("#a3be8c"),
		BorderFocus: lipgloss.Color("#88c0d0"),
		BorderIdle:  lipgloss.Color("#434c5e"),
		StatusBg:    lipgloss.Color("#3b4252"),
		StatusFg:    lipgloss.Color("#eceff4"),
	}
}

func Gruvbox() Theme {
	return Theme{
		Name:        "gruvbox",
		Bg:          lipgloss.Color("#282828"),
		Fg:          lipgloss.Color("#ebdbb2"),
		Subtle:      lipgloss.Color("#928374"),
		Accent:      lipgloss.Color("#fabd2f"),
		Warn:        lipgloss.Color("#fe8019"),
		Err:         lipgloss.Color("#fb4934"),
		Ok:          lipgloss.Color("#b8bb26"),
		BorderFocus: lipgloss.Color("#fabd2f"),
		BorderIdle:  lipgloss.Color("#504945"),
		StatusBg:    lipgloss.Color("#3c3836"),
		StatusFg:    lipgloss.Color("#ebdbb2"),
	}
}

func Solarized() Theme {
	return Theme{
		Name:        "solarized",
		Bg:          lipgloss.Color("#002b36"),
		Fg:          lipgloss.Color("#839496"),
		Subtle:      lipgloss.Color("#586e75"),
		Accent:      lipgloss.Color("#268bd2"),
		Warn:        lipgloss.Color("#b58900"),
		Err:         lipgloss.Color("#dc322f"),
		Ok:          lipgloss.Color("#859900"),
		BorderFocus: lipgloss.Color("#268bd2"),
		BorderIdle:  lipgloss.Color("#073642"),
		StatusBg:    lipgloss.Color("#073642"),
		StatusFg:    lipgloss.Color("#839496"),
	}
}
