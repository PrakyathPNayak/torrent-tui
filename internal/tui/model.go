package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"torrent-tui/internal/config"
	"torrent-tui/internal/engine"
	"torrent-tui/internal/rss"
	"torrent-tui/internal/search"
	"torrent-tui/internal/stats"
	"torrent-tui/internal/tui/action"
	"torrent-tui/internal/tui/theme"
)

// Tab identifies a top-level section.
type Tab int

const (
	TabTransfers Tab = iota
	TabSearch
	TabRSS
	TabStats
	TabLog
	tabCount
)

func (t Tab) String() string {
	return []string{"Transfers", "Search", "RSS", "Stats", "Log"}[t]
}

// SidebarFilter is a left-pane filter selection.
type SidebarFilter struct {
	Kind  string // status|category|tag|tracker|all
	Value string
}

// tickMsg fires on the refresh interval to re-pull engine snapshots.
type tickMsg time.Time

// statusMsg shows a transient string in the status bar.
type statusMsg struct {
	text string
	err  bool
}

// Model is the bubbletea Model for the entire TUI.
type Model struct {
	cfg       *config.Manager
	eng       *engine.Engine
	reg       *action.Registry
	thm       theme.Theme

	width  int
	height int

	tab       Tab
	sidebar   SidebarFilter
	snapshots []engine.Snapshot
	selected  map[string]bool // infohash -> selected
	cursor    int             // index into filtered list
	listOff   int             // viewport offset

	statusText string
	statusErr  bool
	statusUntil time.Time

	showHelp     bool
	showPalette  bool
	paletteInput string
	paletteIdx   int
	paletteRes   []*action.Action

	pendingChord string // for "g g", "g t" multi-key chords
	chordExpires time.Time

	prompt prompt
	quitFn func()

	showDetail bool
	detailTab  detailTab
	fileCursor int

	search     searchState
	searchPump chan tea.Msg
	rss        *rss.Service
	stats      *stats.Tracker
}

// SetStats attaches the stats tracker for status-bar and Stats tab rendering.
func (m *Model) SetStats(s *stats.Tracker) { m.stats = s }

// NewModel builds the TUI model and registers default actions.
func NewModel(cfgMgr *config.Manager, eng *engine.Engine) *Model {
	thm := theme.ByName(cfgMgr.Get().UI.Theme)
	m := &Model{
		cfg:        cfgMgr,
		eng:        eng,
		reg:        action.NewRegistry(),
		thm:        thm,
		selected:   map[string]bool{},
		searchPump: make(chan tea.Msg, 256),
	}
	m.search.engine = newSearchEngine(cfgMgr.Get())
	m.registerActions()
	m.registerSearchActions()
	m.registerAltSpeedAction()
	return m
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.tick(), m.pumpSearchResults(), tea.SetWindowTitle("torrent-tui"))
}

