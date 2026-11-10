package ui

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func key(s string) tea.KeyPressMsg {
	switch s {
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "ctrl+s":
		return tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}
	case "ctrl+d":
		return tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	}
	return press(s)
}

// formEnv is a temp HOME with git repos under ~/src and a workspace store.
type formEnv struct {
	home, src string
	store     *workspace.Store
	storeDir  string
}

func newFormEnv(t *testing.T) formEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	e := formEnv{home: home, src: filepath.Join(home, "src"), storeDir: filepath.Join(t.TempDir(), "workspaces")}
	e.store = workspace.NewStore(e.storeDir)
	return e
}

func (e formEnv) repo(t *testing.T, rel string) string {
	t.Helper()
	dir := filepath.Join(e.home, rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return dir
}

func (e formEnv) form(dir string, taken ...string) *wsForm {
	return newWorkspaceForm(wsFormOptions{
		Title:  "new workspace",
		Dir:    dir,
		Home:   e.home,
		Taken:  taken,
		Create: e.store.Create,
	})
}

func typeText(m *wsForm, s string) {
	for _, r := range s {
		m.Update(key(string(r)))
	}
}

func clearAdd(m *wsForm) { m.Update(key("ctrl+u")) }

// addRepo types a path into the add-repo field and presses enter.
func addRepo(m *wsForm, path string) {
	typeText(m, path)
	m.Update(key("enter"))
}

func msgOf(cmd tea.Cmd) tea.Msg {
	if cmd == nil {
		return nil
	}
	return cmd()
}

func (e formEnv) files(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(e.storeDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	return names
}

func TestWorkspaceFormPrefillFromRepoSubdir(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/Shop_API")
	sub := filepath.Join(api, "pkg", "x")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	m := e.form(sub)

	if got := m.name.Value(); got != "shop-api" {
		t.Errorf("name = %q, want shop-api", got)
	}
	if got := m.repoPaths(); !reflect.DeepEqual(got, []string{"~/src/Shop_API"}) {
		t.Errorf("repos = %q, want [~/src/Shop_API]", got)
	}
	if !m.focusAdd() {
		t.Error("focus should start on the add-repo field when a repo is pre-filled")
	}
}

func TestWorkspaceFormPrefillEmptyOutsideRepo(t *testing.T) {
	e := newFormEnv(t)
	for _, dir := range []string{t.TempDir(), ""} {
		m := e.form(dir)
		if m.name.Value() != "" || len(m.repoPaths()) != 0 {
			t.Errorf("dir %q: name %q, repos %q, want both empty", dir, m.name.Value(), m.repoPaths())
		}
		if m.focusAdd() {
			t.Errorf("dir %q: focus should start on the name field", dir)
		}
	}
}

func TestWorkspaceFormAddRejects(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	e.repo(t, "other/api")
	if err := os.MkdirAll(filepath.Join(api, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(e.home, "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, input, reason string
	}{
		{"missing path", "~/src/gone", "does not exist"},
		{"not a git repo", "~/plain", "not a git repository"},
		{"same folder name", "~/other/api", `name "api" is already used`},
		{"same repo", "~/src/api/pkg", "already in the list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := e.form(api)
			addRepo(m, tt.input)
			if got := m.repoPaths(); !reflect.DeepEqual(got, []string{"~/src/api"}) {
				t.Errorf("repos = %q, want only the pre-filled one", got)
			}
			if got := m.add.Value(); got != tt.input {
				t.Errorf("add field = %q, want the text kept (%q)", got, tt.input)
			}
			if !strings.Contains(m.View(), tt.reason) {
				t.Errorf("view does not show %q:\n%s", tt.reason, m.View())
			}
		})
	}
}

func TestWorkspaceFormAddAppendsInOrder(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	e.repo(t, "src/web")
	outside := filepath.Join(t.TempDir(), "infra")
	if out, err := exec.Command("git", "init", "-q", outside).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}

	m := e.form(api)
	addRepo(m, "../web")
	addRepo(m, outside)

	want := []string{"~/src/api", "~/src/web", outside}
	if got := m.repoPaths(); !reflect.DeepEqual(got, want) {
		t.Errorf("repos = %q, want %q", got, want)
	}
	if m.add.Value() != "" {
		t.Errorf("add field = %q, want cleared", m.add.Value())
	}
	if strings.Count(m.View(), "✓") != 3 {
		t.Errorf("want three ✓ marks:\n%s", m.View())
	}
}

func TestWorkspaceFormTabCompletes(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/shop-api")
	e.repo(t, "src/shop-web")

	m := e.form(api)
	typeText(m, "~/src/shop-w")
	m.Update(key("tab"))
	if got := m.add.Value(); got != "~/src/shop-web/" {
		t.Errorf("after one match: %q, want ~/src/shop-web/", got)
	}

	clearAdd(m)
	typeText(m, "~/src/s")
	m.Update(key("tab"))
	if got := m.add.Value(); got != "~/src/shop-" {
		t.Errorf("after two matches: %q, want the common prefix ~/src/shop-", got)
	}
	if v := m.View(); !strings.Contains(v, "~/src/shop-api/") || !strings.Contains(v, "~/src/shop-web/") {
		t.Errorf("view does not list both candidates:\n%s", v)
	}
}

func TestCommonPrefixKeepsRunesWhole(t *testing.T) {
	tests := []struct {
		in   []string
		want string
	}{
		{[]string{"~/src/shop-api/", "~/src/shop-web/"}, "~/src/shop-"},
		{[]string{"~/u/α/", "~/u/β/"}, "~/u/"},
		{[]string{"~/u/αx/", "~/u/αy/"}, "~/u/α"},
	}
	for _, tt := range tests {
		if got := commonPrefix(tt.in); got != tt.want {
			t.Errorf("commonPrefix(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestWorkspaceFormRemove(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	e.repo(t, "src/web")
	e.repo(t, "src/infra")
	m := e.form(api)
	addRepo(m, "~/src/web")
	addRepo(m, "~/src/infra")

	m.Update(key("up"))
	m.Update(key("up"))
	m.Update(key("ctrl+d"))
	if got := m.repoPaths(); !reflect.DeepEqual(got, []string{"~/src/api", "~/src/infra"}) {
		t.Fatalf("after removing the middle repo: %q", got)
	}

	m.Update(key("up"))
	m.Update(key("up"))
	m.Update(key("ctrl+d"))
	if got := m.repoPaths(); !reflect.DeepEqual(got, []string{"~/src/infra"}) {
		t.Fatalf("after removing the primary: %q, want infra as the new primary", got)
	}
	if !strings.Contains(m.View(), "1. ~/src/infra") {
		t.Errorf("view does not show infra as repo 1:\n%s", m.View())
	}
}

func TestWorkspaceFormSaveWritesSameAsCLI(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	e.repo(t, "src/web")
	m := e.form(api)
	m.Update(key("shift+tab"))
	for range len("api") {
		m.Update(key("backspace"))
	}
	typeText(m, "shop")
	m.Update(key("enter"))
	addRepo(m, "~/src/web")

	msg := msgOf(m.Update(key("enter")))

	saved, ok := msg.(workspaceSavedMsg)
	if !ok {
		t.Fatalf("enter on an empty add field returned %#v, want workspaceSavedMsg (message: %q)", msg, m.message)
	}
	if saved.w.Name != "shop" {
		t.Errorf("saved name = %q, want shop", saved.w.Name)
	}
	got, err := os.ReadFile(filepath.Join(e.storeDir, "shop.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cliDir := filepath.Join(t.TempDir(), "cli")
	cli := workspace.Workspace{Name: "shop", Repos: []workspace.Repo{{Path: "~/src/api"}, {Path: "~/src/web"}}}
	if err := workspace.NewStore(cliDir).Create(context.Background(), cli); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(cliDir, "shop.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("popup wrote:\n%s\nCLI writes:\n%s", got, want)
	}
}

func TestWorkspaceFormCtrlSSaves(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	m := e.form(api)
	typeText(m, "~/src/half-typed")

	if _, ok := msgOf(m.Update(key("ctrl+s"))).(workspaceSavedMsg); !ok {
		t.Fatalf("ctrl+s did not save (message: %q)", m.message)
	}
	if got := e.files(t); !reflect.DeepEqual(got, []string{"api.toml"}) {
		t.Errorf("files = %q, want [api.toml]", got)
	}
}

func TestWorkspaceFormSaveRejects(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	tests := []struct {
		name   string
		setup  func(m *wsForm)
		taken  []string
		reason string
	}{
		{"invalid name", func(m *wsForm) {
			m.Update(key("shift+tab"))
			typeText(m, " X")
		}, nil, "api X"},
		{"taken name", func(*wsForm) {}, []string{"api"}, "already exists"},
		{"no repos", func(m *wsForm) {
			m.Update(key("up"))
			m.Update(key("ctrl+d"))
		}, nil, "at least one repo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := e.form(api, tt.taken...)
			tt.setup(m)
			if msg := msgOf(m.Update(key("ctrl+s"))); msg != nil {
				t.Fatalf("save returned %#v, want no message", msg)
			}
			if !strings.Contains(m.View(), tt.reason) {
				t.Errorf("view does not show %q:\n%s", tt.reason, m.View())
			}
			if files := e.files(t); len(files) != 0 {
				t.Errorf("files written: %q", files)
			}
		})
	}
}

func TestWorkspaceFormSaveShowsCreateError(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	if err := e.store.Create(context.Background(), workspace.Workspace{Name: "api", Repos: []workspace.Repo{{Path: api}}}); err != nil {
		t.Fatal(err)
	}
	m := e.form(api)

	msg := msgOf(m.Update(key("ctrl+s")))
	if _, saved := msg.(workspaceSavedMsg); saved || msg == nil {
		t.Fatalf("save returned %#v, want the create error reported", msg)
	}
	m.Update(msg)
	if !strings.Contains(m.View(), "already exists") {
		t.Errorf("view does not show the create error:\n%s", m.View())
	}
}

func TestWorkspaceFormEscGoesBack(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	m := e.form(api)
	typeText(m, "~/src")

	if _, ok := msgOf(m.Update(key("esc"))).(formBackMsg); !ok {
		t.Fatal("esc did not return formBackMsg")
	}
	if files := e.files(t); len(files) != 0 {
		t.Errorf("files written: %q", files)
	}
}

func TestWorkspaceFormPrefillImportMarksFailing(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	missing := filepath.Join(e.home, "src", "gone")
	imported := workspace.Workspace{Name: "shop", Repos: []workspace.Repo{{Path: api, Name: "backend"}, {Path: missing}}}
	m := newWorkspaceForm(wsFormOptions{Title: "import", Dir: e.home, Home: e.home, Create: e.store.Create, Import: &imported})

	if got := m.repoPaths(); !reflect.DeepEqual(got, []string{"~/src/api", "~/src/gone"}) {
		t.Fatalf("repos = %q", got)
	}
	v := m.View()
	if !strings.Contains(v, "✓") || !strings.Contains(v, "✗") || !strings.Contains(v, "does not exist") {
		t.Errorf("view lacks ✓ / ✗ with the reason:\n%s", v)
	}
	if msg := msgOf(m.Update(key("ctrl+s"))); msg != nil {
		t.Fatalf("save with a ✗ repo returned %#v", msg)
	}
	if !strings.Contains(m.View(), "✗") || len(e.files(t)) != 0 {
		t.Fatal("save with a ✗ repo wrote a file")
	}

	m.Update(key("up"))
	m.Update(key("ctrl+d"))
	saved, ok := msgOf(m.Update(key("ctrl+s"))).(workspaceSavedMsg)
	if !ok {
		t.Fatalf("save after removing the ✗ repo failed: %q", m.message)
	}
	if want := []workspace.Repo{{Path: "~/src/api", Name: "backend"}}; !reflect.DeepEqual(saved.w.Repos, want) {
		t.Errorf("saved repos = %+v, want %+v", saved.w.Repos, want)
	}
}
