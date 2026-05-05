package torrentmaker

import (
	"os"
	"path/filepath"
)

// walkDir recursively visits all entries; isolated here to keep imports tidy.
func walkDir(root string, fn func(string, os.FileInfo)) error {
	return filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			fn(p, info)
		}
		return nil
	})
}
