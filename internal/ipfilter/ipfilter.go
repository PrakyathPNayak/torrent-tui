// Package ipfilter loads peer block lists in .p2p / .dat format and combines
// them with a session-only ban list. It produces an iplist.Ranger which
// anacrolix/torrent consumes via clientConfig.IPBlocklist.
package ipfilter

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/anacrolix/torrent/iplist"
)

// Filter implements iplist.Ranger. Safe for concurrent use.
type Filter struct {
	mu     sync.RWMutex
	list   *iplist.IPList
	banned map[string]struct{}
}

func New() *Filter {
	return &Filter{list: iplist.New(nil), banned: map[string]struct{}{}}
}

// LoadFile picks a parser based on the file extension and replaces the list.
// Supports .p2p, .p2p.gz, .dat, .dat.gz. Empty path clears the list.
func (f *Filter) LoadFile(path string) error {
	if path == "" {
		f.mu.Lock()
		f.list = iplist.New(nil)
		f.mu.Unlock()
		return nil
	}
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	var r io.Reader = fh
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(fh)
		if err != nil {
			return err
		}
		defer gz.Close()
		r = gz
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSuffix(path, ".gz")))
	var ranges []iplist.Range
	switch ext {
	case ".p2p":
		ranges, err = parseP2P(r)
	case ".dat":
		ranges, err = parseDAT(r)
	default:
		return errors.New("unsupported ipfilter format: " + ext)
	}
	if err != nil {
		return err
	}
	list := iplist.New(ranges)
	f.mu.Lock()
	f.list = list
	f.mu.Unlock()
	return nil
}

func (f *Filter) Ban(ip string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.banned[ip] = struct{}{}
}

func (f *Filter) Unban(ip string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.banned, ip)
}

func (f *Filter) Bans() []string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]string, 0, len(f.banned))
	for ip := range f.banned {
		out = append(out, ip)
	}
	return out
}

func (f *Filter) NumRanges() int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.list.NumRanges()
}

// Lookup satisfies iplist.Ranger. Bans are reported as a synthetic range.
func (f *Filter) Lookup(ip net.IP) (iplist.Range, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if _, ok := f.banned[ip.String()]; ok {
		return iplist.Range{First: ip, Last: ip, Description: "session-ban"}, true
	}
	return f.list.Lookup(ip)
}

func parseP2P(r io.Reader) ([]iplist.Range, error) {
	out := []iplist.Range{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rg, ok, err := iplist.ParseBlocklistP2PLine([]byte(line))
		if err != nil || !ok {
			continue
		}
		out = append(out, rg)
	}
	return out, sc.Err()
}

// parseDAT reads eMule-style lines. Blocked when access level < 128.
func parseDAT(r io.Reader) ([]iplist.Range, error) {
	out := []iplist.Range{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, ",", 3)
		if len(parts) < 2 {
			continue
		}
		dash := strings.SplitN(strings.TrimSpace(parts[0]), "-", 2)
		if len(dash) != 2 {
			continue
		}
		first := net.ParseIP(strings.TrimSpace(dash[0])).To4()
		last := net.ParseIP(strings.TrimSpace(dash[1])).To4()
		if first == nil || last == nil {
			continue
		}
		if isHigh(strings.TrimSpace(parts[1])) {
			continue
		}
		desc := ""
		if len(parts) == 3 {
			desc = strings.TrimSpace(parts[2])
		}
		out = append(out, iplist.Range{First: first, Last: last, Description: desc})
	}
	return out, sc.Err()
}

func isHigh(s string) bool {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
		if n > 1000 {
			return false
		}
	}
	return n >= 128
}
