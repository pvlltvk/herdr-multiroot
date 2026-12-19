package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// loadTimeout bounds one load of the tree's workspaces and statuses.
const loadTimeout = 5 * time.Second

// DefaultRefreshEvery is how long the tree waits after a load before the next.
const DefaultRefreshEvery = 2 * time.Second

// actionTimeout bounds opening a workspace or focusing a tab, which may
// create a herdr workspace.
const actionTimeout = 30 * time.Second

// finishTimeout bounds a finish, which removes a worktree per repo.
const finishTimeout = 5 * time.Minute

// FinishFunc finishes a task; *task.Manager's Finish method satisfies it.
type FinishFunc func(ctx context.Context, workspace, task string, force bool) (task.FinishResult, error)

// ReopenFunc brings back a task; *task.Manager's Reopen method satisfies it.
type ReopenFunc func(ctx context.Context, o task.ReopenOpts) (task.ReopenResult, error)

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
	RepoStates            RepoStatesFunc
	ReadPane              ReadPaneFunc
	PreviewEvery          time.Duration
	OpenWorkspace         func(ctx context.Context, name string) error
	FocusTask             func(ctx context.Context, workspace, task string) error
	// Reopen, when set, is what Enter on a task runs instead of FocusTask.
	Reopen          ReopenFunc
	UpdateWorkspace func(ctx context.Context, oldName string, w workspace.Workspace) error
	RemoveWorkspace func(ctx context.Context, name string) error
	Finish          FinishFunc
	// CloseTab closes the task's tab after a finish run from inside it,
	// once its notes are read; the popup closes with it.
	CloseTab func(ctx context.Context, tabID string) error

	// For the start, new and import forms.
	Agents               []string
	Start                StartFunc
	StartTimeout         time.Duration
	IsolatedStartTimeout time.Duration
	Create               CreateFunc
	Dir                  string // the focused pane's directory
	Home                 string
}

// RunTree shows the tree until the user leaves it.
func RunTree(o TreeOptions) error {
	m := newTree(o)
	m.color = true
	_, err := tea.NewProgram(m).Run()
	return err
}

type overviewMsg struct {
	views []task.WorkspaceView
	err   error
}

// actionDoneMsg reports an action run from the tree; quit closes the popup
// when it succeeded.
type actionDoneMsg struct {
	err  error
	quit bool
	done string // the notice on success
}

// ownTabClosedMsg reports closing the tab of a task finished from inside it.
type ownTabClosedMsg struct{ err error }

type reopenDoneMsg struct {
	task task.Status
	res  task.ReopenResult
	err  error
}

type finishDoneMsg struct {
	ws    string
	name  string
	force bool
	res   task.FinishResult
	err   error
}

// prompt is a question shown in place of the tree; y runs yes, any other key
// drops it.
type prompt struct {
	text string
	yes  func() tea.Cmd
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
	color  bool // style agent names; off in tests, which compare plain text

	loading bool // a load is running
	pending bool // reload once the running load is done
	gen     int  // counts finished loads

	details details
	busy    bool   // an action is running
	notice  string // the outcome of the last action, until the next key

	screen       subForm // a form shown in place of the tree
	selectAfter  *rowKey // a saved row to select once a load has it
	prompt       *prompt
	finishing    bool        // a finish is running; it is not cut short
	removing     bool        // a delete is running; it is not cut short
	reopening    bool        // a reopen is running; it is not cut short
	report       string      // a finish's or reopen's outcome, shown until a key
	quitOnKey    bool        // the key that dismisses the report also closes the popup
	reopenedTask task.Status // focused when the report of its reopen closes
	ownTab       string      // the finished task's tab the popup belongs to, closed after the report
}

// startScreen runs the start form as one of the tree's screens.
type startScreen struct{ *startForm }

func (s *startScreen) Update(msg tea.Msg) tea.Cmd {
	_, cmd := s.startForm.Update(msg)
	return cmd
}

func (s *startScreen) View() string { return s.startForm.View().Content }

