package ui

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

const (
	gitTimeout  = 2 * time.Second
	saveTimeout = 10 * time.Second
)

// CreateFunc saves a new workspace; *workspace.Store's Create satisfies it.
type CreateFunc func(ctx context.Context, w workspace.Workspace) error

type wsFormOptions struct {
	Title  string
	Dir    string // the focused pane's directory; relative paths resolve against it
	Home   string
	Taken  []string // names of existing workspaces
	Agents []string // the default agents to choose from
	Create CreateFunc
	Import *workspace.Workspace // pre-fill from an imported file instead of Dir
	// Edit is the workspace being edited. Fields the form does not show are
	// saved as they are.
	Edit *workspace.Workspace
	// NameLocked says why the name cannot change; empty when it can.
	NameLocked string
}

// workspaceSavedMsg reports a workspace the form has written.
type workspaceSavedMsg struct{ w workspace.Workspace }

// formBackMsg asks the parent to leave a sub-form without changes.
type formBackMsg struct{}

type saveFailedMsg struct{ err error }

type wsFocus int

const (
	focusName wsFocus = iota
	focusList
	focusAdd
)

type repoEntry struct {
	repo workspace.Repo
	top  string // git top level, to spot the same repo under another path
	err  error  // why the repo cannot be saved; nil when it passed its checks
}

// wsForm creates a workspace: a name and an ordered list of repos, the first
// being primary. It runs inside the start form and reports back with
// workspaceSavedMsg or formBackMsg.
type wsForm struct {
	opts    wsFormOptions
	name    textinput.Model
	add     pathField
	repos   []repoEntry
	focus   wsFocus
	cursor  int
	message string
	agent   string
	isolate bool
	saving  bool
	height  int // 0 until the window size is known
}

func newWorkspaceForm(o wsFormOptions) *wsForm {
	name := textinput.New()
	name.Prompt = ""
	name.Placeholder = "shop"
	m := &wsForm{opts: o, name: name, add: newPathField("path to a git repo", nil), agent: "claude"}

	switch {
	case o.Edit != nil:
		m.name.SetValue(o.Edit.Name)
		m.agent, m.isolate = cmp.Or(o.Edit.DefaultAgent, m.agent), o.Edit.Isolate
		for _, r := range o.Edit.Repos {
			abs, err := r.Dir()
			if err != nil {
				m.repos = append(m.repos, repoEntry{repo: r, err: err})
				continue
			}
			m.repos = append(m.repos, m.check(r, abs))
		}
	case o.Import != nil:
		m.name.SetValue(o.Import.Name)
		for _, r := range o.Import.Repos {
			abs := resolvePath(r.Path, o.Dir, o.Home)
			r.Path = displayPath(abs, o.Home)
			m.repos = append(m.repos, m.check(r, abs))
		}
	case o.Dir != "":
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		top, err := gitx.TopLevel(ctx, o.Dir)
		cancel()
		if err == nil {
			m.repos = append(m.repos, m.check(workspace.Repo{Path: displayPath(top, o.Home)}, top))
			m.name.SetValue(workspace.Slug(filepath.Base(top)))
		}
	}
	m.name.CursorEnd()
	if len(m.repos) > 0 {
		m.setFocus(focusAdd)
	} else {
		m.setFocus(focusName)
	}
	return m
}

// check runs the per-repo checks and compares r with the repos already
// listed.
func (m *wsForm) check(r workspace.Repo, abs string) repoEntry {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	if err := workspace.CheckRepo(ctx, r); err != nil {
		return repoEntry{repo: r, err: err}
	}
	top, err := gitx.TopLevel(ctx, abs)
	if err != nil {
		return repoEntry{repo: r, err: err}
	}
	for _, o := range m.repos {
		if o.top == top {
			return repoEntry{repo: r, err: fmt.Errorf("%s is already in the list as %s", r.Path, o.repo.Path)}
		}
		if o.repo.DirName() == r.DirName() {
			return repoEntry{repo: r, err: fmt.Errorf("repo name %q is already used by %s", r.DirName(), o.repo.Path)}
		}
	}
	return repoEntry{repo: r, top: top}
}

