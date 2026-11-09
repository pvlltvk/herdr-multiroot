package task

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// failingUpdate makes Update of the wrapped source fail.
type failingUpdate struct {
	WorkspaceSource
	err error
}

func (f failingUpdate) Update(context.Context, string, workspace.Workspace) error { return f.err }

func renameCall(id, label string) []string {
	return []string{"workspace", "rename", id, label}
}

// updateEnv is removeEnv with herdr accepting renames and focus.
func updateEnv(t *testing.T, listed []byte) (*Manager, *Store, *fakeHerdr) {
	t.Helper()
	m, store, f := removeEnv(t, listed)
	f.handlers["workspace rename"] = replyWith([]byte(`{}`))
	f.handlers["workspace focus"] = replyWith(herdrFixture(t, "tab-focus.json"))
	return m, store, f
}

func renamedShop(name string) workspace.Workspace {
	w := shopWorkspace()
	w.Name = name
	return w
}

func assertWorkspaceFile(t *testing.T, m *Manager, name string, want workspace.Workspace) {
	t.Helper()
	got, err := m.Workspaces.Get(name)
	if err != nil {
		t.Fatalf("Get(%s) = %v", name, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Get(%s) = %+v, want %+v", name, got, want)
	}
}

func assertNoWorkspaceFile(t *testing.T, m *Manager, name string) {
	t.Helper()
	if _, err := m.Workspaces.Get(name); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("Get(%s) = %v, want ErrNotFound", name, err)
	}
}

func assertOpenFocuses(t *testing.T, m *Manager, f *fakeHerdr, name, id string) {
	t.Helper()
	f.calls = nil
	got, err := m.Open(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	if got != id {
		t.Fatalf("Open id = %q, want %q", got, id)
	}
	f.assertCalls(t, []string{"workspace", "list"}, []string{"workspace", "focus", id})
}

func TestUpdateWorkspace_SameNameSavesWithoutHerdr(t *testing.T) {
	m, store, f := updateEnv(t, workspaceListJSON(t, "w1=shop"))
	seedTasks(t, store, sampleTask("t1"))
	before := loadState(t, store)
	w := shopWorkspace()
	w.DefaultAgent = "codex"
	w.Isolate = true
	w.Repos = append(w.Repos, workspace.Repo{Path: "/src/shop-web"})
	f.calls = nil

	if err := m.UpdateWorkspace(context.Background(), "shop", w); err != nil {
		t.Fatal(err)
	}

	assertWorkspaceFile(t, m, "shop", w)
	assertStateUnchanged(t, store, before)
	f.assertCalls(t)
}

func TestUpdateWorkspace_RenameRelabelsOpenWorkspaceAndKeepsID(t *testing.T) {
	m, store, f := updateEnv(t, workspaceListJSON(t, "w1=shop"))
	f.calls = nil

	if err := m.UpdateWorkspace(context.Background(), "shop", renamedShop("store")); err != nil {
		t.Fatal(err)
	}

	assertWorkspaceFile(t, m, "store", renamedShop("store"))
	assertNoWorkspaceFile(t, m, "shop")
	st := loadState(t, store)
	if got := st.Workspaces["store"].HerdrWorkspaceID; got != "w1" {
		t.Errorf("stored id under store = %q, want w1", got)
	}
	if _, ok := st.Workspaces["shop"]; ok {
		t.Error("state still has an entry for shop")
	}
	f.assertCalls(t, []string{"workspace", "list"}, renameCall("w1", "store"))
}

func TestUpdateWorkspace_RenameOfClosedWorkspaceMovesStateOnly(t *testing.T) {
	tests := []struct {
		name   string
		listed []byte
	}{
		{"id not listed", workspaceListJSON(t, "w2=blog")},
		{"id listed under another label", workspaceListJSON(t, "w1=blog")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, store, f := updateEnv(t, tt.listed)
			f.calls = nil

			if err := m.UpdateWorkspace(context.Background(), "shop", renamedShop("store")); err != nil {
				t.Fatal(err)
			}

			assertWorkspaceFile(t, m, "store", renamedShop("store"))
			assertNoWorkspaceFile(t, m, "shop")
			st := loadState(t, store)
			if got := st.Workspaces["store"].HerdrWorkspaceID; got != "w1" {
				t.Errorf("stored id under store = %q, want w1", got)
			}
			if _, ok := st.Workspaces["shop"]; ok {
				t.Error("state still has an entry for shop")
			}
			f.assertCalls(t, []string{"workspace", "list"})
		})
	}
}

func TestUpdateWorkspace_RenameWithoutStateEntryNeedsNoHerdr(t *testing.T) {
	f := &fakeHerdr{handlers: map[string]herdrHandler{}}
	m, store := newOpenManager(t, f, shopWorkspace())
	before := loadState(t, store)

	if err := m.UpdateWorkspace(context.Background(), "shop", renamedShop("store")); err != nil {
		t.Fatal(err)
	}

	assertWorkspaceFile(t, m, "store", renamedShop("store"))
	assertNoWorkspaceFile(t, m, "shop")
	assertStateUnchanged(t, store, before)
	f.assertCalls(t)
}

