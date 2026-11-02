package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func gitInit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return dir
}

func TestIsWorkTree(t *testing.T) {
	repo := gitInit(t)
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		dir  string
		want bool
	}{
		{"repository root", repo, true},
		{"subdirectory of a repository", sub, true},
		{"plain directory", t.TempDir(), false},
		{"missing path", filepath.Join(t.TempDir(), "nope"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := IsWorkTree(context.Background(), tt.dir)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("IsWorkTree(%q) = %v, want %v", tt.dir, got, tt.want)
			}
		})
	}
}

func TestTopLevel(t *testing.T) {
	repo := gitInit(t)
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{repo, sub} {
		got, err := TopLevel(context.Background(), dir)
		if err != nil {
			t.Fatalf("TopLevel(%s): %v", dir, err)
		}
		if got != want {
			t.Errorf("TopLevel(%s) = %q, want %q", dir, got, want)
		}
	}
	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "nope")} {
		if got, err := TopLevel(context.Background(), dir); err == nil {
			t.Errorf("TopLevel(%s) = %q, want an error", dir, got)
		}
	}
}
