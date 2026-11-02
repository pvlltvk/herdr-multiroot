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

// StartFunc starts a task; *task.Manager's Start method satisfies it.
type StartFunc func(ctx context.Context, o task.StartOpts) (task.StartResult, error)

// StartFormOptions configures the start form.
type StartFormOptions struct {
	Workspaces []workspace.Workspace
	Agents     []string
	Start      StartFunc
	Timeout    time.Duration
	Create     CreateFunc // saves a workspace made in the popup
	Dir        string     // the focused pane's directory
	Home       string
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
	Update(tea.Msg) tea.Cmd
	View() string
}

// RunStartForm shows the start form until the task starts or the user leaves.
func RunStartForm(o StartFormOptions) error {
	_, err := tea.NewProgram(newStartForm(o)).Run()
	return err
}

type phase int

const (
	phaseForm phase = iota
	phaseSub
	phaseStarting
	phaseDone
)

type startedMsg struct {
	res task.StartResult
	err error
}

type startForm struct {
	opts    StartFormOptions
	phase   phase
	form    *huh.Form
	sub     subForm
	spinner spinner.Model

	ws, name, agent string
	// movingBack is set by a shift+tab until the next key: huh validates a
	// field whenever it loses focus, and an empty task name is only an error
	// when the user moves on.
	movingBack bool

	message string
}

func newStartForm(o StartFormOptions) *startForm {
	if o.Timeout == 0 {
		o.Timeout = DefaultStartTimeout
	}
	m := &startForm{opts: o, spinner: spinner.New(), phase: phaseForm}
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
	agentOptions := []huh.Option[string]{huh.NewOption("workspace default", "")}
	for _, a := range m.opts.Agents {
		agentOptions = append(agentOptions, huh.NewOption(a, a))
	}
	m.form = huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Key("workspace").Title("Workspace").Options(wsOptions...).Value(&m.ws),
		huh.NewInput().Key("task").Title("Task name").Placeholder("fix-auth").Validate(m.checkTaskName).Value(&m.name),
		huh.NewSelect[string]().Key("agent").Title("Agent").Options(agentOptions...).Value(&m.agent),
	)).WithShowHelp(true)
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

func (m *startForm) Init() tea.Cmd {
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
		m.sub = newImportForm(importFormOptions{Dir: m.opts.Dir, Home: m.opts.Home, Taken: taken, Create: m.opts.Create})
	} else {
		m.sub = newWorkspaceForm(wsFormOptions{Title: "new workspace", Dir: m.opts.Dir, Home: m.opts.Home, Taken: taken, Create: m.opts.Create})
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
	switch m.phase {
	case phaseDone:
		if _, ok := msg.(tea.KeyPressMsg); ok {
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
			if msg.String() == "ctrl+c" {
				return m, tea.Quit
			}
		}
		return m, m.sub.Update(msg)
	case phaseForm:
		k, isKey := msg.(tea.KeyPressMsg)
		if isKey && (k.Code == tea.KeyEscape || k.String() == "ctrl+c") {
			return m, tea.Quit
		}
		if isKey {
			m.movingBack = k.String() == "shift+tab"
		}
		onWorkspace := m.form.GetFocusedField().GetKey() == "workspace"
		form, cmd := m.form.Update(msg)
		if f, ok := form.(*huh.Form); ok {
			m.form = f
		}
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
			return m, tea.Quit
		}
		return m, cmd
	case phaseStarting:
		switch msg := msg.(type) {
		case startedMsg:
			return m.finish(msg)
		case spinner.TickMsg:
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	}
	return m, nil
}

// submit starts the task in the background so the UI keeps responding; the
// result arrives as a startedMsg.
func (m *startForm) submit() tea.Cmd {
	m.phase = phaseStarting
	opts := task.StartOpts{Workspace: m.ws, Task: m.name, Agent: m.agent, Focus: true}
	start, timeout := m.opts.Start, m.opts.Timeout
	run := func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		done := make(chan startedMsg, 1)
		go func() {
			res, err := start(ctx, opts)
			done <- startedMsg{res: res, err: err}
		}()
		// Start may block outside herdr calls (the ops lock), where the
		// context does not reach, so the timeout is enforced here too.
		select {
		case msg := <-done:
			return msg
		case <-ctx.Done():
			return startedMsg{err: fmt.Errorf("start timed out after %s", timeout)}
		}
	}
	return tea.Batch(m.spinner.Tick, run)
}

func (m *startForm) finish(msg startedMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil && len(msg.res.Warnings) == 0 {
		return m, tea.Quit
	}
	m.phase = phaseDone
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

func (m *startForm) View() tea.View {
	switch m.phase {
	case phaseSub:
		return tea.NewView(m.sub.View())
	case phaseForm:
		return tea.NewView("multiroot · start a task\n\n" + m.form.View())
	case phaseStarting:
		return tea.NewView(fmt.Sprintf("%s Starting %s in %s…", m.spinner.View(), m.name, m.ws))
	default:
		return tea.NewView(m.message)
	}
}
