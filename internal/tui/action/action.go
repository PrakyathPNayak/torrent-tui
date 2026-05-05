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

func (r *Registry) Search(q string) []*Action {
	q = strings.ToLower(strings.TrimSpace(q))
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []*Action{}
	for _, a := range r.actions {
		if q == "" || strings.Contains(strings.ToLower(a.Title), q) || strings.Contains(strings.ToLower(string(a.ID)), q) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}
