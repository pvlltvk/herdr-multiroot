package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func screenTree(t *testing.T, r *startRecorder) *treeModel {
	t.Helper()
	return newTestTree(t, TreeOptions{
		Agents: []string{"claude", "codex"},
		Start:  r.start,
		Create: func(context.Context, workspace.Workspace) error { return nil },
		Home:   t.TempDir(),
	}, treeViews(), 80, 24)
}

// back runs the command a sub-screen returned and gives its message to the
// tree.
func back(t *testing.T, m *treeModel, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("no command, want the sub-screen to report back")
	}
	_, next := m.Update(cmd())
	return next
}

func TestTreeStartsATaskInTheSelectedWorkspace(t *testing.T) {
	for name, downs := range map[string]int{"workspace row": 1, "task row": 2} {
		t.Run(name, func(t *testing.T) {
			m := screenTree(t, &startRecorder{})
			for range downs {
				m.Update(press("j"))
			}

			_, cmd := m.Update(press("s"))

			sf, ok := m.screen.(*startScreen)
			if !ok {
				t.Fatalf("screen = %T, want the start form:\n%s", m.screen, view(m))
			}
			pump(sf.startForm, cmd)
			if sf.ws != "shop" {
				t.Errorf("start form workspace = %q, want shop", sf.ws)
			}
			if got := sf.form.GetFocusedField().GetKey(); got != "task" {
				t.Errorf("focused field = %q, want the task name, since the workspace is chosen", got)
			}
			if !strings.Contains(view(m), "start a task") {
				t.Errorf("start form not shown:\n%s", view(m))
			}
		})
	}
}

func TestTreeStartFormEscReturnsToTheTree(t *testing.T) {
	m := screenTree(t, &startRecorder{})
	m.Update(press("s"))

	_, cmd := m.Update(press("esc"))
	if isQuit(cmd) {
		t.Fatal("esc in the start form quit the popup, want back to the tree")
	}
	back(t, m, cmd)

	if m.screen != nil || !strings.Contains(view(m), "multiroot · workspaces") {
		t.Errorf("tree not shown again:\n%s", view(m))
	}
}

func TestTreeQuitsOnceATaskHasStarted(t *testing.T) {
	r := &startRecorder{}
	m := screenTree(t, r)
	m.Update(press("j"))
	m.Update(press("s"))
	sf := m.screen.(*startScreen)
	sf.name = "t1"

	_, cmd := m.Update(runStart(t, sf.submit()))

	if !isQuit(cmd) || r.count() != 1 {
		t.Errorf("quit = %v, starts = %d; want one start and the popup closed", isQuit(cmd), r.count())
	}
}

func TestTreeOpensTheNewAndImportForms(t *testing.T) {
	for k, title := range map[string]string{"n": "multiroot · new workspace", "i": "multiroot · import .code-workspace"} {
		t.Run(k, func(t *testing.T) {
			m := screenTree(t, &startRecorder{})

			m.Update(press(k))
			if !strings.Contains(view(m), title) {
				t.Fatalf("%s did not open %q:\n%s", k, title, view(m))
			}

			_, cmd := m.Update(press("esc"))
			back(t, m, cmd)
			if m.screen != nil {
				t.Errorf("esc did not return to the tree:\n%s", view(m))
			}
		})
	}
}

func TestTreeSelectsASavedWorkspace(t *testing.T) {
	m := screenTree(t, &startRecorder{})
	m.Update(press("n"))

	reload := back(t, m, func() tea.Msg { return workspaceSavedMsg{w: workspace.Workspace{Name: "blog"}} })
	if m.screen != nil {
		t.Fatal("still on the form after saving")
	}
	runUntil[overviewMsg](t, reload)
	views := append([]task.WorkspaceView{{Workspace: workspace.Workspace{Name: "blog", Repos: repos(1)}}}, treeViews()...)
	m.Update(overviewMsg{views: views})
	m.Update(overviewMsg{views: views})

	if got := selected(t, m); !strings.HasPrefix(got, "blog") {
		t.Errorf("selected %q, want the new workspace blog", got)
	}
}

func TestTreeCtrlCQuitsFromEveryForm(t *testing.T) {
	for _, k := range []string{"s", "n", "i"} {
		t.Run(k, func(t *testing.T) {
			m := screenTree(t, &startRecorder{})
			m.Update(press(k))
			if _, cmd := m.Update(ctrlC()); !isQuit(cmd) {
				t.Errorf("ctrl+c in the %s form did not quit", k)
			}
		})
	}
}

func TestTreeCtrlCWaitsForARunningStart(t *testing.T) {
	r := &startRecorder{block: make(chan struct{})}
	t.Cleanup(func() { close(r.block) })
	m := screenTree(t, r)
	m.Update(press("j"))
	m.Update(press("s"))
	sf := m.screen.(*startScreen)
	sf.opts.Timeout = 50 * time.Millisecond
	sf.name = "t1"
	cmd := sf.submit()

	if _, c := m.Update(ctrlC()); isQuit(c) {
		t.Fatal("ctrl+c while a start runs closed the popup")
	}
	m.Update(runStart(t, cmd))
	if _, c := m.Update(ctrlC()); !isQuit(c) {
		t.Error("ctrl+c once the start timed out and is cancelling did not quit")
	}
}

