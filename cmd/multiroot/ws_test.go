package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func TestWsAdd(t *testing.T) {
	e := newTestEnv(t)
	root := t.TempDir()
	api := gitRepo(t, filepath.Join(root, "api"))
	web := gitRepo(t, filepath.Join(root, "web"))

	out, _, err := runMultiroot(t, "ws", "add", "shop", api, web)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "shop") {
		t.Errorf("output %q does not mention the workspace", out)
	}
	w, err := workspace.NewStore(filepath.Dir(e.workspaceFile("shop"))).Get("shop")
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Repos) != 2 || w.Repos[0].Path != api || w.Repos[1].Path != web {
		t.Errorf("repos = %+v, want %s then %s", w.Repos, api, web)
	}
	if w.DefaultAgent != "claude" {
		t.Errorf("default agent = %q, want claude", w.DefaultAgent)
	}
}

func TestWsAddRelativePath(t *testing.T) {
	e := newTestEnv(t)
	root := t.TempDir()
	api := gitRepo(t, filepath.Join(root, "api"))
	t.Chdir(root)

	if _, _, err := runMultiroot(t, "ws", "add", "shop", "api"); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.NewStore(filepath.Dir(e.workspaceFile("shop"))).Get("shop")
	if err != nil {
		t.Fatal(err)
	}
	if w.Repos[0].Path != api {
		t.Errorf("path = %q, want absolute %q", w.Repos[0].Path, api)
	}
}

func TestWsAddInvalid(t *testing.T) {
	root := t.TempDir()
	api := gitRepo(t, filepath.Join(root, "api"))
	otherAPI := gitRepo(t, filepath.Join(root, "other", "api"))
	plain := filepath.Join(root, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"bad slug", []string{"Shop", api}, "Shop"},
		{"missing path", []string{"shop", filepath.Join(root, "gone")}, "gone"},
		{"non-git path", []string{"shop", plain}, plain},
		{"duplicate repo names", []string{"shop", api, otherAPI}, "api"},
		{"no paths", []string{"shop"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEnv(t)
			_, _, err := runMultiroot(t, append([]string{"ws", "add"}, tc.args...)...)
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %q, want it to name %q", err, tc.want)
			}
			if entries, _ := os.ReadDir(filepath.Dir(e.workspaceFile("x"))); len(entries) != 0 {
				t.Errorf("files written: %v", entries)
			}
		})
	}
}

func TestWsAddDuplicate(t *testing.T) {
	e := newTestEnv(t)
	root := t.TempDir()
	api := gitRepo(t, filepath.Join(root, "api"))
	web := gitRepo(t, filepath.Join(root, "web"))
	if _, _, err := runMultiroot(t, "ws", "add", "shop", api); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(e.workspaceFile("shop"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runMultiroot(t, "ws", "add", "shop", web); err == nil || !strings.Contains(err.Error(), "shop") {
		t.Fatalf("err = %v, want a duplicate error naming shop", err)
	}
	after, _ := os.ReadFile(e.workspaceFile("shop"))
	if !bytes.Equal(after, before) {
		t.Errorf("existing workspace file changed")
	}
}

func TestWsList(t *testing.T) {
	newTestEnv(t)
	out, _, err := runMultiroot(t, "ws", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "multiroot ws add") {
		t.Errorf("empty list output %q should hint at ws add", out)
	}

	root := t.TempDir()
	api := gitRepo(t, filepath.Join(root, "api"))
	web := gitRepo(t, filepath.Join(root, "web"))
	infra := gitRepo(t, filepath.Join(root, "infra"))
	if _, _, err := runMultiroot(t, "ws", "add", "shop", api, web); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runMultiroot(t, "ws", "add", "ops", infra); err != nil {
		t.Fatal(err)
	}
	out, _, err = runMultiroot(t, "ws", "list")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("want a header and 2 rows, got:\n%s", out)
	}
	if !strings.HasPrefix(lines[1], "ops") || !strings.Contains(lines[1], infra) {
		t.Errorf("row 1 = %q, want ops with %s", lines[1], infra)
	}
	if !strings.HasPrefix(lines[2], "shop") || !strings.Contains(lines[2], "2") || !strings.Contains(lines[2], api) {
		t.Errorf("row 2 = %q, want shop, 2 repos, primary %s", lines[2], api)
	}
}

func TestWsRm(t *testing.T) {
	e := newTestEnv(t)
	root := t.TempDir()
	api := gitRepo(t, filepath.Join(root, "api"))
	if _, _, err := runMultiroot(t, "ws", "add", "shop", api); err != nil {
		t.Fatal(err)
	}
	store := task.NewStore(e.stateDir())
	err := store.Update(func(s *task.State) error {
		s.Workspaces["shop"] = task.WorkspaceState{HerdrWorkspaceID: "w1"}
		s.Workspaces["ops"] = task.WorkspaceState{HerdrWorkspaceID: "w2"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := runMultiroot(t, "ws", "rm", "shop"); err != nil {
		t.Fatal(err)
	}
	st, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]task.WorkspaceState{"ops": {HerdrWorkspaceID: "w2"}}; !reflect.DeepEqual(st.Workspaces, want) {
		t.Errorf("state workspaces = %+v, want %+v", st.Workspaces, want)
	}
	if _, err := os.Stat(e.workspaceFile("shop")); !os.IsNotExist(err) {
		t.Errorf("workspace file still exists: %v", err)
	}
	out, _, _ := runMultiroot(t, "ws", "list")
	if strings.Contains(out, "shop") {
		t.Errorf("list still shows shop:\n%s", out)
	}

	if _, _, err := runMultiroot(t, "ws", "rm", "shop"); err == nil {
		t.Error("removing a missing workspace should fail")
	}
}

func TestWsRmWithTasks(t *testing.T) {
	e := newTestEnv(t)
	root := t.TempDir()
	api := gitRepo(t, filepath.Join(root, "api"))
	if _, _, err := runMultiroot(t, "ws", "add", "shop", api); err != nil {
		t.Fatal(err)
	}
	err := task.NewStore(e.stateDir()).Update(func(s *task.State) error {
		s.Tasks = append(s.Tasks, task.Task{ID: "abcd1234", Workspace: "shop", Name: "t1", Agent: "claude"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, err = runMultiroot(t, "ws", "rm", "shop")
	if err == nil || !strings.Contains(err.Error(), "task") {
		t.Fatalf("err = %v, want a refusal mentioning tasks", err)
	}
	if _, err := os.Stat(e.workspaceFile("shop")); err != nil {
		t.Errorf("workspace file removed despite tasks: %v", err)
	}
}

func TestWsImport(t *testing.T) {
	e := newTestEnv(t)
	root := t.TempDir()
	gitRepo(t, filepath.Join(root, "api"))
	gitRepo(t, filepath.Join(root, "web"))
	file := filepath.Join(root, "My Shop.code-workspace")
	content := `{
	// two repos
	"folders": [
		{"path": "api"},
		{"path": "web", "name": "frontend"},
	],
}`
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := runMultiroot(t, "ws", "import", file); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.NewStore(filepath.Dir(e.workspaceFile("x"))).Get("my-shop")
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Repos) != 2 || w.Repos[0].Path != filepath.Join(root, "api") || w.Repos[1].Name != "frontend" {
		t.Errorf("repos = %+v", w.Repos)
	}

	if _, _, err := runMultiroot(t, "ws", "import", file, "--name", "store"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.workspaceFile("store")); err != nil {
		t.Errorf("--name did not override the file stem: %v", err)
	}
}
