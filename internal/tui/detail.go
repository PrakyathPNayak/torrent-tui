package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"torrent-tui/internal/engine"
)

// detailTab is which sub-tab is shown in the detail pane.
type detailTab int

const (
	detailInfo detailTab = iota
	detailTrackers
	detailPeers
	detailFiles
	detailPieces
	detailSpeed
	detailTabCount
)

func (d detailTab) String() string {
	return []string{"Info", "Trackers", "Peers", "Files", "Pieces", "Speed"}[d]
}

// renderDetail shows the detail pane for the cursor torrent. Returns empty
// string if the torrent has no metadata yet, in which case the caller chooses
// whether to render anything at all.
func (m *Model) renderDetail(w, h int) string {
	list := m.filteredSnapshots()
	if m.cursor < 0 || m.cursor >= len(list) {
		return ""
	}
	s := list[m.cursor]

	tabsBar := m.detailTabsBar()
	body := ""
	bodyW := w - 2
	bodyH := h - lipgloss.Height(tabsBar) - 2
	if bodyH < 3 {
		bodyH = 3
	}
	switch m.detailTab {
	case detailInfo:
		body = m.renderDetailInfo(s, bodyW, bodyH)
	case detailTrackers:
		body = m.renderDetailTrackers(s, bodyW, bodyH)
	case detailPeers:
		body = m.renderDetailPeers(s, bodyW, bodyH)
	case detailFiles:
		body = m.renderDetailFiles(s, bodyW, bodyH)
	case detailPieces:
		body = m.renderDetailPieces(s, bodyW, bodyH)
	case detailSpeed:
		body = m.renderTorrentSpeedPanel(s.InfoHash, bodyW)
	}
	return lipgloss.NewStyle().
		Width(w).Height(h).
		Border(lipgloss.NormalBorder(), true, false, false, false).
		BorderForeground(m.thm.BorderIdle).
		Padding(0, 1).
		Render(tabsBar + "\n" + body)
}

