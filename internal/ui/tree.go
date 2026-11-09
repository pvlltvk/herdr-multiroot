package ui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

// loadTimeout bounds one load of the tree's workspaces and statuses.
const loadTimeout = 5 * time.Second

// DefaultRefreshEvery is how long the tree waits after a load before the next.
const DefaultRefreshEvery = 2 * time.Second

// OverviewFunc lists the workspaces with their tasks; *task.Manager's
// Overview method satisfies it.
type OverviewFunc func(ctx context.Context) ([]task.WorkspaceView, error)

// TreeOptions configures the popup's tree of workspaces and tasks.
type TreeOptions struct {
	Overview OverviewFunc
	// FocusedHerdrWorkspace is the herdr workspace the popup was opened
	// from; its row is selected first.
	FocusedHerdrWorkspace string
	RefreshEvery          time.Duration
}

// RunTree shows the tree until the user leaves it.
func RunTree(o TreeOptions) error {
	_, err := tea.NewProgram(newTree(o)).Run()
	return err
}

type overviewMsg struct {
	views []task.WorkspaceView
	err   error
}

// refreshMsg asks for the next load. Only the one scheduled after the latest
// load counts, so reloads after actions do not start a second refresh loop.
type refreshMsg struct{ gen int }

// treeRow is a workspace (task < 0) or one of its tasks.
type treeRow struct {
	ws, task int
}

type treeModel struct {
	opts   TreeOptions
	views  []task.WorkspaceView
	rows   []treeRow
	cursor int
	offset int // first row shown
	width  int
	height int
	loaded bool
	help   bool
	err    error

	loading bool // a load is running
	pending bool // reload once the running load is done
	gen     int  // counts finished loads
}

func newTree(o TreeOptions) *treeModel {
	if o.RefreshEvery == 0 {
		o.RefreshEvery = DefaultRefreshEvery
	}
	return &treeModel{opts: o, width: 80, height: 24}
}

func (m *treeModel) Init() tea.Cmd {
	return m.reload()
}

// reload loads the tree now, or right after the load that is running.
func (m *treeModel) reload() tea.Cmd {
	if m.loading {
		m.pending = true
		return nil
	}
	m.loading = true
	return m.load()
}

func (m *treeModel) load() tea.Cmd {
	overview := m.opts.Overview
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		views, err := overview(ctx)
		return overviewMsg{views: views, err: err}
	}
}

func (m *treeModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.scroll()
	case overviewMsg:
		return m, m.setOverview(msg)
	case refreshMsg:
		if msg.gen != m.gen || m.loading {
			return m, nil
		}
		return m, m.reload()
	case tea.KeyPressMsg:
		return m, m.press(msg)
	}
	return m, nil
}

func (m *treeModel) setOverview(msg overviewMsg) tea.Cmd {
	m.loading = false
	m.gen++
	m.err = msg.err
	if msg.err == nil {
		m.setViews(msg.views)
	}
	if m.pending {
		m.pending = false
		return m.reload()
	}
	gen := m.gen
	return tea.Tick(m.opts.RefreshEvery, func(time.Time) tea.Msg { return refreshMsg{gen: gen} })
}

// rowKey names a row so the selection can follow it when rows move.
type rowKey struct{ ws, task string }

func (m *treeModel) key(r treeRow) rowKey {
	v := m.views[r.ws]
	k := rowKey{ws: v.Workspace.Name}
	if r.task >= 0 {
		k.task = v.Tasks[r.task].Name
	}
	return k
}

func (m *treeModel) setViews(views []task.WorkspaceView) {
	first := !m.loaded
	var was *rowKey
	if !first && m.cursor < len(m.rows) {
		k := m.key(m.rows[m.cursor])
		was = &k
	}
	m.views = views
	m.loaded = true
	m.rows = m.rows[:0]
	for i, v := range m.views {
		m.rows = append(m.rows, treeRow{ws: i, task: -1})
		for j := range v.Tasks {
			m.rows = append(m.rows, treeRow{ws: i, task: j})
		}
	}
	if first {
		m.cursor = 0
		for i, r := range m.rows {
			v := m.views[r.ws]
			if r.task < 0 && v.Open && v.HerdrID != "" && v.HerdrID == m.opts.FocusedHerdrWorkspace {
				m.cursor = i
				break
			}
		}
	}
	if was != nil {
		for i, r := range m.rows {
			if m.key(r) == *was {
				m.cursor = i
				break
			}
		}
	}
	m.cursor = min(m.cursor, max(len(m.rows)-1, 0))
	m.scroll()
}

func (m *treeModel) press(k tea.KeyPressMsg) tea.Cmd {
	if k.String() == "ctrl+c" {
		return tea.Quit
	}
	if m.help {
		m.help = false
		return nil
	}
	switch k.String() {
	case "q", "esc":
		return tea.Quit
	case "?":
		m.help = true
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	}
	return nil
}

