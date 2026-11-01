// Package xdg resolves wsm's XDG base directories.
package xdg

import (
	"os"
	"path/filepath"
)

// ConfigDir is $XDG_CONFIG_HOME/wsm, defaulting to ~/.config/wsm.
func ConfigDir() (string, error) { return dir("XDG_CONFIG_HOME", ".config") }

// StateDir is $XDG_STATE_HOME/wsm, defaulting to ~/.local/state/wsm.
func StateDir() (string, error) { return dir("XDG_STATE_HOME", filepath.Join(".local", "state")) }

// DataDir is $XDG_DATA_HOME/wsm, defaulting to ~/.local/share/wsm.
func DataDir() (string, error) { return dir("XDG_DATA_HOME", filepath.Join(".local", "share")) }

// The XDG spec says relative values are invalid and must be ignored.
func dir(env, fallback string) (string, error) {
	if v := os.Getenv(env); filepath.IsAbs(v) {
		return filepath.Join(v, "wsm"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, fallback, "wsm"), nil
}
