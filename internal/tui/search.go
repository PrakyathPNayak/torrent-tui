package tui

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"torrent-tui/internal/config"
	"torrent-tui/internal/plugins"
	"torrent-tui/internal/search"
	"torrent-tui/internal/tui/action"
)

// fetchTorrentToTemp downloads a remote .torrent file to a tempfile and
// returns its path. The caller is responsible for unlinking it.
func fetchTorrentToTemp(url string) (string, error) {
	cli := &http.Client{Timeout: 30 * time.Second}
	resp, err := cli.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("fetch %s: %s", url, resp.Status)
	}
	f, err := os.CreateTemp("", "tt-*.torrent")
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 32<<20)); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	f.Close()
	return f.Name(), nil
}

// searchState owns the Search tab. Results stream in via a channel; bubbletea
// commands forward each Result and the close into the Update loop.
type searchState struct {
	engine    *search.Engine
	results   []search.Result
	cursor    int
	listOff   int
	query     string
	running   bool
	startedAt time.Time
	cancel    context.CancelFunc
	sortKey   string // name|size|seeders|source
	sortDesc  bool
	minSeeds  int
}

func newSearchEngine(cfg *config.Config) *search.Engine {
	se := search.NewEngine(time.Duration(maxInt(cfg.Search.TimeoutSecs, 30)) * time.Second)
	if cfg.Search.JackettURL != "" {
		se.Register(search.NewJackett(cfg.Search.JackettURL, cfg.Search.JackettKey))
	}
	if cfg.Search.ProwlarrURL != "" {
		se.Register(search.NewProwlarr(cfg.Search.ProwlarrURL, cfg.Search.ProwlarrKey))
	}
	for _, ix := range cfg.Search.Torznab {
		if !ix.Enabled || ix.URL == "" {
			continue
		}
		name := ix.Name
		if name == "" {
			name = ix.URL
		}
		se.Register(&search.Torznab{IndexerName: name, BaseURL: ix.URL, APIKey: ix.APIKey})
	}
	if dir := cfg.Search.PluginsDir; dir != "" {
		if plugs, err := plugins.LoadDir(dir); err == nil {
			for _, p := range plugs {
				se.Register(p)
			}
		}
	}
	return se
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// searchResultMsg streams a single Torznab/plugin hit into the model.
type searchResultMsg search.Result

// searchDoneMsg signals that all indexers have finished or context cancelled.
type searchDoneMsg struct {
	count   int
	elapsed time.Duration
}

// startSearch kicks off the federated query. It returns a tea.Cmd that
// listens on the result channel until close.
func (m *Model) startSearch(text string) tea.Cmd {
	if m.search.engine == nil {
		return func() tea.Msg { return statusMsg{text: "search engine not configured", err: true} }
	}
	if m.search.cancel != nil {
		m.search.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.search.cancel = cancel
	m.search.query = text
	m.search.results = m.search.results[:0]
	m.search.cursor = 0
	m.search.listOff = 0
	m.search.running = true
	m.search.startedAt = time.Now()

	ch := m.search.engine.Search(ctx, search.Query{Text: text, Limit: 200})
	startedAt := m.search.startedAt
	return func() tea.Msg {
		count := 0
		for r := range ch {
			count++
			// We can't cleanly stream from an arbitrary goroutine into
			// bubbletea's Update — so we send via a buffered subscribe channel
			// kept on the Model. See subscribeSearchPump.
			m.searchPump <- searchResultMsg(r)
		}
		m.searchPump <- searchDoneMsg{count: count, elapsed: time.Since(startedAt)}
		return nil
	}
}

// pumpSearchResults is a tea.Cmd that drains m.searchPump and re-emits
// messages one at a time so the Update loop sees them in order.
func (m *Model) pumpSearchResults() tea.Cmd {
	return func() tea.Msg {
		msg := <-m.searchPump
		return msg
	}
}

func (m *Model) handleSearchResultMsg(r search.Result) {
	m.search.results = append(m.search.results, search.Result(r))
	m.applySearchSort()
}

func (m *Model) handleSearchDone(count int, elapsed time.Duration) {
	m.search.running = false
	m.search.cancel = nil
}

func (m *Model) applySearchSort() {
	rs := m.search.results
	switch m.search.sortKey {
	case "size":
		sort.SliceStable(rs, func(i, j int) bool { return rs[i].Size < rs[j].Size })
	case "seeders":
		sort.SliceStable(rs, func(i, j int) bool { return rs[i].Seeders < rs[j].Seeders })
	case "source":
		sort.SliceStable(rs, func(i, j int) bool { return rs[i].Source < rs[j].Source })
	default:
		sort.SliceStable(rs, func(i, j int) bool { return strings.ToLower(rs[i].Title) < strings.ToLower(rs[j].Title) })
	}
	if m.search.sortDesc {
		for i, j := 0, len(rs)-1; i < j; i, j = i+1, j-1 {
			rs[i], rs[j] = rs[j], rs[i]
		}
	}
}

// renderSearch draws the Search tab.
func (m *Model) renderSearch(w, h int) string {
	thm := m.thm
	header := lipgloss.NewStyle().Foreground(thm.Accent).Bold(true).Render(
		fmt.Sprintf("Search: %s", display(m.search.query, "(/ to query)")),
	)
	statusLine := ""
	if m.search.running {
		statusLine = lipgloss.NewStyle().Foreground(thm.Subtle).Render(
			fmt.Sprintf("searching… %d hits, %s elapsed",
				len(m.search.results), time.Since(m.search.startedAt).Truncate(100*time.Millisecond)))
	} else if m.search.query != "" {
		statusLine = lipgloss.NewStyle().Foreground(thm.Subtle).Render(
			fmt.Sprintf("%d results in %s · sort:%s",
				len(m.search.results),
				time.Since(m.search.startedAt).Truncate(time.Millisecond),
				display(m.search.sortKey, "name")))
	}
	if m.search.engine == nil || len(m.search.engine.Indexers()) == 0 {
		statusLine = lipgloss.NewStyle().Foreground(thm.Warn).Render("no indexers configured (set jackett_url, prowlarr_url, or [[search.torznab]])")
	}

	titleW := w - 50
	if titleW < 30 {
		titleW = 30
	}
	hdr := lipgloss.NewStyle().Bold(true).Foreground(thm.Subtle).Render(
		fmt.Sprintf("%-*s %10s %6s %6s %12s %8s",
			titleW, "Title", "Size", "Seed", "Leech", "Source", "Cat"))

	rows := []string{hdr}
	visible := h - 4
	if visible < 1 {
		visible = 1
	}
	if m.search.cursor >= len(m.search.results) {
		m.search.cursor = len(m.search.results) - 1
	}
	if m.search.cursor < 0 {
		m.search.cursor = 0
	}
	if m.search.cursor < m.search.listOff {
		m.search.listOff = m.search.cursor
	}
	if m.search.cursor >= m.search.listOff+visible {
		m.search.listOff = m.search.cursor - visible + 1
	}
	end := m.search.listOff + visible
	if end > len(m.search.results) {
		end = len(m.search.results)
	}
	for i := m.search.listOff; i < end; i++ {
		r := m.search.results[i]
		if m.search.minSeeds > 0 && r.Seeders < m.search.minSeeds {
			continue
		}
		row := fmt.Sprintf("%-*s %10s %6d %6d %12s %8s",
			titleW, truncate(r.Title, titleW),
			humanBytes(r.Size), r.Seeders, r.Leechers,
			truncate(r.Source, 12), truncate(r.Category, 8))
		style := lipgloss.NewStyle()
		if i == m.search.cursor {
			style = style.Background(thm.BorderIdle).Foreground(thm.Accent).Bold(true)
		}
		rows = append(rows, style.Render(row))
	}
	return strings.Join([]string{header, statusLine, strings.Join(rows, "\n")}, "\n")
}

// addCurrentSearchResult adds the result under the search cursor as a torrent.
func (m *Model) addCurrentSearchResult() (string, error) {
	if m.search.cursor < 0 || m.search.cursor >= len(m.search.results) {
		return "", nil
	}
	r := m.search.results[m.search.cursor]
	opts := defaultAddOptions(m.cfg.Get())
	switch {
	case r.Magnet != "":
		_, err := m.eng.AddMagnet(r.Magnet, opts)
		if err != nil {
			return "", err
		}
	case r.URL != "":
		// Fetch the .torrent over HTTP, write to a temp file, then add it.
		tmp, err := fetchTorrentToTemp(r.URL)
		if err != nil {
			return "", err
		}
		defer os.Remove(tmp)
		if _, err := m.eng.AddFile(tmp, opts); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("no magnet or URL on result")
	}
	return fmt.Sprintf("queued: %s", truncate(r.Title, 60)), nil
}

func (m *Model) registerSearchActions() {
	r := m.reg
	r.Register(action.Action{
		ID: "search.query", Title: "New search query",
		Contexts: []action.Context{action.CtxSearch}, Keys: []string{"/"},
		Run: func() (string, error) {
			m.prompt = newPrompt(promptSearch, "Search torrents", "query…")
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "search.cursor.down", Title: "Move cursor down",
		Contexts: []action.Context{action.CtxSearch}, Keys: []string{"j", "down"},
		Run: func() (string, error) {
			if m.search.cursor < len(m.search.results)-1 {
				m.search.cursor++
			}
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "search.cursor.up", Title: "Move cursor up",
		Contexts: []action.Context{action.CtxSearch}, Keys: []string{"k", "up"},
		Run: func() (string, error) {
			if m.search.cursor > 0 {
				m.search.cursor--
			}
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "search.add", Title: "Add result as torrent",
		Contexts: []action.Context{action.CtxSearch}, Keys: []string{"d", "enter"},
		Run:      m.addCurrentSearchResult,
	})
	r.Register(action.Action{
		ID: "search.cancel", Title: "Cancel running search",
		Contexts: []action.Context{action.CtxSearch}, Keys: []string{"esc"},
		Run: func() (string, error) {
			if m.search.cancel != nil {
				m.search.cancel()
				m.search.running = false
			}
			return "", nil
		},
	})
	r.Register(action.Action{
		ID: "search.sort", Title: "Cycle sort key",
		Contexts: []action.Context{action.CtxSearch}, Keys: []string{"s"},
		Run: func() (string, error) {
			order := []string{"name", "size", "seeders", "source"}
			cur := 0
			for i, k := range order {
				if k == m.search.sortKey {
					cur = i
				}
			}
			m.search.sortKey = order[(cur+1)%len(order)]
			m.applySearchSort()
			return "sort: " + m.search.sortKey, nil
		},
	})
}

func display(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
