// Package uilock implements an interactive password gate used before the TUI
// starts. The hashed password is stored in config; the user types their
// passphrase at the terminal (echo off) and we compare a SHA-256 hex digest.
//
// SHA-256 is sufficient for a local UI lock; this is not a remote
// authentication boundary. The Web API uses real Basic Auth + API key.
package uilock

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"golang.org/x/term"
)

// Hash returns the SHA-256 hex digest used by both Set and Verify so the on-
// disk format is stable across processes.
func Hash(pass string) string {
	sum := sha256.Sum256([]byte(pass))
	return hex.EncodeToString(sum[:])
}

// Prompt blocks on stdin until the user enters a password matching expected.
// It echoes nothing. After three wrong attempts it returns an error so the
// caller can exit with a non-zero status.
func Prompt(expected string) error {
	if expected == "" {
		return nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("ui-lock requires a terminal")
	}
	for attempt := 0; attempt < 3; attempt++ {
		fmt.Fprint(os.Stderr, "torrent-tui locked, password: ")
		pw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return err
		}
		if Hash(string(pw)) == expected {
			return nil
		}
		fmt.Fprintln(os.Stderr, "incorrect")
	}
	return errors.New("too many failed attempts")
}
