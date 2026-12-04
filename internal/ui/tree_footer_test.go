package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func footerOf(m *treeModel) string {
	ls := lines(m)
	return ls[len(ls)-1]
}

func TestTreeFooterListsTheKeysOfTheSelectedRow(t *testing.T) {
	stopped := treeViews()
	stopped[1].Tasks[0].Status = task.StatusStopped
	missing := []task.WorkspaceView{{
		Workspace: workspace.Workspace{Name: "b"}, Missing: true, Status: "closed",
		Tasks: []task.Status{taskStatus("b", "gone", "claude", false, "closed")},
	}}

	tests := []struct {
		name  string
		views []task.WorkspaceView
		down  int
		want  string
	}{
		{"workspace", treeViews(), 0, "enter open · s start · e edit · d delete · ? help · q quit"},
		{"live task", treeViews(), 2, "enter go to · F finish · s start · ? help · q quit"},
		{"stopped task", stopped, 2, "enter reopen · R fresh · F finish · ? help · q quit"},
		{"closed task", missing, 1, "enter reopen · R fresh · F finish · ? help · q quit"},
		{"missing workspace", missing, 0, "select a task to finish it · ? help · q quit"},
		{"no workspaces", nil, 0, "n new · i import · ? help · q quit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestTree(t, TreeOptions{}, tt.views, 80, 24)
			for range tt.down {
				m.Update(press("j"))
			}
			if got := footerOf(m); got != tt.want {
				t.Errorf("footer = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestTreeFooterKeepsHelpAndQuitWhenNarrow(t *testing.T) {
	m := newTestTree(t, TreeOptions{}, treeViews(), 40, 24)
	if got := footerOf(m); !strings.HasSuffix(got, "? help · q quit") {
		t.Errorf("footer = %q, want it to end with the help and quit keys", got)
	}
}

func TestTreeFinishAndReopenOnAWorkspaceRowExplainThemselves(t *testing.T) {
	tests := []struct {
		name string
		key  string
		down int
		want string
	}{
		{"finish", "F", 1, "F finishes a task: select one of shop's tasks."},
		{"reopen", "R", 1, "R reopens a task: select one of shop's tasks."},
		{"finish without tasks", "F", 0, "infra has no tasks."},
		{"reopen without tasks", "R", 0, "infra has no tasks."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &finishRecorder{}
			m := newTestTree(t, TreeOptions{
				Finish: r.finish,
				Reopen: func(context.Context, task.ReopenOpts) (task.ReopenResult, error) {
					t.Error("reopen called")
					return task.ReopenResult{}, nil
				},
			}, treeViews(), 80, 24)
			for range tt.down {
				m.Update(press("j"))
			}
			_, cmd := m.Update(press(tt.key))
			if cmd != nil {
				t.Error("want no command")
			}
			if m.prompt != nil {
				t.Errorf("prompt = %q, want none", m.prompt.text)
			}
			if m.notice != tt.want {
				t.Errorf("notice = %q, want %q", m.notice, tt.want)
			}
		})
	}
}
