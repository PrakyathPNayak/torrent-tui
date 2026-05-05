package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// renderStats draws the Statistics tab: global speed graph plus session
// totals. All-time persistence ships in a later loop.
func (m *Model) renderStats(w, h int) string {
	graphW := w - 4
	if graphW < 20 {
		graphW = 20
	}
	graph := m.renderSpeedPanel(graphW)

	var totDL, totUL int64
	active, completed := 0, 0
	for _, s := range m.snapshots {
		totDL += s.DLSpeed
		totUL += s.ULSpeed
		if s.State == "downloading" {
			active++
		}
		if s.State == "completed" || s.State == "seeding" {
			completed++
		}
	}
	rows := []string{
		lipgloss.NewStyle().Bold(true).Foreground(m.thm.Accent).Render("Global"),
		"",
		graph,
		"",
		kv("Active downloads", fmt.Sprintf("%d", active)),
		kv("Completed", fmt.Sprintf("%d", completed)),
		kv("Total torrents", fmt.Sprintf("%d", len(m.snapshots))),
		kv("Now ⇣", humanBytes(totDL)+"/s"),
		kv("Now ⇡", humanBytes(totUL)+"/s"),
	}
	return lipgloss.NewStyle().Width(w).Height(h).Padding(1, 2).Render(strings.Join(rows, "\n"))
}