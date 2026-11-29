// Package ui holds multiroot's terminal UI, shown in herdr's popup pane.
package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// DefaultStartTimeout bounds a whole start from the popup.
const DefaultStartTimeout = 30 * time.Second

// DefaultIsolatedStartTimeout bounds an isolated start, which checks out a
// worktree per repo first.
const DefaultIsolatedStartTimeout = 5 * time.Minute

// StartFunc starts a task; *task.Manager's Start method satisfies it.
type StartFunc func(ctx context.Context, o task.StartOpts) (task.StartResult, error)

// StartFormOptions configures the start form.
type StartFormOptions struct {
	Workspaces      []workspace.Workspace
	Agents          []string
	Start           StartFunc
	Timeout         time.Duration
	IsolatedTimeout time.Duration
	Create          CreateFunc // saves a workspace made in the popup
	Dir             string     // the focused pane's directory
	Home            string
	Workspace       string // selected first
	FocusTask       func(ctx context.Context, workspace, task string) error
}

// Select values for the create entries; workspace names are slugs, so they
// cannot collide.
const (
	newWorkspaceEntry    = "\x00new"
	importWorkspaceEntry = "\x00import"
)

// subForm is a screen shown in place of the start form until it reports
// workspaceSavedMsg or formBackMsg.
type subForm interface {
	Init() tea.Cmd
	Update(msg tea.Msg) tea.Cmd
	View() string
}

type phase int

const (
	phaseForm phase = iota
	phaseSub
	phaseStarting
	phaseDone
)

// startFocusedMsg reports focusing the started task's tab.
type startFocusedMsg struct{ err error }

type startedMsg struct {
	res task.StartResult
	err error
}

// startTimedOutMsg reports a start whose deadline passed; done delivers its
// result once it has rolled back.
type startTimedOutMsg struct {
	done    <-chan startedMsg
	timeout time.Duration
}

type startForm struct {
	opts    StartFormOptions
	phase   phase
	form    *huh.Form
	sub     subForm
	spinner spinner.Model

	ws, name, agent string
	isolate         bool
	presetFor       string // the workspace whose isolate setting isolate was last set from
	cancelling      bool
	// movingBack is set by a shift+tab until the next key: huh validates a
	// field whenever it loses focus, and an empty task name is only an error
	// when the user moves on.
	movingBack bool

	message      string
	focusOnClose bool // the key that closes the report focuses the task first
}

func newStartForm(o StartFormOptions) *startForm {
	if o.Timeout == 0 {
		o.Timeout = DefaultStartTimeout
	}
	if o.IsolatedTimeout == 0 {
		o.IsolatedTimeout = DefaultIsolatedStartTimeout
	}
	m := &startForm{opts: o, spinner: spinner.New(), phase: phaseForm, ws: o.Workspace}
	m.buildForm()
	return m
}

func (m *startForm) buildForm() {
	wsOptions := make([]huh.Option[string], 0, len(m.opts.Workspaces)+2)
	for _, w := range m.opts.Workspaces {
		label := fmt.Sprintf("%s (%d repos)", w.Name, len(w.Repos))
		wsOptions = append(wsOptions, huh.NewOption(label, w.Name))
	}
	wsOptions = append(wsOptions,
		huh.NewOption("+ New workspace…", newWorkspaceEntry),
		huh.NewOption("+ Import .code-workspace…", importWorkspaceEntry),
	)
	agentOptions := make([]huh.Option[string], 0, 1+len(m.opts.Agents))
	agentOptions = append(agentOptions, huh.NewOption("workspace default", ""))
	for _, a := range m.opts.Agents {
		agentOptions = append(agentOptions, huh.NewOption(a, a))
	}
	m.form = huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Key("workspace").Title("Workspace").Options(wsOptions...).Value(&m.ws),
		huh.NewInput().Key("task").Title("Task name").Placeholder("fix-auth").Validate(m.checkTaskName).Value(&m.name),
		huh.NewSelect[string]().Key("agent").Title("Agent").Options(agentOptions...).Value(&m.agent),
		huh.NewConfirm().Key("isolate").Title("Isolate in worktrees").Value(&m.isolate),
	)).WithShowHelp(true)
	m.presetIsolate()
}

