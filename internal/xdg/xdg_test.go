package xdg

import (
	"path/filepath"
	"testing"
)

func TestDirs(t *testing.T) {
	home := t.TempDir()
	abs := t.TempDir()
	tests := []struct {
		name string
		fn   func() (string, error)
		env  string
		sub  string
	}{
		{"config", ConfigDir, "XDG_CONFIG_HOME", ".config"},
		{"state", StateDir, "XDG_STATE_HOME", ".local/state"},
		{"data", DataDir, "XDG_DATA_HOME", ".local/share"},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/env set", func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv(tt.env, abs)
			got, err := tt.fn()
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(abs, "wsm"); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
		t.Run(tt.name+"/env unset", func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv(tt.env, "")
			got, err := tt.fn()
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(home, tt.sub, "wsm"); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
		t.Run(tt.name+"/relative env ignored", func(t *testing.T) {
			t.Setenv("HOME", home)
			t.Setenv(tt.env, "relative/dir")
			got, err := tt.fn()
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(home, tt.sub, "wsm"); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}
