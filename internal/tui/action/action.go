// Package action provides a global registry of TUI actions. Actions are the
// single source of truth wired by the keybinding dispatcher, command palette,
// help overlay, and (future) Web API to ensure consistency.
package action

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

type ID string

type Context string

const (
	CtxGlobal   Context = "global"
	CtxTransfer Context = "transfer"
	CtxSearch   Context = "search"
	CtxRSS      Context = "rss"
	CtxStats    Context = "stats"
	CtxLog      Context = "log"
	CtxModal    Context = "modal"
)

type Action struct {
	ID       ID
	Title    string
	Help     string
	Contexts []Context
	Keys     []string
	Run      func() (status string, err error)
}

type Registry struct {
	mu      sync.RWMutex
	actions map[ID]*Action
	keymap  map[Context]map[string]ID
}

func NewRegistry() *Registry {
	return &Registry{
		actions: map[ID]*Action{},
		keymap:  map[Context]map[string]ID{},
	}
}

func (r *Registry) Register(a Action) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.ID == "" {
		panic("action: empty ID")
	}
	if _, exists := r.actions[a.ID]; exists {
		panic("action: duplicate ID " + string(a.ID))
	}
	cp := a
	r.actions[a.ID] = &cp
	for _, ctx := range a.Contexts {
		if r.keymap[ctx] == nil {
			r.keymap[ctx] = map[string]ID{}
		}
		for _, k := range a.Keys {
			if existing, ok := r.keymap[ctx][k]; ok && existing != a.ID {
				panic(fmt.Sprintf("action: key conflict %q in context %q (%s vs %s)", k, ctx, existing, a.ID))
			}
			r.keymap[ctx][k] = a.ID
		}
	}
}

func (r *Registry) Lookup(ctx Context, key string) (*Action, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if m := r.keymap[ctx]; m != nil {
		if id, ok := m[key]; ok {
			return r.actions[id], true
		}
	}
	if ctx != CtxGlobal {
		if m := r.keymap[CtxGlobal]; m != nil {
			if id, ok := m[key]; ok {
				return r.actions[id], true
			}
		}
	}
	return nil, false
}

func (r *Registry) Get(id ID) (*Action, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.actions[id]
	return a, ok
}

func (r *Registry) AllForContext(ctx Context) []*Action {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []*Action{}
	for _, a := range r.actions {
		for _, c := range a.Contexts {
			if c == ctx || c == CtxGlobal {
				out = append(out, a)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

// Search returns actions matching q ranked by fuzzy match quality. An empty
// query returns all actions sorted alphabetically. The ranking favors
// contiguous prefix matches in the title, then word-boundary matches, then
// scattered subsequence matches; ties break alphabetically.
func (r *Registry) Search(q string) []*Action {
	q = strings.ToLower(strings.TrimSpace(q))
	r.mu.RLock()
	defer r.mu.RUnlock()
	if q == "" {
		out := make([]*Action, 0, len(r.actions))
		for _, a := range r.actions {
			out = append(out, a)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
		return out
	}
	type scored struct {
		a *Action
		s int
	}
	hits := []scored{}
	for _, a := range r.actions {
		t := strings.ToLower(a.Title)
		id := strings.ToLower(string(a.ID))
		score := fuzzyScore(q, t)
		if s2 := fuzzyScore(q, id); s2 > score {
			score = s2
		}
		if score <= 0 {
			continue
		}
		hits = append(hits, scored{a, score})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].s != hits[j].s {
			return hits[i].s > hits[j].s
		}
		return hits[i].a.Title < hits[j].a.Title
	})
	out := make([]*Action, len(hits))
	for i, h := range hits {
		out[i] = h.a
	}
	return out
}

// fuzzyScore returns 0 if q is not a subsequence of s, otherwise a positive
// integer where larger is a better match. Bonuses: contiguous run, prefix
// alignment, word-boundary character, exact substring.
func fuzzyScore(q, s string) int {
	if q == "" {
		return 1
	}
	if strings.HasPrefix(s, q) {
		return 1000 + (100 - min(len(s), 100))
	}
	if i := strings.Index(s, q); i >= 0 {
		return 600 + (50 - min(i, 50))
	}
	score := 0
	qi := 0
	prev := -2
	prevCh := byte(' ')
	for i := 0; i < len(s) && qi < len(q); i++ {
		if s[i] == q[qi] {
			score += 5
			if i == prev+1 {
				score += 8
			}
			if prevCh == ' ' || prevCh == '-' || prevCh == '_' || prevCh == '.' || prevCh == '/' {
				score += 6
			}
			prev = i
			qi++
		}
		prevCh = s[i]
	}
	if qi < len(q) {
		return 0
	}
	return score
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
