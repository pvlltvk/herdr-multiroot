package task

import (
	"context"
	"fmt"
	"os"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// Relaunch is the agent command of a task: run Argv in Dir with Env added
// to the caller's environment.
type Relaunch struct {
	Dir      string
	Argv     []string
	Env      []string
	Action   ReopenAction
	Warnings []string
}

// Relaunch works out, at launch time, how to bring back the agent of task
// taskID: resumed when its session is known and not fresh, else started
// anew, with the session id the adapter chose stored on the task, so a task
// closed before its agent reports can still be resumed. It writes the
// agent's launch files, so the command can run at once.
// Reopen and herdr's resume after a restart run it through `hook relaunch`,
// which keeps the env values out of shell history and herdr's session file.
func (m *Manager) Relaunch(_ context.Context, taskID string, fresh bool) (Relaunch, error) {
	st, err := m.Store.Load()
	if err != nil {
		return Relaunch{}, err
	}
	found := st.FindID(taskID)
	if found == nil {
		return Relaunch{}, fmt.Errorf("%w: %s", ErrTaskNotFound, taskID)
	}
	t := *found
	name := t.Workspace + "/" + t.Name
	w, err := m.Workspaces.Get(t.Workspace)
	if err != nil {
		return Relaunch{}, fmt.Errorf("task %s: %w", name, err)
	}
	if err := checkWorktrees(t); err != nil {
		return Relaunch{}, err
	}
	launch, action, err := m.reopenLaunch(t, w, fresh)
	if err != nil {
		return Relaunch{}, fmt.Errorf("task %s: %w", name, err)
	}
	if err := writeLaunchFiles(launch.Files); err != nil {
		return Relaunch{}, err
	}
	if launch.SessionID != "" {
		err := m.Store.Update(func(st *State) error {
			stored := st.FindID(t.ID)
			if stored == nil {
				return fmt.Errorf("%w: %s", ErrTaskNotFound, t.ID)
			}
			stored.AgentSessionID, stored.AgentTranscript = launch.SessionID, ""
			stored.UpdatedAt = m.now()
			return nil
		})
		if err != nil {
			return Relaunch{}, fmt.Errorf("task %s: store session %s: %w", name, launch.SessionID, err)
		}
	}
	return Relaunch{Dir: t.Dirs[0], Argv: launch.Argv, Env: taskEnv(t, w, launch), Action: action, Warnings: launch.Warnings}, nil
}

func checkWorktrees(t Task) error {
	if !t.Isolated {
		return nil
	}
	for _, d := range t.Dirs {
		if _, err := os.Stat(d); err != nil {
			return fmt.Errorf("task %s/%s: %s: %w", t.Workspace, t.Name, d, ErrWorktreeGone)
		}
	}
	return nil
}

func taskEnv(t Task, w workspace.Workspace, launch adapter.Launch) []string {
	env := append([]string{"MULTIROOT_TASK_ID=" + t.ID}, envList(w.Env)...)
	return append(env, launch.Env...)
}

// relaunchArgv is the command that runs Relaunch for task id.
func (m *Manager) relaunchArgv(id string, fresh bool) []string {
	argv := []string{m.Self, "hook", "relaunch"}
	if fresh {
		argv = append(argv, "--fresh")
	}
	return append(argv, id)
}
