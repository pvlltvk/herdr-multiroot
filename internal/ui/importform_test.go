package ui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func (e formEnv) importForm(dir string) *importForm {
	return newImportForm(importFormOptions{Dir: dir, Home: e.home, Create: e.store.Create})
}

func (e formEnv) write(t *testing.T, rel, content string) string {
	t.Helper()
	path := filepath.Join(e.home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const shopWorkspaceFile = `{
	// VS Code allows comments and trailing commas
	"folders": [
		{"path": "api"},
		{"path": "web", "name": "frontend"},
		{"path": "gone"},
	],
}`

func typeImport(m *importForm, s string) {
	for _, r := range s {
		m.Update(key(string(r)))
	}
}

func TestImportFormStartsInContextDir(t *testing.T) {
	e := newFormEnv(t)
	src := filepath.Join(e.home, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := e.importForm(src).path.Value(); got != "~/src/" {
		t.Errorf("field = %q, want ~/src/", got)
	}
}

func TestImportFormCompletesWorkspaceFiles(t *testing.T) {
	e := newFormEnv(t)
	e.write(t, "src/shop.code-workspace", shopWorkspaceFile)
	e.write(t, "src/shop-notes.txt", "")
	e.repo(t, "src/shop-api")

	m := e.importForm(filepath.Join(e.home, "src"))
	typeImport(m, "sh")
	m.Update(key("tab"))

	v := m.View()
	if !strings.Contains(v, "~/src/shop.code-workspace") || !strings.Contains(v, "~/src/shop-api/") {
		t.Errorf("candidates lack the workspace file or the directory:\n%s", v)
	}
	if strings.Contains(v, "shop-notes.txt") {
		t.Errorf("candidates include a plain file:\n%s", v)
	}
}

func TestImportFormPrefillsWorkspaceForm(t *testing.T) {
	e := newFormEnv(t)
	e.repo(t, "src/shop/api")
	e.repo(t, "src/shop/web")
	e.write(t, "src/shop/Shop.code-workspace", shopWorkspaceFile)

	m := e.importForm(filepath.Join(e.home, "src", "shop"))
	typeImport(m, "Shop.code-workspace")
	if msg := msgOf(m.Update(key("enter"))); msg != nil {
		t.Fatalf("enter on a valid file returned %#v", msg)
	}

	v := m.View()
	for _, want := range []string{"import Shop.code-workspace", "~/src/shop/api", "~/src/shop/web", "✗"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
	if m.form == nil || m.form.name.Value() != "shop" {
		t.Fatalf("workspace form not pre-filled with the name shop: %+v", m.form)
	}
	if msg := msgOf(m.Update(key("ctrl+s"))); msg != nil || len(e.files(t)) != 0 {
		t.Fatalf("saved despite the missing folder: %#v", msg)
	}

	m.Update(key("up"))
	m.Update(key("ctrl+d"))
	saved, ok := msgOf(m.Update(key("ctrl+s"))).(workspaceSavedMsg)
	if !ok {
		t.Fatalf("save after removing the missing folder failed: %q", m.form.message)
	}
	want := []workspace.Repo{{Path: "~/src/shop/api"}, {Path: "~/src/shop/web", Name: "frontend"}}
	if !reflect.DeepEqual(saved.w.Repos, want) {
		t.Errorf("saved repos = %+v, want %+v", saved.w.Repos, want)
	}
	if got := e.files(t); !reflect.DeepEqual(got, []string{"shop.toml"}) {
		t.Errorf("files = %q, want [shop.toml]", got)
	}
}

func TestImportFormAddsRelativeToContextDir(t *testing.T) {
	e := newFormEnv(t)
	e.repo(t, "src/shop/api")
	e.repo(t, "src/work/extra")
	e.write(t, "src/shop/shop.code-workspace", `{"folders": [{"path": "api"}]}`)

	m := e.importForm(filepath.Join(e.home, "src", "work"))
	typeImport(m, "../shop/shop.code-workspace")
	m.Update(key("enter"))
	if m.form == nil {
		t.Fatalf("import failed: %q", m.message)
	}
	typeImport(m, "extra")
	m.Update(key("enter"))

	if got, want := m.form.repoPaths(), []string{"~/src/shop/api", "~/src/work/extra"}; !reflect.DeepEqual(got, want) {
		t.Errorf("repos = %q, want %q; view:\n%s", got, want, m.View())
	}
}

func TestImportFormShowsParseErrors(t *testing.T) {
	tests := []struct {
		name, content, reason string
	}{
		{"bad json", `{"folders": [`, "bad.code-workspace"},
		{"uri folder", `{"folders": [{"uri": "vscode-remote://x/y"}]}`, "uri folders are not supported"},
		{"no folders", `{"folders": []}`, "no folders"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newFormEnv(t)
			e.write(t, "bad.code-workspace", tt.content)
			m := e.importForm(e.home)
			typeImport(m, "bad.code-workspace")

			if msg := msgOf(m.Update(key("enter"))); msg != nil {
				t.Fatalf("enter returned %#v", msg)
			}
			if m.form != nil {
				t.Fatal("the workspace form opened for a broken file")
			}
			if !strings.Contains(m.View(), tt.reason) {
				t.Errorf("view does not show %q:\n%s", tt.reason, m.View())
			}
		})
	}
}

func TestImportFormEscGoesBack(t *testing.T) {
	e := newFormEnv(t)
	e.repo(t, "src/shop/api")
	e.write(t, "src/shop/shop.code-workspace", `{"folders": [{"path": "api"}]}`)

	m := e.importForm(e.home)
	if _, ok := msgOf(m.Update(key("esc"))).(formBackMsg); !ok {
		t.Fatal("esc in the picker did not return formBackMsg")
	}

	m = e.importForm(filepath.Join(e.home, "src", "shop"))
	typeImport(m, "shop.code-workspace")
	m.Update(key("enter"))
	if _, ok := msgOf(m.Update(key("esc"))).(formBackMsg); !ok {
		t.Fatal("esc in the pre-filled form did not return formBackMsg")
	}
	if files := e.files(t); len(files) != 0 {
		t.Errorf("files written: %q", files)
	}
}