func newTree(o TreeOptions) *treeModel {
	if o.RefreshEvery == 0 {
		o.RefreshEvery = DefaultRefreshEvery
	}
	if o.PreviewEvery == 0 {
		o.PreviewEvery = DefaultPreviewEvery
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
	if m.screen != nil {
		if cmd, handled := m.updateScreen(msg); handled {
			return m, cmd
		}
	}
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
	case reposMsg, previewMsg, previewTickMsg:
		return m, m.updateDetails(msg)
	case finishDoneMsg:
		m.finished(msg)
		return m, nil
	case ownTabClosedMsg:
		m.busy = false
		if msg.err == nil {
			return m, tea.Quit
		}
		m.report = fmt.Sprintf("Could not close the tab: %v\n\nPress any key to try again.", msg.err)
		return m, nil
	case reopenDoneMsg:
		return m, m.reopened(msg)
	case actionDoneMsg:
		m.busy, m.removing = false, false
		if msg.err == nil && msg.quit {
			return m, tea.Quit
		}
		m.setNotice(msg.done)
		if msg.err != nil {
			m.setNotice("! " + msg.err.Error())
		}
		return m, m.reload()
	}
	return m, nil
}

// updateScreen gives the open form what is not the tree's own: keys, window
// sizes and the form's messages. Its result closes it.
func (m *treeModel) updateScreen(msg tea.Msg) (tea.Cmd, bool) {
	// The start form's own create forms report back to the start form.
	if s, ok := m.screen.(*startScreen); ok && s.phase == phaseSub {
		switch msg.(type) {
		case workspaceSavedMsg, formBackMsg:
			return m.screen.Update(msg), true
		}
	}
	switch msg := msg.(type) {
	case overviewMsg, refreshMsg, reposMsg, previewMsg, previewTickMsg, actionDoneMsg, finishDoneMsg, reopenDoneMsg:
		return nil, false
	case workspaceSavedMsg:
		m.screen = nil
		m.selectAfter = &rowKey{ws: msg.w.Name}
		m.details.valid = false
		return m.reload(), true
	case formBackMsg:
		m.screen = nil
		return m.reload(), true
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" && !screenBusy(m.screen) {
			return tea.Quit, true
		}
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.scroll()
	}
	return m.screen.Update(msg), true
}

func (m *treeModel) openScreen(s subForm) tea.Cmd {
	m.screen = s
	s.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	return s.Init()
}

// edit opens the workspace form on the selected row's workspace. Its name
// can change only while it has no tasks.
func (m *treeModel) edit() tea.Cmd {
	if len(m.rows) == 0 || m.opts.UpdateWorkspace == nil {
		return nil
	}
	v := m.views[m.rows[m.cursor].ws]
	if v.Missing {
		m.setNotice("The workspace file of " + v.Workspace.Name + " is gone; finish its tasks.")
		return nil
	}
	locked := ""
	if n := len(v.Tasks); n > 0 {
		locked = "it has " + plural(n, "task")
	}
	w, update := v.Workspace, m.opts.UpdateWorkspace
	return m.openScreen(newWorkspaceForm(wsFormOptions{
		Title:      "edit workspace",
		Dir:        m.opts.Dir,
		Home:       m.opts.Home,
		Taken:      m.takenNames(),
		Agents:     m.opts.Agents,
		Edit:       &w,
		NameLocked: locked,
		Create:     func(ctx context.Context, nw workspace.Workspace) error { return update(ctx, w.Name, nw) },
	}))
}

func (m *treeModel) workspaces() []workspace.Workspace {
	var list []workspace.Workspace
	for _, v := range m.views {
		if !v.Missing {
			list = append(list, v.Workspace)
		}
	}
	return list
}

func (m *treeModel) takenNames() []string {
	names := make([]string, 0, len(m.views))
	for _, v := range m.views {
		names = append(names, v.Workspace.Name)
	}
	return names
}

// start opens the start form for the selected row's workspace.
func (m *treeModel) start() tea.Cmd {
	if len(m.workspaces()) == 0 {
		m.setNotice("Create a workspace first: n, or i to import one.")
		return nil
	}
	v := m.views[m.rows[m.cursor].ws]
	if v.Missing {
		m.setNotice("The workspace file of " + v.Workspace.Name + " is gone; finish its tasks.")
		return nil
	}
	return m.openScreen(&startScreen{newStartForm(StartFormOptions{
		Workspaces:      m.workspaces(),
		Agents:          m.opts.Agents,
		Start:           m.opts.Start,
		Timeout:         m.opts.StartTimeout,
		IsolatedTimeout: m.opts.IsolatedStartTimeout,
		Create:          m.opts.Create,
		Dir:             m.opts.Dir,
		Home:            m.opts.Home,
		Workspace:       v.Workspace.Name,
		FocusTask:       m.opts.FocusTask,
	})})
}

