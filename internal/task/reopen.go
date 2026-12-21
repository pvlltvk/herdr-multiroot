package task

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

var (
	// ErrWorktreeGone is returned when reopening an isolated task whose
	// worktree directory no longer exists.
	ErrWorktreeGone = errors.New("the task's worktree is gone; finish the task")
	// ErrRootPaneGone is returned when reopening a stopped task whose tab
	// exists but whose root pane does not.
	ErrRootPaneGone = errors.New("the task's root pane is gone; close the tab or finish the task")
	// ErrControlCharacter is returned when a command typed into a pane
	// would hold a control character.
	ErrControlCharacter = errors.New("a control character cannot be typed into a pane")
)

// ReopenOpts selects the task to reopen.
type ReopenOpts struct {
	Workspace string
	Task      string
	Fresh     bool // start a new agent even when a session is stored
	Focus     bool
}

// ReopenAction is what a reopen did.
type ReopenAction string

const (
	ReopenResumed ReopenAction = "resumed" // ran the adapter's resume command
	ReopenStarted ReopenAction = "started" // ran the adapter's start command
	ReopenFocused ReopenAction = "focused" // the agent was running; only focused
)

// ReopenResult is the reopened task and any warnings for the user.
type ReopenResult struct {
	Task     Task
	Action   ReopenAction
	Warnings []string
}

// Reopen brings back a task whose tab is closed, in a new tab, or whose
// agent has stopped, in its root pane: resumed when its session is known
// and not Fresh, else started anew. A task whose agent runs is only
// focused. Setup commands are not run again.
func (m *Manager) Reopen(ctx context.Context, o ReopenOpts) (ReopenResult, error) {
	res, err := m.reopen(ctx, o)
	if err == nil && res.Action != ReopenFocused {
		m.refreshSidebar(ctx, o.Workspace)
	}
	return res, err
}

func (m *Manager) reopen(ctx context.Context, o ReopenOpts) (ReopenResult, error) {
	unlock, err := m.Store.Lock()
	if err != nil {
		return ReopenResult{}, err
	}
	defer func() { _ = unlock() }()
	if err := ctx.Err(); err != nil {
		return ReopenResult{}, err
	}

	st, err := m.Store.Load()
	if err != nil {
		return ReopenResult{}, err
	}
	found := st.Find(o.Workspace, o.Task)
	if found == nil {
		return ReopenResult{}, fmt.Errorf("%w: %s/%s", ErrTaskNotFound, o.Workspace, o.Task)
	}
	t := *found
	name := t.Workspace + "/" + t.Name
	w, err := m.Workspaces.Get(t.Workspace)
	if err != nil {
		return ReopenResult{}, fmt.Errorf("task %s: %w", name, err)
	}
	if err := checkWorktrees(t); err != nil {
		return ReopenResult{}, err
	}

	live, err := m.liveStatuses(ctx, []Task{t})
	if err != nil {
		return ReopenResult{}, err
	}
	switch live[0].Status {
	case StatusClosed:
	case StatusStopped:
		panes, err := m.Herdr.ListPanes(ctx)
		if err != nil {
			return ReopenResult{}, err
		}
		if !slices.ContainsFunc(panes, func(p herdr.Pane) bool { return p.ID == t.Herdr.PaneID }) {
			return ReopenResult{}, fmt.Errorf("task %s: %w", name, ErrRootPaneGone)
		}
	default:
		res := ReopenResult{Task: t, Action: ReopenFocused}
		if o.Focus {
			if err := m.focus(ctx, t.Herdr); err != nil {
				return ReopenResult{}, err
			}
		}
		return res, nil
	}

	// The launch here only decides the action and the tab's env: the pane
	// runs `hook relaunch`, which works the command out again at launch.
	launch, action, err := m.reopenLaunch(t, w, o.Fresh)
	if err != nil {
		return ReopenResult{}, fmt.Errorf("task %s: %w", name, err)
	}
	relaunch := m.relaunchArgv(t.ID, o.Fresh)
	typed := adapter.ShellJoin(relaunch)
	if live[0].Status == StatusStopped {
		// The pane's shell may be elsewhere, and after a herdr restart it no
		// longer has the tab's env; relaunch adds the env itself.
		typed = adapter.ShellJoin([]string{"cd", t.Dirs[0]}) + " && " + typed
	}
	// Checked before anything changes, so a refusal leaves the task as it was.
	if err := checkTyped(typed); err != nil {
		return ReopenResult{}, fmt.Errorf("task %s: %w", name, err)
	}

	res := ReopenResult{Action: action, Warnings: launch.Warnings}
	if live[0].Status == StatusStopped {
		if err := m.typeInPane(ctx, t.Herdr.PaneID, typed); err != nil {
			return ReopenResult{}, err
		}
	} else {
		if t, err = m.reopenInNewTab(ctx, t, w, taskEnv(t, w, launch), relaunch); err != nil {
			return ReopenResult{}, err
		}
		// The agent's own hook may not report before the next herdr restart:
		// Codex runs it with the first message. omp's extension registers
		// once omp runs: herdr drops a registration made before that.
		if action == ReopenResumed && t.Agent != "omp" {
			if _, err := m.RegisterResume(ctx, t.ID); err != nil && !errors.Is(err, ErrResumeUnsupported) {
				res.Warnings = append(res.Warnings, fmt.Sprintf("the agent will not be resumed after a herdr restart until it reports its session: %v", err))
			}
		}
	}

	res.Task = t
	if live[0].Status == StatusClosed {
		if warning := m.closeHomeTab(ctx, "reopened", w.Name, t.Herdr.WorkspaceID, t.Herdr.TabID); warning != "" {
			res.Warnings = append(res.Warnings, warning)
		}
	}
	if o.Focus {
		if err := m.focus(ctx, t.Herdr); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("task reopened, but its tab could not be focused: %v", err))
		}
	}
	return res, nil
}

