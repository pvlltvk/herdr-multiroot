// Package task holds multiroot's task state and the task lifecycle.
package task

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

// StateVersion is the state.json format this build reads and writes.
const StateVersion = 1

var ErrUnsupportedVersion = errors.New("unsupported state version")

// HerdrRef holds the herdr ids of a task's open tab; empty when closed.
type HerdrRef struct {
	WorkspaceID string `json:"workspace_id,omitempty"`
	TabID       string `json:"tab_id,omitempty"`
	PaneID      string `json:"pane_id,omitempty"`
}

// Task is one agent bound to a workspace. It outlives its tab.
type Task struct {
	ID              string            `json:"id"`
	Workspace       string            `json:"workspace"`
	Name            string            `json:"task"`
	Agent           string            `json:"agent"`
	Isolated        bool              `json:"isolated"`
	Branch          string            `json:"branch,omitempty"`
	Base            map[string]string `json:"base,omitempty"`
	Dirs            []string          `json:"dirs"`
	AgentSessionID  string            `json:"agent_session_id,omitempty"`
	AgentTranscript string            `json:"agent_transcript,omitempty"`
	Herdr           HerdrRef          `json:"herdr"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

// WorkspaceState is what multiroot remembers about an opened workspace.
type WorkspaceState struct {
	HerdrWorkspaceID string `json:"herdr_workspace_id,omitempty"`
	// HomeTabID is the tab herdr created with the workspace, until a start
	// closes it or leaves it for good.
	HomeTabID string `json:"home_tab_id,omitempty"`
}

// State is the content of state.json.
type State struct {
	Version    int                       `json:"version"`
	Workspaces map[string]WorkspaceState `json:"workspaces"`
	Tasks      []Task                    `json:"tasks"`
}

func newState() *State {
	return &State{Version: StateVersion, Workspaces: map[string]WorkspaceState{}, Tasks: []Task{}}
}

// Find returns the task with the given name in a workspace, or nil.
func (s *State) Find(workspace, name string) *Task {
	for i := range s.Tasks {
		if s.Tasks[i].Workspace == workspace && s.Tasks[i].Name == name {
			return &s.Tasks[i]
		}
	}
	return nil
}

// FindID returns the task with the given id, or nil.
func (s *State) FindID(id string) *Task {
	for i := range s.Tasks {
		if s.Tasks[i].ID == id {
			return &s.Tasks[i]
		}
	}
	return nil
}

// TasksIn returns the tasks of a workspace in stored order.
func (s *State) TasksIn(workspace string) []Task {
	var tasks []Task
	for _, t := range s.Tasks {
		if t.Workspace == workspace {
			tasks = append(tasks, t)
		}
	}
	return tasks
}

// NewID returns a short random task id.
func NewID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
