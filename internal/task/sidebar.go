package task

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// sidebarSource is the source multiroot reports herdr metadata under.
const sidebarSource = "multiroot"

// sidebarTimeout bounds the refresh after Open, Start and Finish.
const sidebarTimeout = 5 * time.Second

// tokenLimit is the most characters herdr keeps of a token value.
const tokenLimit = 80

// minDetail is how short fitToken shortens a branch before it gives up on
// branches altogether.
const minDetail = 8

const tokenSep = " · "

// repoHead is what the $repos token shows for one repo. An empty branch
// means the repo could not be read.
type repoHead struct {
	name   string
	branch string
	dirty  bool
}

// repoWork is what the $task token shows for one repo of an isolated task.
// commits is -1 when the task's base no longer resolves.
type repoWork struct {
	name    string
	gone    bool
	commits int
	dirty   bool
}

// RefreshSidebar reports the $repos token of each multiroot workspace open
// in herdr and the $task token of its isolated tasks whose pane is open; with
// herdrWorkspaceID set, only that workspace's. It changes neither git nor the
// state, so it reads without the ops lock. A failure for one workspace or
// task does not stop the others.
func (m *Manager) RefreshSidebar(ctx context.Context, herdrWorkspaceID string) error {
	seq := m.now().UnixMilli()
	st, err := m.Store.Load()
	if err != nil {
		return err
	}
	listed, err := m.Herdr.ListWorkspaces(ctx)
	if err != nil {
		return err
	}
	var panes []herdr.Pane
	panesRead := false
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(st.Workspaces)) {
		id := st.Workspaces[name].HerdrWorkspaceID
		if herdrWorkspaceID != "" && id != herdrWorkspaceID {
			continue
		}
		if !slices.ContainsFunc(listed, func(l herdr.Workspace) bool { return ownedBy(l, name, id) }) {
			continue
		}
		w, err := m.Workspaces.Get(name)
		if errors.Is(err, workspace.ErrNotFound) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("workspace %s: %w", name, err))
			continue
		}
		heads := make([]repoHead, 0, len(w.Repos))
		for _, r := range w.Repos {
			heads = append(heads, readRepoHead(ctx, r))
		}
		if err := m.Herdr.ReportWorkspaceToken(ctx, id, sidebarSource, seq, "repos", reposToken(heads)); err != nil {
			errs = append(errs, fmt.Errorf("workspace %s: %w", name, err))
		}
		for _, t := range st.Tasks {
			if t.Workspace != name || !t.Isolated {
				continue
			}
			if !panesRead {
				if panes, err = m.Herdr.ListPanes(ctx); err != nil {
					errs = append(errs, err)
					break
				}
				panesRead = true
			}
			open := func(p herdr.Pane) bool {
				return p.ID == t.Herdr.PaneID && p.TabID == t.Herdr.TabID && p.WorkspaceID == id
			}
			if !slices.ContainsFunc(panes, open) {
				continue
			}
			if err := m.reportTaskWork(ctx, t, seq); err != nil {
				errs = append(errs, fmt.Errorf("task %s/%s: %w", t.Workspace, t.Name, err))
			}
		}
	}
	return errors.Join(errs...)
}

// refreshSidebar refreshes the tokens of the multiroot workspace a command
// just changed. The command has already succeeded, so a failure is dropped:
// the next hook refreshes the tokens again.
func (m *Manager) refreshSidebar(ctx context.Context, workspace string) {
	if !m.Sidebar {
		return
	}
	st, err := m.Store.Load()
	if err != nil {
		return
	}
	id := st.Workspaces[workspace].HerdrWorkspaceID
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sidebarTimeout)
	defer cancel()
	_ = m.RefreshSidebar(ctx, id)
}

func (m *Manager) reportTaskWork(ctx context.Context, t Task, seq int64) error {
	wts, _, err := m.inspectWorktrees(ctx, t)
	if err != nil {
		return err
	}
	work := make([]repoWork, 0, len(wts))
	for _, wt := range wts {
		work = append(work, repoWork{
			name:    wt.name,
			gone:    !wt.exists,
			commits: wt.commits,
			dirty:   len(wt.changed) > 0 || wt.loose > 0,
		})
	}
	return m.Herdr.ReportPaneToken(ctx, t.Herdr.PaneID, sidebarSource, seq, "task", taskToken(work))
}

func readRepoHead(ctx context.Context, r workspace.Repo) repoHead {
	head := repoHead{name: r.DirName()}
	dir, err := r.Dir()
	if err != nil {
		return head
	}
	if ok, err := gitx.IsWorkTree(ctx, dir); err != nil || !ok {
		return head
	}
	branch, err := gitx.HeadName(ctx, dir)
	if err != nil {
		return head
	}
	changes, err := gitx.StatusChanges(ctx, dir)
	if err != nil {
		return head
	}
	head.branch = branch
	head.dirty = len(changes.Tracked)+len(changes.Untracked) > 0
	return head
}

// tokenPart is one repo in a token: name, an optional detail and a marker.
type tokenPart struct {
	name, detail, mark string
	shrinkable         bool
}

func (p tokenPart) String() string {
	if p.detail == "" {
		return p.name + p.mark
	}
	return p.name + " " + p.detail + p.mark
}

func reposToken(heads []repoHead) string {
	parts := make([]tokenPart, 0, len(heads))
	for _, h := range heads {
		p := tokenPart{name: h.name, detail: h.branch, shrinkable: true}
		if h.branch == "" {
			p.detail, p.shrinkable = "?", false
		}
		if h.dirty {
			p.mark = "*"
		}
		parts = append(parts, p)
	}
	return fitToken(parts)
}

func taskToken(work []repoWork) string {
	var parts []tokenPart
	for _, w := range work {
		p := tokenPart{name: w.name}
		switch {
		case w.gone:
			p.detail = "gone"
		case w.commits < 0:
			p.detail = "+?"
		case w.commits > 0:
			p.detail = "+" + strconv.Itoa(w.commits)
		}
		if w.dirty {
			p.mark = "*"
		}
		if p.detail == "" && p.mark == "" {
			continue
		}
		parts = append(parts, p)
	}
	return fitToken(parts)
}

// fitToken joins parts within tokenLimit: it shortens the longest branch
// from the left first, then drops the details, then cuts the text.
func fitToken(parts []tokenPart) string {
	join := func() string {
		s := make([]string, len(parts))
		for i, p := range parts {
			s[i] = p.String()
		}
		return strings.Join(s, tokenSep)
	}
	for {
		over := utf8.RuneCountInString(join()) - tokenLimit
		if over <= 0 {
			return join()
		}
		longest := -1
		for i, p := range parts {
			n := utf8.RuneCountInString(p.detail)
			if p.shrinkable && n > minDetail && (longest < 0 || n > utf8.RuneCountInString(parts[longest].detail)) {
				longest = i
			}
		}
		if longest < 0 {
			break
		}
		parts[longest].detail = shortenLeft(parts[longest].detail, max(minDetail, utf8.RuneCountInString(parts[longest].detail)-over))
	}
	for i := range parts {
		parts[i].detail = ""
	}
	return cut(join(), tokenLimit)
}

// shortenLeft keeps the last n-1 characters of s behind an ellipsis.
func shortenLeft(s string, n int) string {
	r := []rune(s)
	return "…" + string(r[len(r)-(n-1):])
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