func (m *treeModel) setOverview(msg overviewMsg) tea.Cmd {
	m.loading = false
	m.gen++
	m.err = msg.err
	var selected tea.Cmd
	if msg.err == nil {
		m.setViews(msg.views)
		selected = m.selectionChanged()
	}
	m.scroll()
	if m.pending {
		m.pending = false
		return tea.Batch(m.reload(), selected)
	}
	gen := m.gen
	return tea.Batch(selected, tea.Tick(m.opts.RefreshEvery, func(time.Time) tea.Msg { return refreshMsg{gen: gen} }))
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
	// A load that started before a save does not have the saved row yet;
	// the wait for it ends when a load has it or the user moves.
	if m.selectAfter != nil && m.selectRow(*m.selectAfter) {
		m.selectAfter = nil
	} else if was != nil {
		m.selectRow(*was)
	}
	m.cursor = min(m.cursor, max(len(m.rows)-1, 0))
	m.scroll()
}

func (m *treeModel) selectRow(k rowKey) bool {
	for i, r := range m.rows {
		if m.key(r) == k {
			m.cursor = i
			return true
		}
	}
	return false
}

func (m *treeModel) press(k tea.KeyPressMsg) tea.Cmd {
	if k.String() == "ctrl+c" {
		switch {
		case m.finishing || m.removing || m.reopening:
			return nil
		case m.report != "" && m.quitOnKey:
			// The reopen report: ctrl+c closes it, as any key does.
		case m.ownTab == "":
			return tea.Quit
		case m.report == "":
			return nil // the finished task's tab is being closed
		}
		// Otherwise the notes of a task finished from inside its tab are
		// shown: ctrl+c closes that tab, as any key does.
	}
	if m.report != "" {
		m.report = ""
		if m.quitOnKey {
			return focusThenQuit(m.opts.FocusTask, m.reopenedTask)
		}
		if m.ownTab != "" {
			return m.closeOwnTab()
		}
		return m.reload()
	}
	if m.help {
		m.help = false
		return nil
	}
	if p := m.prompt; p != nil {
		m.prompt = nil
		if k.String() == "y" || k.String() == "Y" {
			return p.yes()
		}
		return nil
	}
	m.setNotice("")
	if m.busy {
		return nil
	}
	switch k.String() {
	case "enter":
		return m.enter()
	case "s":
		return m.start()
	case "e":
		return m.edit()
	case "d":
		return m.remove()
	case "F":
		return m.askFinish()
	case "R":
		ts, ok := m.selectedTask()
		if !ok {
			m.explainTaskKey("R reopens a task")
		} else if m.opts.Reopen != nil {
			return m.reopen(ts, true)
		}
	case "n":
		return m.openScreen(newWorkspaceForm(wsFormOptions{Title: "new workspace", Dir: m.opts.Dir, Home: m.opts.Home, Taken: m.takenNames(), Agents: m.opts.Agents, Create: m.opts.Create}))
	case "i":
		return m.openScreen(newImportForm(importFormOptions{Dir: m.opts.Dir, Home: m.opts.Home, Taken: m.takenNames(), Agents: m.opts.Agents, Create: m.opts.Create}))
	case "q", "esc":
		return tea.Quit
	case "?":
		m.help = true
	case "j", "down":
		return m.move(1)
	case "k", "up":
		return m.move(-1)
	}
	return nil
}

func (m *treeModel) setNotice(s string) {
	m.notice = s
	m.scroll()
}

// run runs an action in the background; its outcome arrives as
// actionDoneMsg.
func (m *treeModel) run(timeout time.Duration, done string, quit bool, action func(ctx context.Context) error) tea.Cmd {
	m.busy = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		return actionDoneMsg{err: action(ctx), quit: quit, done: done}
	}
}

// remove deletes the selected row's workspace after a y/N. The CLI's rule
// applies first: a workspace with tasks stays.
func (m *treeModel) remove() tea.Cmd {
	if len(m.rows) == 0 || m.opts.RemoveWorkspace == nil {
		return nil
	}
	v := m.views[m.rows[m.cursor].ws]
	name := v.Workspace.Name
	if n := len(v.Tasks); n > 0 {
		m.setNotice(fmt.Sprintf("Workspace %s has %s; finish them first.", name, plural(n, "task")))
		return nil
	}
	remove := m.opts.RemoveWorkspace
	m.prompt = &prompt{
		text: fmt.Sprintf("Delete workspace %s? Its repos are not touched. y/N", name),
		yes: func() tea.Cmd {
			m.removing = true
			return m.run(actionTimeout, "Deleted "+name+".", false, func(ctx context.Context) error { return remove(ctx, name) })
		},
	}
	return nil
}

