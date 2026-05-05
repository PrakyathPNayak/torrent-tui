// Package search defines the search engine interface and ships a native
// Torznab indexer plus Jackett and Prowlarr adapters. A future loop adds a
// Python plugin host that registers as another Indexer implementation.
package search

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Result is a single torrent hit returned by an indexer.
type Result struct {
	Title       string
	Size        int64
	Seeders     int
	Leechers    int
	Source      string // indexer name
	Category    string
	URL         string // download link (.torrent or magnet)
	Magnet      string
	InfoHash    string
	PublishedAt time.Time
	Description string
}

// Indexer is anything that can be queried for torrent results.
type Indexer interface {
	// Name is human-readable, must be unique within an Engine.
	Name() string
	// Search streams results onto the channel and returns when done or ctx cancelled.
	Search(ctx context.Context, q Query, out chan<- Result) error
}

// Query is the search request.
type Query struct {
	Text     string
	Category string // normalized category id (e.g. "movies", "tv", "music"); "" = any
	Limit    int    // 0 = no limit
}

// Engine fans queries out to all enabled indexers and merges results.
type Engine struct {
	mu       sync.RWMutex
	indexers map[string]Indexer
	timeout  time.Duration
	client   *http.Client
}

func NewEngine(timeout time.Duration) *Engine {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &Engine{
		indexers: map[string]Indexer{},
		timeout:  timeout,
		client:   &http.Client{Timeout: timeout},
	}
}

func (e *Engine) Register(idx Indexer) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.indexers[idx.Name()] = idx
}

func (e *Engine) Unregister(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.indexers, name)
}

func (e *Engine) Indexers() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]string, 0, len(e.indexers))
	for k := range e.indexers {
		out = append(out, k)
	}
	return out
}

// Search runs query against all indexers in parallel. Results are streamed on
// the returned channel which closes when all indexers finish.
func (e *Engine) Search(ctx context.Context, q Query) <-chan Result {
	out := make(chan Result, 32)
	e.mu.RLock()
	indexers := make([]Indexer, 0, len(e.indexers))
	for _, idx := range e.indexers {
		indexers = append(indexers, idx)
	}
	e.mu.RUnlock()

	var wg sync.WaitGroup
	for _, idx := range indexers {
		wg.Add(1)
		go func(idx Indexer) {
			defer wg.Done()
			ctx2, cancel := context.WithTimeout(ctx, e.timeout)
			defer cancel()
			_ = idx.Search(ctx2, q, out)
		}(idx)
	}
	go func() { wg.Wait(); close(out) }()
	return out
}

// =====================================================================
// Native Torznab indexer (BEP-style RSS+attrs).
// =====================================================================

type Torznab struct {
	IndexerName string
	BaseURL     string // e.g. https://torznab.example.com/api
	APIKey      string
	Categories  map[string]string // normalized -> torznab cat IDs (csv)
	HTTPClient  *http.Client
}

func (t *Torznab) Name() string { return t.IndexerName }

func (t *Torznab) httpClient() *http.Client {
	if t.HTTPClient != nil {
		return t.HTTPClient
	}
	return http.DefaultClient
}

func (t *Torznab) Search(ctx context.Context, q Query, out chan<- Result) error {
	if t.BaseURL == "" {
		return fmt.Errorf("%s: no base URL", t.IndexerName)
	}
	u, err := url.Parse(t.BaseURL)
	if err != nil {
		return err
	}
	v := u.Query()
	v.Set("t", "search")
	v.Set("q", q.Text)
	if t.APIKey != "" {
		v.Set("apikey", t.APIKey)
	}
	if cat, ok := t.Categories[q.Category]; ok && cat != "" {
		v.Set("cat", cat)
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	u.RawQuery = v.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	resp, err := t.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: HTTP %d", t.IndexerName, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	return parseTorznab(body, t.IndexerName, out, ctx)
}

type torznabRSS struct {
	XMLName xml.Name `xml:"rss"`
	Channel struct {
		Items []torznabItem `xml:"item"`
	} `xml:"channel"`
}

type torznabItem struct {
	Title       string         `xml:"title"`
	GUID        string         `xml:"guid"`
	Link        string         `xml:"link"`
	PubDate     string         `xml:"pubDate"`
	Description string         `xml:"description"`
	Comments    string         `xml:"comments"`
	Size        int64          `xml:"size"`
	Enclosure   torznabEncl    `xml:"enclosure"`
	Attrs       []torznabAttr  `xml:"http://torznab.com/schema/attributes/v1 attr"`
}

type torznabEncl struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
}