// presetIsolate sets the isolate field from the selected workspace's
// setting whenever the selection changes.
func (m *startForm) presetIsolate() {
	ws := m.ws
	if ws == "" && len(m.opts.Workspaces) > 0 {
		ws = m.opts.Workspaces[0].Name
	}
	if ws == m.presetFor {
		return
	}
	m.presetFor = ws
	m.isolate = false
	for _, w := range m.opts.Workspaces {
		if w.Name == ws {
			m.isolate = w.Isolate
		}
	}
}

func (m *startForm) checkTaskName(name string) error {
	if name == "" {
		if m.movingBack {
			return nil
		}
		return errors.New("enter a task name")
	}
	return workspace.ValidName(name)
}

// Init starts on the task name when the workspace was chosen already.
func (m *startForm) Init() tea.Cmd {
	if m.opts.Workspace != "" {
		return tea.Batch(m.form.Init(), m.form.NextField())
	}
	return m.form.Init()
}

func isCreateEntry(ws string) bool {
	return ws == newWorkspaceEntry || ws == importWorkspaceEntry
}

// openSub replaces the start form with the form for the picked create entry.
func (m *startForm) openSub() tea.Cmd {
	taken := make([]string, len(m.opts.Workspaces))
	for i, w := range m.opts.Workspaces {
		taken[i] = w.Name
	}
	if m.ws == importWorkspaceEntry {
		m.sub = newImportForm(importFormOptions{Dir: m.opts.Dir, Home: m.opts.Home, Taken: taken, Agents: m.opts.Agents, Create: m.opts.Create})
	} else {
		m.sub = newWorkspaceForm(wsFormOptions{Title: "new workspace", Dir: m.opts.Dir, Home: m.opts.Home, Taken: taken, Agents: m.opts.Agents, Create: m.opts.Create})
	}
	m.phase = phaseSub
	return m.sub.Init()
}

// closeSub shows the start form again, with ws selected; a saved workspace
// moves the focus on to the task name.
func (m *startForm) closeSub(ws string, saved bool) tea.Cmd {
	m.sub = nil
	m.phase = phaseForm
	m.ws = ws
	m.buildForm()
	cmds := []tea.Cmd{m.form.Init()}
	if saved {
		cmds = append(cmds, m.form.NextField())
	}
	return tea.Batch(cmds...)
}