func (m *treeModel) move(by int) {
	m.cursor = max(0, min(m.cursor+by, len(m.rows)-1))
	m.scroll()
}

// bodyHeight is the number of lines left for rows under the title and above
// the error and key lines.
func (m *treeModel) bodyHeight() int {
	h := m.height - 3
	if m.err != nil {
		h--
	}
	return max(h, 1)
}

// window returns the rows shown from offset and whether markers for hidden
// rows above and below take a line each.
func (m *treeModel) window() (start, end int, above, below bool) {
	h := m.bodyHeight()
	n := len(m.rows)
	if n <= h {
		return 0, n, false, false
	}
	above = m.offset > 0
	avail := h
	if above {
		avail--
	}
	if m.offset+avail < n {
		below = true
		avail--
	}
	return m.offset, min(m.offset+max(avail, 1), n), above, below
}

// scroll moves the window so the selected row is shown.
func (m *treeModel) scroll() {
	if len(m.rows) <= m.bodyHeight() {
		m.offset = 0
		return
	}
	m.offset = min(m.offset, m.cursor)
	for {
		if _, end, _, _ := m.window(); m.cursor < end || m.offset >= m.cursor {
			return
		}
		m.offset++
	}
}

func (m *treeModel) View() tea.View {
	if m.help {
		return tea.NewView(m.fitLines(helpText))
	}
	var b strings.Builder
	b.WriteString("multiroot · workspaces\n\n")
	switch {
	case !m.loaded && m.err == nil:
		b.WriteString("Loading…\n")
	case m.loaded && len(m.rows) == 0:
		b.WriteString("No workspaces yet.\n\n  n  new workspace\n  i  import a .code-workspace file\n")
	default:
		start, end, above, below := m.window()
		if above {
			fmt.Fprintf(&b, "  ↑ %d more\n", start)
		}
		for i := start; i < end; i++ {
			b.WriteString(m.rowLine(i) + "\n")
		}
		if below {
			fmt.Fprintf(&b, "  ↓ %d more\n", len(m.rows)-end)
		}
	}
	if m.err != nil {
		fmt.Fprintf(&b, "! %v\n", m.err)
	}
	b.WriteString("enter open · s start · F finish · ? help · q quit")
	return tea.NewView(m.fitLines(b.String()))
}

const helpText = `multiroot · keys

enter    open the workspace, or go to the task's tab
s        start a task in the workspace
n        new workspace
i        import a .code-workspace file
e        edit the workspace
d        delete the workspace
F        finish the task
↑/↓ j/k  move
?        this help
q/esc    quit (agents keep running)

Any key closes this help.`

// fitLines cuts every line to the popup's width.
func (m *treeModel) fitLines(s string) string {
	ls := strings.Split(s, "\n")
	for i, l := range ls {
		ls[i] = truncate(l, m.width)
	}
	return strings.Join(ls, "\n")
}

func (m *treeModel) rowLine(i int) string {
	marker := "  "
	if i == m.cursor {
		marker = "> "
	}
	left, right := m.rowText(m.rows[i])
	return spread(marker+left, right, m.width)
}

func (m *treeModel) rowText(r treeRow) (left, right string) {
	v := m.views[r.ws]
	if r.task >= 0 {
		ts := v.Tasks[r.task]
		branch := "├"
		if r.task == len(v.Tasks)-1 {
			branch = "└"
		}
		left = fmt.Sprintf("  %s %s  %s", branch, ts.Name, ts.Agent)
		if ts.Isolated {
			left += "  isolated"
		}
		return left, statusLabel(ts.Status)
	}
	left = v.Workspace.Name
	switch {
	case v.Missing:
		return left, "! missing"
	case len(v.Workspace.Repos) == 1:
		left += " (1 repo)"
	default:
		left += fmt.Sprintf(" (%d repos)", len(v.Workspace.Repos))
	}
	switch {
	case !v.Open:
		right = "· not open"
	case len(v.Tasks) == 0:
		right = "○ open"
	default:
		right = statusLabel(v.Status)
	}
	return left, right
}

func statusLabel(status string) string {
	switch status {
	case "blocked", "working", "done":
		return "● " + status
	case "idle", task.StatusStopped:
		return "○ " + status
	}
	return "· " + status
}

// spread puts right at the end of a line of width, cutting left when both
// do not fit.
func spread(left, right string, width int) string {
	rw := utf8.RuneCountInString(right)
	if width < rw+4 {
		return truncate(left+" "+right, width)
	}
	left = truncate(left, width-rw-1)
	return left + strings.Repeat(" ", width-rw-utf8.RuneCountInString(left)) + right
}

// truncate cuts s to width runes, ending in … when it was cut.
func truncate(s string, width int) string {
	if utf8.RuneCountInString(s) <= width {
		return s
	}
	if width <= 0 {
		return ""
	}
	r := []rune(s)
	return string(r[:width-1]) + "…"
}