type torznabAttr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

func parseTorznab(body []byte, source string, out chan<- Result, ctx context.Context) error {
	var rss torznabRSS
	if err := xml.Unmarshal(body, &rss); err != nil {
		return err
	}
	for _, it := range rss.Channel.Items {
		r := Result{
			Title:       strings.TrimSpace(it.Title),
			Source:      source,
			URL:         it.Link,
			Description: it.Description,
		}
		if r.URL == "" {
			r.URL = it.Enclosure.URL
		}
		if it.Size > 0 {
			r.Size = it.Size
		} else if it.Enclosure.Length > 0 {
			r.Size = it.Enclosure.Length
		}
		if pd, err := time.Parse(time.RFC1123Z, it.PubDate); err == nil {
			r.PublishedAt = pd
		}
		for _, a := range it.Attrs {
			switch a.Name {
			case "seeders":
				r.Seeders, _ = strconv.Atoi(a.Value)
			case "peers", "leechers":
				r.Leechers, _ = strconv.Atoi(a.Value)
			case "infohash":
				r.InfoHash = strings.ToLower(a.Value)
			case "magneturl":
				r.Magnet = a.Value
			case "category":
				r.Category = a.Value
			case "size":
				if r.Size == 0 {
					r.Size, _ = strconv.ParseInt(a.Value, 10, 64)
				}
			}
		}
		if r.Magnet == "" && r.InfoHash != "" {
			r.Magnet = "magnet:?xt=urn:btih:" + r.InfoHash + "&dn=" + url.QueryEscape(r.Title)
		}
		select {
		case out <- r:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// =====================================================================
// Jackett adapter — Jackett exposes a Torznab feed per indexer at
// /api/v2.0/indexers/<id>/results/torznab/api. Configure with one base URL
// pointing at the all-indexers aggregator: /api/v2.0/indexers/all/results/torznab.
// =====================================================================

func NewJackett(baseURL, apiKey string) *Torznab {
	if baseURL != "" && !strings.Contains(baseURL, "torznab") {
		baseURL = strings.TrimRight(baseURL, "/") + "/api/v2.0/indexers/all/results/torznab/api"
	}
	return &Torznab{
		IndexerName: "jackett",
		BaseURL:     baseURL,
		APIKey:      apiKey,
		Categories:  defaultTorznabCategories(),
	}
}

// NewProwlarr behaves the same as Jackett but defaults the path to Prowlarr's
// aggregated torznab endpoint.
func NewProwlarr(baseURL, apiKey string) *Torznab {
	if baseURL != "" && !strings.Contains(baseURL, "torznab") {
		baseURL = strings.TrimRight(baseURL, "/") + "/api/v1/search"
	}
	return &Torznab{
		IndexerName: "prowlarr",
		BaseURL:     baseURL,
		APIKey:      apiKey,
		Categories:  defaultTorznabCategories(),
	}
}

// defaultTorznabCategories normalizes our internal category names to torznab
// numeric ids (per Jackett conventions).
func defaultTorznabCategories() map[string]string {
	return map[string]string{
		"movies": "2000",
		"tv":     "5000",
		"music":  "3000",
		"books":  "8000",
		"games":  "1000,4000",
		"apps":   "4000",
		"anime":  "5070",
	}
}