func (m *wsForm) setFocus(f wsFocus) tea.Cmd {
	m.focus = f
	m.name.Blur()
	m.add.Blur()
	switch f {
	case focusName:
		return m.name.Focus()
	case focusAdd:
		return m.add.Focus()
	case focusList:
	}
	return nil
}

func (m *wsForm) busy() bool { return m.saving }

func (m *wsForm) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case saveFailedMsg:
		m.saving = false
		m.message = msg.err.Error()
		return nil
	case tea.WindowSizeMsg:
		m.height = msg.Height
		return nil
	}
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m.forward(msg)
	}
	if m.saving {
		return nil
	}
	switch k.String() {
	case "esc":
		return func() tea.Msg { return formBackMsg{} }
	case "ctrl+s":
		return m.save()
	case "ctrl+g":
		m.nextAgent()
		return nil
	case "ctrl+t":
		m.isolate = !m.isolate
		return nil
	}
	switch m.focus {
	case focusName:
		switch k.String() {
		case "enter", "tab", "down":
			return m.setFocus(focusAdd)
		}
		if m.opts.NameLocked != "" {
			return nil
		}
	case focusList:
		return m.updateList(k.String())
	case focusAdd:
		switch k.String() {
		case "tab":
			if !m.add.complete(m.opts.Dir, m.opts.Home) {
				m.message = "no matching paths"
			}
			return nil
		case "enter":
			if strings.TrimSpace(m.add.Value()) == "" {
				return m.save()
			}
			m.addFromField()
			return nil
		case "up":
			if len(m.repos) > 0 {
				m.cursor = len(m.repos) - 1
				return m.setFocus(focusList)
			}
			return nil
		case "shift+tab":
			return m.setFocus(focusName)
		}
	}
	return m.forward(msg)
}

func (m *wsForm) nextAgent() {
	agents := m.opts.Agents
	if len(agents) == 0 {
		return
	}
	i := slices.Index(agents, m.agent)
	m.agent = agents[(i+1)%len(agents)]
}

func (m *wsForm) updateList(key string) tea.Cmd {
	switch key {
	case "up":
		m.cursor = max(m.cursor-1, 0)
	case "down":
		if m.cursor < len(m.repos)-1 {
			m.cursor++
			return nil
		}
		return m.setFocus(focusAdd)
	case "ctrl+d":
		m.repos = slices.Delete(m.repos, m.cursor, m.cursor+1)
		if len(m.repos) == 0 {
			return m.setFocus(focusAdd)
		}
		m.cursor = min(m.cursor, len(m.repos)-1)
	case "enter", "tab":
		return m.setFocus(focusAdd)
	case "shift+tab":
		return m.setFocus(focusName)
	}
	return nil
}

func (m *wsForm) forward(msg tea.Msg) tea.Cmd {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		m.message = ""
	}
	switch m.focus {
	case focusName:
		var cmd tea.Cmd
		m.name, cmd = m.name.Update(msg)
		return cmd
	case focusAdd:
		return m.add.Update(msg)
	case focusList:
	}
	return nil
}

func (m *wsForm) addFromField() {
	abs := resolvePath(strings.TrimSpace(m.add.Value()), m.opts.Dir, m.opts.Home)
	e := m.check(workspace.Repo{Path: displayPath(abs, m.opts.Home)}, abs)
	if e.err != nil {
		m.message = e.err.Error()
		return
	}
	m.repos = append(m.repos, e)
	m.add.SetValue("")
	m.message = ""
}

