package task

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func clearReposReport(ws string) []string {
	return []string{"workspace", "report-metadata", ws, "--source", "multiroot", "--seq", sidebarSeq, "--clear-token", "repos"}
}

// removeEnv is a manager whose workspace shop was opened as herdr workspace
// w1; herdr answers workspace list with listed and accepts reports.
func removeEnv(t *testing.T, listed []byte) (*Manager, *Store, *fakeHerdr) {
	t.Helper()
	f := &fakeHerdr{handlers: map[string]herdrHandler{
		"workspace list":            func([]string) ([]byte, error) { return listed, nil },
		"workspace report-metadata": func([]string) ([]byte, error) { return []byte(`{}`), nil },
	}}
	m, store := newOpenManager(t, f, shopWorkspace())
	m.Now = func() time.Time { return startNow }
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m, store, f
}

func assertWorkspaceForgotten(t *testing.T, m *Manager, store *Store) {
	t.Helper()
	if _, err := m.Workspaces.Get("shop"); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("Get(shop) after remove = %v, want ErrNotFound", err)
	}
	if _, ok := loadState(t, store).Workspaces["shop"]; ok {
		t.Error("state still has an entry for shop")
	}
}

func TestRemoveWorkspace_ClearsReposWhenOpen(t *testing.T) {
	m, store, f := removeEnv(t, workspaceListJSON(t, "w1=shop"))

	if err := m.RemoveWorkspace(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}

	assertWorkspaceForgotten(t, m, store)
	assertReports(t, f, clearReposReport("w1"))
}

func TestRemoveWorkspace_NotOpenReportsNothing(t *testing.T) {
	m, store, f := removeEnv(t, workspaceListJSON(t, "w1=blog"))

	if err := m.RemoveWorkspace(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}

	assertWorkspaceForgotten(t, m, store)
	assertReports(t, f)
}

func TestRemoveWorkspace_WithoutHerdr(t *testing.T) {
	m, store, _ := removeEnv(t, nil)
	m.Herdr = nil

	if err := m.RemoveWorkspace(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}

	assertWorkspaceForgotten(t, m, store)
}

func TestRemoveWorkspace_FailingHerdrDoesNotFailTheRemoval(t *testing.T) {
	m, store, f := removeEnv(t, nil)
	f.handlers["workspace list"] = func([]string) ([]byte, error) { return nil, errors.New("herdr is down") }

	if err := m.RemoveWorkspace(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}

	assertWorkspaceForgotten(t, m, store)
}

func TestRemoveWorkspace_RefusesWithTasks(t *testing.T) {
	m, store, f := removeEnv(t, workspaceListJSON(t, "w1=shop"))
	seedTasks(t, store, sampleTask("t1"))
	before := loadState(t, store)

	err := m.RemoveWorkspace(context.Background(), "shop")

	if err == nil || !strings.Contains(err.Error(), "task") {
		t.Fatalf("err = %v, want a refusal mentioning tasks", err)
	}
	if _, err := m.Workspaces.Get("shop"); err != nil {
		t.Errorf("workspace removed despite tasks: %v", err)
	}
	assertStateUnchanged(t, store, before)
	f.assertCalls(t)
}

func TestRemoveWorkspace_Unknown(t *testing.T) {
	m, _, _ := removeEnv(t, nil)

	if err := m.RemoveWorkspace(context.Background(), "blog"); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
