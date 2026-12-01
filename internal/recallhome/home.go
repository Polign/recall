// Package recallhome says where Recall keeps its own files on this machine.
// It is shared by the local backend (configuration and data) and the model
// package (downloaded models), which cannot import each other.
package recallhome

import (
	"errors"
	"os"
	"path/filepath"
)

// Home is the directory Recall keeps its configuration and, when nothing
// names a database, its memory in: $RECALL_HOME, else $XDG_DATA_HOME/recall,
// else ~/.local/share/recall.
//
// When $RECALL_HOME is not set, a setup saved in the default before 0.23.0,
// ~/.config/polign/recall, is the home, so an upgrade finds the memory it
// kept there. Nothing is moved. $POLIGN_RECALL_HOME is not read; see Check.
//
// It returns "" when the user's home directory is unknown, rather than a
// relative path that would scatter configuration and a private key wherever
// the command happened to run.
func Home() string {
	if dir := os.Getenv("RECALL_HOME"); dir != "" {
		return dir
	}
	if old := LegacyHome(); old != "" {
		if _, err := os.Stat(filepath.Join(old, "config.json")); err == nil {
			return old
		}
	}
	if data := os.Getenv("XDG_DATA_HOME"); data != "" {
		return filepath.Join(data, "recall")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "recall")
}

// Check is an error when only $POLIGN_RECALL_HOME, removed in 0.28.0, names
// the home. Using another directory instead would hide the memory kept there
// and forget a choice to turn usage statistics off.
func Check() error {
	if os.Getenv("RECALL_HOME") == "" && os.Getenv("POLIGN_RECALL_HOME") != "" {
		return errors.New("POLIGN_RECALL_HOME is no longer read (removed in 0.28.0); set RECALL_HOME to the same directory instead")
	}
	return nil
}

// LegacyHome is where setups before 0.23.0 lived, ~/.config/polign/recall,
// or "" when the user's home directory is unknown.
func LegacyHome() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "polign", "recall")
}