// tick schedules a refresh based on the configured interval.
func (m *Model) tick() tea.Cmd {
	d := time.Duration(m.cfg.Get().UI.RefreshMillis) * time.Millisecond
	if d < 50*time.Millisecond {
		d = 500 * time.Millisecond
	}
	return tea.Tick(d, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tickMsg:
		m.snapshots = m.eng.Snapshots()
		if m.pendingChord != "" && time.Now().After(m.chordExpires) {
			m.pendingChord = ""
		}
		if m.statusUntil.Before(time.Now()) {
			m.statusText = ""
		}
		return m, m.tick()
	case statusMsg:
		m.statusText = msg.text
		m.statusErr = msg.err
		m.statusUntil = time.Now().Add(3 * time.Second)
		return m, nil
	case searchResultMsg:
		m.handleSearchResultMsg(search.Result(msg))
		return m, m.pumpSearchResults()
	case searchDoneMsg:
		m.handleSearchDone(msg.count, msg.elapsed)
		return m, tea.Batch(
			m.pumpSearchResults(),
			func() tea.Msg {
				return statusMsg{text: fmt.Sprintf("search done: %d results in %s", msg.count, msg.elapsed.Truncate(time.Millisecond))}
			},
		)
	case tea.KeyMsg:
		// Modal prompt has highest priority; only ctrl+c escapes globally.
		if m.prompt.kind != promptNone {
			if msg.String() == "ctrl+c" {
				if m.quitFn != nil {
					m.quitFn()
				}
				return m, nil
			}
			return m.updatePrompt(msg)
		}
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := k.String()

	if m.showPalette {
		return m.updatePalette(key)
	}
	if m.showHelp {
		if key == "?" || key == "esc" || key == "q" {
			m.showHelp = false
		}
		return m, nil
	}

	// Multi-key chords: "g" then "t"/"T"/"g"
	if m.pendingChord == "g" {
		m.pendingChord = ""
		switch key {
		case "g":
			m.cursor = 0
			m.listOff = 0
		case "t":
			m.tab = (m.tab + 1) % tabCount
		case "T":
			m.tab = (m.tab + tabCount - 1) % tabCount
		}
		return m, nil
	}
	if key == "g" {
		m.pendingChord = "g"
		m.chordExpires = time.Now().Add(time.Second)
		return m, nil
	}

	ctx := m.currentContext()
	if a, ok := m.reg.Lookup(ctx, key); ok {
		status, err := a.Run()
		if status != "" || err != nil {
			text := status
			isErr := false
			if err != nil {
				text = err.Error()
				isErr = true
			}
			return m, func() tea.Msg { return statusMsg{text: text, err: isErr} }
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) currentContext() action.Context {
	switch m.tab {
	case TabTransfers:
		return action.CtxTransfer
	case TabSearch:
		return action.CtxSearch
	case TabRSS:
		return action.CtxRSS
	case TabStats:
		return action.CtxStats
	case TabLog:
		return action.CtxLog
	}
	return action.CtxGlobal
}

// View renders the full TUI.
func (m *Model) View() string {
	if m.width == 0 || m.height == 0 {
		return "loading..."
	}
	if m.showHelp {
		return m.renderHelp()
	}

	header := m.renderTabs()
	status := m.renderStatus()

	bodyHeight := m.height - lipgloss.Height(header) - lipgloss.Height(status)
	if bodyHeight < 3 {
		bodyHeight = 3
	}

	sidebar := m.renderSidebar(bodyHeight)
	mainW := m.width - lipgloss.Width(sidebar)
	if mainW < 20 {
		mainW = 20
	}
	main := m.renderMain(mainW, bodyHeight)

	body := lipgloss.JoinHorizontal(lipgloss.Top, sidebar, main)
	full := lipgloss.JoinVertical(lipgloss.Left, header, body, status)

	if m.showPalette {
		full = m.overlayPalette(full)
	}
	if m.prompt.kind != promptNone {
		full = m.renderPrompt(full)
	}
	return full
}

func (m *Model) renderTabs() string {
	var parts []string
	tabStyle := lipgloss.NewStyle().Padding(0, 2).Foreground(m.thm.Subtle)
	active := lipgloss.NewStyle().Padding(0, 2).Foreground(m.thm.Accent).Bold(true).Underline(true)
	for t := Tab(0); t < tabCount; t++ {
		s := tabStyle
		if t == m.tab {
			s = active
		}
		parts = append(parts, s.Render(fmt.Sprintf("%d:%s", int(t)+1, t.String())))
	}
	bar := lipgloss.JoinHorizontal(lipgloss.Top, parts...)
	return lipgloss.NewStyle().Width(m.width).Background(m.thm.StatusBg).Render(bar)
}

func (m *Model) renderSidebar(h int) string {
	w := 20
	if m.width < 80 {
		w = 14
	}
	title := lipgloss.NewStyle().Bold(true).Foreground(m.thm.Accent).Render("Filter")
	statusCounts := map[string]int{}
	catCounts := map[string]int{}
	tagCounts := map[string]int{}
	for _, s := range m.snapshots {
		statusCounts[string(s.State)]++
		if s.Category != "" {
			catCounts[s.Category]++
		}
		for _, t := range s.Tags {
			if t != "" {
				tagCounts[t]++
			}
		}
	}
	label := func(name string, n int) string {
		if n > 0 {
			return fmt.Sprintf("%s (%d)", name, n)
		}
		return name
	}
	items := []string{
		title,
		m.sidebarItem(label("All", len(m.snapshots)), m.sidebar.Kind == "all" || m.sidebar.Kind == ""),
		m.sidebarItem(label("Downloading", statusCounts["downloading"]), m.sidebar.Kind == "status" && m.sidebar.Value == "downloading"),
		m.sidebarItem(label("Seeding", statusCounts["seeding"]), m.sidebar.Kind == "status" && m.sidebar.Value == "seeding"),
		m.sidebarItem(label("Paused", statusCounts["paused"]), m.sidebar.Kind == "status" && m.sidebar.Value == "paused"),
		m.sidebarItem(label("Errored", statusCounts["errored"]), m.sidebar.Kind == "status" && m.sidebar.Value == "errored"),
		m.sidebarItem(label("Stalled", statusCounts["stalled"]), m.sidebar.Kind == "status" && m.sidebar.Value == "stalled"),
		m.sidebarItem(label("Completed", statusCounts["completed"]), m.sidebar.Kind == "status" && m.sidebar.Value == "completed"),
	}
	if len(catCounts) > 0 {
		items = append(items, lipgloss.NewStyle().Foreground(m.thm.Subtle).Render("Categories"))
		cats := make([]string, 0, len(catCounts))
		for k := range catCounts {
			cats = append(cats, k)
		}
		sort.Strings(cats)
		for _, c := range cats {
			items = append(items, m.sidebarItem(label(c, catCounts[c]), m.sidebar.Kind == "category" && m.sidebar.Value == c))
		}
	}
	if len(tagCounts) > 0 {
		items = append(items, lipgloss.NewStyle().Foreground(m.thm.Subtle).Render("Tags"))
		tags := make([]string, 0, len(tagCounts))
		for k := range tagCounts {
			tags = append(tags, k)
		}
		sort.Strings(tags)
		for _, t := range tags {
			items = append(items, m.sidebarItem(label(t, tagCounts[t]), m.sidebar.Kind == "tag" && m.sidebar.Value == t))
		}
	}
	body := strings.Join(items, "\n")
	return lipgloss.NewStyle().
		Width(w).Height(h).
		Border(lipgloss.NormalBorder(), false, true, false, false).
		BorderForeground(m.thm.BorderIdle).
		Padding(0, 1).Render(body)
}

func (m *Model) sidebarItem(label string, active bool) string {
	s := lipgloss.NewStyle().Foreground(m.thm.Fg)
	if active {
		s = s.Foreground(m.thm.Accent).Bold(true)
		return s.Render("▸ " + label)
	}
	return s.Render("  " + label)
}

func (m *Model) renderMain(w, h int) string {
	switch m.tab {
	case TabTransfers:
		if m.showDetail {
			topH := h / 2
			if topH < 6 {
				topH = h
			}
			top := m.renderTransfers(w, topH)
			bot := m.renderDetail(w, h-topH)
			return lipgloss.JoinVertical(lipgloss.Left, top, bot)
		}
		return m.renderTransfers(w, h)
	case TabSearch:
		return m.renderSearch(w, h)
	case TabRSS:
		return m.renderRSSTab(w, h)
	case TabStats:
		return m.renderStats(w, h)
	case TabLog:
		return m.placeholder("Log", "engine + UI events stream here", w, h)
	}
	return ""
}

func (m *Model) placeholder(title, hint string, w, h int) string {
	return lipgloss.NewStyle().Width(w).Height(h).Padding(1, 2).Render(
		lipgloss.NewStyle().Bold(true).Foreground(m.thm.Accent).Render(title) + "\n\n" +
			lipgloss.NewStyle().Foreground(m.thm.Subtle).Render(hint),
	)
}

func (m *Model) renderTransfers(w, h int) string {
	list := m.filteredSnapshots()
	if len(list) == 0 {
		return m.placeholder("Transfers",
			"No torrents loaded. Press a to add a magnet, A for a .torrent file.", w, h)
	}
	header := fmt.Sprintf("%-40s %8s %6s %12s %10s %10s",
		"Name", "Size", "Done%", "State", "DL", "UL")
	headerStyle := lipgloss.NewStyle().Bold(true).Foreground(m.thm.Subtle).Render(header)
	rows := []string{headerStyle}
	maxRows := h - 3
	if maxRows < 1 {
		maxRows = 1
	}
	if m.cursor >= len(list) {
		m.cursor = len(list) - 1
	}
	if m.cursor < m.listOff {
		m.listOff = m.cursor
	}
	if m.cursor >= m.listOff+maxRows {
		m.listOff = m.cursor - maxRows + 1
	}
	for i := m.listOff; i < len(list) && i < m.listOff+maxRows; i++ {
		s := list[i]
		pct := 0.0
		if s.BytesTotal > 0 {
			pct = float64(s.BytesCompleted) / float64(s.BytesTotal) * 100
		}
		row := fmt.Sprintf("%-40s %8s %5.1f%% %12s %10s %10s",
			truncate(s.Name, 40),
			humanBytes(s.BytesTotal),
			pct,
			s.State,
			humanBytes(s.DLSpeed)+"/s",
			humanBytes(s.ULSpeed)+"/s",
		)
		style := lipgloss.NewStyle()
		if i == m.cursor {
			style = style.Background(m.thm.BorderIdle).Foreground(m.thm.Accent).Bold(true)
		}
		if m.selected[s.InfoHash] {
			row = "*" + row[1:]
		}
		rows = append(rows, style.Render(row))
	}
	return lipgloss.NewStyle().Width(w).Height(h).Padding(0, 1).Render(strings.Join(rows, "\n"))
}

func (m *Model) filteredSnapshots() []engine.Snapshot {
	if m.sidebar.Kind == "" || m.sidebar.Kind == "all" {
		return m.snapshots
	}
	out := make([]engine.Snapshot, 0, len(m.snapshots))
	for _, s := range m.snapshots {
		switch m.sidebar.Kind {
		case "status":
			if string(s.State) == m.sidebar.Value {
				out = append(out, s)
			}
		case "category":
			if s.Category == m.sidebar.Value {
				out = append(out, s)
			}
		}
	}
	return out
}

func (m *Model) renderStatus() string {
	cfg := m.cfg.Get()
	dl, ul := int64(0), int64(0)
	for _, s := range m.snapshots {
		dl += s.DLSpeed
		ul += s.ULSpeed
	}
	left := fmt.Sprintf(" ⇣ %s/s   ⇡ %s/s   torrents %d   port %d ",
		humanBytes(dl), humanBytes(ul), len(m.snapshots), cfg.Network.ListenPort)
	if m.eng != nil {
		left += fmt.Sprintf(" DHT %d   peers %d ", m.eng.DHTNodes(), m.eng.ActiveConnections())
		if m.eng.AltSpeedActive() {
			left += lipgloss.NewStyle().Foreground(m.thm.Warn).Render(" ◐ALT ")
		}
	}
	if m.stats != nil {
		st := m.stats.Snapshot()
		left += fmt.Sprintf(" sess %s↓/%s↑ all %s↓/%s↑ ",
			humanBytes(st.SessionDownloaded), humanBytes(st.SessionUploaded),
			humanBytes(st.AllTimeDownloaded), humanBytes(st.AllTimeUploaded))
	}
	right := " ? help · : palette · q quit "
	statusText := m.statusText
	if statusText != "" {
		col := m.thm.Ok
		if m.statusErr {
			col = m.thm.Err
		}
		statusText = lipgloss.NewStyle().Foreground(col).Render(" " + statusText + " ")
	}
	pad := m.width - lipgloss.Width(left) - lipgloss.Width(right) - lipgloss.Width(statusText)
	if pad < 0 {
		pad = 0
	}
	bar := left + statusText + strings.Repeat(" ", pad) + right
	return lipgloss.NewStyle().Width(m.width).Background(m.thm.StatusBg).Foreground(m.thm.StatusFg).Render(bar)
}

// renderHelp shows actions split into a "Pane" section (the currently focused
// context) and a "Global" section. Items missing a Help string fall back to
// the Title so every binding shows something useful.
func (m *Model) renderHelp() string {
	ctx := m.currentContext()
	acts := m.reg.AllForContext(ctx)

	var pane, global []*action.Action
	for _, a := range acts {
		isGlobal := false
		for _, c := range a.Contexts {
			if c == action.CtxGlobal {
				isGlobal = true
				break
			}
		}
		if isGlobal && ctx != action.CtxGlobal {
			global = append(global, a)
		} else {
			pane = append(pane, a)
		}
	}

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(m.thm.Accent)
	sectionStyle := lipgloss.NewStyle().Bold(true).Foreground(m.thm.Warn)
	keyStyle := lipgloss.NewStyle().Foreground(m.thm.Accent)
	subtle := lipgloss.NewStyle().Foreground(m.thm.Subtle)

	var rows []string
	rows = append(rows, titleStyle.Render(fmt.Sprintf("Help — %s pane", ctx)))
	rows = append(rows, "")

	render := func(label string, list []*action.Action) {
		if len(list) == 0 {
			return
		}
		rows = append(rows, sectionStyle.Render(label))
		for _, a := range list {
			keys := strings.Join(a.Keys, " / ")
			if keys == "" {
				keys = "—"
			}
			desc := a.Help
			if desc == "" {
				desc = a.Title
			}
			rows = append(rows, fmt.Sprintf("  %s  %s", keyStyle.Render(padRight(keys, 14)), desc))
		}
		rows = append(rows, "")
	}
	render("This pane", pane)
	render("Global", global)
	rows = append(rows, subtle.Render("press ? or esc to close"))

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(m.thm.BorderFocus).
		Padding(1, 2).
		Render(strings.Join(rows, "\n"))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func padRight(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return s + strings.Repeat(" ", n-len(s))
}

func (m *Model) overlayPalette(base string) string {
	w := m.width / 2
	if w < 40 {
		w = m.width - 4
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(m.thm.BorderFocus).
		Padding(1, 2).Width(w)

	header := lipgloss.NewStyle().Bold(true).Foreground(m.thm.Accent).Render(":" + m.paletteInput + "█")
	rows := []string{header, ""}
	max := 10
	for i, a := range m.paletteRes {
		if i >= max {
			break
		}
		line := fmt.Sprintf("  %s   %s", a.Title, lipgloss.NewStyle().Foreground(m.thm.Subtle).Render(string(a.ID)))
		if i == m.paletteIdx {
			line = lipgloss.NewStyle().Foreground(m.thm.Accent).Bold(true).Render("▸ ") + line[2:]
		}
		rows = append(rows, line)
	}
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box.Render(strings.Join(rows, "\n")))
}

func (m *Model) updatePalette(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.showPalette = false
		m.paletteInput = ""
		return m, nil
	case "enter":
		if m.paletteIdx < len(m.paletteRes) {
			a := m.paletteRes[m.paletteIdx]
			m.showPalette = false
			m.paletteInput = ""
			status, err := a.Run()
			if status != "" || err != nil {
				text := status
				isErr := false
				if err != nil {
					text = err.Error()
					isErr = true
				}
				return m, func() tea.Msg { return statusMsg{text: text, err: isErr} }
			}
		}
		return m, nil
	case "up", "ctrl+p":
		if m.paletteIdx > 0 {
			m.paletteIdx--
		}
		return m, nil
	case "down", "ctrl+n":
		if m.paletteIdx < len(m.paletteRes)-1 {
			m.paletteIdx++
		}
		return m, nil
	case "backspace":
		if len(m.paletteInput) > 0 {
			m.paletteInput = m.paletteInput[:len(m.paletteInput)-1]
		}
	default:
		if len(key) == 1 {
			m.paletteInput += key
		}
	}
	m.paletteRes = m.reg.Search(m.paletteInput)
	if m.paletteIdx >= len(m.paletteRes) {
		m.paletteIdx = 0
	}
	return m, nil
}

func truncate(s string, w int) string {
	if len(s) <= w {
		return s
	}
	if w < 3 {
		return s[:w]
	}
	return s[:w-1] + "…"
}

func humanBytes(b int64) string {
	const k = 1024
	if b < k {
		return fmt.Sprintf("%dB", b)
	}
	units := []string{"K", "M", "G", "T", "P"}
	v := float64(b)
	i := -1
	for v >= k && i < len(units)-1 {
		v /= k
		i++
	}
	return fmt.Sprintf("%.1f%s", v, units[i])
}
