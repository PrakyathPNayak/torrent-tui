// Package autocat implements rule-based category/tag assignment for newly
// added torrents. Rules are matched against the torrent's name, the first
// tracker URL, file extension and total size; the first matching rule wins.
package autocat

import (
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"torrent-tui/internal/config"
)

type Match struct {
	Name      string
	Tracker   string
	Extension string
	SizeBytes int64
}

type Outcome struct {
	Category string
	Tags     []string
	SavePath string
	Matched  string
}

type Engine struct {
	mu    sync.RWMutex
	rules []compiledRule
}

type compiledRule struct {
	cfg     config.AutoCatRule
	nameRe  *regexp.Regexp
	trackRe *regexp.Regexp
	ext     string
}

func New(rules []config.AutoCatRule) *Engine {
	e := &Engine{}
	e.Replace(rules)
	return e
}

func (e *Engine) Replace(rules []config.AutoCatRule) {
	compiled := make([]compiledRule, 0, len(rules))
	for _, r := range rules {
		cr := compiledRule{cfg: r, ext: strings.ToLower(r.Extension)}
		if r.NameRegex != "" {
			re, err := regexp.Compile("(?i)" + r.NameRegex)
			if err != nil {
				continue
			}
			cr.nameRe = re
		}
		if r.TrackerRegex != "" {
			re, err := regexp.Compile("(?i)" + r.TrackerRegex)
			if err != nil {
				continue
			}
			cr.trackRe = re
		}
		compiled = append(compiled, cr)
	}
	e.mu.Lock()
	e.rules = compiled
	e.mu.Unlock()
}

// Apply returns the first matching rule's outcome, or zero-Outcome if none.
func (e *Engine) Apply(m Match) Outcome {
	e.mu.RLock()
	defer e.mu.RUnlock()
	ext := strings.ToLower(filepath.Ext(m.Extension))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(m.Name))
	}
	for _, r := range e.rules {
		if r.nameRe != nil && !r.nameRe.MatchString(m.Name) {
			continue
		}
		if r.trackRe != nil && !r.trackRe.MatchString(m.Tracker) {
			continue
		}
		if r.ext != "" && r.ext != ext {
			continue
		}
		if r.cfg.MinSizeMB > 0 && m.SizeBytes < r.cfg.MinSizeMB*1024*1024 {
			continue
		}
		if r.cfg.MaxSizeMB > 0 && m.SizeBytes > r.cfg.MaxSizeMB*1024*1024 {
			continue
		}
		return Outcome{
			Category: r.cfg.Category,
			Tags:     append([]string(nil), r.cfg.Tags...),
			SavePath: r.cfg.SavePath,
			Matched:  r.cfg.Name,
		}
	}
	return Outcome{}
}
