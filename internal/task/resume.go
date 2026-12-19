package task

import (
	"context"
	"errors"
	"fmt"
	"slices"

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
	return m.report(ctx, taskID, "idle", true)
}

// report sends herdr the state of the task's agent with the resume command.
// herdr 0.9.1 rejects a report with a resume command, so there the state goes
// alone, unless needResume asks for ErrResumeUnsupported.
func (m *Manager) report(ctx context.Context, taskID, state string, needResume bool) (ResumeRegistration, error) {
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
	var argv []string
	switch {
	case v.AtLeast(minResumeHerdr):
		// herdr wants a plain command name first.
		argv = append([]string{"env"}, m.relaunchArgv(t.ID, false)...)
		if err := herdr.CheckResumeArgv(argv); err != nil {
			return ResumeRegistration{}, fmt.Errorf("task %s: %w", name, err)
		}
	case needResume:
		return ResumeRegistration{}, fmt.Errorf("%w: herdr is %s", ErrResumeUnsupported, v)
	}
	r := ResumeRegistration{PaneID: t.Herdr.PaneID, Seq: m.now().UnixNano()}
	err = m.Herdr.ReportAgent(ctx, r.PaneID, herdr.AgentReport{
		Source:    "multiroot",
		Agent:     t.Agent,
		State:     state,
		Seq:       r.Seq,
		SessionID: t.AgentSessionID,
		Resume:    argv,
	})
	if err != nil {
		return ResumeRegistration{}, err
	}
	return r, nil
}

// agentStates are the states an agent's extension reports.
var agentStates = []string{"idle", "working", "blocked"}

// StateReport is what an agent's extension reports: the state of the agent
// in PaneID, which runs session SessionID for task TaskID.
type StateReport struct {
	Agent     string
	TaskID    string
	PaneID    string
	State     string
	SessionID string
}

// ReportState stores the reported session on the task, which a /new in the
// agent changes, and passes the state on to herdr with the resume command.
// Reports are for the pane the task is in only: a nested agent inherits the
// task's env.
func (m *Manager) ReportState(ctx context.Context, r StateReport) (ResumeRegistration, error) {
	if !slices.Contains(agentStates, r.State) {
		return ResumeRegistration{}, fmt.Errorf("%w: unknown state %q", ErrSessionIgnored, r.State)
	}
	if !sessionIDPattern.MatchString(r.SessionID) {
		return ResumeRegistration{}, fmt.Errorf("%w: session id %q is not an agent session id", ErrSessionIgnored, r.SessionID)
	}
	st, err := m.Store.Load()
	if err != nil {
		return ResumeRegistration{}, err
	}
	if t := st.FindID(r.TaskID); t == nil || t.AgentSessionID != r.SessionID {
		if err := m.storeReportedSession(r); err != nil {
			return ResumeRegistration{}, err
		}
	} else if err := checkReport(t, r); err != nil {
		return ResumeRegistration{}, err
	}
	return m.report(ctx, r.TaskID, r.State, false)
}

// storeReportedSession takes the ops lock like RecordSession: the extension
// can report while start still holds it.
func (m *Manager) storeReportedSession(r StateReport) error {
	unlock, err := m.Store.Lock()
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()
	return m.Store.Update(func(st *State) error {
		t := st.FindID(r.TaskID)
		if t == nil {
			return fmt.Errorf("%w: no task %s", ErrSessionIgnored, r.TaskID)
		}
		if err := checkReport(t, r); err != nil {
			return err
		}
		t.AgentSessionID, t.AgentTranscript = r.SessionID, ""
		t.UpdatedAt = m.now()
		return nil
	})
}

func checkReport(t *Task, r StateReport) error {
	switch {
	case t.Agent != r.Agent:
		return fmt.Errorf("%w: task %s/%s runs %s, not %s", ErrSessionIgnored, t.Workspace, t.Name, t.Agent, r.Agent)
	case t.Herdr.PaneID != r.PaneID:
		return fmt.Errorf("%w: task %s/%s is in pane %s, not %s", ErrSessionIgnored, t.Workspace, t.Name, t.Herdr.PaneID, r.PaneID)
	}
	return nil
}
