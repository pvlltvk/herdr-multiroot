package task

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// undoEnv is updateEnv on real workspace files: shop has the repos api and
// gone, and gone's directory is deleted after shop was saved.
func undoEnv(t *testing.T) (*Manager, *Store, *fakeHerdr, workspace.Workspace) {
	t.Helper()
	m, store, f := updateEnv(t, workspaceListJSON(t, "w1=shop"))
	files := workspace.NewStore(t.TempDir())
	gone := initRepo(t, "gone")
	original := workspace.Workspace{Name: "shop", Repos: []workspace.Repo{{Path: initRepo(t, "api")}, {Path: gone}}}
	if err := files.Create(context.Background(), original); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	saved, err := files.Get("shop")
	if err != nil {
		t.Fatal(err)
	}
	m.Workspaces = files
	return m, store, f, saved
}

func assertFileOnlyUnder(t *testing.T, m *Manager, name string, want workspace.Workspace, gone string) {
	t.Helper()
	got, err := m.Workspaces.Get(name)
	if err != nil {
		t.Fatalf("Get(%s) = %v, want the original back", name, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Get(%s) = %+v, want %+v", name, got, want)
	}
	if _, err := m.Workspaces.Get(gone); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("Get(%s) = %v, want ErrNotFound", gone, err)
	}
}

func TestUpdateWorkspace_UndoRestoresAFileThatNoLongerValidates(t *testing.T) {
	m, store, f, original := undoEnv(t)
	f.handlers["workspace rename"] = failWith([]byte(`{"error":{"code":"workspace_not_found","message":"gone"}}`))
	before := loadState(t, store)
	edited := original
	edited.Name, edited.Repos = "store", original.Repos[:1]

	if err := m.UpdateWorkspace(context.Background(), "shop", edited); err == nil {
		t.Fatal("expected the rename error")
	}

	assertFileOnlyUnder(t, m, "shop", original, "store")
	assertStateUnchanged(t, store, before)
}

func TestUpdateWorkspace_UndoRunsAfterTheContextExpired(t *testing.T) {
	m, store, f, original := undoEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.handlers["workspace rename"] = func([]string) ([]byte, error) {
		cancel()
		return nil, context.DeadlineExceeded
	}
	before := loadState(t, store)
	edited := original
	edited.Name, edited.Repos = "store", original.Repos[:1]

	if err := m.UpdateWorkspace(ctx, "shop", edited); err == nil {
		t.Fatal("expected the rename error")
	}

	assertFileOnlyUnder(t, m, "shop", original, "store")
	assertStateUnchanged(t, store, before)
}
