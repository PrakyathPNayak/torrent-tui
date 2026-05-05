package main

import (
	"flag"
	"fmt"
	"os"

	"torrent-tui/internal/config"
)

func main() {
	var (
		cfgPath = flag.String("config", config.DefaultPath(), "path to config.toml")
		printCfg = flag.Bool("print-config", false, "print the active config and exit")
		version  = flag.Bool("version", false, "print version and exit")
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
	_ = mgr // engine + TUI will consume this in subsequent loops
	fmt.Fprintf(os.Stderr, "torrent-tui: scaffold only — engine + TUI not yet wired (config loaded from %s)\n", *cfgPath)
}
