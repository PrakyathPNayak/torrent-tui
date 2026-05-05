package engine

import "github.com/anacrolix/torrent"

func priorityName(p torrent.PiecePriority) string {
	switch p {
	case torrent.PiecePriorityNone:
		return "none"
	case torrent.PiecePriorityHigh:
		return "high"
	case torrent.PiecePriorityNow:
		return "now"
	default:
		return "normal"
	}
}

func parsePriority(name string) torrent.PiecePriority {
	switch name {
	case "none":
		return torrent.PiecePriorityNone
	case "high":
		return torrent.PiecePriorityHigh
	case "now":
		return torrent.PiecePriorityNow
	default:
		return torrent.PiecePriorityNormal
	}
}
