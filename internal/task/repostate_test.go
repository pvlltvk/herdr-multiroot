package task

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func TestRepoStates(t *testing.T) {
	clean := initRepo(t, "api")
	dirty := initRepo(t, "web")
	writeFile(t, filepath.Join(dirty, "README.md"), "edited\n")
	untracked := initRepo(t, "docs")
	writeFile(t, filepath.Join(untracked, "new.md"), "x\n")
	plain := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "gone")
	w := workspace.Workspace{Name: "shop", Repos: []workspace.Repo{
		{Path: clean, Name: "backend"}, {Path: dirty}, {Path: untracked}, {Path: plain}, {Path: gone},
	}}

	got := RepoStates(context.Background(), w)

	want := []RepoState{
		{Name: "backend", Path: clean, Branch: "main"},
		{Name: "web", Path: dirty, Branch: "main", Dirty: true},
		{Name: "docs", Path: untracked, Branch: "main", Dirty: true},
		{Name: "plain", Path: plain, Missing: true},
		{Name: "gone", Path: gone, Missing: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RepoStates =\n %+v\nwant\n %+v", got, want)
	}
}
