package task

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
)

// ErrSessionIgnored is returned for a session report that is not stored.
var ErrSessionIgnored = errors.New("session report ignored")

// sessionIDPattern covers Claude's and Codex's ids. The id comes from the
// hook's stdin and ends up in a command line, so it must not read as an
// option or carry shell or terminal syntax.
var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// SessionReport is what an agent's session hook learned: the session the
// agent in PaneID now runs for the task TaskID.
type SessionReport struct {
	Agent      string
	TaskID     string
	PaneID     string
	SessionID  string
	Cwd        string
	Transcript string
}

// RecordSession stores r.SessionID on the task it names. It takes the ops
// lock first: an agent's first hook can fire while start still holds it,
// before the task is stored.
func (m *Manager) RecordSession(_ context.Context, r SessionReport) error {
	if r.SessionID == "" {
		return fmt.Errorf("%w: no session id", ErrSessionIgnored)
	}
	if !sessionIDPattern.MatchString(r.SessionID) {
		return fmt.Errorf("%w: session id %q is not an agent session id", ErrSessionIgnored, r.SessionID)
	}
	// Codex's own background sessions run the same hook with the task's
	// env, but in another directory and without a transcript.
	if r.Transcript == "" {
		return fmt.Errorf("%w: session %s has no transcript", ErrSessionIgnored, r.SessionID)
	}
	unlock, err := m.Store.Lock()
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()
	return m.Store.Update(func(st *State) error {
		t := st.FindID(r.TaskID)
		switch {
		case t == nil:
			return fmt.Errorf("%w: no task %s", ErrSessionIgnored, r.TaskID)
		case t.Agent != r.Agent:
			return fmt.Errorf("%w: task %s/%s runs %s, not %s", ErrSessionIgnored, t.Workspace, t.Name, t.Agent, r.Agent)
		case t.Herdr.PaneID != r.PaneID:
			return fmt.Errorf("%w: task %s/%s is in pane %s, not %s", ErrSessionIgnored, t.Workspace, t.Name, t.Herdr.PaneID, r.PaneID)
		case len(t.Dirs) == 0 || !samePath(t.Dirs[0], r.Cwd):
			return fmt.Errorf("%w: session %s runs in %q, not in task %s/%s", ErrSessionIgnored, r.SessionID, r.Cwd, t.Workspace, t.Name)
		}
		t.AgentSessionID = r.SessionID
		t.AgentTranscript = r.Transcript
		t.UpdatedAt = m.now()
		return nil
	})
}

func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}