// askFinish asks before finishing the selected task, since finishing closes
// its tab and the agent with it.
func (m *treeModel) askFinish() tea.Cmd {
	ts, ok := m.selectedTask()
	if !ok {
		m.explainTaskKey("F finishes a task")
		return nil
	}
	if m.opts.Finish == nil {
		return nil
	}
	m.prompt = &prompt{
		text: fmt.Sprintf("Finish %s? y/N", ts.Name),
		yes:  func() tea.Cmd { return m.finish(ts, false) },
	}
	return nil
}

// explainTaskKey tells why a task key did nothing on the selected workspace
// row.
func (m *treeModel) explainTaskKey(what string) {
	if len(m.rows) == 0 {
		return
	}
	v := m.views[m.rows[m.cursor].ws]
	if len(v.Tasks) == 0 {
		m.setNotice(v.Workspace.Name + " has no tasks.")
		return
	}
	m.setNotice(fmt.Sprintf("%s: select one of %s's tasks.", what, v.Workspace.Name))
}

func (m *treeModel) finish(ts task.Status, force bool) tea.Cmd {
	m.busy, m.finishing = true, true
	finish := m.opts.Finish
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), finishTimeout)
		defer cancel()
		res, err := finish(ctx, ts.Workspace, ts.Name, force)
		return finishDoneMsg{ws: ts.Workspace, name: ts.Name, force: force, res: res, err: err}
	}
}

// finished shows a finish's notes or error. A refusal that force overrides
// is offered once more with force; the task's work is backed up first.
func (m *treeModel) finished(msg finishDoneMsg) {
	m.busy, m.finishing = false, false
	refused := errors.Is(msg.err, task.ErrUncommitted) || errors.Is(msg.err, task.ErrAgentBusy)
	if refused && !msg.force {
		ts := task.Status{Workspace: msg.ws, Name: msg.name}
		m.prompt = &prompt{
			text: fmt.Sprintf("Could not finish %s: %v\n\nForce: back up work, delete ignored files, finish? y/N", msg.name, msg.err),
			yes:  func() tea.Cmd { return m.finish(ts, true) },
		}
		return
	}
	if msg.err != nil {
		m.report = fmt.Sprintf("Could not finish %s: %v", msg.name, msg.err)
	} else {
		m.report = "Finished " + msg.name + "."
		for _, n := range msg.res.Notes {
			m.report += "\n" + n
		}
		if m.ownTab = msg.res.OwnTab; m.ownTab != "" {
			m.report += "\n\nPress any key to close its tab and this popup."
			return
		}
	}
	m.report += "\n\nPress any key."
}

// closeOwnTab closes the tab the popup belongs to, which herdr closes the
// popup with; quitting covers a herdr that does not. A failed close is
// offered again.
func (m *treeModel) closeOwnTab() tea.Cmd {
	closeTab, id := m.opts.CloseTab, m.ownTab
	if closeTab == nil {
		return tea.Quit
	}
	m.busy = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		return ownTabClosedMsg{err: closeTab(ctx, id)}
	}
}

// enter opens the selected workspace or goes to the selected task, which
// Reopen brings back when it is closed or stopped. Without Reopen, a closed
// task has nowhere to go; its details say what to do instead.
func (m *treeModel) enter() tea.Cmd {
	if len(m.rows) == 0 {
		return nil
	}
	r := m.rows[m.cursor]
	v := m.views[r.ws]
	var run func(ctx context.Context) error
	switch {
	case r.task >= 0 && m.opts.Reopen != nil:
		return m.reopen(v.Tasks[r.task], false)
	case r.task < 0 && !v.Missing && m.opts.OpenWorkspace != nil:
		name := v.Workspace.Name
		run = func(ctx context.Context) error { return m.opts.OpenWorkspace(ctx, name) }
		m.setNotice("Opening " + name + "…")
	case r.task >= 0 && v.Tasks[r.task].Status != task.StatusClosed && m.opts.FocusTask != nil:
		ts := v.Tasks[r.task]
		run = func(ctx context.Context) error { return m.opts.FocusTask(ctx, ts.Workspace, ts.Name) }
	default:
		return nil
	}
	return m.run(actionTimeout, "", true, run)
}

