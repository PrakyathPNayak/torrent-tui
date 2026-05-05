package tui

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"torrent-tui/internal/tui/action"
	"torrent-tui/internal/tui/theme"
)

// registerActions populates the global action registry. Each Run callback is
// captured against m so subsequent state mutations stay in this model.
func (m *Model) registerActions() {
	r := m.reg

	r.Register(action.Action{
		ID: "ui.quit", Title: "Quit", Help: "Exit torrent-tui",
		Contexts: []action.Context{action.CtxGlobal}, Keys: []string{"q", "ctrl+c"},
		Run: func() (string, error) {
			go func() {
				// graceful path: the program has no direct hook here, so we
				// signal via a dedicated quit channel set by Run().
				if m.quitFn != nil {
					m.quitFn()
				}
			}()
			return "", nil
		},
	})

	r.Register(action.Action{
		ID: "ui.help", Title: "Toggle help overlay",
		Contexts: []action.Context{action.CtxGlobal}, Keys: []string{"?"},
		Run: func() (string, error) { m.showHelp = !m.showHelp; return "", nil },
	})

	r.Register(action.Action{
		ID: "ui.palette", Title: "Open command palette",
		Contexts: []action.Context{action.CtxGlobal}, Keys: []string{":"},
		Run: func() (string, error) {
			m.showPalette = true
			m.paletteInput = ""
			m.paletteIdx = 0
			m.paletteRes = m.reg.Search("")
			return "", nil
		},
	})

	for i := 0; i < int(tabCount); i++ {
		i := i
		r.Register(action.Action{
			ID:       action.ID(fmt.Sprintf("ui.tab.%d", i+1)),
			Title:    fmt.Sprintf("Switch to %s tab", Tab(i).String()),
			Contexts: []action.Context{action.CtxGlobal},
			Keys:     []string{fmt.Sprintf("%d", i+1)},
			Run:      func() (string, error) { m.tab = Tab(i); return "", nil },
		})
	}

	// Movement (transfer list).
	r.Register(action.Action{
		ID: "transfer.cursor.down", Title: "Move cursor down",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"j", "down"},
		Run: func() (string, error) {
			if m.cursor < len(m.filteredSnapshots())-1 {
				m.cursor++
			}
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "transfer.cursor.up", Title: "Move cursor up",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"k", "up"},
		Run: func() (string, error) {
			if m.cursor > 0 {
				m.cursor--
			}
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "transfer.cursor.bottom", Title: "Jump to bottom",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"G"},
		Run: func() (string, error) {
			n := len(m.filteredSnapshots())
			if n > 0 {
				m.cursor = n - 1
			}
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "transfer.toggle.select", Title: "Toggle selection",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{" "},
		Run: func() (string, error) {
			list := m.filteredSnapshots()
			if m.cursor >= 0 && m.cursor < len(list) {
				h := list[m.cursor].InfoHash
				m.selected[h] = !m.selected[h]
				if !m.selected[h] {
					delete(m.selected, h)
				}
			}
			return "", nil
		},
	})

	// Pause / resume / remove are wired against the engine.
	r.Register(action.Action{
		ID: "transfer.pause", Title: "Pause torrent",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"p"},
		Run: func() (string, error) { return m.applyToCursorOrSelected(m.eng.Pause, "paused %d") },
	})
	r.Register(action.Action{
		ID: "transfer.resume", Title: "Resume torrent",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"r"},
		Run: func() (string, error) { return m.applyToCursorOrSelected(m.eng.Resume, "resumed %d") },
	})
	r.Register(action.Action{
		ID: "transfer.recheck", Title: "Force re-check",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"R"},
		Run: func() (string, error) { return m.applyToCursorOrSelected(m.eng.Recheck, "rechecking %d") },
	})
	r.Register(action.Action{
		ID: "transfer.reannounce", Title: "Force re-announce",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"A"},
		Run: func() (string, error) { return m.applyToCursorOrSelected(m.eng.Reannounce, "reannounced %d") },
	})
	r.Register(action.Action{
		ID: "transfer.remove", Title: "Remove torrent (keep files)",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"x"},
		Run: func() (string, error) {
			fn := func(h string) error { return m.eng.Remove(h, false) }
			return m.applyToCursorOrSelected(fn, "removed %d")
		},
	})
	r.Register(action.Action{
		ID: "transfer.remove.with_files", Title: "Remove torrent and delete files",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"X"},
		Run: func() (string, error) {
			fn := func(h string) error { return m.eng.Remove(h, true) }
			return m.applyToCursorOrSelected(fn, "removed (with files) %d")
		},
	})

	// Add dialogs.
	r.Register(action.Action{
		ID: "transfer.add.magnet", Title: "Add magnet URI",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"a"},
		Run: func() (string, error) {
			m.prompt = newPrompt(promptAddMagnet, "Add magnet URI", "magnet:?xt=urn:btih:...")
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "transfer.add.file", Title: "Add .torrent file by path",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"A"},
		Run: func() (string, error) {
			m.prompt = newPrompt(promptAddFile, "Add .torrent file", "/path/to/file.torrent")
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "transfer.detail.toggle", Title: "Toggle detail pane",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"enter", "v"},
		Run: func() (string, error) { m.showDetail = !m.showDetail; return "", nil },
	})
	r.Register(action.Action{
		ID: "transfer.detail.next", Title: "Next detail tab",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"]"},
		Run: func() (string, error) {
			if m.showDetail {
				m.detailTab = (m.detailTab + 1) % detailTabCount
			}
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "transfer.detail.prev", Title: "Previous detail tab",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"["},
		Run: func() (string, error) {
			if m.showDetail {
				m.detailTab = (m.detailTab + detailTabCount - 1) % detailTabCount
			}
			return "", nil
		},
	})

	// File priority editor — only meaningful while the Files detail tab is up.
	prio := func(name string) func() (string, error) {
		return func() (string, error) {
			if !m.showDetail || m.detailTab != detailFiles {
				return "", nil
			}
			list := m.filteredSnapshots()
			if m.cursor < 0 || m.cursor >= len(list) {
				return "", nil
			}
			s := &list[m.cursor]
			files, err := m.eng.Files(s.InfoHash)
			if err != nil || m.fileCursor >= len(files) {
				return "", err
			}
			if err := m.eng.SetFilePriority(s.InfoHash, files[m.fileCursor].Index, name); err != nil {
				return "", err
			}
			return "priority: " + name, nil
		}
	}
	for _, p := range []struct {
		key, name string
	}{{"0", "none"}, {"1", "normal"}, {"2", "high"}, {"3", "now"}} {
		p := p
		r.Register(action.Action{
			ID:       action.ID("file.prio." + p.name),
			Title:    "Set file priority: " + p.name,
			Contexts: []action.Context{action.CtxTransfer},
			Keys:     []string{p.key},
			Run:      prio(p.name),
		})
	}
	r.Register(action.Action{
		ID: "file.cursor.down", Title: "Files: cursor down",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"J"},
		Run: func() (string, error) {
			if m.showDetail && m.detailTab == detailFiles {
				m.fileCursor++
			}
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "file.cursor.up", Title: "Files: cursor up",
		Contexts: []action.Context{action.CtxTransfer}, Keys: []string{"K"},
		Run: func() (string, error) {
			if m.showDetail && m.detailTab == detailFiles {
				if m.fileCursor > 0 {
					m.fileCursor--
				}
			}
			return "", nil
		},
	})
}

