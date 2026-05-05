# Stack Decision — LOCKED

**Stack: Go 1.26 + bubbletea (charmbracelet) + anacrolix/torrent**

## Rationale

1. **anacrolix/torrent** is the most complete pure-Go BitTorrent library. It already implements core BEPs we need: 3, 5 (DHT), 6 (Fast), 9 (magnet), 10 (extension protocol), 11 (PEX), 15 (UDP tracker), 19 (web seeds), 23 (compact), 29 (uTP), 41 (UT_metadata). MSE/PE supported. Web seeds supported. This saves us writing thousands of lines of protocol code.

2. **bubbletea + lipgloss + bubbles** for TUI: Elm-style architecture is well-suited to torrent state (constant updates from engine via channel → Msg). tmux-safe. Mature ecosystem.

3. **Go advantages**: single static binary, channels/goroutines map onto torrent event flow, fast iteration matters for spec scope.

4. **Rust + ratatui** rejected: native Rust torrent libs less complete than anacrolix; performance differential negligible for network/disk-bound torrent workloads.

## Locked Dependencies (initial)

- github.com/anacrolix/torrent
- github.com/charmbracelet/bubbletea
- github.com/charmbracelet/bubbles
- github.com/charmbracelet/lipgloss
- github.com/BurntSushi/toml
- github.com/mmcdole/gofeed

Final.