// reopen runs Reopen in the background. The manager decides from the live
// status, so a row shown as running whose agent has exited is reopened too.
func (m *treeModel) reopen(ts task.Status, fresh bool) tea.Cmd {
	m.busy, m.reopening = true, true
	m.setNotice("Reopening " + ts.Name + "…")
	reopen := m.opts.Reopen
	o := task.ReopenOpts{Workspace: ts.Workspace, Task: ts.Name, Fresh: fresh}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		res, err := reopen(ctx, o)
		return reopenDoneMsg{task: ts, res: res, err: err}
	}
}

// reopened closes the popup after a reopen, unless there is an error or a
// warning to read first.
func (m *treeModel) reopened(msg reopenDoneMsg) tea.Cmd {
	m.busy, m.reopening = false, false
	if msg.err != nil {
		m.setNotice("! " + msg.err.Error())
		return m.reload()
	}
	if len(msg.res.Warnings) == 0 {
		return focusThenQuit(m.opts.FocusTask, msg.task)
	}
	m.setNotice("")
	m.report = "Reopened " + msg.task.Name + "."
	for _, w := range msg.res.Warnings {
		m.report += "\nwarning: " + w
	}
	m.report += "\n\nPress any key to close."
	m.quitOnKey, m.reopenedTask = true, msg.task
	return nil
}

// focusThenQuit goes to the task's tab as the popup closes. herdr hides a
// popup when another tab gets focus and then refuses to open a new one, so
// the popup focuses only once nothing is left to read. A failed focus leaves
// the user where they were.
func focusThenQuit(focus func(ctx context.Context, workspace, task string) error, ts task.Status) tea.Cmd {
	if focus == nil {
		return tea.Quit
	}
	return tea.Sequence(func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		_ = focus(ctx, ts.Workspace, ts.Name)
		return nil
	}, tea.Quit)
}

func (m *treeModel) move(by int) tea.Cmd {
	if len(m.rows) == 0 {
		return nil
	}
	m.cursor = max(0, min(m.cursor+by, len(m.rows)-1))
	m.selectAfter = nil
	m.scroll()
	return m.selectionChanged()
}

// bodyHeight is the number of lines left for the tree and the details under
// the title and above the error and key lines.
func (m *treeModel) bodyHeight() int {
	h := m.height - 3
	if m.err != nil {
		h--
	}
	if m.notice != "" {
		h--
	}
	return max(h, 1)
}

func (m *treeModel) sideBySide() bool {
	return m.width >= sideBySideWidth
}

func (m *treeModel) showsDetails() bool {
	return m.loaded && len(m.rows) > 0
}

// detailsHeight is the height of the details below the tree, including
// their separator line; 0 when they sit beside it or there is no room. The
// tree takes the lines its rows need, up to half.
func (m *treeModel) detailsHeight() int {
	h := m.bodyHeight()
	if !m.showsDetails() || m.sideBySide() || h < 4 {
		return 0
	}
	return h - max(min(len(m.rows), (h+1)/2), 1)
}

func (m *treeModel) treeHeight() int {
	return max(m.bodyHeight()-m.detailsHeight(), 1)
}

func (m *treeModel) treeWidth() int {
	if m.showsDetails() && m.sideBySide() {
		return m.width * 9 / 20
	}
	return m.width
}

// window returns the rows shown from offset and whether markers for hidden
// rows above and below take a line each.
func (m *treeModel) window() (start, end int, above, below bool) {
	h := m.treeHeight()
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
	// Too short for both markers and a row: the row wins.
	if avail < 1 && above {
		above, avail = false, avail+1
	}
	if avail < 1 && below {
		below, avail = false, avail+1
	}
	return m.offset, min(m.offset+avail, n), above, below
}

