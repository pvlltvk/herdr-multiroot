package ui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func ctrl(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl} }

// editShop writes the workspace shop with fields the form does not show and
// returns it as the store loads it.
func editShop(t *testing.T, e formEnv) workspace.Workspace {
	t.Helper()
	e.repo(t, "src/api")
	w := workspace.Workspace{
		Name: "shop", DefaultAgent: "claude", Notes: "~/notes/shop.md", Env: map[string]string{"FOO": "bar"},
		Repos: []workspace.Repo{{Path: "~/src/api", Name: "backend", Copy: []string{".env"}, Setup: []string{"make deps"}}},
	}
	if err := e.store.Create(context.Background(), w); err != nil {
		t.Fatal(err)
	}
	got, err := e.store.Get("shop")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (e formEnv) editForm(w workspace.Workspace, locked string, taken ...string) *wsForm {
	return newWorkspaceForm(wsFormOptions{
		Title:      "edit workspace",
		Home:       e.home,
		Taken:      taken,
		Agents:     []string{"claude", "codex"},
		Edit:       &w,
		NameLocked: locked,
		Create:     func(ctx context.Context, nw workspace.Workspace) error { return e.store.Update(ctx, w.Name, nw) },
	})
}

func TestWorkspaceFormEditStartsFromTheWorkspace(t *testing.T) {
	e := newFormEnv(t)
	w := editShop(t, e)
	w.DefaultAgent, w.Isolate = "codex", true

	out := e.editForm(w, "").View()

	for _, want := range []string{"edit workspace", "shop", "~/src/api", "codex", "isolate"} {
		if !strings.Contains(out, want) {
			t.Errorf("view does not contain %q:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "yes") {
		t.Errorf("isolate not shown as on:\n%s", out)
	}
}

func TestWorkspaceFormEditKeepsWhatTheFormDoesNotShow(t *testing.T) {
	e := newFormEnv(t)
	w := editShop(t, e)
	e.repo(t, "src/web")
	m := e.editForm(w, "", "shop")

	m.Update(ctrl('g'))
	m.Update(ctrl('t'))
	addRepo(m, "~/src/web")
	msg := msgOf(m.Update(key("ctrl+s")))

	if _, ok := msg.(workspaceSavedMsg); !ok {
		t.Fatalf("ctrl+s returned %#v, want workspaceSavedMsg (message: %q)", msg, m.message)
	}
	got, err := e.store.Get("shop")
	if err != nil {
		t.Fatal(err)
	}
	want := w
	want.DefaultAgent, want.Isolate = "codex", true
	want.Repos = append(want.Repos, workspace.Repo{Path: "~/src/web"})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("saved\n %+v\nwant\n %+v", got, want)
	}
}

func TestWorkspaceFormNewSavesAgentAndIsolate(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	m := newWorkspaceForm(wsFormOptions{Title: "new workspace", Dir: api, Home: e.home, Agents: []string{"claude", "codex"}, Create: e.store.Create})

	m.Update(ctrl('g'))
	m.Update(ctrl('t'))
	if _, ok := msgOf(m.Update(key("ctrl+s"))).(workspaceSavedMsg); !ok {
		t.Fatalf("not saved (message: %q)", m.message)
	}

	got, err := e.store.Get("api")
	if err != nil {
		t.Fatal(err)
	}
	if got.DefaultAgent != "codex" || !got.Isolate {
		t.Errorf("saved agent %q, isolate %v; want codex, true", got.DefaultAgent, got.Isolate)
	}
}

func TestWorkspaceFormEditWithALockedName(t *testing.T) {
	e := newFormEnv(t)
	w := editShop(t, e)
	m := e.editForm(w, "it has 2 tasks", "shop")

	m.Update(key("shift+tab"))
	typeText(m, "x")
	m.Update(key("backspace"))
	m.Update(key("backspace"))

	if got := m.name.Value(); got != "shop" {
		t.Errorf("name = %q, want shop unchanged", got)
	}
	if !strings.Contains(m.View(), "it has 2 tasks") {
		t.Errorf("view does not say why the name is locked:\n%s", m.View())
	}
	if _, ok := msgOf(m.Update(key("ctrl+s"))).(workspaceSavedMsg); !ok {
		t.Errorf("saving with a locked name failed: %q", m.message)
	}
}

func TestWorkspaceFormEditRefusesATakenName(t *testing.T) {
	e := newFormEnv(t)
	w := editShop(t, e)
	m := e.editForm(w, "", "blog", "shop")

	m.Update(key("shift+tab"))
	for range len("shop") {
		m.Update(key("backspace"))
	}
	typeText(m, "blog")

	if msg := msgOf(m.Update(key("ctrl+s"))); msg != nil {
		t.Fatalf("saved under a taken name: %#v", msg)
	}
	if !strings.Contains(m.message, "already exists") {
		t.Errorf("message = %q, want it to say the name is taken", m.message)
	}
	if got := e.files(t); !reflect.DeepEqual(got, []string{"shop.toml"}) {
		t.Errorf("files = %q, want only shop.toml", got)
	}
}

func TestWorkspaceFormSavesInTheBackground(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	release := make(chan struct{})
	saveErr := errors.New("disk full")
	m := newWorkspaceForm(wsFormOptions{Title: "new workspace", Dir: api, Home: e.home, Create: func(context.Context, workspace.Workspace) error {
		<-release
		return saveErr
	}})

	cmd := m.Update(key("ctrl+s"))
	if cmd == nil {
		t.Fatal("ctrl+s started no save")
	}
	if !strings.Contains(m.View(), "Saving") {
		t.Errorf("view does not say it is saving:\n%s", m.View())
	}
	typeText(m, "~/src/x")
	if m.add.Value() != "" {
		t.Errorf("typing while saving changed the form: %q", m.add.Value())
	}

	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	close(release)
	m.Update(<-done)

	if !strings.Contains(m.message, "disk full") || strings.Contains(m.View(), "Saving") {
		t.Errorf("message = %q, want the save error and saving over:\n%s", m.message, m.View())
	}
}

func TestWorkspaceFormFitsASmallPopup(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	m := e.form(api)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	for i := range 24 {
		e.repo(t, fmt.Sprintf("src/r%02d", i))
		addRepo(m, fmt.Sprintf("~/src/r%02d", i))
	}
	if len(m.repos) != 25 {
		t.Fatalf("repos = %d, want 25 (message: %q)", len(m.repos), m.message)
	}

	fits := func(what string) {
		t.Helper()
		if n := len(strings.Split(m.View(), "\n")); n > 12 {
			t.Fatalf("%s: %d lines, want at most 12:\n%s", what, n, m.View())
		}
	}
	fits("add field focused")
	if !strings.Contains(m.View(), "Add repo") {
		t.Errorf("add field not shown while focused:\n%s", m.View())
	}
	m.Update(key("up"))
	for i := 25; i >= 1; i-- {
		fits(fmt.Sprintf("repo %d focused", i))
		if !strings.Contains(m.View(), fmt.Sprintf("> %d. ", i)) {
			t.Fatalf("focused repo %d not shown:\n%s", i, m.View())
		}
		m.Update(key("up"))
	}
	m.Update(key("shift+tab"))
	fits("name focused")
	if !strings.Contains(m.View(), "Name") || !strings.Contains(m.View(), "api") {
		t.Errorf("name not shown while focused:\n%s", m.View())
	}
}

// updateRecorder records the tree's workspace saves.
type updateRecorder struct{ calls []string }

func (r *updateRecorder) update(_ context.Context, old string, w workspace.Workspace) error {
	r.calls = append(r.calls, old+"->"+w.Name)
	return nil
}

func TestTreeEditsTheSelectedWorkspace(t *testing.T) {
	r := &updateRecorder{}
	views := treeViews()
	m := newTestTree(t, TreeOptions{UpdateWorkspace: r.update, Agents: []string{"claude"}, Home: t.TempDir()}, views, 80, 24)

	m.Update(press("e"))
	f, ok := m.screen.(*wsForm)
	if !ok || f.opts.Edit == nil || f.opts.Edit.Name != "infra" || f.opts.NameLocked != "" {
		t.Fatalf("screen = %T %+v, want the edit form for infra with the name editable", m.screen, f)
	}
	if err := f.opts.Create(context.Background(), workspace.Workspace{Name: "infra2"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.calls, []string{"infra->infra2"}) {
		t.Errorf("updates = %q, want infra->infra2", r.calls)
	}

	m.screen = nil
	m.Update(press("j"))
	m.Update(press("j"))
	m.Update(press("e"))
	f, ok = m.screen.(*wsForm)
	if !ok || f.opts.Edit == nil || f.opts.Edit.Name != "shop" || !strings.Contains(f.opts.NameLocked, "2 tasks") {
		t.Fatalf("screen = %T %+v, want the edit form for shop with the name locked for its 2 tasks", m.screen, f)
	}
}

func TestTreeDoesNotEditAMissingWorkspace(t *testing.T) {
	views := []task.WorkspaceView{{Workspace: workspace.Workspace{Name: "ghost"}, Missing: true}}
	m := newTestTree(t, TreeOptions{UpdateWorkspace: (&updateRecorder{}).update}, views, 80, 24)

	m.Update(press("e"))

	if m.screen != nil || !strings.Contains(view(m), "gone") {
		t.Errorf("screen = %T, want a notice that the file is gone:\n%s", m.screen, view(m))
	}
}
