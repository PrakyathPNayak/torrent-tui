// Package rss polls configured feeds and applies download filter rules.
//
// The service is a long-running goroutine started by Start() and stopped by
// Stop(). It deduplicates items by GUID/Link, tracks "seen" episodes for smart
// filters, and dispatches matched items to a TorrentAdder callback so the
// engine package can stay decoupled from feed parsing.
package rss

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/mmcdole/gofeed"

	"torrent-tui/internal/config"
)

// Item is a normalized representation of a feed entry.
type Item struct {
	FeedName    string
	GUID        string
	Title       string
	Link        string // download URL or magnet
	Description string
	Published   time.Time
	Read        bool
	Matched     []string // names of rules that matched
	Downloaded  bool
}

// FeedHealth tracks the most recent fetch result for a feed.
type FeedHealth struct {
	Name      string
	URL       string
	LastFetch time.Time
	NextFetch time.Time
	Items     int
	Errors    int
	LastError string
}

// TorrentAdder is the engine entrypoint used to enqueue matched items.
// Implemented by a thin adapter in main that bridges to engine.AddMagnet etc.
type TorrentAdder func(magnetOrPath string, opts AddOptions) error

// AddOptions mirrors engine.AddOptions to keep this package import-cycle-free.
type AddOptions struct {
	SavePath    string
	Category    string
	Tags        []string
	StartPaused bool
}

// Service is the RSS poller and rule engine.
type Service struct {
	mu       sync.RWMutex
	cfg      *config.Manager
	adder    TorrentAdder
	feeds    map[string]*FeedHealth // feed name -> health
	items    []Item                 // newest first, capped at maxItems
	seenGUID map[string]struct{}
	episodes map[string]struct{} // "<rule>|<show>|<sxe>"
	lastFire map[string]time.Time
	stop     chan struct{}
	wg       sync.WaitGroup
	parser   *gofeed.Parser
}

const maxItems = 5000

// New constructs the service. Call Start() to begin polling.
func New(cfg *config.Manager, adder TorrentAdder) *Service {
	return &Service{
		cfg:      cfg,
		adder:    adder,
		feeds:    map[string]*FeedHealth{},
		seenGUID: map[string]struct{}{},
		episodes: map[string]struct{}{},
		lastFire: map[string]time.Time{},
		stop:     make(chan struct{}),
		parser:   gofeed.NewParser(),
	}
}

func (s *Service) Start(ctx context.Context) {
	s.wg.Add(1)
	go s.run(ctx)
}

func (s *Service) Stop() {
	close(s.stop)
	s.wg.Wait()
}

func (s *Service) run(ctx context.Context) {
	defer s.wg.Done()
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	s.poll(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		case <-tick.C:
			s.poll(ctx)
		}
	}
}

// poll iterates each enabled feed whose NextFetch has elapsed.
func (s *Service) poll(ctx context.Context) {
	cfg := s.cfg.Get().RSS
	if !cfg.Enabled {
		return
	}
	now := time.Now()
	for _, f := range cfg.Feeds {
		if !f.Enabled || f.URL == "" {
			continue
		}
		s.mu.RLock()
		h, ok := s.feeds[f.Name]
		s.mu.RUnlock()
		if ok && h.NextFetch.After(now) {
			continue
		}
		s.fetchFeed(ctx, f, cfg)
	}
}

func (s *Service) fetchFeed(ctx context.Context, f config.RSSFeed, cfg config.RSS) {
	refresh := f.RefreshMins
	if refresh <= 0 {
		refresh = cfg.RefreshMins
	}
	if refresh <= 0 {
		refresh = 30
	}
	feed, err := s.parser.ParseURLWithContext(f.URL, ctx)
	now := time.Now()
	s.mu.Lock()
	h, ok := s.feeds[f.Name]
	if !ok {
		h = &FeedHealth{Name: f.Name, URL: f.URL}
		s.feeds[f.Name] = h
	}
	h.LastFetch = now
	h.NextFetch = now.Add(time.Duration(refresh) * time.Minute)
	if err != nil {
		h.Errors++
		h.LastError = err.Error()
		s.mu.Unlock()
		return
	}
	h.LastError = ""
	added := 0
	for _, fi := range feed.Items {
		guid := fi.GUID
		if guid == "" {
			guid = fi.Link
		}
		if guid == "" {
			continue
		}
		if _, seen := s.seenGUID[guid]; seen {
			continue
		}
		s.seenGUID[guid] = struct{}{}
		it := Item{
			FeedName:    f.Name,
			GUID:        guid,
			Title:       fi.Title,
			Link:        magnetOrLink(fi),
			Description: fi.Description,
		}
		if fi.PublishedParsed != nil {
			it.Published = *fi.PublishedParsed
		} else {
			it.Published = now
		}
		s.items = append([]Item{it}, s.items...)
		added++
	}
	h.Items += added
	if len(s.items) > maxItems {
		s.items = s.items[:maxItems]
	}
	// Snapshot newly-added items so we can drop the lock before running
	// regex-heavy rule evaluation.
	newItems := make([]Item, added)
	copy(newItems, s.items[:added])
	s.mu.Unlock()
	for i := range newItems {
		s.applyRules(&newItems[i], cfg)
	}
	// Reflect Matched/Downloaded back onto canonical store.
	if added > 0 {
		s.mu.Lock()
		for i := 0; i < added && i < len(s.items); i++ {
			s.items[i].Matched = newItems[i].Matched
			s.items[i].Downloaded = newItems[i].Downloaded
		}
		s.mu.Unlock()
	}
}

