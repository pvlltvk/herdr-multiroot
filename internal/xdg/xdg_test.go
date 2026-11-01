package xdg

import (
	"path/filepath"
	"testing"
)

func TestDirs(t *testing.T) {
	home := t.TempDir()
	abs := t.TempDir()
	plugin := t.TempDir()
	tests := []struct {
		name      string
		fn        func() (string, error)
		pluginEnv string
		env       string
		sub       string
		kind      string
	}{
		{"config", ConfigDir, "HERDR_PLUGIN_CONFIG_DIR", "XDG_CONFIG_HOME", ".config", "config"},
		{"state", StateDir, "HERDR_PLUGIN_STATE_DIR", "XDG_STATE_HOME", ".local/state", ""},
		{"data", DataDir, "", "XDG_DATA_HOME", ".local/share", ""},
	}
	for _, tt := range tests {
		// setup clears the plugin env so the cases stay hermetic.
		setup := func(t *testing.T, xdgValue string) {
			t.Helper()
			t.Setenv("HOME", home)
			t.Setenv("HERDR_PLUGIN_ID", "")
			t.Setenv("HERDR_PLUGIN_CONFIG_DIR", "")
			t.Setenv("HERDR_PLUGIN_STATE_DIR", "")
			t.Setenv(tt.env, xdgValue)
		}
		check := func(t *testing.T, want string) {
			t.Helper()
			got, err := tt.fn()
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		}
		fromXDG := filepath.Join(abs, "herdr", "plugins", tt.kind, "multiroot")
		fromHome := filepath.Join(home, tt.sub, "herdr", "plugins", tt.kind, "multiroot")

		t.Run(tt.name+"/env set", func(t *testing.T) {
			setup(t, abs)
			check(t, fromXDG)
		})
		t.Run(tt.name+"/env unset", func(t *testing.T) {
			setup(t, "")
			check(t, fromHome)
		})
		t.Run(tt.name+"/relative env ignored", func(t *testing.T) {
			setup(t, "relative/dir")
			check(t, fromHome)
		})
		if tt.pluginEnv == "" {
			continue
		}
		t.Run(tt.name+"/plugin env honoured", func(t *testing.T) {
			setup(t, abs)
			t.Setenv("HERDR_PLUGIN_ID", "multiroot")
			t.Setenv(tt.pluginEnv, plugin)
			check(t, plugin)
		})
		t.Run(tt.name+"/plugin env ignored for another plugin", func(t *testing.T) {
			setup(t, abs)
			t.Setenv("HERDR_PLUGIN_ID", "other")
			t.Setenv(tt.pluginEnv, plugin)
			check(t, fromXDG)
		})
		t.Run(tt.name+"/plugin env ignored without plugin id", func(t *testing.T) {
			setup(t, abs)
			t.Setenv(tt.pluginEnv, plugin)
			check(t, fromXDG)
		})
		t.Run(tt.name+"/relative plugin env ignored", func(t *testing.T) {
			setup(t, abs)
			t.Setenv("HERDR_PLUGIN_ID", "multiroot")
			t.Setenv(tt.pluginEnv, "relative/dir")
			check(t, fromXDG)
		})
	}
}
