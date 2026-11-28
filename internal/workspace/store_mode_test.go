package workspace

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// setUmask022 sets the process-wide umask, so tests using it must not run in
// parallel with tests that create files.
func setUmask022(t *testing.T) {
	t.Helper()
	old := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(old) })
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s mode = %04o, want %04o", path, got, want)
	}
}

func TestStore_Create_ModeNewDirAndFile(t *testing.T) {
	setUmask022(t)
	repo := newRepo(t, "api")
	parent := filepath.Join(t.TempDir(), "config")
	dir := filepath.Join(parent, "workspaces")

	if err := NewStore(dir).Create(context.Background(), Workspace{Name: "shop", Repos: []Repo{{Path: repo}}}); err != nil {
		t.Fatal(err)
	}

	assertMode(t, dir, 0o700)
	assertMode(t, parent, 0o700)
	assertMode(t, filepath.Join(dir, "shop.toml"), 0o600)
}

func TestStore_Create_ModeKeepsExistingDir(t *testing.T) {
	setUmask022(t)
	repo := newRepo(t, "api")
	dir := storeDir(t)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := NewStore(dir).Create(context.Background(), Workspace{Name: "shop", Repos: []Repo{{Path: repo}}}); err != nil {
		t.Fatal(err)
	}

	assertMode(t, dir, 0o755)
	assertMode(t, filepath.Join(dir, "shop.toml"), 0o600)
}

func TestStore_Update_ModeInPlaceAndRename(t *testing.T) {
	setUmask022(t)
	repo := newRepo(t, "api")
	s := NewStore(storeDir(t))
	createWorkspaces(t, s, Workspace{Name: "shop", Repos: []Repo{{Path: repo}}})
	w, err := s.Get("shop")
	if err != nil {
		t.Fatal(err)
	}

	w.DefaultAgent = "codex"
	if err := s.Update(context.Background(), "shop", w); err != nil {
		t.Fatal(err)
	}
	assertMode(t, s.path("shop"), 0o600)

	w.Name = "store"
	if err := s.Update(context.Background(), "shop", w); err != nil {
		t.Fatal(err)
	}
	assertMode(t, s.path("store"), 0o600)
}

func TestStore_Restore_ModeFile(t *testing.T) {
	setUmask022(t)
	repo := newRepo(t, "api")
	s := NewStore(storeDir(t))
	createWorkspaces(t, s, Workspace{Name: "shop", Repos: []Repo{{Path: repo}}})
	w, err := s.Get("shop")
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Restore("shop", w); err != nil {
		t.Fatal(err)
	}
	assertMode(t, s.path("shop"), 0o600)

	w.Name = "store"
	if err := s.Restore("shop", w); err != nil {
		t.Fatal(err)
	}
	assertMode(t, s.path("store"), 0o600)
}

func TestStore_Load_ModeKeepsExistingFileUntilUpdate(t *testing.T) {
	setUmask022(t)
	repo := newRepo(t, "api")
	s := NewStore(storeDir(t))
	createWorkspaces(t, s, Workspace{Name: "shop", Repos: []Repo{{Path: repo}}})
	if err := os.Chmod(s.path("shop"), 0o644); err != nil {
		t.Fatal(err)
	}

	w, err := s.Get("shop")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(); err != nil {
		t.Fatal(err)
	}
	assertMode(t, s.path("shop"), 0o644)

	if err := s.Update(context.Background(), "shop", w); err != nil {
		t.Fatal(err)
	}
	assertMode(t, s.path("shop"), 0o600)
}
