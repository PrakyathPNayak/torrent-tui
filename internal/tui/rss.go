package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"torrent-tui/internal/rss"
)

// SetRSS attaches the RSS service so the RSS tab can render and act on it.
func (m *Model) SetRSS(s *rss.Service) { m.rss = s }

func (m *Model) renderRSSTab(w, h int) string {
	if m.rss == nil {
		return m.placeholder("RSS", "RSS service not attached", w, h)
	}
	thm := m.thm
	feeds := m.rss.Health()
	items := m.rss.Items(200)

	header := lipgloss.NewStyle().Bold(true).Foreground(thm.Accent).Render(
		fmt.Sprintf("RSS — %d feeds, %d items", len(feeds), len(items)))

	var feedRows []string
	feedRows = append(feedRows, lipgloss.NewStyle().Bold(true).Foreground(thm.Subtle).
		Render(fmt.Sprintf("%-20s %-30s %-19s %-19s %5s %5s", "Feed", "Last error", "Last fetch", "Next fetch", "Items", "Errs")))
	for _, f := range feeds {
		errMsg := f.LastError
		if errMsg == "" {
			errMsg = "ok"
		}
		fetched := "never"
		if !f.LastFetch.IsZero() {
			fetched = f.LastFetch.Format("2006-01-02 15:04:05")
		}
		nextStr := "-"
		if !f.NextFetch.IsZero() {
			d := time.Until(f.NextFetch).Round(time.Second)
			if d < 0 {
				nextStr = "due"
			} else {
				nextStr = d.String()
			}
		}
		row := fmt.Sprintf("%-20s %-30s %-19s %-19s %5d %5d",
			truncate(f.Name, 20), truncate(errMsg, 30), fetched, truncate(nextStr, 19), f.Items, f.Errors)
		s := lipgloss.NewStyle()
		if f.Errors > 0 {
			s = s.Foreground(thm.Warn)
		}
		feedRows = append(feedRows, s.Render(row))
	}

	var itemRows []string
	itemRows = append(itemRows, "")
	itemRows = append(itemRows, lipgloss.NewStyle().Bold(true).Foreground(thm.Subtle).
		Render(fmt.Sprintf("%-15s %-19s %-50s %s", "Feed", "Published", "Title", "Status")))
	rem := h - len(feedRows) - 4
	if rem < 1 {
		rem = 1
	}
	if rem > len(items) {
		rem = len(items)
	}
	for i := 0; i < rem; i++ {
		it := items[i]
		status := ""
		if it.Downloaded {
			status = "↓"
		} else if len(it.Matched) > 0 {
			status = "✓ " + strings.Join(it.Matched, ",")
		}
		row := fmt.Sprintf("%-15s %-19s %-50s %s",
			truncate(it.FeedName, 15),
			it.Published.Format("2006-01-02 15:04:05"),
			truncate(it.Title, 50),
			truncate(status, 30))
		s := lipgloss.NewStyle()
		if it.Downloaded {
			s = s.Foreground(thm.Ok)
		} else if len(it.Matched) > 0 {
			s = s.Foreground(thm.Accent)
		}
		itemRows = append(itemRows, s.Render(row))
	}
	return strings.Join(append([]string{header}, append(feedRows, itemRows...)...), "\n")
}

// suppress unused import lint when time isn't used elsewhere in this file.
var _ = time.Time{}
