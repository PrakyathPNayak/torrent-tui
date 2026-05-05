package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/lipgloss"
)

// promptKind tells handleSubmit how to interpret the input value.
type promptKind int

const (
	promptNone promptKind = iota
	promptAddMagnet
	promptAddFile
	promptAddHash
	promptRename
	promptSearch
	promptSetCategory
	promptSetTags
	promptMinSeeds
	promptSeedLimit
)

// prompt is a single-line modal text prompt. We keep it minimal — multi-field
// dialogs (rich add) will compose multiple prompts in sequence.
type prompt struct {
	kind   promptKind
	title  string
	hint   string
	input  textinput.Model
	target string // optional context (e.g. infohash being renamed)
}

func newPrompt(kind promptKind, title, placeholder string) prompt {
	ti := textinput.New()
	ti.Placeholder = placeholder
	ti.Focus()
	ti.CharLimit = 4096
	ti.Width = 80
	return prompt{kind: kind, title: title, input: ti}
}

func (m *Model) renderPrompt(base string) string {
	if m.prompt.kind == promptNone {
		return base
	}
	w := m.width * 3 / 4
	if w < 60 {
		w = m.width - 4
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(m.thm.BorderFocus).
		Padding(1, 2).Width(w)
	body := strings.Join([]string{
		lipgloss.NewStyle().Bold(true).Foreground(m.thm.Accent).Render(m.prompt.title),
		"",
		m.prompt.input.View(),
		"",
		lipgloss.NewStyle().Foreground(m.thm.Subtle).Render("enter to submit · esc to cancel"),
	}, "\n")
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box.Render(body))
}

func (m *Model) updatePrompt(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch k := msg.(type) {
	case tea.KeyMsg:
		switch k.String() {
		case "esc":
			m.prompt = prompt{}
			return m, nil
		case "enter":
			val := strings.TrimSpace(m.prompt.input.Value())
			kind := m.prompt.kind
			target := m.prompt.target
			m.prompt = prompt{}
			return m, m.handlePromptSubmit(kind, val, target)
		}
	}
	var cmd tea.Cmd
	m.prompt.input, cmd = m.prompt.input.Update(msg)
	return m, cmd
}

func (m *Model) handlePromptSubmit(kind promptKind, val, target string) tea.Cmd {
	if val == "" {
		return nil
	}
	cfg := m.cfg.Get()
	switch kind {
	case promptAddMagnet:
		_, err := m.eng.AddMagnet(val, defaultAddOptions(cfg))
		return statusCmd(addResult("magnet", err))
	case promptAddFile:
		_, err := m.eng.AddFile(val, defaultAddOptions(cfg))
		return statusCmd(addResult("file", err))
	case promptAddHash:
		_, err := m.eng.AddInfoHash(val, defaultAddOptions(cfg))
		return statusCmd(addResult("infohash", err))
	case promptRename:
		_ = target
		return statusCmd(statusMsg{text: "rename: not yet implemented", err: false})
	case promptSearch:
		return m.startSearch(val)
	case promptSetCategory:
		msg, err := m.applyToCursorOrSelected(func(h string) error {
			return m.eng.SetCategory(h, val)
		}, "category set on %d torrents")
		if err != nil {
			return statusCmd(statusMsg{text: "set category: " + err.Error(), err: true})
		}
		return statusCmd(statusMsg{text: msg, err: false})
	case promptSetTags:
		tags := []string{}
		for _, t := range strings.Split(val, ",") {
			t = strings.TrimSpace(t)
			if t != "" {
				tags = append(tags, t)
			}
		}
		msg, err := m.applyToCursorOrSelected(func(h string) error {
			return m.eng.SetTags(h, tags)
		}, "tags set on %d torrents")
		if err != nil {
			return statusCmd(statusMsg{text: "set tags: " + err.Error(), err: true})
		}
		return statusCmd(statusMsg{text: msg, err: false})
	case promptMinSeeds:
		n := 0
		for _, c := range val {
			if c < '0' || c > '9' {
				return statusCmd(statusMsg{text: "min-seeds: digits only", err: true})
			}
			n = n*10 + int(c-'0')
		}
		m.search.minSeeds = n
		return statusCmd(statusMsg{text: fmt.Sprintf("min seeders filter: %d", n), err: false})
	case promptSeedLimit:
		// Format: "<ratio>,<minutes>" — either may be empty/0 to clear that limit.
		parts := strings.SplitN(val, ",", 2)
		ratioS := strings.TrimSpace(parts[0])
		minsS := ""
		if len(parts) == 2 {
			minsS = strings.TrimSpace(parts[1])
		}
		var ratio float64
		var dur time.Duration
		if ratioS != "" {
			f, err := strconv.ParseFloat(ratioS, 64)
			if err != nil {
				return statusCmd(statusMsg{text: "ratio: " + err.Error(), err: true})
			}
			ratio = f
		}
		if minsS != "" {
			n, err := strconv.Atoi(minsS)
			if err != nil {
				return statusCmd(statusMsg{text: "minutes: " + err.Error(), err: true})
			}
			dur = time.Duration(n) * time.Minute
		}
		msg, err := m.applyToCursorOrSelected(func(h string) error {
			return m.eng.SetSeedLimits(h, ratio, dur)
		}, "seed limits set on %d torrents")
		if err != nil {
			return statusCmd(statusMsg{text: "seed limits: " + err.Error(), err: true})
		}
		return statusCmd(statusMsg{text: msg, err: false})
	}
	return nil
}

func addResult(kind string, err error) statusMsg {
	if err != nil {
		return statusMsg{text: "add " + kind + ": " + err.Error(), err: true}
	}
	return statusMsg{text: "added " + kind, err: false}
}

func statusCmd(s statusMsg) tea.Cmd { return func() tea.Msg { return s } }