// SetQuitFunc wires the bubbletea quit signal back into the model so the
// "ui.quit" action can fire it. Called once from Run().
func (m *Model) SetQuitFunc(fn func()) { m.quitFn = fn }

// applyToCursorOrSelected runs fn against either the multi-select set or the
// torrent under the cursor.
func (m *Model) applyToCursorOrSelected(fn func(string) error, fmtMsg string) (string, error) {
	hashes := []string{}
	for h, sel := range m.selected {
		if sel {
			hashes = append(hashes, h)
		}
	}
	if len(hashes) == 0 {
		list := m.filteredSnapshots()
		if m.cursor >= 0 && m.cursor < len(list) {
			hashes = []string{list[m.cursor].InfoHash}
		}
	}
	if len(hashes) == 0 {
		return "", nil
	}
	ok := 0
	var firstErr error
	for _, h := range hashes {
		if err := fn(h); err == nil {
			ok++
		} else if firstErr == nil {
			firstErr = err
		}
	}
	for h := range m.selected {
		delete(m.selected, h)
	}
	if firstErr != nil && ok == 0 {
		return "", firstErr
	}
	return fmt.Sprintf(fmtMsg, ok), nil
}

// Run starts the TUI program. It blocks until the user quits or ctx cancels.
func Run(m *Model) error {
	prog := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	m.SetQuitFunc(func() { prog.Quit() })
	_, err := prog.Run()
	return err
}

