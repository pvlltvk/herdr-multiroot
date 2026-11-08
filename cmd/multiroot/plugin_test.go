package main

import "testing"

func TestHookWorkspace(t *testing.T) {
	tests := []struct {
		name, event, workspace, want string
	}{
		{"event hook", "workspace.focused", "w2", "w2"},
		{"startup hook refreshes all", "startup", "w1", ""},
		{"run by hand in a herdr pane refreshes all", "", "w1", ""},
		{"event without a workspace refreshes all", "pane.agent_status_changed", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HERDR_PLUGIN_EVENT", tt.event)
			t.Setenv("HERDR_WORKSPACE_ID", tt.workspace)
			if got := hookWorkspace(); got != tt.want {
				t.Errorf("hookWorkspace() = %q, want %q", got, tt.want)
			}
		})
	}
}