func (m *wsForm) save() tea.Cmd {
	name := strings.TrimSpace(m.name.Value())
	if err := workspace.ValidName(name); err != nil {
		m.message = err.Error()
		return nil
	}
	if slices.Contains(m.opts.Taken, name) && (m.opts.Edit == nil || name != m.opts.Edit.Name) {
		m.message = fmt.Sprintf("workspace %s already exists", name)
		return nil
	}
	if len(m.repos) == 0 {
		m.message = "add at least one repo"
		return nil
	}
	var w workspace.Workspace
	if m.opts.Edit != nil {
		w = *m.opts.Edit
	}
	w.Name, w.DefaultAgent, w.Isolate, w.Repos = name, m.agent, m.isolate, nil
	for _, e := range m.repos {
		if e.err != nil {
			m.message = "remove the repos marked ✗ first"
			return nil
		}
		w.Repos = append(w.Repos, e.repo)
	}
	m.saving = true
	m.message = ""
	create := m.opts.Create
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		if err := create(ctx, w); err != nil {
			return saveFailedMsg{err: err}
		}
		return workspaceSavedMsg{w: w}
	}
}

func (m *wsForm) View() string {
	lines := []string{"multiroot · " + m.opts.Title, "", "Name"}
	nameLine := "  " + m.name.View()
	if m.opts.NameLocked != "" {
		nameLine = fmt.Sprintf("  %s  (cannot be renamed: %s)", m.name.Value(), m.opts.NameLocked)
	}
	lines = append(lines, nameLine, "")
	isolate := "no"
	if m.isolate {
		isolate = "yes"
	}
	lines = append(lines, fmt.Sprintf("Default agent %s · isolate tasks %s  (ctrl+g, ctrl+t)", m.agent, isolate), "", "Repos (first is primary)")
	focusFrom, focusTo := 2, 3
	if len(m.repos) == 0 {
		lines = append(lines, "  none yet")
	}
	for i, e := range m.repos {
		marker := "  "
		if m.focus == focusList && i == m.cursor {
			marker = "> "
			focusFrom, focusTo = len(lines), len(lines)
		}
		status := "✓"
		if e.err != nil {
			status = "✗ " + e.err.Error()
		}
		lines = append(lines, fmt.Sprintf("%s%d. %-32s %s", marker, i+1, e.repo.Path, status))
	}
	lines = append(lines, "", "Add repo  (tab completes, enter adds, enter on an empty field saves)")
	addFrom := len(lines) - 1
	lines = append(lines, strings.Split(m.add.View(), "\n")...)
	if m.focus == focusAdd {
		focusFrom, focusTo = addFrom, len(lines)-1
	}
	switch {
	case m.saving:
		lines = append(lines, "", "Saving…")
	case m.message != "":
		lines = append(lines, "", m.message)
	}
	lines = append(lines, "", "↑ repos · ctrl+d remove · shift+tab name · ctrl+s save · esc back")
	return strings.Join(scrollLines(lines, focusFrom, focusTo, m.height), "\n")
}

// scrollLines keeps lines from..to in view when lines do not fit in height,
// marking the lines left out above and below. A height of 0 fits all.
func scrollLines(lines []string, from, to, height int) []string {
	if height <= 0 || len(lines) <= height {
		return lines
	}
	inner := max(height-2, 1)
	start := 0
	if to >= inner {
		start = to - inner + 1
	}
	start = min(start, from)
	end := min(start+inner, len(lines))
	out := make([]string, 0, height)
	if start > 0 {
		out = append(out, "  ↑ more")
	}
	out = append(out, lines[start:end]...)
	if end < len(lines) {
		out = append(out, "  ↓ more")
	}
	return out
}

func (m *wsForm) repoPaths() []string {
	paths := make([]string, len(m.repos))
	for i, e := range m.repos {
		paths[i] = e.repo.Path
	}
	return paths
}

func (m *wsForm) focusAdd() bool { return m.focus == focusAdd }

func (m *wsForm) Init() tea.Cmd { return m.setFocus(m.focus) }
