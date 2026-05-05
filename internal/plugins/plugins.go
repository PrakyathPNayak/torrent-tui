// Package plugins runs Python search plugins as sandboxed subprocesses and
// adapts each one as a search.Indexer. Plugins receive a JSON request on
// stdin and stream JSON results on stdout, one per line. They are killed if
// they exceed a wall-clock or memory limit.
//
// The protocol is intentionally simpler than qBittorrent's nova3: plugins
// only need to read one JSON request and emit JSONL on stdout. A small
// shim could translate qBittorrent plugins to this protocol; that's a
// future loop.
package plugins

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"torrent-tui/internal/search"
)

// Plugin describes a single Python plugin file.
type Plugin struct {
	PluginName string
	Path       string
	TimeoutSec int
	MemLimitMB int
}

// pythonExe selects an interpreter. Plugins are pinned to python3.
func pythonExe() string {
	for _, c := range []string{"python3", "python"} {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return ""
}

// Search satisfies search.Indexer. It launches python3 against the plugin
// path with a JSON request on stdin and parses one JSON object per line
// from stdout. Plugins are killed when ctx ends or after TimeoutSec.
func (p *Plugin) Search(ctx context.Context, q search.Query, out chan<- search.Result) error {
	exe := pythonExe()
	if exe == "" {
		return errors.New("python3 not found")
	}
	to := time.Duration(p.TimeoutSec) * time.Second
	if to <= 0 {
		to = 30 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, to)
	defer cancel()

	cmd := exec.CommandContext(cctx, exe, "-I", "-S", "-u", p.Path)
	cmd.Env = []string{
		"PATH=/usr/bin:/bin",
		"PYTHONDONTWRITEBYTECODE=1",
		"LANG=C.UTF-8",
	}
	// Prevent the plugin from inheriting the parent's TTY/file descriptors.
	cmd.Stderr = io.Discard

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	applyResourceLimits(cmd, p.MemLimitMB)

	if err := cmd.Start(); err != nil {
		return err
	}

	req, _ := json.Marshal(map[string]any{
		"text":     q.Text,
		"category": q.Category,
		"limit":    q.Limit,
	})
	go func() {
		_, _ = stdin.Write(append(req, '\n'))
		_ = stdin.Close()
	}()

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var r search.Result
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			continue
		}
		if r.Source == "" {
			r.Source = p.PluginName
		}
		select {
		case <-cctx.Done():
			break
		case out <- r:
		}
	}
	_ = cmd.Wait()
	if cctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("plugin %s timed out", p.PluginName)
	}
	return nil
}

func (p *Plugin) Name() string { return p.PluginName }

// LoadDir discovers plugins. Each plugin is a .py file under dir whose first
// line is `# torrent-tui plugin: <Name>`. Files lacking that header are
// skipped so users can keep helper modules in the same directory.
func LoadDir(dir string) ([]*Plugin, error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []*Plugin{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".py") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		name := pluginName(path)
		if name == "" {
			continue
		}
		out = append(out, &Plugin{PluginName: name, Path: path})
	}
	return out, nil
}

// pluginName reads the magic comment from the file's first non-blank line.
func pluginName(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	const magic = "# torrent-tui plugin:"
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, magic) {
			return strings.TrimSpace(strings.TrimPrefix(line, magic))
		}
		return ""
	}
	return ""
}

// Manager owns the loaded plugins for hot-reload at runtime.
type Manager struct {
	mu      sync.RWMutex
	dir     string
	plugins []*Plugin
}

func NewManager(dir string) *Manager { return &Manager{dir: dir} }

func (m *Manager) Reload() error {
	plugs, err := LoadDir(m.dir)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.plugins = plugs
	m.mu.Unlock()
	return nil
}

func (m *Manager) Plugins() []*Plugin {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]*Plugin(nil), m.plugins...)
}
