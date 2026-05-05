package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"torrent-tui/internal/config"
	"torrent-tui/internal/engine"
	"torrent-tui/internal/tui"
)

func main() {
	var (
		cfgPath  = flag.String("config", config.DefaultPath(), "path to config.toml")
		printCfg = flag.Bool("print-config", false, "print active config and exit")
		version  = flag.Bool("version", false, "print version and exit")
		headless = flag.Bool("headless", false, "run engine only, no TUI (for daemon/Web API mode)")
	)
	flag.Parse()

	if *version {
		fmt.Println("torrent-tui 0.1.0")
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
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

	if *headless {
		<-ctx.Done()
		eng.Close()
		return
	}

	m := tui.NewModel(mgr, eng)
	if err := tui.Run(m); err != nil {
		fmt.Fprintln(os.Stderr, "tui:", err)
		eng.Close()
		os.Exit(1)
	}
	eng.Close()
}

func signalContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	go func() { <-c; cancel() }()
	return ctx, cancel
}