func (m *Model) detailTabsBar() string {
	idle := lipgloss.NewStyle().Padding(0, 2).Foreground(m.thm.Subtle)
	active := lipgloss.NewStyle().Padding(0, 2).Foreground(m.thm.Accent).Bold(true).Underline(true)
	parts := []string{}
	for t := detailTab(0); t < detailTabCount; t++ {
		s := idle
		if t == m.detailTab {
			s = active
		}
		parts = append(parts, s.Render(t.String()))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

func (m *Model) renderDetailInfo(s engine.Snapshot, w, h int) string {
	pct := 0.0
	if s.BytesTotal > 0 {
		pct = float64(s.BytesCompleted) / float64(s.BytesTotal) * 100
	}
	bar := progressBar(s.BytesCompleted, s.BytesTotal, w-12)
	rows := []string{
		kv("Name", s.Name),
		kv("InfoHash", s.InfoHash),
		kv("State", string(s.State)),
		kv("Size", humanBytes(s.BytesTotal)),
		kv("Done", fmt.Sprintf("%s / %s (%.2f%%)", humanBytes(s.BytesCompleted), humanBytes(s.BytesTotal), pct)),
		kv("Pieces", fmt.Sprintf("%d / %d", s.PiecesDone, s.NumPieces)),
		kv("DL/UL", fmt.Sprintf("%s/s ⇣  %s/s ⇡", humanBytes(s.DLSpeed), humanBytes(s.ULSpeed))),
		kv("Peers / Seeds", fmt.Sprintf("%d / %d", s.Peers, s.Seeds)),
		kv("Ratio", fmt.Sprintf("%.3f", s.Ratio)),
		kv("ETA", formatETA(s.ETA)),
		kv("Save Path", s.SavePath),
		kv("Added", s.AddedAt.Format(time.RFC3339)),
		kv("Private", fmt.Sprintf("%v", s.Private)),
		"",
		bar,
	}
	return strings.Join(rows, "\n")
}

func (m *Model) renderDetailTrackers(s engine.Snapshot, w, h int) string {
	trackers, err := m.eng.Trackers(s.InfoHash)
	if err != nil || len(trackers) == 0 {
		return lipgloss.NewStyle().Foreground(m.thm.Subtle).Render("no trackers")
	}
	rows := []string{lipgloss.NewStyle().Bold(true).Render(fmt.Sprintf("%-3s  %-12s  %s", "Tier", "Status", "URL"))}
	for _, t := range trackers {
		rows = append(rows, fmt.Sprintf("%-3d  %-12s  %s", t.Tier, t.Status, truncate(t.URL, w-22)))
	}
	return strings.Join(rows, "\n")
}

func (m *Model) renderDetailPeers(s engine.Snapshot, w, h int) string {
	peers, err := m.eng.Peers(s.InfoHash)
	if err != nil {
		return lipgloss.NewStyle().Foreground(m.thm.Err).Render(err.Error())
	}
	if len(peers) == 0 {
		return lipgloss.NewStyle().Foreground(m.thm.Subtle).Render("no peers connected")
	}
	rows := []string{lipgloss.NewStyle().Bold(true).Render(
		fmt.Sprintf("%-21s %6s %s", "Peer", "Prog%", "Client"))}
	for _, p := range peers {
		rows = append(rows, fmt.Sprintf("%-21s %5.1f%% %s",
			truncate(fmt.Sprintf("%s:%d", p.IP, p.Port), 21), p.Progress*100, truncate(p.ClientName, 30)))
	}
	return strings.Join(rows, "\n")
}

func (m *Model) renderDetailFiles(s engine.Snapshot, w, h int) string {
	files, err := m.eng.Files(s.InfoHash)
	if err != nil || files == nil {
		return lipgloss.NewStyle().Foreground(m.thm.Subtle).Render("metadata not yet received")
	}
	if m.fileCursor >= len(files) {
		m.fileCursor = len(files) - 1
	}
	if m.fileCursor < 0 {
		m.fileCursor = 0
	}

	cursorStyle := lipgloss.NewStyle().Background(m.thm.Accent).Foreground(m.thm.Bg)
	dirStyle := lipgloss.NewStyle().Foreground(m.thm.Warn).Bold(true)
	subStyle := lipgloss.NewStyle().Foreground(m.thm.Subtle)

	rows := []string{lipgloss.NewStyle().Bold(true).Render(
		fmt.Sprintf("  %-48s %10s %6s %s", "Path", "Size", "Done%", "Prio"))}
	for _, line := range buildFileTree(files, m.fileCursor, cursorStyle, dirStyle) {
		rows = append(rows, line)
	}
	rows = append(rows, subStyle.Render(
		"j/k move · 0 skip · 1 normal · 2 high · 3 now"))
	return strings.Join(rows, "\n")
}

// buildFileTree renders files in directory order with tree-style ASCII guides.
// fileCursor refers to the index in the original Files() slice; the caller is
// responsible for clamping it to a valid range.
func buildFileTree(files []engine.FileDetail, fileCursor int, cursorStyle, dirStyle lipgloss.Style) []string {
	type node struct {
		name     string
		isDir    bool
		children map[string]*node
		order    []string
		fileIdx  int
		file     *engine.FileDetail
	}
	root := &node{isDir: true, children: map[string]*node{}}
	for i := range files {
		f := &files[i]
		parts := strings.Split(f.Path, "/")
		cur := root
		for d, p := range parts {
			child, ok := cur.children[p]
			if !ok {
				child = &node{name: p, children: map[string]*node{}}
				cur.children[p] = child
				cur.order = append(cur.order, p)
			}
			if d == len(parts)-1 {
				child.isDir = false
				child.fileIdx = i
				child.file = f
			} else {
				child.isDir = true
			}
			cur = child
		}
	}
	var rows []string
	var walk func(n *node, prefix string, last bool)
	walk = func(n *node, prefix string, last bool) {
		if n != root {
			branch := "├─"
			if last {
				branch = "└─"
			}
			line := prefix + branch + " "
			if n.isDir {
				row := line + dirStyle.Render(n.name+"/")
				rows = append(rows, "  "+row)
			} else {
				f := n.file
				pct := 0.0
				if f.Length > 0 {
					pct = float64(f.Done) / float64(f.Length) * 100
				}
				name := truncate(line+n.name, 48)
				body := fmt.Sprintf("  %-48s %10s %5.1f%% %s",
					name, humanBytes(f.Length), pct, f.Priority)
				if n.fileIdx == fileCursor {
					body = cursorStyle.Render(">" + body[1:])
				}
				rows = append(rows, body)
			}
		}
		newPrefix := prefix
		if n != root {
			if last {
				newPrefix += "   "
			} else {
				newPrefix += "│  "
			}
		}
		for i, name := range n.order {
			walk(n.children[name], newPrefix, i == len(n.order)-1)
		}
	}
	walk(root, "", true)
	return rows
}

// renderDetailPieces draws a piece bitmap heatmap using Unicode block chars.
// Each cell aggregates several pieces when the torrent has more pieces than
// available cells.
func (m *Model) renderDetailPieces(s engine.Snapshot, w, h int) string {
	bm, err := m.eng.PieceBitmap(s.InfoHash)
	if err != nil || bm == nil {
		return lipgloss.NewStyle().Foreground(m.thm.Subtle).Render("metadata not yet received")
	}
	cells := w * (h - 2)
	if cells <= 0 {
		return ""
	}
	if len(bm) <= cells {
		return renderPieces(bm, w, m.thm.Ok, m.thm.Warn, m.thm.Subtle)
	}
	// downsample
	step := float64(len(bm)) / float64(cells)
	out := make([]byte, cells)
	for i := 0; i < cells; i++ {
		start := int(float64(i) * step)
		end := int(float64(i+1) * step)
		if end > len(bm) {
			end = len(bm)
		}
		var sum int
		for _, v := range bm[start:end] {
			sum += int(v)
		}
		avg := 0
		if end > start {
			avg = sum * 2 / (2 * (end - start)) // round-down
		}
		out[i] = byte(avg)
	}
	return renderPieces(out, w, m.thm.Ok, m.thm.Warn, m.thm.Subtle)
}

func renderPieces(bm []byte, width int, done, partial, missing lipgloss.Color) string {
	doneStyle := lipgloss.NewStyle().Foreground(done)
	partStyle := lipgloss.NewStyle().Foreground(partial)
	missStyle := lipgloss.NewStyle().Foreground(missing)
	var sb strings.Builder
	for i, v := range bm {
		ch := "·"
		st := missStyle
		switch v {
		case 2:
			ch = "█"
			st = doneStyle
		case 1:
			ch = "▒"
			st = partStyle
		}
		sb.WriteString(st.Render(ch))
		if (i+1)%width == 0 {
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func progressBar(done, total int64, w int) string {
	if w < 4 {
		w = 4
	}
	if total <= 0 {
		return strings.Repeat("·", w)
	}
	pct := float64(done) / float64(total)
	if pct > 1 {
		pct = 1
	}
	full := int(pct * float64(w))
	// 8 fractional levels via Unicode blocks for sub-cell precision.
	blocks := []rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉'}
	frac := int((pct*float64(w) - float64(full)) * 8)
	if frac < 0 {
		frac = 0
	}
	if frac > 7 {
		frac = 7
	}
	bar := strings.Repeat("█", full)
	if full < w {
		bar += string(blocks[frac])
		bar += strings.Repeat(" ", w-full-1)
	}
	return fmt.Sprintf("[%s] %5.1f%%", bar, pct*100)
}

func formatETA(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	if d > 365*24*time.Hour {
		return "∞"
	}
	if d > time.Hour {
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	if d > time.Minute {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

func kv(k, v string) string {
	return fmt.Sprintf("  %-14s  %s", k+":", v)
}