// registerAltSpeedAction wires the alt-speed toggle hotkey. Bound at NewModel.
func (m *Model) registerAltSpeedAction() {
	m.reg.Register(action.Action{
		ID: "speed.alt.toggle", Title: "Toggle alt speed limits",
		Contexts: []action.Context{action.CtxGlobal}, Keys: []string{"S"},
		Run: func() (string, error) {
			cur := m.cfg.Get().Speed.UseAlt
			m.eng.SetAltSpeed(!cur)
			if !cur {
				return "alt speed: ON", nil
			}
			return "alt speed: OFF", nil
		},
	})
	for _, name := range []string{"dark", "light", "dracula", "catppuccin", "nord", "gruvbox", "solarized"} {
		n := name
		m.reg.Register(action.Action{
			ID: action.ID("ui.theme." + n), Title: "Theme: " + n,
			Help:     "Switch UI theme to " + n + " and persist to config.",
			Contexts: []action.Context{action.CtxGlobal},
			Run: func() (string, error) {
				cur := m.cfg.Get()
				next := *cur
				next.UI = cur.UI
				next.UI.Theme = n
				m.cfg.Replace(&next)
				m.thm = theme.ByName(n)
				return "theme: " + n, nil
			},
		})
	}
	m.reg.Register(action.Action{
		ID: "search.filter.minseeds", Title: "Search: set min seeders",
		Help:     "Hide search results below this seeder count.",
		Contexts: []action.Context{action.CtxGlobal},
		Run: func() (string, error) {
			m.prompt = newPrompt(promptMinSeeds, "Min seeders filter (0 = off)", "5")
			return "", nil
		},
	})
	m.reg.Register(action.Action{
		ID: "net.ipv6.toggle", Title: "Toggle IPv6 (restart to apply)",
		Help:     "Flips network.engine.enable_ipv6 in the config.",
		Contexts: []action.Context{action.CtxGlobal},
		Run: func() (string, error) {
			cur := m.cfg.Get()
			next := *cur
			next.Engine = cur.Engine
			next.Engine.EnableIPv6 = !cur.Engine.EnableIPv6
			m.cfg.Replace(&next)
			if next.Engine.EnableIPv6 {
				return "ipv6: ON (restart to apply)", nil
			}
			return "ipv6: OFF (restart to apply)", nil
		},
	})
	m.reg.Register(action.Action{
		ID: "stats.export.csv", Title: "Export speed history (CSV)",
		Help:     "Writes global speed history to ~/.cache/torrent-tui/speed-history-*.csv",
		Contexts: []action.Context{action.CtxGlobal},
		Run: func() (string, error) {
			path, err := exportSpeedHistoryCSV(m.eng.GlobalHistory())
			if err != nil {
				return "", err
			}
			return "exported: " + path, nil
		},
	})
	m.reg.Register(action.Action{
		ID: "torrent.category.set", Title: "Set category (cursor/selected)",
		Help:     "Prompts for a category and applies to the current cursor row or all selected torrents.",
		Contexts: []action.Context{action.CtxGlobal},
		Run: func() (string, error) {
			m.prompt = newPrompt(promptSetCategory, "Set category", "movies/hd")
			return "", nil
		},
	})
	m.reg.Register(action.Action{
		ID: "torrent.tags.set", Title: "Set tags (cursor/selected)",
		Help:     "Comma-separated tags; replaces existing tag set.",
		Contexts: []action.Context{action.CtxGlobal},
		Run: func() (string, error) {
			m.prompt = newPrompt(promptSetTags, "Set tags (comma separated)", "1080p,bluray,x265")
			return "", nil
		},
	})
	m.reg.Register(action.Action{
		ID: "torrent.seedlimits.set", Title: "Set seed limits (ratio,minutes)",
		Help:     "Per-torrent seed ratio and seed-time-minutes overrides; comma-separated, blank/0 to clear.",
		Contexts: []action.Context{action.CtxGlobal},
		Run: func() (string, error) {
			m.prompt = newPrompt(promptSeedLimit, "Seed limits ratio,minutes", "2.0,1440")
			return "", nil
		},
	})
	m.reg.Register(action.Action{
		ID: "net.anonymous.toggle", Title: "Toggle anonymous mode",
		Help:     "Blanks user-agent and randomizes peer ID prefix; takes effect after restart.",
		Contexts: []action.Context{action.CtxGlobal},
		Run: func() (string, error) {
			cur := m.cfg.Get()
			next := *cur
			next.Network = cur.Network
			next.Network.AnonymousMode = !cur.Network.AnonymousMode
			m.cfg.Replace(&next)
			if next.Network.AnonymousMode {
				return "anonymous mode: ON (restart to apply)", nil
			}
			return "anonymous mode: OFF (restart to apply)", nil
		},
	})
}