func TestUpdateWorkspace_RenameWithTasksIsRefused(t *testing.T) {
	m, store, f := updateEnv(t, workspaceListJSON(t, "w1=shop"))
	seedTasks(t, store, sampleTask("t1"))
	before := loadState(t, store)
	f.calls = nil

	err := m.UpdateWorkspace(context.Background(), "shop", renamedShop("store"))

	if err == nil || !strings.Contains(err.Error(), "task") {
		t.Fatalf("err = %v, want a refusal mentioning tasks", err)
	}
	assertWorkspaceFile(t, m, "shop", shopWorkspace())
	assertNoWorkspaceFile(t, m, "store")
	assertStateUnchanged(t, store, before)
	f.assertCalls(t)
}

func TestUpdateWorkspace_TakenNameIsRefused(t *testing.T) {
	m, store, f := updateEnv(t, workspaceListJSON(t, "w1=shop"))
	blog := renamedShop("blog")
	m.Workspaces.(mapWorkspaces)["blog"] = blog
	before := loadState(t, store)
	f.calls = nil

	err := m.UpdateWorkspace(context.Background(), "shop", renamedShop("blog"))

	if !errors.Is(err, workspace.ErrExists) {
		t.Fatalf("err = %v, want ErrExists", err)
	}
	assertWorkspaceFile(t, m, "shop", shopWorkspace())
	assertWorkspaceFile(t, m, "blog", blog)
	assertStateUnchanged(t, store, before)
	f.assertCalls(t)
}

func TestUpdateWorkspace_UnknownWorkspace(t *testing.T) {
	m, store, f := updateEnv(t, workspaceListJSON(t, "w1=shop"))
	before := loadState(t, store)
	f.calls = nil

	err := m.UpdateWorkspace(context.Background(), "blog", renamedShop("store"))

	if !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	assertNoWorkspaceFile(t, m, "store")
	assertStateUnchanged(t, store, before)
	f.assertCalls(t)
}

func TestUpdateWorkspace_UndoesFileAndStateWhenHerdrRenameFails(t *testing.T) {
	m, store, f := updateEnv(t, workspaceListJSON(t, "w1=shop"))
	f.handlers["workspace rename"] = failWith([]byte(`{"id":"cli:workspace:rename","error":{"code":"workspace_not_found","message":"workspace w1 not found"}}`))
	original := shopWorkspace()
	original.Notes = "/notes/shop.md"
	original.Env = map[string]string{"FOO": "bar"}
	original.Repos[0].Setup = []string{"make deps"}
	m.Workspaces.(mapWorkspaces)["shop"] = original
	before := loadState(t, store)
	f.calls = nil

	edited := renamedShop("store")
	edited.DefaultAgent = "codex"
	if err := m.UpdateWorkspace(context.Background(), "shop", edited); err == nil {
		t.Fatal("expected error")
	}

	f.assertCalls(t, []string{"workspace", "list"}, renameCall("w1", "store"))
	assertWorkspaceFile(t, m, "shop", original)
	assertNoWorkspaceFile(t, m, "store")
	assertStateUnchanged(t, store, before)
	assertOpenFocuses(t, m, f, "shop", "w1")
}

func TestUpdateWorkspace_ChangesNothingWhenSavingTheFileFails(t *testing.T) {
	m, store, f := updateEnv(t, workspaceListJSON(t, "w1=shop"))
	m.Workspaces = failingUpdate{WorkspaceSource: m.Workspaces, err: errors.New("disk full")}
	before := loadState(t, store)
	f.calls = nil

	err := m.UpdateWorkspace(context.Background(), "shop", renamedShop("store"))

	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v, want the save error", err)
	}
	assertWorkspaceFile(t, m, "shop", shopWorkspace())
	assertNoWorkspaceFile(t, m, "store")
	assertStateUnchanged(t, store, before)
	f.assertCalls(t)
	assertOpenFocuses(t, m, f, "shop", "w1")
}

func TestUpdateWorkspace_RefreshesSidebarOfRenamedWorkspace(t *testing.T) {
	m, _, f := updateEnv(t, nil)
	label := "shop"
	f.handlers["workspace list"] = func([]string) ([]byte, error) { return workspaceListJSON(t, "w1="+label), nil }
	f.handlers["workspace rename"] = func(args []string) ([]byte, error) {
		label = args[3]
		return []byte(`{}`), nil
	}
	m.Sidebar = true
	f.calls = nil

	if err := m.UpdateWorkspace(context.Background(), "shop", renamedShop("store")); err != nil {
		t.Fatal(err)
	}

	reports := reportCalls(f)
	if len(reports) != 1 || reports[0][2] != "w1" {
		t.Fatalf("reports = %q, want one for w1", reports)
	}
}
