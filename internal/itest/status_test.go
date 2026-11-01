//go:build integration

package itest

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type lsEntry struct {
	ID        string `json:"id"`
	Workspace string `json:"workspace"`
	Task      string `json:"task"`
	Agent     string `json:"agent"`
	Status    string `json:"status"`
	Herdr     struct {
		WorkspaceID string `json:"workspace_id"`
		TabID       string `json:"tab_id"`
		PaneID      string `json:"pane_id"`
	} `json:"herdr"`
}

func (e *env) ls() []lsEntry {
	e.t.Helper()
	var entries []lsEntry
	if err := json.Unmarshal([]byte(e.mustMultiroot("ls", "--json")), &entries); err != nil {
		e.t.Fatal(err)
	}
	return entries
}

func (e *env) statusOf(task string) string {
	for _, en := range e.ls() {
		if en.Task == task {
			return en.Status
		}
	}
	return ""
}

func TestStatus(t *testing.T) {
	e := newEnv(t)
	api := e.gitRepo("api")
	e.mustMultiroot("ws", "add", "shop", api)
	e.mustMultiroot("start", "shop", "t1", "--no-focus")

	// herdr reports the fake agent with status unknown: its screen matches
	// no agent state herdr recognises.
	eventually(t, 10*time.Second, "t1 to show its live agent status", func() bool { return e.statusOf("t1") == "unknown" })

	entries := e.ls()
	if len(entries) != 1 {
		t.Fatalf("ls --json = %+v, want one task", entries)
	}
	tk := e.state().Tasks[0]
	en := entries[0]
	if en.ID != tk.ID || en.Workspace != "shop" || en.Agent != "claude" || en.Herdr.TabID != tk.Herdr.TabID || en.Herdr.PaneID != tk.Herdr.PaneID || en.Herdr.WorkspaceID != tk.Herdr.WorkspaceID {
		t.Errorf("ls --json entry = %+v, state task = %+v", en, tk)
	}
	text := e.mustMultiroot("ls")
	if !strings.Contains(text, "t1") || !strings.Contains(text, "unknown") || !strings.Contains(text, "shop") {
		t.Errorf("ls output lacks the task row:\n%s", text)
	}

	e.herdrCmd("pane", "send-keys", tk.Herdr.PaneID, "C-c")
	eventually(t, 10*time.Second, "t1 to become stopped", func() bool { return e.statusOf("t1") == "stopped" })

	e.herdrCmd("tab", "close", tk.Herdr.TabID)
	eventually(t, 10*time.Second, "t1 to become closed", func() bool { return e.statusOf("t1") == "closed" })
}