func (m *startForm) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if msg, ok := msg.(startFocusedMsg); ok {
		return m.focused(msg)
	}
	switch m.phase {
	case phaseDone:
		if _, ok := msg.(tea.KeyPressMsg); ok {
			if m.focusOnClose {
				m.focusOnClose = false
				return m, m.focusTask()
			}
			return m, tea.Quit
		}
	case phaseSub:
		switch msg := msg.(type) {
		case workspaceSavedMsg:
			m.opts.Workspaces = append(m.opts.Workspaces, msg.w)
			slices.SortFunc(m.opts.Workspaces, func(a, b workspace.Workspace) int { return strings.Compare(a.Name, b.Name) })
			return m, m.closeSub(msg.w.Name, true)
		case formBackMsg:
			return m, m.closeSub(m.ws, false)
		case tea.KeyPressMsg:
			if msg.String() == "ctrl+c" && !screenBusy(m.sub) {
				return m, tea.Quit
			}
		}
		return m, m.sub.Update(msg)
	case phaseForm:
		k, isKey := msg.(tea.KeyPressMsg)
		if isKey && k.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if isKey && k.Code == tea.KeyEscape {
			return m, goBack
		}
		if isKey {
			m.movingBack = k.String() == "shift+tab"
		}
		onWorkspace := m.form.GetFocusedField().GetKey() == "workspace"
		form, cmd := m.form.Update(msg)
		if f, ok := form.(*huh.Form); ok {
			m.form = f
		}
		m.presetIsolate()
		if isKey && onWorkspace && isCreateEntry(m.ws) && (k.String() == "enter" || k.String() == "tab") {
			return m, m.openSub()
		}
		switch m.form.State {
		case huh.StateCompleted:
			if isCreateEntry(m.ws) {
				return m, m.openSub()
			}
			return m, m.submit()
		case huh.StateAborted:
			return m, goBack
		}
		return m, cmd
	case phaseStarting:
		switch msg := msg.(type) {
		case startedMsg:
			return m.finish(msg)
		case startTimedOutMsg:
			m.cancelling = true
			return m, func() tea.Msg {
				r := <-msg.done
				if r.err != nil {
					r.err = fmt.Errorf("start timed out after %s: %w", msg.timeout, r.err)
				}
				return r
			}
		case tea.KeyPressMsg:
			// Leaving while cancelling may cut a rollback short; it is the
			// way out of a start stuck waiting for another multiroot.
			if m.cancelling && msg.String() == "ctrl+c" {
				return m, tea.Quit
			}
		case spinner.TickMsg:
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}

// goBack leaves the form for the tree it runs in.
func goBack() tea.Msg { return formBackMsg{} }

// busy reports a start that must not be cut short: until it has timed out
// and is cancelling, leaving could stop it halfway.
func (m *startForm) busy() bool {
	return m.phase == phaseStarting && !m.cancelling || m.phase == phaseSub && screenBusy(m.sub)
}

// screenBusy reports whether s runs something ctrl+c must not cut short.
func screenBusy(s subForm) bool {
	b, ok := s.(interface{ busy() bool })
	return ok && b.busy()
}

// submit starts the task in the background so the UI keeps responding; the
// result arrives as a startedMsg.
func (m *startForm) submit() tea.Cmd {
	m.phase = phaseStarting
	isolate := m.isolate
	opts := task.StartOpts{Workspace: m.ws, Task: m.name, Agent: m.agent, Isolate: &isolate}
	start, timeout := m.opts.Start, m.opts.Timeout
	if isolate {
		timeout = m.opts.IsolatedTimeout
	}
	run := func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		// Cancelling after Start returns, from the goroutine, would make a
		// finished start and a done context ready together, and select
		// picks one at random: an instant result could show as a timeout.
		defer cancel()
		done := make(chan startedMsg, 1)
		go func() {
			res, err := start(ctx, opts)
			done <- startedMsg{res: res, err: err}
		}()
		// Start may block where the context does not reach (the ops lock),
		// so the timeout is reported here; the popup then waits for Start
		// to roll back before it can close.
		select {
		case msg := <-done:
			return msg
		case <-ctx.Done():
			return startTimedOutMsg{done: done, timeout: timeout}
		}
	}
	return tea.Batch(m.spinner.Tick, run)
}

// finish reports a start. The task's tab gets focus only as the popup
// closes: herdr hides a popup when another tab is focused.
func (m *startForm) finish(msg startedMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil && len(msg.res.Warnings) == 0 {
		return m, m.focusTask()
	}
	m.phase = phaseDone
	m.focusOnClose = msg.err == nil
	var b strings.Builder
	if msg.err != nil {
		fmt.Fprintf(&b, "Could not start %s: %v\n", m.name, msg.err)
	} else {
		fmt.Fprintf(&b, "Started %s in %s.\n", m.name, m.ws)
		for _, w := range msg.res.Warnings {
			fmt.Fprintf(&b, "\nwarning: %s\n", w)
		}
	}
	b.WriteString("\nPress any key to close.")
	m.message = b.String()
	return m, nil
}

func (m *startForm) focusTask() tea.Cmd {
	focus, ws, name := m.opts.FocusTask, m.ws, m.name
	if focus == nil {
		return tea.Quit
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		return startFocusedMsg{err: focus(ctx, ws, name)}
	}
}

// focused closes the popup, unless the focus failed before the user had
// read anything: the task then started without them seeing where.
func (m *startForm) focused(msg startFocusedMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil || m.phase == phaseDone {
		return m, tea.Quit
	}
	m.phase = phaseDone
	m.message = fmt.Sprintf("Started %s in %s, but its tab could not be focused: %v\n\nPress any key to close.", m.name, m.ws, msg.err)
	return m, nil
}

func (m *startForm) View() tea.View {
	switch m.phase {
	case phaseSub:
		return tea.NewView(m.sub.View())
	case phaseForm:
		return tea.NewView("multiroot · start a task\n\n" + m.form.View())
	case phaseStarting:
		if m.cancelling {
			return tea.NewView(fmt.Sprintf("%s Starting %s timed out; cancelling… (ctrl+c leaves now)", m.spinner.View(), m.name))
		}
		return tea.NewView(fmt.Sprintf("%s Starting %s in %s…", m.spinner.View(), m.name, m.ws))
	default:
		return tea.NewView(m.message)
	}
}
