package engine

import (
	"sync"
	"time"
)

// History is a fixed-size ring buffer of (dl, ul) speed samples taken once per
// second. Used by the TUI speed graphs and the Web API stats endpoint.
type History struct {
	mu      sync.RWMutex
	samples []HistorySample
	idx     int
	full    bool
}

type HistorySample struct {
	At time.Time
	DL int64
	UL int64
}

func NewHistory(capacity int) *History {
	if capacity < 16 {
		capacity = 16
	}
	return &History{samples: make([]HistorySample, capacity)}
}

func (h *History) Push(s HistorySample) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.samples[h.idx] = s
	h.idx = (h.idx + 1) % len(h.samples)
	if h.idx == 0 {
		h.full = true
	}
}

// Snapshot returns the samples in chronological order (oldest first).
func (h *History) Snapshot() []HistorySample {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if !h.full {
		out := make([]HistorySample, h.idx)
		copy(out, h.samples[:h.idx])
		return out
	}
	out := make([]HistorySample, len(h.samples))
	copy(out, h.samples[h.idx:])
	copy(out[len(h.samples)-h.idx:], h.samples[:h.idx])
	return out
}

// Last returns the most recent sample or zero value if empty.
func (h *History) Last() HistorySample {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if !h.full && h.idx == 0 {
		return HistorySample{}
	}
	prev := h.idx - 1
	if prev < 0 {
		prev = len(h.samples) - 1
	}
	return h.samples[prev]
}
