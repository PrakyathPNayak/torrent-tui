package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"torrent-tui/internal/engine"
)

// Braille dot bit positions per Unicode (U+2800).
//   col0 col1
//   1    4
//   2    5
//   3    6
//   7    8   <-- the "8th dot" for 8-dot Braille
// Each Braille cell is 2 columns wide and 4 rows tall.
var brailleBits = [4][2]rune{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// renderBrailleSparkline maps an arbitrary-length sample slice to a single
// row of Braille characters of the given width. Two series are supported (dl,
// ul) — they share the y-axis: peak across both becomes the upper bound.
func renderBrailleSparkline(width int, dl, ul []int64, dlColor, ulColor lipgloss.Color) string {
	if width <= 0 {
		return ""
	}
	pixelW := width * 2
	rows := 4
	canvas := make([][]rune, rows)
	for i := range canvas {
		canvas[i] = make([]rune, pixelW)
	}

	dlPix := resampleColumns(dl, pixelW)
	ulPix := resampleColumns(ul, pixelW)

	max := int64(1)
	for _, v := range dlPix {
		if v > max {
			max = v
		}
	}
	for _, v := range ulPix {
		if v > max {
			max = v
		}
	}

	plot := func(series []int64, marker rune) {
		for x, v := range series {
			h := int(float64(v) / float64(max) * float64(rows))
			if h > rows {
				h = rows
			}
			for y := 0; y < h; y++ {
				canvas[rows-1-y][x] = marker
			}
		}
	}
	plot(dlPix, 'd')
	plot(ulPix, 'u')

	dlStyle := lipgloss.NewStyle().Foreground(dlColor)
	ulStyle := lipgloss.NewStyle().Foreground(ulColor)
	mixStyle := lipgloss.NewStyle().Foreground(dlColor)

	var sb strings.Builder
	for cx := 0; cx < width; cx++ {
		var dlBits, ulBits rune
		for cy := 0; cy < rows; cy++ {
			for sub := 0; sub < 2; sub++ {
				px := cx*2 + sub
				if px >= pixelW {
					continue
				}
				switch canvas[cy][px] {
				case 'd':
					dlBits |= brailleBits[cy][sub]
				case 'u':
					ulBits |= brailleBits[cy][sub]
				}
			}
		}
		switch {
		case dlBits != 0 && ulBits != 0:
			sb.WriteString(mixStyle.Render(string(0x2800 + dlBits | ulBits)))
		case dlBits != 0:
			sb.WriteString(dlStyle.Render(string(0x2800 + dlBits)))
		case ulBits != 0:
			sb.WriteString(ulStyle.Render(string(0x2800 + ulBits)))
		default:
			sb.WriteRune(0x2800)
		}
	}
	return sb.String()
}

// resampleColumns turns N input samples into width output columns by averaging
// or zero-padding from the right (so the latest sample is always at x = width-1).
func resampleColumns(in []int64, width int) []int64 {
	out := make([]int64, width)
	if len(in) == 0 {
		return out
	}
	if len(in) >= width {
		// downsample by averaging buckets
		ratio := float64(len(in)) / float64(width)
		for x := 0; x < width; x++ {
			start := int(float64(x) * ratio)
			end := int(float64(x+1) * ratio)
			if end > len(in) {
				end = len(in)
			}
			var sum int64
			n := end - start
			if n <= 0 {
				continue
			}
			for _, v := range in[start:end] {
				sum += v
			}
			out[x] = sum / int64(n)
		}
		return out
	}
	// upsample: align right, pad zeros on the left.
	off := width - len(in)
	for i, v := range in {
		out[off+i] = v
	}
	return out
}

// renderTorrentSpeedPanel renders a per-torrent speed graph using
// Engine.TorrentHistory; falls back to an empty placeholder if no history.
func (m *Model) renderTorrentSpeedPanel(infohash string, width int) string {
	hist, err := m.eng.TorrentHistory(infohash)
	if err != nil || len(hist) == 0 {
		return lipgloss.NewStyle().Foreground(m.thm.Subtle).Render("(no speed history yet)")
	}
	dl := make([]int64, len(hist))
	ul := make([]int64, len(hist))
	for i, h := range hist {
		dl[i] = h.DL
		ul[i] = h.UL
	}
	graph := renderBrailleSparkline(width, dl, ul, m.thm.Accent, m.thm.Warn)
	last := hist[len(hist)-1]
	label := lipgloss.NewStyle().Foreground(m.thm.Subtle).Render(
		"⇣ " + lipgloss.NewStyle().Foreground(m.thm.Accent).Render(humanBytes(last.DL)+"/s") +
			"   ⇡ " + lipgloss.NewStyle().Foreground(m.thm.Warn).Render(humanBytes(last.UL)+"/s"))
	return graph + "\n" + label
}

// renderSpeedPanel renders a 4-row Braille graph for the global engine
// history, with a label below.
func (m *Model) renderSpeedPanel(width int) string {
	hist := m.eng.GlobalHistory()
	dl := make([]int64, len(hist))
	ul := make([]int64, len(hist))
	for i, h := range hist {
		dl[i] = h.DL
		ul[i] = h.UL
	}
	graph := renderBrailleSparkline(width, dl, ul, m.thm.Accent, m.thm.Warn)
	last := engine.HistorySample{}
	if len(hist) > 0 {
		last = hist[len(hist)-1]
	}
	label := lipgloss.NewStyle().Foreground(m.thm.Subtle).Render(
		"⇣ " + lipgloss.NewStyle().Foreground(m.thm.Accent).Render(humanBytes(last.DL)+"/s") +
			"   ⇡ " + lipgloss.NewStyle().Foreground(m.thm.Warn).Render(humanBytes(last.UL)+"/s"))
	return graph + "\n" + label
}
