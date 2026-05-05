package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"torrent-tui/internal/api"
	"torrent-tui/internal/config"
	"torrent-tui/internal/engine"
	"torrent-tui/internal/hooks"
	"torrent-tui/internal/killswitch"
	"torrent-tui/internal/qbtimport"
	"torrent-tui/internal/rss"
	"torrent-tui/internal/scheduler"
	"torrent-tui/internal/stats"
	"torrent-tui/internal/tracker"
	"torrent-tui/internal/tui"
	"torrent-tui/internal/uilock"

	"golang.org/x/term"
)

func main() {
	var (
		cfgPath   = flag.String("config", config.DefaultPath(), "path to config.toml")
		printCfg  = flag.Bool("print-config", false, "print active config and exit")
		version   = flag.Bool("version", false, "print version and exit")
		headless  = flag.Bool("headless", false, "run engine only, no TUI (for daemon/Web API mode)")
		importQbt = flag.String("import-qbt", "", "import qBittorrent.ini and write to -config, then exit")
		setLock   = flag.Bool("set-ui-lock", false, "prompt for a UI-lock password, write its hash to -config, then exit")
	)
	flag.Parse()

	if *version {
		fmt.Println("torrent-tui 0.1.0")
		return
	}
	if *setLock {
		fmt.Fprint(os.Stderr, "new ui-lock password (empty to disable): ")
		pw, err := os.ReadFile("/dev/stdin")
		_ = pw
		_ = err
		// Use uilock helpers indirectly: fall back to plain stdin if not a tty.
		var hashed string
		if h, err := readPasswordOrEmpty(); err == nil {
			if h != "" {
				hashed = uilock.Hash(h)
			}
		}
		base, _ := config.Load(*cfgPath)
		if base == nil {
			base = config.Defaults()
		}
		base.Security.UILockHash = hashed
		if err := config.Save(*cfgPath, base); err != nil {
			fmt.Fprintln(os.Stderr, "save:", err)
			os.Exit(1)
		}
		if hashed == "" {
			fmt.Fprintln(os.Stderr, "ui-lock disabled")
		} else {
			fmt.Fprintln(os.Stderr, "ui-lock password set")
		}
		return
	}
	if *importQbt != "" {
		cfg, warns, err := qbtimport.Import(*importQbt)
		if err != nil {
			fmt.Fprintln(os.Stderr, "import:", err)
			os.Exit(1)
		}
		if err := config.Save(*cfgPath, cfg); err != nil {
			fmt.Fprintln(os.Stderr, "save:", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "imported qBittorrent.ini -> %s (%d unmapped keys)\n", *cfgPath, len(warns))
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	if !*headless && cfg.Security.UILockHash != "" {
		if err := uilock.Prompt(cfg.Security.UILockHash); err != nil {
			fmt.Fprintln(os.Stderr, "ui-lock:", err)
			os.Exit(1)
		}
	}
	if *printCfg {
		_ = config.Save("/dev/stdout", cfg)
		return
	}

	mgr := config.NewManager(*cfgPath, cfg)
	eng, err := engine.New(mgr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "engine:", err)
		os.Exit(1)
	}
	if n, err := eng.LoadAll(); err != nil {
		fmt.Fprintln(os.Stderr, "warn: state restore:", err)
	} else if n > 0 {
		fmt.Fprintf(os.Stderr, "restored %d torrent(s) from state\n", n)
	}

	ctx, cancel := signalContext()
	defer cancel()
	eng.Start(ctx)

	rssAdder := func(link string, opts rss.AddOptions) error {
		eopts := engine.AddOptions{
			SavePath:    opts.SavePath,
			Category:    opts.Category,
			Tags:        opts.Tags,
			StartPaused: opts.StartPaused,
		}
		_, err := eng.AddMagnet(link, eopts)
		return err
	}
	rssSvc := rss.New(mgr, rssAdder)
	rssSvc.Start(ctx)

	apiSrv := api.New(mgr, eng)
	if err := apiSrv.Start(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "warn: webapi:", err)
	}
	hk := hooks.New(mgr, eng)
	hk.Start(ctx)

	st, err := stats.New(cfg.General.DataDir, eng)
	if err != nil {
		fmt.Fprintln(os.Stderr, "warn: stats:", err)
	} else {
		st.Start(5*time.Second, 30*time.Second)
	}

	sched := scheduler.New(mgr, eng)
	sched.Start(ctx)

	var ks *killswitch.Watcher
	if cfg.Network.KillSwitch {
		ks = killswitch.New(eng, cfg.Network.KillSwitchIface)
		ks.Start(ctx)
	}

	var trk *tracker.Tracker
	if cfg.Tracker.Enabled {
		trk = tracker.New(tracker.Config{
			Bind:         cfg.Tracker.Bind,
			Interval:     time.Duration(cfg.Tracker.IntervalSecs) * time.Second,
			MinInterval:  time.Duration(cfg.Tracker.MinIntervalSecs) * time.Second,
			MaxStaleness: time.Duration(cfg.Tracker.MaxStalenessSecs) * time.Second,
		})
		if err := trk.Start(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "warn: tracker:", err)
			trk = nil
		}
	}

	if *headless {
		<-ctx.Done()
		if st != nil {
			st.Stop()
		}
		if ks != nil {
			ks.Stop()
		}
		sched.Stop()
		hk.Stop()
		rssSvc.Stop()
		eng.Close()
		return
	}

	m := tui.NewModel(mgr, eng)
	m.SetRSS(rssSvc)
	if st != nil {
		m.SetStats(st)
	}
	if err := tui.Run(m); err != nil {
		fmt.Fprintln(os.Stderr, "tui:", err)
		if st != nil {
			st.Stop()
		}
		if ks != nil {
			ks.Stop()
		}
		sched.Stop()
		hk.Stop()
		rssSvc.Stop()
		eng.Close()
		os.Exit(1)
	}
	if st != nil {
		st.Stop()
	}
	if ks != nil {
		ks.Stop()
	}
	sched.Stop()
	hk.Stop()
	rssSvc.Stop()
	eng.Close()
}

func signalContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	go func() { <-c; cancel() }()
	return ctx, cancel
}

// readPasswordOrEmpty asks for a password without echoing. Empty input is
// returned as "" rather than an error so the caller can use that to disable
// the UI lock.
func readPasswordOrEmpty() (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", nil
	}
	pw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	return string(pw), nil
}
