package task

import (
	"cmp"
	"context"
	"slices"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

// Task statuses multiroot derives itself; the others are herdr agent statuses.
const (
	StatusStopped = "stopped"
	StatusClosed  = "closed"
)

// TaskStatus is a task with its live status.
type TaskStatus struct {
	Task
	Status string
}

// Status reports the live status of every task, most urgent first. It only
// reads, so it does not take the ops lock.
func (m *Manager) Status(ctx context.Context) ([]TaskStatus, error) {
	st, err := m.Store.Load()
	if err != nil {
		return nil, err
	}
	out, err := m.liveStatuses(ctx, st.Tasks)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b TaskStatus) int {
		return cmp.Or(
			cmp.Compare(statusRank(a.Status), statusRank(b.Status)),
			cmp.Compare(a.Workspace, b.Workspace),
			cmp.Compare(a.Name, b.Name),
		)
	})
	return out, nil
}

// liveStatuses looks up the live status of each task in herdr, in the order
// given.
func (m *Manager) liveStatuses(ctx context.Context, tasks []Task) ([]TaskStatus, error) {
	if len(tasks) == 0 {
		return nil, nil
	}

	workspaces, err := m.Herdr.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	live := func(t Task) bool {
		return slices.ContainsFunc(workspaces, func(l herdr.Workspace) bool { return ownedBy(l, t.Workspace, t.Herdr.WorkspaceID) })
	}

	var wanted []string
	for _, t := range tasks {
		if id := t.Herdr.WorkspaceID; live(t) && !slices.Contains(wanted, id) {
			wanted = append(wanted, id)
		}
	}
	tabs := map[string]herdr.Tab{}
	for _, id := range wanted {
		list, err := m.Herdr.ListTabs(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, tab := range list {
			tabs[tab.ID] = tab
		}
	}

	agents, err := m.Herdr.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	agentStatus := map[string]string{}
	for _, a := range agents {
		agentStatus[a.PaneID] = a.AgentStatus
	}

	out := make([]TaskStatus, 0, len(tasks))
	for _, t := range tasks {
		status := StatusClosed
		h := t.Herdr
		if tab, ok := tabs[h.TabID]; ok && live(t) {
			status = StatusStopped
			if s, ok := agentStatus[h.PaneID]; ok {
				status = moreUrgent(s, tab.AgentStatus)
			}
		}
		out = append(out, TaskStatus{Task: t, Status: status})
	}
	return out, nil
}

// moreUrgent returns the pane agent's status unless the tab's rolled-up
// status, which also covers agents in split panes, needs more attention.
func moreUrgent(pane, tab string) string {
	if statusRank(tab) < statusRank(pane) {
		return tab
	}
	return pane
}

// statusRank orders statuses by how much attention they need. Unrecognised
// statuses rank with unknown.
func statusRank(status string) int {
	switch status {
	case "blocked":
		return 0
	case "done":
		return 1
	case "working":
		return 2
	case "idle":
		return 3
	case StatusStopped:
		return 5
	case StatusClosed:
		return 6
	default:
		return 4
	}
}