// scroll moves the window so the selected row is shown.
func (m *treeModel) scroll() {
	if len(m.rows) <= m.treeHeight() {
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
	if m.screen != nil {
		// Not cut to the width: form fields carry terminal styling, and the
		// forms fit their own lines.
		return tea.NewView(m.screen.View())
	}
	if m.help {
		return tea.NewView(m.fitLines(helpText))
	}
	if m.prompt != nil {
		return tea.NewView(m.fitLines("multiroot · workspaces\n\n" + m.prompt.text))
	}
	if m.report != "" {
		return tea.NewView(m.fitLines("multiroot · workspaces\n\n" + m.report))
	}
	out := []string{"multiroot · workspaces", ""}
	tree := m.treeLines()
	switch {
	case !m.showsDetails():
		out = append(out, tree...)
	case m.sideBySide():
		tw := m.treeWidth()
		right := m.detailLines(m.width-tw-3, m.bodyHeight())
		for i := range max(len(tree), len(right)) {
			l, r := "", ""
			if i < len(tree) {
				l = tree[i]
			}
			if i < len(right) {
				r = right[i]
			}
			out = append(out, l+strings.Repeat(" ", max(tw-utf8.RuneCountInString(l), 0))+" │ "+r)
		}
	default:
		out = append(out, tree...)
		if h := m.detailsHeight(); h > 0 {
			out = append(out, strings.Repeat("─", m.width))
			out = append(out, m.detailLines(m.width, h-1)...)
		}
	}
	if m.err != nil {
		out = append(out, fmt.Sprintf("! %v", m.err))
	}
	if m.notice != "" {
		out = append(out, m.notice)
	}
	out = append(out, m.footer())
	return tea.NewView(m.fitLines(strings.Join(out, "\n")))
}

// footer lists the keys that work on the selected row. Keys are dropped from
// the end of the list before the popup's width would cut off help and quit.
func (m *treeModel) footer() string {
	var keys []string
	switch {
	case len(m.rows) == 0:
		if m.loaded {
			keys = []string{"n new", "i import"}
		}
	case m.rows[m.cursor].task < 0:
		if m.views[m.rows[m.cursor].ws].Missing {
			keys = []string{"select a task to finish it"}
		} else {
			keys = []string{"enter open", "s start", "e edit", "d delete"}
		}
	default:
		r := m.rows[m.cursor]
		v := m.views[r.ws]
		keys = []string{"enter go to", "F finish"}
		if v.Tasks[r.task].Status == task.StatusClosed || v.Tasks[r.task].Status == task.StatusStopped {
			keys = []string{"enter reopen", "R fresh", "F finish"}
		} else if !v.Missing {
			keys = append(keys, "s start")
		}
	}
	for {
		line := strings.Join(append(slices.Clone(keys), "? help", "q quit"), " · ")
		if len(keys) == 0 || utf8.RuneCountInString(line) <= m.width {
			return line
		}
		keys = keys[:len(keys)-1]
	}
}

// treeLines renders the tree's rows, or what stands in for them, padded to
// the tree's height when details follow below.
func (m *treeModel) treeLines() []string {
	var out []string
	switch {
	case !m.loaded && m.err == nil:
		return []string{"Loading…"}
	case m.loaded && len(m.rows) == 0:
		return []string{"No workspaces yet.", "", "  n  new workspace", "  i  import a .code-workspace file"}
	}
	start, end, above, below := m.window()
	if above {
		out = append(out, fmt.Sprintf("  ↑ %d more", start))
	}
	for i := start; i < end; i++ {
		out = append(out, m.rowLine(i))
	}
	if below {
		out = append(out, fmt.Sprintf("  ↓ %d more", len(m.rows)-end))
	}
	if m.showsDetails() && !m.sideBySide() {
		for len(out) < m.treeHeight() {
			out = append(out, "")
		}
	}
	return out
}

const helpText = `multiroot · keys

enter    open the workspace, or go to the task (reopening it when closed or stopped)
R        reopen the task with a fresh agent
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
	r := m.rows[i]
	left, right := m.rowText(r)
	line := spread(marker+left, right, m.treeWidth())
	if r.task < 0 {
		return line
	}
	ts := m.views[r.ws].Tasks[r.task]
	return m.colorAgent(line, marker+m.taskRowPrefix(r), ts.Agent)
}

// colorAgent styles the agent name that follows prefix in an already cut
// line. Cutting and padding count runes, so styling comes last; a name the
// cut went through stays plain.
func (m *treeModel) colorAgent(line, prefix, agent string) string {
	if !m.color || !strings.HasPrefix(line, prefix+agent) {
		return line
	}
	return prefix + agentStyle(agent).Render(agent) + line[len(prefix+agent):]
}

func (m *treeModel) taskRowPrefix(r treeRow) string {
	branch := "├"
	if r.task == len(m.views[r.ws].Tasks)-1 {
		branch = "└"
	}
	return fmt.Sprintf("  %s %s  ", branch, m.views[r.ws].Tasks[r.task].Name)
}

func (m *treeModel) rowText(r treeRow) (left, right string) {
	v := m.views[r.ws]
	if r.task >= 0 {
		ts := v.Tasks[r.task]
		left = m.taskRowPrefix(r) + ts.Agent
		if ts.Isolated {
			left += "  isolated"
		}
		return left, statusLabel(ts.Status)
	}
	left = v.Workspace.Name
	if v.Missing {
		return left, "! missing"
	}
	left += " (" + plural(len(v.Workspace.Repos), "repo") + ")"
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
