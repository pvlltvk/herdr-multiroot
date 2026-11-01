// Package xdg resolves the config, state and data directories of the
// multiroot herdr plugin.
package xdg

import (
	"os"
	"path/filepath"
)

// PluginID is the herdr plugin id from herdr-plugin.toml.
const PluginID = "multiroot"

// ConfigDir is herdr's plugin config dir:
// $XDG_CONFIG_HOME/herdr/plugins/config/multiroot, defaulting to
// ~/.config/herdr/plugins/config/multiroot.
func ConfigDir() (string, error) {
	return dir("HERDR_PLUGIN_CONFIG_DIR", "XDG_CONFIG_HOME", ".config", "config")
}

// StateDir is herdr's plugin state dir: $XDG_STATE_HOME/herdr/plugins/multiroot,
// defaulting to ~/.local/state/herdr/plugins/multiroot.
func StateDir() (string, error) {
	return dir("HERDR_PLUGIN_STATE_DIR", "XDG_STATE_HOME", filepath.Join(".local", "state"), "")
}

// DataDir is $XDG_DATA_HOME/herdr/plugins/multiroot, defaulting to
// ~/.local/share/herdr/plugins/multiroot. herdr has no plugin data dir, so
// there is no override.
func DataDir() (string, error) {
	return dir("", "XDG_DATA_HOME", filepath.Join(".local", "share"), "")
}

func dir(pluginEnv, xdgEnv, fallback, kind string) (string, error) {
	// herdr sets HERDR_PLUGIN_* for the plugin that spawned the process; they
	// point at another plugin's dirs when the binary runs inside one.
	if v := os.Getenv(pluginEnv); pluginEnv != "" && os.Getenv("HERDR_PLUGIN_ID") == PluginID && filepath.IsAbs(v) {
		return v, nil
	}
	// The XDG spec says relative values are invalid and must be ignored.
	base := os.Getenv(xdgEnv)
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, fallback)
	}
	return filepath.Join(base, "herdr", "plugins", kind, PluginID), nil
}
