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
	busy   string // working or blocked when any agent in the task's tab is, whatever Status shows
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
	slices.SortFunc(out, byUrgency)
	return out, nil
}

// byUrgency orders task statuses most urgent first, then by workspace and
// task name.
func byUrgency(a, b TaskStatus) int {
	return cmp.Or(
		cmp.Compare(statusRank(a.Status), statusRank(b.Status)),
		cmp.Compare(a.Workspace, b.Workspace),
		cmp.Compare(a.Name, b.Name),
	)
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
		ts := TaskStatus{Task: t, Status: StatusClosed}
		h := t.Herdr
		if tab, ok := tabs[h.TabID]; ok && live(t) {
			s, ok := agentStatus[h.PaneID]
			switch {
			case ok:
				ts.Status = moreUrgent(s, tab.AgentStatus)
			case statusRank(tab.AgentStatus) <= statusRank("working"):
				ts.Status = tab.AgentStatus
			default:
				ts.Status = StatusStopped
			}
			ts.busy = busyStatus(s, tab.AgentStatus)
		}
		out = append(out, ts)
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

// busyStatus returns blocked or working when any of the statuses is, blocked
// first, and "" otherwise. Status ranks done above working for attention, so
// it cannot tell on its own whether an agent is still busy.
func busyStatus(statuses ...string) string {
	for _, busy := range []string{"blocked", "working"} {
		if slices.Contains(statuses, busy) {
			return busy
		}
	}
	return ""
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
