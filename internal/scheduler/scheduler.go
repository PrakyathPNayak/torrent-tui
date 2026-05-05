// Package scheduler runs cron-driven bandwidth profile switches between the
// "normal" and "alt" speed limits. Each rule is a 5-field crontab plus a
// mode; at every tick the rule's effect is reapplied.
//
// Rationale: a one-shot scheduler would mis-fire if the program is asleep or
// suspended at the rule's instant. Driving the toggle from a periodic poll
// means waking up and re-applying makes the system converge to the latest
// rule's intent regardless of clock skew.
package scheduler

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"torrent-tui/internal/config"
)

// Toggler applies the alt-speed flag to the engine and config.
type Toggler interface {
	SetAltSpeed(on bool)
}

// Service polls cron rules every minute and toggles alt-speed accordingly.
type Service struct {
	cfg    *config.Manager
	tog    Toggler
	parser cron.Parser
	stop   chan struct{}
	wg     sync.WaitGroup
}

func New(cfg *config.Manager, tog Toggler) *Service {
	return &Service{
		cfg:    cfg,
		tog:    tog,
		parser: cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow),
		stop:   make(chan struct{}),
	}
}

func (s *Service) Start(ctx context.Context) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.tick(time.Now())
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stop:
				return
			case now := <-t.C:
				s.tick(now)
			}
		}
	}()
}

func (s *Service) Stop() {
	close(s.stop)
	s.wg.Wait()
}

// tick re-evaluates all rules and applies the most recent matching one.
//
// Algorithm: for each rule, compute the previous fire-time relative to `now`.
// Whichever rule fired most recently wins. If no rule has ever fired (e.g.
// fresh start with all rules in the future), keep current state.
func (s *Service) tick(now time.Time) {
	cfg := s.cfg.Get().Speed
	if len(cfg.Schedule) == 0 {
		return
	}
	type fired struct {
		when time.Time
		mode string
	}
	var fires []fired
	for _, r := range cfg.Schedule {
		sched, err := s.parser.Parse(r.Cron)
		if err != nil {
			continue
		}
		// Search backward up to 24h to find the most recent fire.
		// cron.Schedule has Next() but not Prev(); we approximate by
		// stepping forward from a baseline 24h ago and keeping the last
		// one ≤ now.
		baseline := now.Add(-24 * time.Hour)
		var last time.Time
		for cur := sched.Next(baseline); !cur.After(now); cur = sched.Next(cur) {
			last = cur
		}
		if !last.IsZero() {
			fires = append(fires, fired{when: last, mode: r.Mode})
		}
	}
	if len(fires) == 0 {
		return
	}
	sort.Slice(fires, func(i, j int) bool { return fires[i].when.After(fires[j].when) })
	winner := fires[0]
	s.tog.SetAltSpeed(winner.mode == "alt")
}