func TestTreeStartNeedsAWorkspace(t *testing.T) {
	m := newTestTree(t, TreeOptions{Start: (&startRecorder{}).start}, nil, 80, 24)

	m.Update(press("s"))

	if m.screen != nil {
		t.Fatalf("s without workspaces opened %T", m.screen)
	}
	if !strings.Contains(view(m), "n") || !strings.Contains(view(m), "workspace first") {
		t.Errorf("no hint to create a workspace first:\n%s", view(m))
	}
}

// startSubForm opens the start form's own "+ New workspace…" form from the
// tree, with a task name typed.
func startSubForm(t *testing.T, m *treeModel) *startScreen {
	t.Helper()
	m.Update(press("s"))
	sf, ok := m.screen.(*startScreen)
	if !ok {
		t.Fatalf("screen = %T, want the start form", m.screen)
	}
	sf.name = "half-typed"
	sf.ws = newWorkspaceEntry
	sf.openSub()
	if !strings.Contains(view(m), "multiroot · new workspace") {
		t.Fatalf("new workspace form not shown:\n%s", view(m))
	}
	return sf
}

func TestTreeStartFormsNewWorkspaceEscReturnsToTheStartForm(t *testing.T) {
	m := screenTree(t, &startRecorder{})
	sf := startSubForm(t, m)

	m.Update(formBackMsg{})

	if m.screen != sf || !strings.Contains(view(m), "start a task") {
		t.Fatalf("esc in the start form's new workspace form left the start form:\n%s", view(m))
	}
	if sf.name != "half-typed" {
		t.Errorf("task name = %q, want the typed name kept", sf.name)
	}
}

func TestTreeStartFormsNewWorkspaceSaveSelectsItInTheStartForm(t *testing.T) {
	m := screenTree(t, &startRecorder{})
	sf := startSubForm(t, m)

	m.Update(workspaceSavedMsg{w: workspace.Workspace{Name: "blog", Repos: repos(1)}})

	if m.screen != sf || !strings.Contains(view(m), "start a task") {
		t.Fatalf("saving in the start form's new workspace form left the start form:\n%s", view(m))
	}
	if sf.ws != "blog" || sf.name != "half-typed" {
		t.Errorf("workspace %q, task name %q: want blog selected and the typed name kept", sf.ws, sf.name)
	}
}

func TestTreeSelectsASavedWorkspaceAfterALoadThatStartedBefore(t *testing.T) {
	m := screenTree(t, &startRecorder{})
	m.Update(press("n"))
	m.Update(workspaceSavedMsg{w: workspace.Workspace{Name: "blog", Repos: repos(1)}})

	m.Update(overviewMsg{views: treeViews()})
	views := append([]task.WorkspaceView{{Workspace: workspace.Workspace{Name: "blog", Repos: repos(1)}}}, treeViews()...)
	m.Update(overviewMsg{views: views})

	if got := selected(t, m); !strings.HasPrefix(got, "blog") {
		t.Errorf("selected %q, want the new workspace blog once a load has it", got)
	}
}

func TestTreeMovingDropsTheWaitForASavedWorkspace(t *testing.T) {
	m := screenTree(t, &startRecorder{})
	m.Update(press("n"))
	m.Update(workspaceSavedMsg{w: workspace.Workspace{Name: "blog", Repos: repos(1)}})
	m.Update(overviewMsg{views: treeViews()})
	m.Update(press("j"))
	was := selected(t, m)

	views := append([]task.WorkspaceView{{Workspace: workspace.Workspace{Name: "blog", Repos: repos(1)}}}, treeViews()...)
	m.Update(overviewMsg{views: views})

	if got := selected(t, m); got != was {
		t.Errorf("selected %q, want %q: the user moved before blog appeared", got, was)
	}
}

func TestTreeCtrlCWaitsForARunningSave(t *testing.T) {
	saving := func(t *testing.T, s subForm) {
		t.Helper()
		switch f := s.(type) {
		case *wsForm:
			f.saving = true
		case *importForm:
			f.form = newWorkspaceForm(wsFormOptions{Title: "import"})
			f.form.saving = true
		case *startScreen:
			f.ws = newWorkspaceEntry
			f.openSub()
			f.sub.(*wsForm).saving = true
		default:
			t.Fatalf("screen %T", s)
		}
	}
	for _, k := range []string{"n", "i", "e", "s"} {
		t.Run(k, func(t *testing.T) {
			m := newTestTree(t, TreeOptions{
				Agents:          []string{"claude"},
				Start:           (&startRecorder{}).start,
				Create:          func(context.Context, workspace.Workspace) error { return nil },
				UpdateWorkspace: func(context.Context, string, workspace.Workspace) error { return nil },
				Home:            t.TempDir(),
			}, treeViews(), 80, 24)
			m.Update(press(k))
			saving(t, m.screen)

			if _, cmd := m.Update(ctrlC()); isQuit(cmd) {
				t.Errorf("ctrl+c while the %s form saves closed the popup", k)
			}
		})
	}
}