// applyRules runs every enabled rule against item; on first match, dispatches.
func (s *Service) applyRules(it *Item, cfg config.RSS) {
	for _, r := range cfg.Rules {
		if !r.Enabled {
			continue
		}
		if r.Feed != "" && r.Feed != it.FeedName {
			continue
		}
		if !ruleMatches(r, it.Title) {
			continue
		}
		if r.SmartEpisode {
			key := smartKey(r.Name, it.Title)
			if key != "" {
				s.mu.Lock()
				_, seen := s.episodes[key]
				if seen {
					s.mu.Unlock()
					continue
				}
				s.episodes[key] = struct{}{}
				s.mu.Unlock()
			}
		}
		if r.MinIntervalSec > 0 {
			s.mu.Lock()
			last := s.lastFire[r.Name]
			if !last.IsZero() && time.Since(last) < time.Duration(r.MinIntervalSec)*time.Second {
				s.mu.Unlock()
				continue
			}
			s.lastFire[r.Name] = time.Now()
			s.mu.Unlock()
		}
		it.Matched = append(it.Matched, r.Name)
		if s.adder == nil || it.Link == "" {
			continue
		}
		opts := AddOptions{
			SavePath: r.SavePath,
			Category: r.Category,
			Tags:     append([]string(nil), r.Tags...),
		}
		if strings.HasPrefix(it.Link, "magnet:") {
			if err := s.adder(it.Link, opts); err == nil {
				it.Downloaded = true
			}
		}
		// HTTP .torrent download not supported here; engine integration TODO.
	}
}

// ruleMatches returns true when the rule's match expressions all pass.
func ruleMatches(r config.RSSRule, title string) bool {
	low := strings.ToLower(title)
	if r.Match != "" && !strings.Contains(low, strings.ToLower(r.Match)) {
		return false
	}
	if r.MatchRegex != "" {
		re, err := regexp.Compile(r.MatchRegex)
		if err != nil || !re.MatchString(title) {
			return false
		}
	}
	if r.Reject != "" && strings.Contains(low, strings.ToLower(r.Reject)) {
		return false
	}
	if r.RejectRegex != "" {
		re, err := regexp.Compile(r.RejectRegex)
		if err == nil && re.MatchString(title) {
			return false
		}
	}
	return true
}

// episodeRe identifies S<n>E<m> tags.
var episodeRe = regexp.MustCompile(`(?i)\b[Ss](\d{1,2})[\s._-]?[Ee](\d{1,3})\b`)

// dailyRe identifies YYYY.MM.DD or YYYY-MM-DD tags.
var dailyRe = regexp.MustCompile(`\b(\d{4})[.\-](\d{2})[.\-](\d{2})\b`)

// smartKey builds the dedup key for SmartEpisode filters. Returns "" when
// the title contains no recognizable episode marker (in which case smart
// dedup falls back to never-skip).
func smartKey(rule, title string) string {
	low := strings.ToLower(title)
	if m := episodeRe.FindStringSubmatch(low); m != nil {
		idx := episodeRe.FindStringIndex(low)[0]
		show := strings.TrimSpace(strings.ReplaceAll(low[:idx], ".", " "))
		return fmt.Sprintf("%s|%s|s%se%s", rule, show, m[1], m[2])
	}
	if m := dailyRe.FindStringSubmatch(low); m != nil {
		idx := dailyRe.FindStringIndex(low)[0]
		show := strings.TrimSpace(strings.ReplaceAll(low[:idx], ".", " "))
		return fmt.Sprintf("%s|%s|%s-%s-%s", rule, show, m[1], m[2], m[3])
	}
	return ""
}

// magnetOrLink prefers the enclosure URL when it's a magnet, else the link.
func magnetOrLink(it *gofeed.Item) string {
	for _, e := range it.Enclosures {
		if e == nil {
			continue
		}
		if strings.HasPrefix(e.URL, "magnet:") {
			return e.URL
		}
	}
	if strings.HasPrefix(it.Link, "magnet:") {
		return it.Link
	}
	if len(it.Enclosures) > 0 {
		return it.Enclosures[0].URL
	}
	return it.Link
}

// Items returns up to limit recent items (newest first).
func (s *Service) Items(limit int) []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > len(s.items) {
		limit = len(s.items)
	}
	out := make([]Item, limit)
	copy(out, s.items[:limit])
	return out
}

// Health snapshots feed health for the UI.
func (s *Service) Health() []FeedHealth {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]FeedHealth, 0, len(s.feeds))
	for _, h := range s.feeds {
		out = append(out, *h)
	}
	return out
}

// MatchPreview reports which items would match a candidate rule. Used by
// the rule editor in the TUI.
func (s *Service) MatchPreview(r config.RSSRule, limit int) []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Item{}
	for _, it := range s.items {
		if r.Feed != "" && r.Feed != it.FeedName {
			continue
		}
		if ruleMatches(r, it.Title) {
			out = append(out, it)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}
