package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

const (
	// DefaultPreviewEvery is how often the selected task's pane is read.
	DefaultPreviewEvery = time.Second
	previewLines        = 20
	previewTimeout      = 2 * time.Second
	// sideBySideWidth is the popup width from which the details sit beside
	// the tree instead of below it.
	sideBySideWidth = 100
)

// RepoStatesFunc reads a workspace's repos; task.RepoStates satisfies it.
type RepoStatesFunc func(ctx context.Context, w workspace.Workspace) []task.RepoState

// ReadPaneFunc returns the last lines of a pane; *herdr.Client's ReadPane
// method satisfies it.
type ReadPaneFunc func(ctx context.Context, paneID string, lines int) (string, error)

type reposMsg struct {
	ws     string
	states []task.RepoState
}

// previewMsg and previewTickMsg carry the selection they were made for, so
// replies for a row that is no longer selected are dropped.
type previewMsg struct {
	sel  int
	text string
	err  error
}

type previewTickMsg struct{ sel int }

// details is what the panel shows for the selected row.
type details struct {
	key        rowKey
	valid      bool
	sel        int // counts selection changes
	previewing bool
	preview    string
	previewErr error
	repos      map[string][]task.RepoState
}

// selectionChanged starts the reads the newly selected row needs. Called
// with the same row again, it starts a preview that could not run before,
// such as for a task whose tab has just appeared.
func (m *treeModel) selectionChanged() tea.Cmd {
	if len(m.rows) == 0 {
		return nil
	}
	r := m.rows[m.cursor]
	d := &m.details
	if k := m.key(r); !d.valid || k != d.key {
		d.key, d.valid = k, true
		d.sel++
		d.previewing, d.preview, d.previewErr = false, "", nil
		if r.task < 0 {
			return m.readRepos(m.views[r.ws].Workspace)
		}
	}
	if r.task >= 0 && !d.previewing {
		return m.startPreview()
	}
	return nil
}

func (m *treeModel) readRepos(w workspace.Workspace) tea.Cmd {
	read := m.opts.RepoStates
	if read == nil || len(w.Repos) == 0 {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		return reposMsg{ws: w.Name, states: read(ctx, w)}
	}
}

func (m *treeModel) selectedTask() (task.Status, bool) {
	if len(m.rows) == 0 {
		return task.Status{}, false
	}
	r := m.rows[m.cursor]
	if r.task < 0 {
		return task.Status{}, false
	}
	return m.views[r.ws].Tasks[r.task], true
}

func hasPane(ts task.Status) bool {
	return ts.Status != task.StatusClosed && ts.Herdr.PaneID != ""
}

func (m *treeModel) startPreview() tea.Cmd {
	ts, ok := m.selectedTask()
	if !ok || !hasPane(ts) || m.opts.ReadPane == nil {
		m.details.previewing = false
		return nil
	}
	m.details.previewing = true
	read, sel, pane := m.opts.ReadPane, m.details.sel, ts.Herdr.PaneID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), previewTimeout)
		defer cancel()
		text, err := read(ctx, pane, previewLines)
		return previewMsg{sel: sel, text: text, err: err}
	}
}

func (m *treeModel) updateDetails(msg tea.Msg) tea.Cmd {
	d := &m.details
	switch msg := msg.(type) {
	case reposMsg:
		if d.repos == nil {
			d.repos = map[string][]task.RepoState{}
		}
		d.repos[msg.ws] = msg.states
	case previewMsg:
		if msg.sel != d.sel {
			return nil
		}
		d.preview, d.previewErr = msg.text, msg.err
		sel := d.sel
		return tea.Tick(m.opts.PreviewEvery, func(time.Time) tea.Msg { return previewTickMsg{sel: sel} })
	case previewTickMsg:
		if msg.sel != d.sel {
			return nil
		}
		return m.startPreview()
	}
	return nil
}

// detailLines renders the panel for the selected row in width by height.
func (m *treeModel) detailLines(width, height int) []string {
	if height <= 0 || len(m.rows) == 0 {
		return nil
	}
	r := m.rows[m.cursor]
	v := m.views[r.ws]
	var head, tail []string
	if r.task < 0 {
		head = m.workspaceDetails(v)
	} else {
		head, tail = m.taskDetails(v.Tasks[r.task])
	}
	out := head
	if room := height - len(head); room > 0 && len(tail) > room {
		tail = tail[len(tail)-room:]
	}
	out = append(out, tail...)
	if len(out) > height {
		out = out[:height]
	}
	for i, l := range out {
		out[i] = truncate(l, width)
	}
	if r.task >= 0 {
		ts := v.Tasks[r.task]
		out[0] = m.colorAgent(out[0], ts.Name+" · ", ts.Agent)
	}
	return out
}

func (m *treeModel) workspaceDetails(v task.WorkspaceView) []string {
	if v.Missing {
		return []string{v.Workspace.Name, "Its workspace file is gone; finish its tasks."}
	}
	state := "not open"
	if v.Open {
		state = "open"
	}
	out := []string{fmt.Sprintf("%s · %s · %s", v.Workspace.Name, plural(len(v.Workspace.Repos), "repo"), state)}
	states, ok := m.details.repos[v.Workspace.Name]
	if !ok {
		for _, r := range v.Workspace.Repos {
			out = append(out, fmt.Sprintf("%s  %s", r.DirName(), r.Path))
		}
		return out
	}
	for _, s := range states {
		where := s.Branch
		switch {
		case s.Missing:
			where = "missing"
		case s.Dirty:
			where += " *"
		}
		out = append(out, fmt.Sprintf("%s  %s  %s", s.Name, s.Path, where))
	}
	return out
}

// taskDetails returns the task's facts and, separately, its pane preview,
// whose last lines are kept when space runs out.
func (m *treeModel) taskDetails(ts task.Status) (head, tail []string) {
	kind := "shared checkouts"
	if ts.Isolated {
		kind = "isolated"
	}
	head = append(head, fmt.Sprintf("%s · %s · %s · %s", ts.Name, ts.Agent, kind, ts.Status))
	if ts.Branch != "" {
		head = append(head, "branch "+ts.Branch)
	}
	head = append(head, ts.Dirs...)
	head = append(head, "── agent ──")
	reopen := m.opts.Reopen != nil
	if reopen && ts.Status == task.StatusStopped {
		head = append(head, "agent stopped — Enter to reopen · R fresh")
	}
	switch {
	case ts.Status == task.StatusClosed && reopen:
		tail = []string{"tab closed — Enter to reopen · R fresh · F to finish"}
	case ts.Status == task.StatusClosed:
		tail = []string{"tab closed — F to finish"}
	case m.details.previewErr != nil:
		tail = []string{"! could not read the agent's pane: " + m.details.previewErr.Error()}
	case m.details.preview != "":
		tail = strings.Split(strings.TrimRight(m.details.preview, "\n"), "\n")
	}
	return head, tail
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