// checkTyped refuses text that would act as keys when typed into a pane.
func checkTyped(text string) error {
	if strings.ContainsFunc(text, unicode.IsControl) {
		return fmt.Errorf("%q: %w", text, ErrControlCharacter)
	}
	return nil
}

// typeInPane types command into a pane. Every command typed goes through it,
// as the last guard behind the checks each caller makes before it changes
// anything.
func (m *Manager) typeInPane(ctx context.Context, paneID, command string) error {
	if err := checkTyped(command); err != nil {
		return err
	}
	return m.Herdr.RunInPane(ctx, paneID, command)
}

func (m *Manager) reopenLaunch(t Task, w workspace.Workspace, fresh bool) (adapter.Launch, ReopenAction, error) {
	a, err := m.adapter(t.Agent)
	if err != nil {
		return adapter.Launch{}, "", err
	}
	notes, err := notesPath(w)
	if err != nil {
		return adapter.Launch{}, "", err
	}
	var notesText []byte
	if notes != "" {
		if notesText, err = os.ReadFile(notes); err != nil {
			return adapter.Launch{}, "", fmt.Errorf("notes file: %w", err)
		}
	}
	spec := adapter.Spec{TaskID: t.ID, Dirs: t.Dirs, Notes: notes, NotesText: string(notesText), Self: m.Self, StateDir: m.Store.Dir()}
	var warning string
	if t.AgentSessionID != "" && !fresh {
		if transcriptGone(t.AgentTranscript) {
			warning = fmt.Sprintf("session %s has nothing saved (no message was sent, or its transcript was removed); started a new agent", t.AgentSessionID)
		} else if launch, ok := a.Resume(t.AgentSessionID, spec); ok {
			return launch, ReopenResumed, nil
		}
	}
	launch, err := a.Start(spec)
	if warning != "" {
		launch.Warnings = append(launch.Warnings, warning)
	}
	return launch, ReopenStarted, err
}

// transcriptGone reports whether the agent never saved the session or
// removed it since: Claude reports a session id before its first message
// writes the transcript, and resuming it then fails. Only a missing file
// counts; any other error leaves the resume to the agent.
func transcriptGone(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

// reopenInNewTab runs the agent in a new tab and stores its ids. The tab is
// closed again when that fails, so the task stays as it was and reopen can
// run again.
func (m *Manager) reopenInNewTab(ctx context.Context, t Task, w workspace.Workspace, env, argv []string) (Task, error) {
	wsID, err := m.ensureWorkspace(ctx, w, false)
	if err != nil {
		return Task{}, err
	}
	tab, err := m.Herdr.CreateTab(ctx, wsID, herdr.CreateOpts{Cwd: t.Dirs[0], Label: t.Name, Env: env})
	if err != nil {
		return Task{}, err
	}
	if err := m.typeInPane(ctx, tab.RootPane.ID, adapter.ShellJoin(argv)); err != nil {
		return Task{}, m.closeAfter(ctx, tab.Tab.ID, err)
	}
	t.Herdr = HerdrRef{WorkspaceID: wsID, TabID: tab.Tab.ID, PaneID: tab.RootPane.ID}
	t.UpdatedAt = m.now()
	err = m.Store.Update(func(st *State) error {
		stored := st.FindID(t.ID)
		if stored == nil {
			return fmt.Errorf("task %s/%s is gone", t.Workspace, t.Name)
		}
		stored.Herdr, stored.UpdatedAt = t.Herdr, t.UpdatedAt
		t = *stored
		return nil
	})
	if err != nil {
		return Task{}, m.closeAfter(ctx, tab.Tab.ID, err)
	}
	return t, nil
}

func (m *Manager) focus(ctx context.Context, h HerdrRef) error {
	if err := m.Herdr.FocusWorkspace(ctx, h.WorkspaceID); err != nil {
		return err
	}
	return m.Herdr.FocusTab(ctx, h.TabID)
}
