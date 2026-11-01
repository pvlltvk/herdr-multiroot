// Package ui holds multiroot's terminal UI, shown in herdr's popup pane.
package ui

import (
	"context"
	"fmt"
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
}

// RunStartForm shows the start form until the task starts or the user leaves.
func RunStartForm(o StartFormOptions) error {
	_, err := tea.NewProgram(newStartForm(o)).Run()
	return err
}

type phase int

const (
	phaseHint phase = iota
	phaseForm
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
	spinner spinner.Model

	ws, name, agent string

	message string
}

func newStartForm(o StartFormOptions) *startForm {
	if o.Timeout == 0 {
		o.Timeout = DefaultStartTimeout
	}
	m := &startForm{opts: o, spinner: spinner.New()}
	if len(o.Workspaces) == 0 {
		m.phase = phaseHint
		return m
	}
	m.phase = phaseForm

	wsOptions := make([]huh.Option[string], len(o.Workspaces))
	for i, w := range o.Workspaces {
		label := fmt.Sprintf("%s (%d repos)", w.Name, len(w.Repos))
		wsOptions[i] = huh.NewOption(label, w.Name)
	}
	agentOptions := []huh.Option[string]{huh.NewOption("workspace default", "")}
	for _, a := range o.Agents {
		agentOptions = append(agentOptions, huh.NewOption(a, a))
	}
	m.form = huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Title("Workspace").Options(wsOptions...).Value(&m.ws),
		huh.NewInput().Title("Task name").Placeholder("fix-auth").Validate(workspace.ValidName).Value(&m.name),
		huh.NewSelect[string]().Title("Agent").Options(agentOptions...).Value(&m.agent),
	)).WithShowHelp(true)
	return m
}

func (m *startForm) Init() tea.Cmd {
	if m.form == nil {
		return nil
	}
	return m.form.Init()
}

func (m *startForm) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m.phase {
	case phaseHint, phaseDone:
		if _, ok := msg.(tea.KeyPressMsg); ok {
			return m, tea.Quit
		}
	case phaseForm:
		if k, ok := msg.(tea.KeyPressMsg); ok && (k.Code == tea.KeyEscape || k.String() == "ctrl+c") {
			return m, tea.Quit
		}
		form, cmd := m.form.Update(msg)
		if f, ok := form.(*huh.Form); ok {
			m.form = f
		}
		switch m.form.State {
		case huh.StateCompleted:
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
	case phaseHint:
		return tea.NewView("No workspaces yet.\n\nAdd one from a shell:\n  multiroot ws add <name> <repo-path>...\n\nPress any key to close.")
	case phaseForm:
		return tea.NewView("multiroot · start a task\n\n" + m.form.View())
	case phaseStarting:
		return tea.NewView(fmt.Sprintf("%s Starting %s in %s…", m.spinner.View(), m.name, m.ws))
	default:
		return tea.NewView(m.message)
	}
}
