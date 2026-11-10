package task

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

type mapWorkspaces map[string]workspace.Workspace

var errWorkspaceMissing = workspace.ErrNotFound

func (m mapWorkspaces) Get(name string) (workspace.Workspace, error) {
	w, ok := m[name]
	if !ok {
		return workspace.Workspace{}, errWorkspaceMissing
	}
	return w, nil
}

func (m mapWorkspaces) List() ([]workspace.Workspace, error) {
	list := slices.Collect(maps.Values(m))
	slices.SortFunc(list, func(a, b workspace.Workspace) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

func (m mapWorkspaces) Remove(name string) error {
	if _, ok := m[name]; !ok {
		return errWorkspaceMissing
	}
	delete(m, name)
	return nil
}

func (m mapWorkspaces) Update(_ context.Context, oldName string, w workspace.Workspace) error {
	if _, ok := m[oldName]; !ok {
		return errWorkspaceMissing
	}
	if _, taken := m[w.Name]; taken && w.Name != oldName {
		return fmt.Errorf("%w: %s", workspace.ErrExists, w.Name)
	}
	delete(m, oldName)
	m[w.Name] = w
	return nil
}

func (m mapWorkspaces) Restore(current string, w workspace.Workspace) error {
	delete(m, current)
	m[w.Name] = w
	return nil
}

func shopWorkspace() workspace.Workspace {
	return workspace.Workspace{
		Name:  "shop",
		Repos: []workspace.Repo{{Path: "/src/shop"}, {Path: "/src/shop-api"}},
	}
}

func newOpenManager(t *testing.T, f *fakeHerdr, ws workspace.Workspace) (*Manager, *Store) {
	t.Helper()
	store := NewStore(t.TempDir())
	return &Manager{
		Store:      store,
		Workspaces: mapWorkspaces{ws.Name: ws},
		Herdr:      f.client(),
	}, store
}

func seedHerdrID(t *testing.T, s *Store, name, id string) {
	t.Helper()
	err := s.Update(func(st *State) error {
		st.Workspaces[name] = WorkspaceState{HerdrWorkspaceID: id}
		st.Tasks = append(st.Tasks, sampleTask("t1"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func loadState(t *testing.T, s *Store) *State {
	t.Helper()
	st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func assertStateUnchanged(t *testing.T, s *Store, before *State) {
	t.Helper()
	if after := loadState(t, s); !reflect.DeepEqual(after, before) {
		t.Fatalf("state changed: got %+v, want %+v", after, before)
	}
}

func createHandlers(t *testing.T) map[string]herdrHandler {
	t.Helper()
	return map[string]herdrHandler{
		"workspace create": replyWith(herdrFixture(t, "workspace-create.json")),
		"workspace list":   replyWith(herdrFixture(t, "workspace-list.json")),
		"workspace focus":  replyWith(herdrFixture(t, "tab-focus.json")),
		"workspace close":  replyWith(herdrFixture(t, "workspace-close.json")),
		"tab rename":       replyWith(herdrFixture(t, "tab-rename.json")),
	}
}

func TestOpen_CreatesAndRenamesHomeTab_WhenNoStoredID(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	m, store := newOpenManager(t, f, shopWorkspace())

	id, err := m.Open(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	if id != "w1" {
		t.Fatalf("id = %q, want w1", id)
	}
	f.assertCalls(t,
		[]string{"workspace", "create", "--cwd", "/src/shop", "--label", "shop"},
		[]string{"tab", "rename", "w1:t1", "home"},
	)
	if got := loadState(t, store).Workspaces["shop"].HerdrWorkspaceID; got != "w1" {
		t.Fatalf("stored id = %q, want w1", got)
	}
}

func TestOpen_PassesSortedEnv_WhenWorkspaceHasEnv(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	ws := shopWorkspace()
	ws.Env = map[string]string{"B": "2", "A": "1", "C": "x=y"}
	m, _ := newOpenManager(t, f, ws)

	if _, err := m.Open(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	f.assertCalls(t,
		[]string{"workspace", "create", "--cwd", "/src/shop", "--label", "shop", "--env", "A=1", "--env", "B=2", "--env", "C=x=y"},
		[]string{"tab", "rename", "w1:t1", "home"},
	)
}

func TestOpen_ExpandsHomeInCwd_WhenPrimaryPathUsesTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	f := &fakeHerdr{handlers: createHandlers(t)}
	ws := workspace.Workspace{Name: "shop", Repos: []workspace.Repo{{Path: "~/code/shop"}}}
	m, _ := newOpenManager(t, f, ws)

	if _, err := m.Open(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	f.assertCalls(t,
		[]string{"workspace", "create", "--cwd", filepath.Join(home, "code", "shop"), "--label", "shop"},
		[]string{"tab", "rename", "w1:t1", "home"},
	)
}

func TestOpen_FocusesStoredWorkspace_WhenStillListed(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	m, store := newOpenManager(t, f, shopWorkspace())
	seedHerdrID(t, store, "shop", "w1")
	before := loadState(t, store)

	id, err := m.Open(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	if id != "w1" {
		t.Fatalf("id = %q, want w1", id)
	}
	f.assertCalls(t,
		[]string{"workspace", "list"},
		[]string{"workspace", "focus", "w1"},
	)
	assertStateUnchanged(t, store, before)
}

func TestOpen_RecreatesWorkspace_WhenStoredIDNotListed(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	m, store := newOpenManager(t, f, shopWorkspace())
	seedHerdrID(t, store, "shop", "w9")

	id, err := m.Open(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	if id != "w1" {
		t.Fatalf("id = %q, want w1", id)
	}
	f.assertCalls(t,
		[]string{"workspace", "list"},
		[]string{"workspace", "create", "--cwd", "/src/shop", "--label", "shop"},
		[]string{"tab", "rename", "w1:t1", "home"},
	)
	st := loadState(t, store)
	if got := st.Workspaces["shop"].HerdrWorkspaceID; got != "w1" {
		t.Fatalf("stored id = %q, want w1", got)
	}
	if len(st.Tasks) != 1 {
		t.Fatalf("tasks = %d, want the seeded task kept", len(st.Tasks))
	}
}

func TestOpen_RecreatesWorkspace_WhenStoredIDHasAnotherLabel(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	f.handlers["workspace list"] = replyWith(workspaceListJSON(t, "w1=blog"))
	f.handlers["workspace create"] = replyWith(bytes.ReplaceAll(herdrFixture(t, "workspace-create.json"), []byte("w1"), []byte("w2")))
	m, store := newOpenManager(t, f, shopWorkspace())
	seedHerdrID(t, store, "shop", "w1")

	id, err := m.Open(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	if id != "w2" {
		t.Fatalf("id = %q, want w2", id)
	}
	f.assertCalls(t,
		[]string{"workspace", "list"},
		[]string{"workspace", "create", "--cwd", "/src/shop", "--label", "shop"},
		[]string{"tab", "rename", "w2:t1", "home"},
	)
	if got := loadState(t, store).Workspaces["shop"].HerdrWorkspaceID; got != "w2" {
		t.Fatalf("stored id = %q, want w2", got)
	}
}

func TestOpen_ForgetsTaskTabs_WhenWorkspaceIsRecreated(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	m, store := newOpenManager(t, f, shopWorkspace())
	other := statusTask("blog", "b", "w2", "w2:t2", "w2:p2")
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w9"}
		st.Tasks = append(st.Tasks, statusTask("shop", "a", "w9", "w9:t2", "w9:p2"), other)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.Open(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	st := loadState(t, store)
	if got := st.Find("shop", "a"); got == nil || got.Herdr != (HerdrRef{}) {
		t.Fatalf("shop/a = %+v, want kept with herdr ids cleared", got)
	}
	if got := st.Find("blog", "b"); got == nil || got.Herdr != other.Herdr {
		t.Fatalf("blog/b = %+v, want herdr ids kept", got)
	}
}

func TestOpen_ClosesNewWorkspace_WhenTabRenameFails(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	f.handlers["tab rename"] = failWith([]byte(`{"id":"cli:tab:rename","error":{"code":"tab_not_found","message":"tab w1:t1 not found"}}`))
	m, store := newOpenManager(t, f, shopWorkspace())
	before := loadState(t, store)

	_, err := m.Open(context.Background(), "shop")
	if err == nil {
		t.Fatal("expected error")
	}
	f.assertCalls(t,
		[]string{"workspace", "create", "--cwd", "/src/shop", "--label", "shop"},
		[]string{"tab", "rename", "w1:t1", "home"},
		[]string{"workspace", "close", "w1"},
	)
	assertStateUnchanged(t, store, before)
	if _, statErr := os.Stat(stateFile(store.dir)); statErr == nil {
		t.Fatal("state.json was written")
	}
}

func TestOpen_ClosesNewWorkspace_WhenContextEndsDuringTabRename(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &fakeHerdr{handlers: createHandlers(t)}
	f.handlers["tab rename"] = func([]string) ([]byte, error) {
		cancel()
		return nil, context.Canceled
	}
	m, store := newOpenManager(t, f, shopWorkspace())

	_, err := m.Open(ctx, "shop")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if strings.Contains(err.Error(), "close new workspace") {
		t.Fatalf("err = %v, want the new workspace closed despite the cancelled context", err)
	}
	f.assertCalls(t,
		[]string{"workspace", "create", "--cwd", "/src/shop", "--label", "shop"},
		[]string{"tab", "rename", "w1:t1", "home"},
		[]string{"workspace", "close", "w1"},
	)
	if _, statErr := os.Stat(stateFile(store.dir)); statErr == nil {
		t.Fatal("state.json was written")
	}
}

func TestOpen_ClosesNewWorkspace_WhenSavingItsIDFails(t *testing.T) {
	skipIfRoot(t)
	f := &fakeHerdr{handlers: createHandlers(t)}
	m, store := newOpenManager(t, f, shopWorkspace())
	unlock, err := store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(store.dir, 0o700) })

	if _, err := m.Open(context.Background(), "shop"); err == nil {
		t.Fatal("expected error")
	}
	f.assertCalls(t,
		[]string{"workspace", "create", "--cwd", "/src/shop", "--label", "shop"},
		[]string{"tab", "rename", "w1:t1", "home"},
		[]string{"workspace", "close", "w1"},
	)
}

func TestOpen_KeepsStoredID_WhenRecreateRenameFails(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	f.handlers["tab rename"] = failWith([]byte(`{"id":"cli:tab:rename","error":{"code":"tab_not_found","message":"tab w1:t1 not found"}}`))
	m, store := newOpenManager(t, f, shopWorkspace())
	seedHerdrID(t, store, "shop", "w9")
	before := loadState(t, store)

	if _, err := m.Open(context.Background(), "shop"); err == nil {
		t.Fatal("expected error")
	}
	assertStateUnchanged(t, store, before)
}

func TestOpen_ReturnsServerUnreachable_WhenCreateFails(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	f.handlers["workspace create"] = failWith(herdrFixture(t, "server-down.stderr"))
	m, store := newOpenManager(t, f, shopWorkspace())
	before := loadState(t, store)

	_, err := m.Open(context.Background(), "shop")
	if !errors.Is(err, herdr.ErrServerUnreachable) {
		t.Fatalf("err = %v, want herdr.ErrServerUnreachable", err)
	}
	f.assertCalls(t,
		[]string{"workspace", "create", "--cwd", "/src/shop", "--label", "shop"},
	)
	assertStateUnchanged(t, store, before)
}

func TestOpen_ReturnsLookupError_WhenWorkspaceUnknown(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	m, store := newOpenManager(t, f, shopWorkspace())
	before := loadState(t, store)

	_, err := m.Open(context.Background(), "missing")
	if !errors.Is(err, errWorkspaceMissing) {
		t.Fatalf("err = %v, want errWorkspaceMissing", err)
	}
	f.assertCalls(t)
	assertStateUnchanged(t, store, before)
}
