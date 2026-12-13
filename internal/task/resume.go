package task

import (
	"context"
	"errors"
	"fmt"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// ErrResumeUnsupported is returned when herdr is too old to relaunch agents.
var ErrResumeUnsupported = errors.New("herdr cannot relaunch agents before 0.9.2")

var minResumeHerdr = herdr.Version{Major: 0, Minor: 9, Patch: 2}

// ResumeRegistration is what RegisterResume reported to herdr.
type ResumeRegistration struct {
	PaneID string
	Seq    int64
}

// RegisterResume tells herdr how to relaunch the agent of task taskID in its
// pane after a restart: `hook relaunch`, which adds the tab's env itself,
// since herdr runs the command in a fresh pane. herdr keeps the command in
// its session file, so it holds no env values.
func (m *Manager) RegisterResume(ctx context.Context, taskID string) (ResumeRegistration, error) {
	st, err := m.Store.Load()
	if err != nil {
		return ResumeRegistration{}, err
	}
	t := st.FindID(taskID)
	if t == nil {
		return ResumeRegistration{}, fmt.Errorf("%w: no task %s", ErrSessionIgnored, taskID)
	}
	name := t.Workspace + "/" + t.Name
	if t.AgentSessionID == "" {
		return ResumeRegistration{}, fmt.Errorf("task %s: no agent session to resume", name)
	}
	w, err := m.Workspaces.Get(t.Workspace)
	if err != nil {
		return ResumeRegistration{}, fmt.Errorf("task %s: %w", name, err)
	}
	// The notes file need only exist when herdr relaunches the agent, which
	// may be long after this.
	var notes string
	if w.Notes != "" {
		if notes, err = workspace.ExpandPath(w.Notes); err != nil {
			return ResumeRegistration{}, fmt.Errorf("task %s: %w", name, err)
		}
	}
	a, err := m.adapter(t.Agent)
	if err != nil {
		return ResumeRegistration{}, fmt.Errorf("task %s: %w", name, err)
	}
	spec := adapter.Spec{TaskID: t.ID, Dirs: t.Dirs, Notes: notes, Self: m.Self, StateDir: m.Store.Dir()}
	if _, ok := a.Resume(t.AgentSessionID, spec); !ok {
		if e, ok := a.(adapter.ResumeExplainer); ok {
			return ResumeRegistration{}, fmt.Errorf("task %s: %s cannot resume session %s: %s", name, t.Agent, t.AgentSessionID, e.NoResumeReason(t.AgentSessionID, spec))
		}
		return ResumeRegistration{}, fmt.Errorf("task %s: %s cannot resume session %s", name, t.Agent, t.AgentSessionID)
	}

	v, err := m.Herdr.Version(ctx)
	if err != nil {
		return ResumeRegistration{}, err
	}
	if !v.AtLeast(minResumeHerdr) {
		return ResumeRegistration{}, fmt.Errorf("%w: herdr is %s", ErrResumeUnsupported, v)
	}
	// herdr wants a plain command name first.
	argv := append([]string{"env"}, m.relaunchArgv(t.ID, false)...)
	if err := herdr.CheckResumeArgv(argv); err != nil {
		return ResumeRegistration{}, fmt.Errorf("task %s: %w", name, err)
	}
	r := ResumeRegistration{PaneID: t.Herdr.PaneID, Seq: m.now().UnixNano()}
	err = m.Herdr.ReportAgent(ctx, r.PaneID, herdr.AgentReport{
		Source:    "multiroot",
		Agent:     t.Agent,
		State:     "idle",
		Seq:       r.Seq,
		SessionID: t.AgentSessionID,
		Resume:    argv,
	})
	if err != nil {
		return ResumeRegistration{}, err
	}
	return r, nil
}
