package main

import (
	"regexp"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestVersion_MatchesPluginManifest(t *testing.T) {
	var manifest struct {
		Version string `toml:"version"`
	}
	if _, err := toml.DecodeFile("../../herdr-plugin.toml", &manifest); err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if manifest.Version != version {
		t.Errorf("herdr-plugin.toml version %q, multiroot version %q", manifest.Version, version)
	}
}

func TestVersion_IsMajorMinorPatch(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(version) {
		t.Errorf("multiroot version %q is not MAJOR.MINOR.PATCH", version)
	}
}
